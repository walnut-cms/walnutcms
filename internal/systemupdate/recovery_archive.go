package systemupdate

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

const recoveryChunkSize = 1 << 20

var recoveryMagic = []byte("WCRP1")

type encryptedRecoveryWriter struct {
	output io.Writer
	aead   cipher.AEAD
	prefix [8]byte
	index  uint32
	buffer []byte
}

func newEncryptedRecoveryWriter(output io.Writer, key []byte) (*encryptedRecoveryWriter, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	writer := &encryptedRecoveryWriter{output: output, aead: aead, buffer: make([]byte, 0, recoveryChunkSize)}
	if _, err := rand.Read(writer.prefix[:]); err != nil {
		return nil, err
	}
	if _, err := output.Write(append(append([]byte(nil), recoveryMagic...), writer.prefix[:]...)); err != nil {
		return nil, err
	}
	return writer, nil
}

func (w *encryptedRecoveryWriter) Write(body []byte) (int, error) {
	written := 0
	for len(body) != 0 {
		space := recoveryChunkSize - len(w.buffer)
		count := len(body)
		if count > space {
			count = space
		}
		w.buffer = append(w.buffer, body[:count]...)
		body = body[count:]
		written += count
		if len(w.buffer) == recoveryChunkSize {
			if err := w.flush(false); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (w *encryptedRecoveryWriter) flush(final bool) error {
	if w.index == ^uint32(0) {
		return errors.New("recovery archive exceeds its encryption nonce space")
	}
	var length [4]byte
	if !final {
		binary.LittleEndian.PutUint32(length[:], uint32(len(w.buffer)))
	}
	var nonce [12]byte
	copy(nonce[:8], w.prefix[:])
	binary.BigEndian.PutUint32(nonce[8:], w.index)
	w.index++
	ciphertext := w.aead.Seal(nil, nonce[:], w.buffer, length[:])
	if _, err := w.output.Write(length[:]); err != nil {
		return err
	}
	if _, err := w.output.Write(ciphertext); err != nil {
		return err
	}
	w.buffer = w.buffer[:0]
	return nil
}

func (w *encryptedRecoveryWriter) Close() error {
	if len(w.buffer) != 0 {
		if err := w.flush(false); err != nil {
			return err
		}
	}
	return w.flush(true)
}

type encryptedRecoveryReader struct {
	input  io.Reader
	aead   cipher.AEAD
	prefix [8]byte
	index  uint32
	buffer []byte
	final  bool
}

func newEncryptedRecoveryReader(input io.Reader, key []byte) (*encryptedRecoveryReader, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	header := make([]byte, len(recoveryMagic)+8)
	if _, err := io.ReadFull(input, header); err != nil {
		return nil, err
	}
	if !bytes.Equal(header[:len(recoveryMagic)], recoveryMagic) {
		return nil, errors.New("recovery archive has an invalid format")
	}
	reader := &encryptedRecoveryReader{input: input, aead: aead}
	copy(reader.prefix[:], header[len(recoveryMagic):])
	return reader, nil
}

func (r *encryptedRecoveryReader) Read(destination []byte) (int, error) {
	if len(destination) == 0 {
		return 0, nil
	}
	for len(r.buffer) == 0 {
		if r.final {
			return 0, io.EOF
		}
		if err := r.next(); err != nil {
			return 0, err
		}
	}
	count := copy(destination, r.buffer)
	r.buffer = r.buffer[count:]
	return count, nil
}

func (r *encryptedRecoveryReader) next() error {
	var length [4]byte
	if _, err := io.ReadFull(r.input, length[:]); err != nil {
		return fmt.Errorf("recovery archive frame is incomplete: %w", err)
	}
	plainLength := binary.LittleEndian.Uint32(length[:])
	if plainLength > recoveryChunkSize || r.index == ^uint32(0) {
		return errors.New("recovery archive frame is invalid")
	}
	frame := make([]byte, int(plainLength)+r.aead.Overhead())
	if _, err := io.ReadFull(r.input, frame); err != nil {
		return err
	}
	var nonce [12]byte
	copy(nonce[:8], r.prefix[:])
	binary.BigEndian.PutUint32(nonce[8:], r.index)
	r.index++
	plaintext, err := r.aead.Open(nil, nonce[:], frame, length[:])
	if err != nil {
		return fmt.Errorf("recovery archive authentication failed: %w", err)
	}
	if plainLength == 0 {
		var trailer [1]byte
		if count, err := r.input.Read(trailer[:]); count != 0 || (err != nil && !errors.Is(err, io.EOF)) {
			return errors.New("recovery archive has trailing bytes")
		}
		r.final = true
		return nil
	}
	r.buffer = plaintext
	return nil
}

func createEncryptedRecoveryArchive(root string, point RecoveryPoint, key []byte) (RecoveryFile, error) {
	archivePath := filepath.Join(root, "archive.wcrp")
	output, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return RecoveryFile{}, err
	}
	writer, err := newEncryptedRecoveryWriter(output, key)
	if err != nil {
		_ = output.Close()
		return RecoveryFile{}, err
	}
	tarWriter := tar.NewWriter(writer)
	files := append([]RecoveryFile{point.Dump}, point.Files...)
	files = append(files, RecoveryFile{Path: "point.json"})
	for _, file := range files {
		path := filepath.Join(root, file.Path)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			_ = output.Close()
			return RecoveryFile{}, fmt.Errorf("recovery archive source is unavailable: %s", file.Path)
		}
		if err := tarWriter.WriteHeader(&tar.Header{Name: filepath.ToSlash(file.Path), Mode: 0600, Size: info.Size()}); err != nil {
			_ = output.Close()
			return RecoveryFile{}, err
		}
		input, err := os.Open(path)
		if err != nil {
			_ = output.Close()
			return RecoveryFile{}, err
		}
		_, copyErr := io.Copy(tarWriter, input)
		if err := errors.Join(copyErr, input.Close()); err != nil {
			_ = output.Close()
			return RecoveryFile{}, err
		}
	}
	if err := errors.Join(tarWriter.Close(), writer.Close(), output.Sync(), output.Close()); err != nil {
		return RecoveryFile{}, err
	}
	if err := verifyEncryptedRecoveryArchive(archivePath, point, key); err != nil {
		return RecoveryFile{}, err
	}
	return inspectRecoveryFile(root, archivePath)
}

func verifyEncryptedRecoveryArchive(path string, point RecoveryPoint, key []byte) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	decrypted, err := newEncryptedRecoveryReader(input, key)
	if err != nil {
		return err
	}
	reader := tar.NewReader(decrypted)
	expected := make(map[string]RecoveryFile)
	for _, file := range append([]RecoveryFile{point.Dump}, point.Files...) {
		expected[filepath.ToSlash(file.Path)] = file
	}
	seen := make(map[string]bool)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg || seen[header.Name] {
			return errors.New("recovery archive contains a duplicate or non-regular entry")
		}
		seen[header.Name] = true
		if header.Name == "point.json" {
			if header.Size > 4<<20 {
				return errors.New("recovery metadata is oversized")
			}
			metadata, err := io.ReadAll(io.LimitReader(reader, 4<<20))
			if err != nil {
				return err
			}
			var archived RecoveryPoint
			if err := json.Unmarshal(metadata, &archived); err != nil {
				return fmt.Errorf("recovery archive metadata is invalid: %w", err)
			}
			if archived.OperationID != point.OperationID || archived.DatabaseID != point.DatabaseID ||
				archived.SourceVersion != point.SourceVersion || archived.SourceCommit != point.SourceCommit ||
				archived.TimelineID != point.TimelineID || archived.MigrationHead != point.MigrationHead ||
				archived.SchemaContract != point.SchemaContract || archived.Dump != point.Dump ||
				!reflect.DeepEqual(archived.Files, point.Files) || !reflect.DeepEqual(archived.Media, point.Media) {
				return errors.New("recovery archive metadata differs from the operation")
			}
			continue
		}
		file, found := expected[header.Name]
		if !found || header.Size != file.Size {
			return fmt.Errorf("unexpected recovery archive entry %q", header.Name)
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, reader); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != file.SHA256 {
			return fmt.Errorf("recovery archive entry %q failed checksum verification", header.Name)
		}
	}
	if !seen["point.json"] || len(seen) != len(expected)+1 {
		return errors.New("recovery archive is missing required files")
	}
	// tar.Reader may stop after its end markers without consuming the encrypted
	// final frame. Drain to authenticate the whole ciphertext and reject a tail.
	if _, err := io.Copy(io.Discard, decrypted); err != nil {
		return err
	}
	return nil
}

