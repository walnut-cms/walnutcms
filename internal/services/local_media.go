package services

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// LocalMediaFiles calls visit with every file the database keeps in local
// storage, live assets and ready variants, as a slash-separated path relative
// to the local storage directory.
func LocalMediaFiles(ctx context.Context, db *gorm.DB, visit func(relative string) error) error {
	rows, err := db.WithContext(ctx).Raw(`SELECT site_id, storage_key FROM assets
			WHERE storage_provider = @provider AND deletion_pending = FALSE
		UNION ALL
		SELECT site_id, storage_key FROM asset_variants
			WHERE storage_provider = @provider AND deletion_pending = FALSE AND status = 'ready'`,
		sql.Named("provider", string(models.StorageProviderLocal))).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var siteID, key string
		if err := rows.Scan(&siteID, &key); err != nil {
			return err
		}
		if err := visit(siteID + "/" + key); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CountLocalMedia returns how many files the database keeps in local storage,
// and how many of them are missing from directory. With no directory, every
// file counts as missing.
func CountLocalMedia(ctx context.Context, db *gorm.DB, directory string) (total, missing int, err error) {
	err = LocalMediaFiles(ctx, db, func(relative string) error {
		total++
		if directory == "" {
			missing++
		} else if _, statErr := os.Stat(filepath.Join(directory, filepath.FromSlash(relative))); statErr != nil {
			missing++
		}
		return nil
	})
	return total, missing, err
}
