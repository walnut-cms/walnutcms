package systemupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

func (a *Agent) configureLocalStorage() error {
	directory, err := readEnvironmentValue(a.config.NativeEnvFile, "LOCAL_STORAGE_DIR")
	if err != nil && a.config.Deployment.MediaDirectory != "" {
		directory, err = a.config.Deployment.MediaDirectory, nil
	}
	if err != nil || directory == "" {
		return errors.New("LOCAL_STORAGE_DIR is not set in the installation environment")
	}
	if !filepath.IsAbs(directory) {
		return errors.New("LOCAL_STORAGE_DIR is not an absolute path")
	}
	if _, err := os.Stat(directory); err != nil {
		return fmt.Errorf("the local storage directory is not available: %w", err)
	}
	appURL, err := readEnvironmentValue(a.config.NativeEnvFile, "APP_URL")
	if err != nil {
		return err
	}
	return storage.ConfigureLocal(directory, appURL)
}
