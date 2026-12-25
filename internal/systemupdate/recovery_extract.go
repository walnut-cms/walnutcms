package systemupdate

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// A failed extraction has no database effects. Keep its partial files for
// diagnostics and retry from the authenticated archive without overwriting it.
func (a *Agent) ensureRecoveryExtraction(operationID, destination string, point RecoveryPoint) error {
	info, err := os.Lstat(destination)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("recovery extraction path is not a private directory")
		}
		if err := verifyRecoveryPointFiles(destination, point); err == nil {
			return nil
		}
		// Verify the archive before moving any partial extraction aside.
		if _, _, _, err := a.loadVerifiedRecoveryPoint(operationID); err != nil {
			return err
		}
		if err := os.Rename(destination, destination+".incomplete-"+time.Now().UTC().Format("20060102T150405.000000000")); err != nil {
			return err
		}
		if err := syncStateDirectory(filepath.Dir(destination)); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := a.ExtractRecoveryPoint(operationID, destination); err != nil {
		return err
	}
	return verifyRecoveryPointFiles(destination, point)
}

func (a *Agent) loadVerifiedRecoveryPoint(operationID string) (RecoveryPoint, string, []byte, error) {
	if !validOperationID(operationID) {
		return RecoveryPoint{}, "", nil, errors.New("recovery operation ID is invalid")
	}
	root := filepath.Join(a.config.StateDir, "recovery", operationID)
	body, err := os.ReadFile(filepath.Join(root, "point.json"))
	if err != nil {
		return RecoveryPoint{}, "", nil, err
	}
	var point RecoveryPoint
	if err := json.Unmarshal(body, &point); err != nil {
		return RecoveryPoint{}, "", nil, err
	}
	if point.OperationID != operationID || point.Archive.Path != "archive.wcrp" || point.OffhostReference == "" {
		return RecoveryPoint{}, "", nil, errors.New("recovery point is incomplete or belongs to another operation")
	}
	path := filepath.Join(root, point.Archive.Path)
	archive, err := inspectRecoveryFile(root, path)
	if err != nil || archive != point.Archive {
		return RecoveryPoint{}, "", nil, errors.New("local recovery archive failed its recorded checksum")
	}
	key, err := recoveryEncryptionKey(a.config.NativeEnvFile)
	if err != nil {
		return RecoveryPoint{}, "", nil, err
	}
	if err := verifyEncryptedRecoveryArchive(path, point, key); err != nil {
		return RecoveryPoint{}, "", nil, err
	}
	return point, path, key, nil
}

// ExtractRecoveryPoint decrypts a verified archive into a newly created,
// root-only directory. It never replaces the active database or asset store.
func (a *Agent) ExtractRecoveryPoint(operationID, destination string) error {
	point, archivePath, key, err := a.loadVerifiedRecoveryPoint(operationID)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(destination) {
		return errors.New("recovery extraction destination must be an absolute path")
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		return fmt.Errorf("create exclusive recovery extraction directory: %w", err)
	}
	input, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer input.Close()
	decrypted, err := newEncryptedRecoveryReader(input, key)
	if err != nil {
		return err
	}
	reader := tar.NewReader(decrypted)
	expected := map[string]RecoveryFile{"point.json": {Path: "point.json"}}
	for _, file := range append([]RecoveryFile{point.Dump}, point.Files...) {
		expected[filepath.ToSlash(file.Path)] = file
	}
	seen := make(map[string]bool, len(expected))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		expectedFile, exists := expected[header.Name]
		if !exists || seen[header.Name] || header.Typeflag != tar.TypeReg ||
			!filepath.IsLocal(filepath.FromSlash(header.Name)) {
			return fmt.Errorf("recovery archive entry %q is not allowed", header.Name)
		}
		seen[header.Name] = true
		path := filepath.Join(destination, filepath.FromSlash(header.Name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		hash := sha256.New()
		size, copyErr := io.Copy(io.MultiWriter(output, hash), reader)
		if err := errors.Join(copyErr, output.Sync(), output.Close()); err != nil {
			return err
		}
		if header.Name != "point.json" &&
			(size != expectedFile.Size || hex.EncodeToString(hash.Sum(nil)) != expectedFile.SHA256) {
			return fmt.Errorf("recovery archive entry %q failed integrity verification", header.Name)
		}
	}
	if len(seen) != len(expected) {
		return errors.New("recovery archive is missing required entries")
	}
	if _, err := io.Copy(io.Discard, decrypted); err != nil {
		return err
	}
	return nil
}

func archivedRecoveryFile(point RecoveryPoint, name string) (RecoveryFile, bool) {
	for _, file := range point.Files {
		if filepath.ToSlash(file.Path) == name {
			return file, true
		}
	}
	return RecoveryFile{}, false
}

// copyArchivedRecoveryFile streams one inventoried file out of an encrypted
// recovery archive. Output is only trustworthy when it returns nil: size and
// checksum are verified against the authenticated inventory at the end.
func copyArchivedRecoveryFile(point RecoveryPoint, archivePath string, key []byte, name string, output io.Writer) error {
	expected, found := archivedRecoveryFile(point, name)
	if !found {
		return fmt.Errorf("recovery archive does not contain %s", name)
	}
	input, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer input.Close()
	decrypted, err := newEncryptedRecoveryReader(input, key)
	if err != nil {
		return err
	}
	reader := tar.NewReader(decrypted)
	copied := false
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if header.Name != name {
			continue
		}
		if copied || header.Typeflag != tar.TypeReg || header.Size != expected.Size {
			return fmt.Errorf("recovery archive entry %s is invalid", name)
		}
		copied = true
		hash := sha256.New()
		size, err := io.Copy(io.MultiWriter(output, hash), reader)
		if err != nil {
			return err
		}
		if size != expected.Size || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
			return fmt.Errorf("recovered %s failed checksum verification", name)
		}
	}
	if !copied {
		return fmt.Errorf("recovery archive has no %s entry", name)
	}
	// Reading to the end authenticates the archive's final frame.
	if _, err := io.Copy(io.Discard, decrypted); err != nil {
		return err
	}
	return nil
}