func (a *Agent) uploadRecoveryArchive(ctx context.Context, path string, file RecoveryFile, point RecoveryPoint) (string, error) {
	if a.localRecoveryStorage() {
		// The encrypted archive was already verified where it was written.
		return localRecoveryReferencePrefix + path, nil
	}
	client, provider, bucket, err := a.recoveryStorageClient()
	if err != nil {
		return "", err
	}
	key := "recovery/" + point.OperationID + ".wcrp"
	input, err := os.Open(path)
	if err != nil {
		return "", err
	}
	if file.Size > 64<<20 {
		err = storage.UploadMultipart(ctx, client, key, input, file.Size)
	} else {
		_, err = client.Upload(ctx, key, "application/octet-stream", input, file.Size)
	}
	if err != nil {
		_ = input.Close()
		return "", err
	}
	if err := input.Close(); err != nil {
		return "", err
	}
	remote, err := client.Download(ctx, key)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	size, copyErr := io.Copy(hash, remote)
	if err := errors.Join(copyErr, remote.Close()); err != nil {
		return "", err
	}
	if size != file.Size || hex.EncodeToString(hash.Sum(nil)) != file.SHA256 {
		return "", errors.New("off-host recovery archive failed integrity verification")
	}
	return provider + ":" + bucket + ":" + key, nil
}

