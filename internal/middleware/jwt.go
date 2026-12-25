package middleware

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/deviceproof"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

var jwtSecret []byte

type contextKey string

const UserContextKey contextKey = "user"
const SiteAccessContextKey contextKey = "site_access"
const AuthCookieName = "cms_auth_token"
const DeviceProofHeaderName = "X-CMS-Device-Proof"

const (
	jwtIssuer   = "cms-admin"
	jwtAudience = "cms-admin-ui"
)

type AuthUser struct {
	ID                 string
	Email              string
	Role               string
	MustChangePassword bool
	SessionID          string
	Session            *models.UserSession
}

type SiteAccess struct {
	SiteID string
	Role   string
}

type Claims struct {
	UserID                 string `json:"user_id"`
	Email                  string `json:"email"`
	Role                   string `json:"role"`
	SessionID              string `json:"session_id"`
	CredentialsFingerprint string `json:"credentials_fingerprint"`
	Confirmation           struct {
		JKT string `json:"jkt"`
	} `json:"cnf"`
	jwt.RegisteredClaims
}

type deviceProofClaims struct {
	SessionID string `json:"sid"`
	Method    string `json:"m"`
	Target    string `json:"u"`
	TokenHash string `json:"ath,omitempty"`
	jwt.RegisteredClaims
}

const (
	deviceProofType      = "cms-device-proof+jwt"
	deviceProofClockSkew = time.Minute
)

func InitJWT(secret string) {
	jwtSecret = []byte(secret)
}

// GenerateToken creates a JWT bound to one server-side device session. The
// token expires with the session, so both follow the lifetime that was in
// force when the session was created.
func GenerateToken(user *models.User, session *models.UserSession) (string, error) {
	if session == nil {
		return "", errors.New("device session is required")
	}
	now := time.Now()
	sessionID := session.ID
	claims := &Claims{
		UserID:                 user.ID,
		Email:                  user.Email,
		Role:                   user.Role,
		SessionID:              sessionID,
		CredentialsFingerprint: user.CredentialsFingerprint(),
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{jwtAudience},
			ExpiresAt: jwt.NewNumericDate(session.ExpiresAt),
			ID:        sessionID,
			IssuedAt:  jwt.NewNumericDate(now),
			Issuer:    jwtIssuer,
			NotBefore: jwt.NewNumericDate(now),
			Subject:   user.ID,
		},
	}
	claims.Confirmation.JKT = session.PublicKeyThumbprint

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(jwtSecret)
}

func JWTAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var tokenString string
		authorizationMode := false

		if cookie, err := r.Cookie(AuthCookieName); err == nil {
			tokenString = cookie.Value
		}

		if tokenString == "" {
			authHeader := r.Header.Get("Authorization")
			if authHeader != "" {
				tokenString = strings.TrimPrefix(authHeader, "Bearer ")
				if tokenString == authHeader {
					tokenString = "" // Invalid format
				} else {
					authorizationMode = true
				}
			}
		}

		if tokenString == "" {
			response.Unauthorized(w, "Authentication required")
			return
		}

		claims := &Claims{}
		token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, jwt.ErrSignatureInvalid
			}
			return jwtSecret, nil
		},
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithIssuer(jwtIssuer),
			jwt.WithAudience(jwtAudience),
			jwt.WithExpirationRequired(),
			jwt.WithIssuedAt(),
		)

		if err != nil || !token.Valid ||
			claims.UserID == "" ||
			claims.Subject != claims.UserID ||
			claims.SessionID == "" ||
			claims.ID != claims.SessionID ||
			claims.Confirmation.JKT == "" {
			response.Unauthorized(w, "Invalid or expired token")
			return
		}

		// The session row brings its user along. Only a refused session costs
		// a second lookup, so the account's own problem is still reported first.
		var dbUser models.User
		session, sessionErr := services.ValidateUserSession(claims.SessionID, claims.UserID)
		if sessionErr == nil {
			dbUser = session.User
		} else if err := database.GetDB().First(&dbUser, "id = ?", claims.UserID).Error; err != nil {
			response.Unauthorized(w, "User not found")
			return
		}

		if !dbUser.IsActive {
			response.Unauthorized(w, "Account is disabled")
			return
		}
		if subtle.ConstantTimeCompare(
			[]byte(claims.CredentialsFingerprint),
			[]byte(dbUser.CredentialsFingerprint()),
		) != 1 {
			response.Unauthorized(w, "Session is no longer valid")
			return
		}

		if sessionErr != nil {
			response.Unauthorized(w, "Device session is no longer valid")
			return
		}
		if subtle.ConstantTimeCompare(
			[]byte(claims.Confirmation.JKT),
			[]byte(session.PublicKeyThumbprint),
		) != 1 {
			response.Unauthorized(w, "Device session is no longer valid")
			return
		}
		publicKey, _, parsedThumbprint, err := deviceproof.ParsePublicJWK(json.RawMessage(strings.TrimSpace(session.PublicKeyJWK)))
		if err != nil || subtle.ConstantTimeCompare(
			[]byte(parsedThumbprint),
			[]byte(session.PublicKeyThumbprint),
		) != 1 {
			response.Error(w, http.StatusUnauthorized, "device_proof_invalid", "A valid device proof is required")
			return
		}
		validProof, proofErr := validateDeviceProof(r, tokenString, authorizationMode, session, publicKey)
		if proofErr != nil {
			response.Error(w, http.StatusServiceUnavailable, "device_proof_backend_unavailable", "Device proof validation is temporarily unavailable")
			return
		}
		if !validProof {
			response.Error(w, http.StatusUnauthorized, "device_proof_invalid", "A valid device proof is required")
			return
		}

		if session.HasPendingPasswordChange(time.Now()) && !pendingPasswordRouteAllowed(r) {
			response.Error(w, http.StatusForbidden, "password_change_pending", "Verify your pending password change to continue")
			return
		}

		switch services.GetSettings().AccountAccessPolicy().Check(&dbUser) {
		case services.AccountDisabled:
			response.Unauthorized(w, "Account is disabled")
			return
		case services.AccountEmailNotVerified:
			response.Unauthorized(w, "Email verification required")
			return
		case services.AccountPendingApproval:
			response.Unauthorized(w, "Account approval required")
			return
		}

		user := &AuthUser{
			ID:                 dbUser.ID,
			Email:              dbUser.Email,
			Role:               dbUser.Role,
			MustChangePassword: dbUser.MustChangePassword,
			SessionID:          session.ID,
			Session:            session,
		}

		ctx := context.WithValue(r.Context(), UserContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func validateDeviceProof(
	r *http.Request,
	accessToken string,
	authorizationMode bool,
	session *models.UserSession,
	publicKey *ecdsa.PublicKey,
) (bool, error) {
	proofValue := strings.TrimSpace(r.Header.Get(DeviceProofHeaderName))
	if proofValue == "" || session == nil || publicKey == nil {
		return false, nil
	}

	claims := &deviceProofClaims{}
	token, err := jwt.ParseWithClaims(
		proofValue,
		claims,
		func(token *jwt.Token) (interface{}, error) {
			if token.Method != jwt.SigningMethodES256 ||
				token.Header["typ"] != deviceProofType ||
				token.Header["kid"] != session.PublicKeyThumbprint {
				return nil, jwt.ErrSignatureInvalid
			}
			return publicKey, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(deviceProofClockSkew),
	)
	if err != nil || !token.Valid || claims.IssuedAt == nil ||
		claims.ID == "" || claims.SessionID != session.ID ||
		claims.Method != strings.ToUpper(r.Method) ||
		claims.Target != requestProofTarget(r) {
		return false, nil
	}

	now := time.Now()
	issuedAt := claims.IssuedAt.Time
	if issuedAt.Before(now.Add(-deviceProofClockSkew)) ||
		issuedAt.After(now.Add(deviceProofClockSkew)) {
		return false, nil
	}
	if authorizationMode {
		expectedHash := sha256.Sum256([]byte(accessToken))
		expected := base64.RawURLEncoding.EncodeToString(expectedHash[:])
		if subtle.ConstantTimeCompare([]byte(claims.TokenHash), []byte(expected)) != 1 {
			return false, nil
		}
	} else if claims.TokenHash != "" {
		return false, nil
	}

	return services.RecordDeviceProofWithDB(database.GetDB(), session.ID, claims.ID, now)
}

func requestProofTarget(r *http.Request) string {
	target := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	return target
}

func RequireRecentReauthentication(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r.Context())
		if user == nil {
			response.Unauthorized(w, "Authentication required")
			return
		}
		if !services.IsRecentlyReauthenticated(user.Session, time.Now()) {
			discardRejectedBody(r)
			response.Error(
				w,
				http.StatusForbidden,
				"reauthentication_required",
				"Confirm your password to continue",
			)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// maxDiscardedRejectedBodyBytes bounds how much of a rejected request body is
// read. It covers the largest reauthentication-protected upload (a sidecar
// package).
const maxDiscardedRejectedBodyBytes int64 = 300 << 20

// discardRejectedBody reads the rest of a request body before an early
// rejection. Answering while the client is still uploading makes the server
// close the connection on unread data, and browsers and proxies then report
// a reset instead of the response, so the client never learns it must
// reauthenticate and retry.
func discardRejectedBody(r *http.Request) {
	if r.Body == nil || r.Body == http.NoBody {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxDiscardedRejectedBodyBytes))
}

func GetUser(ctx context.Context) *AuthUser {
	user, ok := ctx.Value(UserContextKey).(*AuthUser)
	if !ok {
		return nil
	}
	return user
}

func GetSiteAccess(ctx context.Context) *SiteAccess {
	siteAccess, ok := ctx.Value(SiteAccessContextKey).(*SiteAccess)
	if !ok {
		return nil
	}
	return siteAccess
}

func RequirePasswordChangeCompleted(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r.Context())
		if user == nil {
			response.Unauthorized(w, "Authentication required")
			return
		}

		if user.MustChangePassword {
			response.Error(w, http.StatusForbidden, "password_change_required", "You must change your password before continuing")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// Only these session operations may proceed while a password awaits TOTP.
func pendingPasswordRouteAllowed(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/auth/me", "GET /api/auth/change-password", "POST /api/auth/change-password/confirm", "POST /api/auth/logout":
		return true
	default:
		return false
	}
}
