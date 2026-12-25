package services

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	TOTPPeriod                 = 30 * time.Second
	TOTPEnrollmentLifetime     = 10 * time.Minute
	TwoFactorChallengeLifetime = 5 * time.Minute
	TwoFactorMaxAttempts       = 10
	TwoFactorLockDuration      = 5 * time.Minute
	RecoveryCodeCount          = 10
)

var (
	ErrTwoFactorNotEnabled       = errors.New("two-factor authentication is not enabled")
	ErrInvalidTwoFactorCode      = errors.New("invalid two-factor authentication code")
	ErrTwoFactorLocked           = errors.New("two-factor authentication is temporarily locked")
	ErrInvalidEnrollment         = errors.New("invalid or expired two-factor enrollment")
	ErrInvalidLoginChallenge     = errors.New("invalid or expired two-factor login challenge")
	ErrLoginChallengeCredentials = errors.New("login challenge credentials changed")
)

type TwoFactorStatus struct {
	Enabled                bool       `json:"enabled"`
	EnabledAt              *time.Time `json:"enabled_at,omitempty"`
	RecoveryCodesRemaining int64      `json:"recovery_codes_remaining"`
}

type TOTPEnrollment struct {
	EnrollmentToken string    `json:"enrollment_token"`
	OTPAuthURI      string    `json:"otpauth_uri"`
	QRCodeDataURL   string    `json:"qr_code_data_url"`
	ManualKey       string    `json:"manual_key"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type SecondFactorResult struct {
	RecoveryCodeUsed       bool  `json:"recovery_code_used"`
	RecoveryCodesRemaining int64 `json:"recovery_codes_remaining"`
}

type LoginChallengeInput struct {
	UserID string
	// CredentialsFingerprint is the user's fingerprint when the password was
	// checked. A challenge is void once the password changes.
	CredentialsFingerprint string
	PublicKeyJWK           string
	PublicKeyThumbprint    string
	DeviceName             string
	IPAddress              string
	ResponseMode           string
}

type LoginChallengeResult struct {
	Token     string
	ExpiresAt time.Time
}

type LoginChallengeCompletion func(
	tx *gorm.DB,
	challenge *models.UserLoginChallenge,
	secondFactor SecondFactorResult,
) error

func GetTwoFactorStatus(userID string) (TwoFactorStatus, error) {
	var credential models.UserTOTPCredential
	err := database.GetDB().First(&credential, "user_id = ?", userID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return TwoFactorStatus{}, nil
	}
	if err != nil {
		return TwoFactorStatus{}, err
	}

	status := TwoFactorStatus{
		Enabled:   credential.EnabledAt != nil && credential.Secret != "",
		EnabledAt: credential.EnabledAt,
	}
	if status.Enabled {
		if err := database.GetDB().Model(&models.UserRecoveryCode{}).
			Where("user_id = ? AND used_at IS NULL", userID).
			Count(&status.RecoveryCodesRemaining).Error; err != nil {
			return TwoFactorStatus{}, err
		}
	}
	return status, nil
}

func IsTwoFactorEnabled(userID string) (bool, error) {
	var count int64
	err := database.GetDB().Model(&models.UserTOTPCredential{}).
		Where("user_id = ? AND enabled_at IS NOT NULL AND secret_ciphertext <> ''", userID).
		Count(&count).Error
	return count > 0, err
}

// twoFactorEnabledCacheTTL bounds how long an enrolled account skips the
// database check in IsTwoFactorEnabledCached.
const twoFactorEnabledCacheTTL = 30 * time.Second

// twoFactorEnabledUntil maps a user ID to the time its cached "enrolled"
// answer expires.
var twoFactorEnabledUntil sync.Map

// IsTwoFactorEnabledCached answers IsTwoFactorEnabled for the per-request
// admin gate. Only "enrolled" is cached, so a new enrollment takes effect at
// once. Disabling or resetting two-factor clears the entry in this process;
// another process sees the change within the TTL, and both paths revoke the
// account's other sessions.
func IsTwoFactorEnabledCached(userID string) (bool, error) {
	if until, ok := twoFactorEnabledUntil.Load(userID); ok {
		if time.Now().Before(until.(time.Time)) {
			return true, nil
		}
		twoFactorEnabledUntil.Delete(userID)
	}
	enabled, err := IsTwoFactorEnabled(userID)
	if err == nil && enabled {
		twoFactorEnabledUntil.Store(userID, time.Now().Add(twoFactorEnabledCacheTTL))
	}
	return enabled, err
}

// TwoFactorEnrollmentRequired reports whether the two_factor_requirement
// setting covers the account and it has not enrolled an authenticator yet.
// Every way of acting as the account checks it: the admin API gate and the
// MCP server, whose existing connections would otherwise keep working.
func TwoFactorEnrollmentRequired(userID, role string) (bool, error) {
	if !GetSettings().TwoFactorRequiredForRole(role) {
		return false, nil
	}
	enabled, err := IsTwoFactorEnabledCached(userID)
	if err != nil {
		return false, err
	}
	return !enabled, nil
}

// forgetTwoFactorEnabled drops the cached answer after the account's
// authenticator is removed.
func forgetTwoFactorEnabled(userID string) {
	twoFactorEnabledUntil.Delete(userID)
}

func BeginTOTPEnrollment(userID, issuer, accountName string) (*TOTPEnrollment, error) {
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		issuer = "WalnutCMS"
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      issuer,
		AccountName: strings.TrimSpace(accountName),
		Period:      uint(TOTPPeriod.Seconds()),
		SecretSize:  20,
		Digits:      otp.DigitsSix,
		Algorithm:   otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, err
	}

	token, err := cmscrypto.RandomToken(32)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	expiresAt := now.Add(TOTPEnrollmentLifetime)

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var credential models.UserTOTPCredential
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&credential, "user_id = ?", userID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			credential = models.UserTOTPCredential{UserID: userID}
		} else if err != nil {
			return err
		}

		pendingTokenHash := cmscrypto.HashSHA256Hex(token)
		credential.PendingSecret = key.Secret()
		credential.PendingTokenHash = &pendingTokenHash
		credential.PendingExpiresAt = &expiresAt
		credential.PendingAttempts = 0
		return tx.Save(&credential).Error
	})
	if err != nil {
		return nil, err
	}

	image, err := key.Image(256, 256)
	if err != nil {
		return nil, err
	}
	var imageBuffer bytes.Buffer
	if err := png.Encode(&imageBuffer, image); err != nil {
		return nil, err
	}

	return &TOTPEnrollment{
		EnrollmentToken: token,
		OTPAuthURI:      key.URL(),
		QRCodeDataURL:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBuffer.Bytes()),
		ManualKey:       key.Secret(),
		ExpiresAt:       expiresAt,
	}, nil
}

func ConfirmTOTPEnrollment(userID, enrollmentToken, code, currentSessionID string) ([]string, bool, error) {
	var recoveryCodes []string
	replaced := false
	var authenticationErr error
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var credential models.UserTOTPCredential
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&credential, "user_id = ?", userID).Error; err != nil {
			return ErrInvalidEnrollment
		}
		now := time.Now()
		if credential.PendingSecret == "" ||
			credential.PendingTokenHash == nil ||
			credential.PendingExpiresAt == nil ||
			!credential.PendingExpiresAt.After(now) ||
			subtle.ConstantTimeCompare(
				[]byte(*credential.PendingTokenHash),
				[]byte(cmscrypto.HashSHA256Hex(strings.TrimSpace(enrollmentToken))),
			) != 1 {
			return ErrInvalidEnrollment
		}

		step, valid := matchingTOTPStep(credential.PendingSecret, code, now)
		if !valid {
			credential.PendingAttempts++
			if credential.PendingAttempts >= TwoFactorMaxAttempts {
				clearPendingEnrollment(&credential)
			}
			if err := tx.Save(&credential).Error; err != nil {
				return err
			}
			authenticationErr = ErrInvalidTwoFactorCode
			return nil
		}

		replaced = credential.EnabledAt != nil && credential.Secret != ""
		var recoveryErr error
		recoveryCodes, recoveryErr = replaceRecoveryCodes(tx, userID)
		if recoveryErr != nil {
			return recoveryErr
		}

		credential.Secret = credential.PendingSecret
		credential.EnabledAt = &now
		credential.LastUsedStep = &step
		credential.FailedAttempts = 0
		credential.LockedUntil = nil
		clearPendingEnrollment(&credential)
		if err := tx.Save(&credential).Error; err != nil {
			return err
		}
		if err := InvalidateEmailVerificationTokens(tx, userID); err != nil {
			return err
		}
		return RevokeOtherSessionsForUser(tx, userID, currentSessionID)
	})
	if err == nil && authenticationErr != nil {
		err = authenticationErr
	}
	return recoveryCodes, replaced, err
}

func RegenerateRecoveryCodes(userID string) ([]string, error) {
	var codes []string
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var credential models.UserTOTPCredential
		if err := tx.First(&credential, "user_id = ? AND enabled_at IS NOT NULL", userID).Error; err != nil {
			return ErrTwoFactorNotEnabled
		}
		var err error
		codes, err = replaceRecoveryCodes(tx, userID)
		return err
	})
	return codes, err
}

func DisableTwoFactor(userID, currentSessionID string) error {
	// Cleared even on failure: a stale "enrolled" answer is the unsafe one.
	defer forgetTwoFactorEnabled(userID)
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(&models.UserTOTPCredential{}, "user_id = ? AND enabled_at IS NOT NULL", userID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrTwoFactorNotEnabled
		}
		if err := tx.Delete(&models.UserRecoveryCode{}, "user_id = ?", userID).Error; err != nil {
			return err
		}
		if err := tx.Delete(&models.UserLoginChallenge{}, "user_id = ?", userID).Error; err != nil {
			return err
		}
		return RevokeOtherSessionsForUser(tx, userID, currentSessionID)
	})
}

func AdminResetTwoFactor(userID string) error {
	// Cleared even on failure: a stale "enrolled" answer is the unsafe one.
	defer forgetTwoFactorEnabled(userID)
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(&models.UserTOTPCredential{}, "user_id = ? AND enabled_at IS NOT NULL", userID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrTwoFactorNotEnabled
		}
		if err := tx.Delete(&models.UserRecoveryCode{}, "user_id = ?", userID).Error; err != nil {
			return err
		}
		if err := tx.Delete(&models.UserLoginChallenge{}, "user_id = ?", userID).Error; err != nil {
			return err
		}
		return RevokeSessionsForUser(tx, userID)
	})
}

func CreateTwoFactorLoginChallenge(input LoginChallengeInput) (*LoginChallengeResult, error) {
	token, err := cmscrypto.RandomToken(32)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	expiresAt := now.Add(TwoFactorChallengeLifetime)
	challenge := &models.UserLoginChallenge{
		UserID:                 input.UserID,
		TokenHash:              cmscrypto.HashSHA256Hex(token),
		CredentialsFingerprint: input.CredentialsFingerprint,
		PublicKeyJWK:           input.PublicKeyJWK,
		PublicKeyThumbprint:    input.PublicKeyThumbprint,
		DeviceName:             normalizedDeviceName(input.DeviceName),
		IPAddress:              strings.TrimSpace(input.IPAddress),
		ResponseMode:           input.ResponseMode,
		ExpiresAt:              expiresAt,
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ? OR consumed_at IS NOT NULL", now).
			Delete(&models.UserLoginChallenge{}).Error; err != nil {
			return err
		}
		return tx.Create(challenge).Error
	})
	if err != nil {
		return nil, err
	}
	return &LoginChallengeResult{Token: token, ExpiresAt: expiresAt}, nil
}

// CompleteTwoFactorLoginChallenge verifies and consumes a login challenge in
// the same transaction as completion. Callers should create the authenticated
// session and sign its token from completion so a failure rolls back the TOTP
// step or recovery code together with the challenge.
func CompleteTwoFactorLoginChallenge(
	token,
	code string,
	completion LoginChallengeCompletion,
) (*models.UserLoginChallenge, SecondFactorResult, error) {
	if completion == nil {
		return nil, SecondFactorResult{}, errors.New("login challenge completion is required")
	}
	var consumed models.UserLoginChallenge
	var secondFactor SecondFactorResult
	var authenticationErr error
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var challenge models.UserLoginChallenge
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&challenge, "token_hash = ?", cmscrypto.HashSHA256Hex(strings.TrimSpace(token))).Error; err != nil {
			return ErrInvalidLoginChallenge
		}
		now := time.Now()
		if challenge.ConsumedAt != nil || !challenge.ExpiresAt.After(now) ||
			challenge.Attempts >= TwoFactorMaxAttempts {
			return ErrInvalidLoginChallenge
		}

		var user models.User
		if err := tx.First(&user, "id = ?", challenge.UserID).Error; err != nil {
			return ErrInvalidLoginChallenge
		}
		if subtle.ConstantTimeCompare(
			[]byte(challenge.CredentialsFingerprint),
			[]byte(user.CredentialsFingerprint()),
		) != 1 {
			return ErrLoginChallengeCredentials
		}

		var err error
		secondFactor, err = verifySecondFactorTx(tx, challenge.UserID, code, now)
		if err != nil {
			challenge.Attempts++
			if saveErr := tx.Model(&challenge).Update("attempts", challenge.Attempts).Error; saveErr != nil {
				return saveErr
			}
			if isTwoFactorAuthenticationError(err) {
				authenticationErr = err
				return nil
			}
			return err
		}

		if err := completion(tx, &challenge, secondFactor); err != nil {
			return err
		}
		challenge.ConsumedAt = &now
		if err := tx.Save(&challenge).Error; err != nil {
			return err
		}
		consumed = challenge
		return nil
	})
	if err == nil && authenticationErr != nil {
		err = authenticationErr
	}
	return &consumed, secondFactor, err
}

func VerifySecondFactor(userID, code string) (SecondFactorResult, error) {
	var result SecondFactorResult
	var authenticationErr error
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var verifyErr error
		result, verifyErr = verifySecondFactorTx(tx, userID, code, time.Now())
		if isTwoFactorAuthenticationError(verifyErr) {
			authenticationErr = verifyErr
			return nil
		}
		return verifyErr
	})
	if err == nil && authenticationErr != nil {
		err = authenticationErr
	}
	return result, err
}

func verifySecondFactorTx(tx *gorm.DB, userID, code string, now time.Time) (SecondFactorResult, error) {
	return verifySecondFactorWithPolicyTx(tx, userID, code, now, true)
}

func verifySecondFactorWithPolicyTx(tx *gorm.DB, userID, code string, now time.Time, allowRecovery bool) (SecondFactorResult, error) {
	var credential models.UserTOTPCredential
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&credential, "user_id = ? AND enabled_at IS NOT NULL", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return SecondFactorResult{}, ErrTwoFactorNotEnabled
		}
		return SecondFactorResult{}, err
	}

	if credential.LockedUntil != nil && credential.LockedUntil.After(now) {
		return SecondFactorResult{}, ErrTwoFactorLocked
	}
	if credential.LockedUntil != nil {
		credential.LockedUntil = nil
		credential.FailedAttempts = 0
	}

	normalized := normalizeCode(code)
	if !allowRecovery && (len(code) != 6 || !onlyDigits(code)) {
		normalized = ""
	}
	if len(normalized) == 6 && onlyDigits(normalized) {
		step, valid := matchingTOTPStep(credential.Secret, normalized, now)
		if valid && (credential.LastUsedStep == nil || step > *credential.LastUsedStep) {
			credential.LastUsedStep = &step
			credential.FailedAttempts = 0
			credential.LockedUntil = nil
			if err := tx.Save(&credential).Error; err != nil {
				return SecondFactorResult{}, err
			}
			remaining, err := countRecoveryCodes(tx, userID)
			return SecondFactorResult{RecoveryCodesRemaining: remaining}, err
		}
	} else if allowRecovery && normalized != "" {
		codeHash := cmscrypto.HashSHA256Hex(normalized)
		var recovery models.UserRecoveryCode
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&recovery, "user_id = ? AND code_hash = ? AND used_at IS NULL", userID, codeHash).Error
		if err == nil {
			recovery.UsedAt = &now
			if err := tx.Save(&recovery).Error; err != nil {
				return SecondFactorResult{}, err
			}
			credential.FailedAttempts = 0
			credential.LockedUntil = nil
			if err := tx.Save(&credential).Error; err != nil {
				return SecondFactorResult{}, err
			}
			remaining, err := countRecoveryCodes(tx, userID)
			return SecondFactorResult{RecoveryCodeUsed: true, RecoveryCodesRemaining: remaining}, err
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return SecondFactorResult{}, err
		}
	}

	credential.FailedAttempts++
	if credential.FailedAttempts >= TwoFactorMaxAttempts {
		lockedUntil := now.Add(TwoFactorLockDuration)
		credential.LockedUntil = &lockedUntil
	}
	if err := tx.Save(&credential).Error; err != nil {
		return SecondFactorResult{}, err
	}
	return SecondFactorResult{}, ErrInvalidTwoFactorCode
}

func replaceRecoveryCodes(tx *gorm.DB, userID string) ([]string, error) {
	if err := tx.Delete(&models.UserRecoveryCode{}, "user_id = ?", userID).Error; err != nil {
		return nil, err
	}
	codes := make([]string, 0, RecoveryCodeCount)
	rows := make([]models.UserRecoveryCode, 0, RecoveryCodeCount)
	for range RecoveryCodeCount {
		code, err := randomRecoveryCode()
		if err != nil {
			return nil, err
		}
		codes = append(codes, formatRecoveryCode(code))
		rows = append(rows, models.UserRecoveryCode{
			UserID:   userID,
			CodeHash: cmscrypto.HashSHA256Hex(code),
		})
	}
	if err := tx.Create(&rows).Error; err != nil {
		return nil, err
	}
	return codes, nil
}

func countRecoveryCodes(tx *gorm.DB, userID string) (int64, error) {
	var count int64
	err := tx.Model(&models.UserRecoveryCode{}).
		Where("user_id = ? AND used_at IS NULL", userID).
		Count(&count).Error
	return count, err
}

func matchingTOTPStep(secret, code string, now time.Time) (int64, bool) {
	opts := totp.ValidateOpts{
		Period:    uint(TOTPPeriod.Seconds()),
		Skew:      0,
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	}
	currentStep := now.Unix() / int64(TOTPPeriod.Seconds())
	for offset := int64(-1); offset <= 1; offset++ {
		candidate, err := totp.GenerateCodeCustom(secret, now.Add(time.Duration(offset)*TOTPPeriod), opts)
		if err == nil && subtle.ConstantTimeCompare([]byte(candidate), []byte(code)) == 1 {
			return currentStep + offset, true
		}
	}
	return 0, false
}

func clearPendingEnrollment(credential *models.UserTOTPCredential) {
	credential.PendingSecret = ""
	credential.PendingTokenHash = nil
	credential.PendingExpiresAt = nil
	credential.PendingAttempts = 0
}

func randomRecoveryCode() (string, error) {
	value := make([]byte, 15)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(value), nil
}

func formatRecoveryCode(code string) string {
	var parts []string
	for len(code) > 4 {
		parts = append(parts, code[:4])
		code = code[4:]
	}
	if code != "" {
		parts = append(parts, code)
	}
	return strings.Join(parts, "-")
}

func normalizeCode(value string) string {
	replacer := strings.NewReplacer("-", "", " ", "")
	return strings.ToUpper(replacer.Replace(strings.TrimSpace(value)))
}

func onlyDigits(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func isTwoFactorAuthenticationError(err error) bool {
	return errors.Is(err, ErrInvalidTwoFactorCode) ||
		errors.Is(err, ErrTwoFactorLocked) ||
		errors.Is(err, ErrTwoFactorNotEnabled)
}