func (a *Agent) FetchRecoveryPoint(ctx context.Context, operationID string) (RecoveryPoint, error) {
	if !validOperationID(operationID) {
		return RecoveryPoint{}, errors.New("recovery operation ID is invalid")
	}
	if a.localRecoveryStorage() {
		return RecoveryPoint{}, errors.New("local recovery archives stay in the controller state directory; copy that directory to recover on another host")
	}
	client, provider, bucket, err := a.recoveryStorageClient()
	if err != nil {
		return RecoveryPoint{}, err
	}
	return a.fetchRecoveryPoint(ctx, client, provider, bucket, operationID)
}

func (a *Agent) fetchRecoveryPoint(ctx context.Context, client storage.Client, provider, bucket, operationID string) (RecoveryPoint, error) {
	key := "recovery/" + operationID + ".wcrp"
	root := filepath.Join(a.config.StateDir, "recovery", operationID)
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return RecoveryPoint{}, err
	}
	if _, err := os.Lstat(root); err == nil {
		if _, _, _, err := a.loadVerifiedRecoveryPoint(operationID); err == nil {
			return RecoveryPoint{}, errors.New("this recovery point is already present on this host")
		}
		// An interrupted fetch from an earlier release; keep it for diagnostics.
		if err := os.Rename(root, root+".incomplete-"+time.Now().UTC().Format("20060102T150405.000000000")); err != nil {
			return RecoveryPoint{}, err
		}
	} else if !os.IsNotExist(err) {
		return RecoveryPoint{}, err
	}
	// Download and verify in a disposable directory so a failed attempt never
	// blocks a retry; only a verified point is renamed into place.
	staging, err := os.MkdirTemp(filepath.Dir(root), "."+operationID+".fetch-")
	if err != nil {
		return RecoveryPoint{}, err
	}
	point, err := a.fetchRecoveryPointInto(ctx, client, provider, bucket, key, operationID, staging)
	if err != nil {
		_ = os.RemoveAll(staging)
		return RecoveryPoint{}, err
	}
	if err := os.Rename(staging, root); err != nil {
		_ = os.RemoveAll(staging)
		return RecoveryPoint{}, fmt.Errorf("install recovered operation directory: %w", err)
	}
	if err := syncStateDirectory(filepath.Dir(root)); err != nil {
		return RecoveryPoint{}, err
	}
	point.Path = root
	return point, nil
}

