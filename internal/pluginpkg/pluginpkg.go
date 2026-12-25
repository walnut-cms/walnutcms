// Package pluginpkg reads, validates, and extracts sidecar plugin packages
// (.cms-plugin.zip). The CMS inspects packages at install time without
// extracting them; the plugin runner extracts them into its own cache. Both
// sides share these limits so a package accepted by one is safe for the other.
package pluginpkg

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
)

var ErrInvalid = errors.New("invalid plugin package")

const (
	MaxPackageBytes         int64 = 256 << 20
	maxEntries                    = 4096
	maxEntryBytes           int64 = 512 << 20
	maxExpandedBytes        int64 = 1 << 30
	extractedFileMode             = 0o644
	extractedExecutableMode       = 0o755
	extractedDirectoryMode        = 0o755
)

// Inspection is what the CMS learns from a package without extracting it.
type Inspection struct {
	Manifest pluginmanifest.Manifest
	Checksum string
	Size     int64
}

// Inspect validates the archive layout and manifest. Every declared
// entrypoint must exist as a regular file so a runner on any declared
// platform can start the plugin.
func Inspect(zipPath string) (Inspection, error) {
	info, err := os.Stat(zipPath)
	if err != nil {
		return Inspection{}, err
	}
	if info.Size() <= 0 || info.Size() > MaxPackageBytes {
		return Inspection{}, invalid("package must be between 1 byte and %d MiB", MaxPackageBytes>>20)
	}
	checksum, err := FileSHA256(zipPath)
	if err != nil {
		return Inspection{}, err
	}

	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return Inspection{}, invalid("open zip: %v", err)
	}
	defer reader.Close()

	files, err := validateEntries(reader.File)
	if err != nil {
		return Inspection{}, err
	}
	manifestFile, ok := files[pluginmanifest.FileName]
	if !ok {
		return Inspection{}, invalid("%s is required at the package root", pluginmanifest.FileName)
	}
	manifest, err := readManifest(manifestFile)
	if err != nil {
		return Inspection{}, err
	}
	for platform, entry := range manifest.Entrypoints {
		if _, ok := files[entry]; !ok {
			return Inspection{}, invalid("entrypoint for %s is missing: %s", platform, entry)
		}
	}
	return Inspection{Manifest: manifest, Checksum: checksum, Size: info.Size()}, nil
}

// Extract unpacks zipPath into dest, which must not exist yet or be empty.
// The entrypoint for the current platform is made executable.
func Extract(zipPath, dest string, entrypoint string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return invalid("open zip: %v", err)
	}
	defer reader.Close()

	files, err := validateEntries(reader.File)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, extractedDirectoryMode); err != nil {
		return err
	}

	var expanded int64
	for _, file := range reader.File {
		rel, err := pluginmanifest.CleanPackagePath(file.Name)
		if err != nil {
			return invalid("unsafe path %s", file.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if err := EnsureWithin(dest, target); err != nil {
			return err
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, extractedDirectoryMode); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), extractedDirectoryMode); err != nil {
			return err
		}
		mode := os.FileMode(extractedFileMode)
		if rel == entrypoint && runtime.GOOS != "windows" {
			mode = extractedExecutableMode
		}
		written, err := extractFile(file, target, mode, maxExpandedBytes-expanded)
		if err != nil {
			return err
		}
		expanded += written
	}
	if entrypoint != "" {
		if _, ok := files[entrypoint]; !ok {
			return invalid("entrypoint is missing: %s", entrypoint)
		}
	}
	return nil
}

func extractFile(file *zip.File, target string, mode os.FileMode, remaining int64) (int64, error) {
	src, err := file.Open()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	limit := min(maxEntryBytes, remaining)
	written, copyErr := io.Copy(dst, &io.LimitedReader{R: src, N: limit + 1})
	closeErr := dst.Close()
	if copyErr != nil {
		return written, copyErr
	}
	if written > limit {
		return written, invalid("expanded package exceeds its size limit")
	}
	return written, closeErr
}

// validateEntries checks counts, sizes, paths, and file types, and returns
// the regular files keyed by their clean package path.
func validateEntries(entries []*zip.File) (map[string]*zip.File, error) {
	if len(entries) > maxEntries {
		return nil, invalid("package contains more than %d entries", maxEntries)
	}
	files := make(map[string]*zip.File, len(entries))
	var expanded uint64
	for _, file := range entries {
		rel, err := pluginmanifest.CleanPackagePath(file.Name)
		if err != nil {
			return nil, invalid("unsafe path %s", file.Name)
		}
		mode := file.FileInfo().Mode()
		if mode&os.ModeSymlink != 0 {
			return nil, invalid("symlinks are not allowed: %s", file.Name)
		}
		if file.FileInfo().IsDir() {
			continue
		}
		if !mode.IsRegular() {
			return nil, invalid("only regular files are allowed: %s", file.Name)
		}
		if file.UncompressedSize64 > uint64(maxEntryBytes) {
			return nil, invalid("entry %s exceeds the expanded size limit", file.Name)
		}
		expanded += file.UncompressedSize64
		if expanded > uint64(maxExpandedBytes) {
			return nil, invalid("expanded package exceeds %d MiB", maxExpandedBytes>>20)
		}
		if _, duplicate := files[rel]; duplicate {
			return nil, invalid("duplicate entry %s", rel)
		}
		files[rel] = file
	}
	return files, nil
}

func readManifest(file *zip.File) (pluginmanifest.Manifest, error) {
	rc, err := file.Open()
	if err != nil {
		return pluginmanifest.Manifest{}, err
	}
	defer rc.Close()
	normalized, err := pluginmanifest.Parse(rc)
	if err != nil {
		return pluginmanifest.Manifest{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return normalized, nil
}

func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// EnsureWithin rejects target paths that escape base.
func EnsureWithin(base, target string) error {
	baseAbs, err := filepath.Abs(base)
	if err != nil {
		return err
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return invalid("path escapes its directory")
	}
	return nil
}

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}
