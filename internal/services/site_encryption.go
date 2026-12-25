package services

import (
	"log/slog"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// BackfillSiteCredentialEncryptionWithDB rewrites any site rows whose storage
// credentials are still stored as plaintext so that they become encrypted at
// rest. Encryption happens in Go (via the Site GORM hooks), so this cannot be a
// pure SQL migration; instead we locate rows with un-prefixed secret columns and
// re-save them, which triggers BeforeSave encryption. It is idempotent and safe
// to run on every startup.
//
// Raw SQL note: the ONLY intentional raw SQL against credential columns is the
// LIKE 'enc::%' predicate below used to find plaintext rows. Application code
// must not SELECT/UPDATE these columns as plaintext outside GORM hooks + this
// backfill. Audit any new SQL touching r2_access_key, r2_secret_key,
// s3_access_key, or s3_secret_key carefully.
func BackfillSiteCredentialEncryptionWithDB(db *gorm.DB) error {
	if db == nil {
		return nil
	}

	// Identify rows that still hold plaintext in any secret column. The encrypted
	// form always carries the "enc::" prefix.
	const needsEncryption = `
		(r2_access_key <> '' AND r2_access_key NOT LIKE 'enc::%') OR
		(r2_secret_key <> '' AND r2_secret_key NOT LIKE 'enc::%') OR
		(s3_access_key <> '' AND s3_access_key NOT LIKE 'enc::%') OR
		(s3_secret_key <> '' AND s3_secret_key NOT LIKE 'enc::%')`

	var ids []string
	if err := db.Model(&models.Site{}).Where(needsEncryption).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}

	if !crypto.Initialized() {
		slog.Warn("Sites have plaintext storage credentials but the encryption key is not initialized; skipping backfill", "sites", len(ids))
		return nil
	}

	for _, id := range ids {
		var site models.Site
		// AfterFind leaves legacy plaintext untouched; Save then encrypts it.
		if err := db.First(&site, "id = ?", id).Error; err != nil {
			return err
		}
		if err := db.Save(&site).Error; err != nil {
			return err
		}
	}

	slog.Info("Encrypted site storage credentials", "sites", len(ids))
	return nil
}