func (a *Agent) fetchRecoveryPointInto(ctx context.Context, client storage.Client, provider, bucket, key, operationID, root string) (RecoveryPoint, error) {
	remote, err := client.Download(ctx, key)
	if err != nil {
		return RecoveryPoint{}, err
	}
	path := filepath.Join(root, "archive.wcrp")
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = remote.Close()
		return RecoveryPoint{}, err
	}
	_, copyErr := io.Copy(output, remote)
	if err := errors.Join(copyErr, output.Sync(), output.Close(), remote.Close()); err != nil {
		return RecoveryPoint{}, fmt.Errorf("download off-host recovery archive: %w", err)
	}
	archive, err := inspectRecoveryFile(root, path)
	if err != nil {
		return RecoveryPoint{}, err
	}
	encryptionKey, err := recoveryEncryptionKey(a.config.NativeEnvFile)
	if err != nil {
		return RecoveryPoint{}, err
	}
	point, err := archivedRecoveryMetadata(path, encryptionKey)
	if err != nil {
		return RecoveryPoint{}, err
	}
	if point.OperationID != operationID {
		return RecoveryPoint{}, errors.New("off-host archive belongs to another operation")
	}
	if err := verifyEncryptedRecoveryArchive(path, point, encryptionKey); err != nil {
		return RecoveryPoint{}, err
	}
	keyHash := sha256.Sum256(encryptionKey)
	point.Archive = archive
	point.OffhostReference = provider + ":" + bucket + ":" + key
	point.EncryptionKeyFingerprint = hex.EncodeToString(keyHash[:])
	body, err := json.MarshalIndent(point, "", "  ")
	if err != nil {
		return RecoveryPoint{}, err
	}
	if err := writePrivateState(filepath.Join(root, "point.json"), append(body, '\n')); err != nil {
		return RecoveryPoint{}, err
	}
	return point, nil
}

func archivedRecoveryMetadata(path string, key []byte) (RecoveryPoint, error) {
	input, err := os.Open(path)
	if err != nil {
		return RecoveryPoint{}, err
	}
	defer input.Close()
	decrypted, err := newEncryptedRecoveryReader(input, key)
	if err != nil {
		return RecoveryPoint{}, err
	}
	reader := tar.NewReader(decrypted)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return RecoveryPoint{}, errors.New("recovery archive has no point metadata")
		}
		if err != nil {
			return RecoveryPoint{}, err
		}
		if header.Name != "point.json" {
			continue
		}
		if header.Typeflag != tar.TypeReg || header.Size > 4<<20 {
			return RecoveryPoint{}, errors.New("recovery archive metadata is invalid")
		}
		body, err := io.ReadAll(io.LimitReader(reader, 4<<20))
		if err != nil {
			return RecoveryPoint{}, err
		}
		var point RecoveryPoint
		if err := json.Unmarshal(body, &point); err != nil {
			return RecoveryPoint{}, err
		}
		return point, nil
	}
}

type recoveryStorageSettings struct {
	provider, bucket, accessKey, secretKey, endpoint, region string
}

func (a *Agent) recoveryStorage() (recoveryStorageSettings, error) {
	read := func(key string) (string, error) { return readEnvironmentValue(a.config.NativeEnvFile, key) }
	var settings recoveryStorageSettings
	var err error
	settings.provider, err = read("WALNUTCMS_RECOVERY_STORAGE_PROVIDER")
	if err != nil || (settings.provider != "s3" && settings.provider != "r2") {
		return settings, errors.New("an S3 or R2 recovery storage provider is required")
	}
	if settings.bucket, err = read("WALNUTCMS_RECOVERY_BUCKET"); err != nil {
		return settings, err
	}
	if settings.accessKey, err = read("WALNUTCMS_RECOVERY_ACCESS_KEY"); err != nil {
		return settings, err
	}
	if settings.secretKey, err = read("WALNUTCMS_RECOVERY_SECRET_KEY"); err != nil {
		return settings, err
	}
	settings.endpoint, _ = read("WALNUTCMS_RECOVERY_ENDPOINT")
	settings.region, _ = read("WALNUTCMS_RECOVERY_REGION")
	return settings, nil
}

func (a *Agent) recoveryStorageClient() (storage.Client, string, string, error) {
	settings, err := a.recoveryStorage()
	if err != nil {
		return nil, "", "", err
	}
	client := storage.NewClient(storage.StorageProvider(settings.provider), &storage.Config{
		Bucket: settings.bucket, AccessKey: settings.accessKey, SecretKey: settings.secretKey,
		Endpoint: settings.endpoint, Region: settings.region,
	})
	return client, settings.provider, settings.bucket, nil
}

func (a *Agent) probeRecoveryStorage(ctx context.Context) error {
	if a.localRecoveryStorage() {
		return nil // capacity is checked with the other recovery prerequisites
	}
	client, _, _, err := a.recoveryStorageClient()
	if err != nil {
		return err
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	key := "recovery/preflight/" + id
	probe := []byte("walnutcms-recovery-preflight")
	if _, err := client.Upload(ctx, key, "application/octet-stream", bytes.NewReader(probe), int64(len(probe))); err != nil {
		return fmt.Errorf("off-host recovery storage is not writable: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.DeleteObject(cleanupCtx, key)
	}()
	reader, err := client.Download(ctx, key)
	if err != nil {
		return fmt.Errorf("off-host recovery storage is not readable: %w", err)
	}
	readBack, readErr := io.ReadAll(io.LimitReader(reader, int64(len(probe)+1)))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return err
	}
	if !bytes.Equal(readBack, probe) {
		return errors.New("off-host recovery storage changed the preflight object")
	}
	return nil
}

func recoveryEncryptionKey(path string) ([]byte, error) {
	value, err := readEnvironmentValue(path, "WALNUTCMS_RECOVERY_ENCRYPTION_KEY")
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil || len(key) != 32 {
		return nil, errors.New("recovery encryption key must be 32 bytes of hex")
	}
	return key, nil
}

// localRecoveryReferencePrefix marks recovery archives kept only on the
// controller host. They protect against a failed release, not a lost host.
const localRecoveryReferencePrefix = "local:"

func (a *Agent) localRecoveryStorage() bool {
	provider, err := readEnvironmentValue(a.config.NativeEnvFile, "WALNUTCMS_RECOVERY_STORAGE_PROVIDER")
	return err == nil && provider == "local"
}

// StoredOffHost reports whether the recovery archive was copied off this host.
func (p RecoveryPoint) StoredOffHost() bool {
	return p.OffhostReference != "" && !strings.HasPrefix(p.OffhostReference, localRecoveryReferencePrefix)
}

func recoveryConfigurationError(path string) error {
	if _, err := recoveryEncryptionKey(path); err != nil {
		return err
	}
	provider, err := readEnvironmentValue(path, "WALNUTCMS_RECOVERY_STORAGE_PROVIDER")
	if err == nil && provider == "local" {
		return nil
	}
	if err != nil || (provider != "s3" && provider != "r2") {
		return errors.New("configure WALNUTCMS_RECOVERY_STORAGE_PROVIDER as s3, r2, or local")
	}
	for _, name := range []string{"WALNUTCMS_RECOVERY_BUCKET", "WALNUTCMS_RECOVERY_ACCESS_KEY", "WALNUTCMS_RECOVERY_SECRET_KEY"} {
		if _, err := readEnvironmentValue(path, name); err != nil {
			return fmt.Errorf("configure %s for off-host recovery", name)
		}
	}
	if provider == "r2" {
		if _, err := readEnvironmentValue(path, "WALNUTCMS_RECOVERY_ENDPOINT"); err != nil {
			return errors.New("configure WALNUTCMS_RECOVERY_ENDPOINT for R2 recovery storage")
		}
	}
	return nil
}
