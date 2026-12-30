// Package restic drives the restic command line tool, which stores backups as
// deduplicated snapshots in object storage.
package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Executable is the name looked up on PATH.
const Executable = "restic"

// minimumVersion is the oldest release with every option this package uses.
var minimumVersion = [3]int{0, 17, 0}

var versionPattern = regexp.MustCompile(`restic (\d+)\.(\d+)\.(\d+)`)

// CheckVersion fails when restic is missing or older than this package needs.
// Distribution packages often are, so the error says what to install.
func CheckVersion(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, Executable, "version")
	cmd.Env = Repository{}.environment()
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("run %s version: %w", Executable, err)
	}
	return checkVersionOutput(output)
}

func checkVersionOutput(output []byte) error {
	match := versionPattern.FindSubmatch(output)
	if match == nil {
		return fmt.Errorf("could not read the restic version from %q", strings.TrimSpace(string(output)))
	}
	var version [3]int
	for index := range version {
		version[index], _ = strconv.Atoi(string(match[index+1]))
	}
	if slices.Compare(version[:], minimumVersion[:]) < 0 {
		return fmt.Errorf("restic %d.%d.%d is older than %d.%d.%d; install a newer release from https://github.com/restic/restic/releases",
			version[0], version[1], version[2], minimumVersion[0], minimumVersion[1], minimumVersion[2])
	}
	return nil
}

const (
	// How long to wait for another restic process to finish with a repository.
	lockWait = "1m"
	// How long restic may take to release its repository lock when canceled.
	stopGracePeriod = 30 * time.Second
	maxErrorOutput  = 64 << 10
)

var (
	// ErrNoRepository means nothing has been stored at the location yet.
	ErrNoRepository = errors.New("no backup repository exists at this location")
	// ErrNoBucket means the bucket itself is missing. Restic would create it
	// along with a repository, which would hide a mistyped name.
	ErrNoBucket = errors.New("the bucket does not exist")
	// ErrLocked means another restic process is changing the repository.
	ErrLocked = errors.New("the backup repository is in use")
	// ErrWrongPassword means the repository opens with a different password.
	ErrWrongPassword = errors.New("the encryption password does not open this backup repository")
	// ErrIncomplete means a snapshot was written without every file.
	ErrIncomplete = errors.New("some files could not be read")
)

type Error struct {
	ExitCode int
	Message  string
}

func (e *Error) Error() string {
	if strings.Contains(strings.ToLower(e.Message), "access denied") {
		return "the storage provider refused access: check the access key, secret key, and bucket name, and that the key can read and write this bucket"
	}
	return e.Message
}

func (e *Error) Is(target error) bool {
	switch e.ExitCode {
	case 3:
		return target == ErrIncomplete
	case 10:
		if strings.Contains(e.Message, "bucket does not exist") {
			return target == ErrNoBucket
		}
		return target == ErrNoRepository
	case 11:
		return target == ErrLocked
	case 12:
		return target == ErrWrongPassword
	}
	return false
}

type Repository struct {
	// Location is restic's repository address, as built by S3Location.
	Location  string
	AccessKey string
	SecretKey string
	Region    string
	// Password encrypts the repository. Empty means it is not protected.
	Password string
}

// S3Location returns the address of a repository in S3-compatible storage.
func S3Location(endpoint, bucket, prefix string) string {
	location := "s3:" + strings.TrimRight(strings.TrimSpace(endpoint), "/") + "/" + bucket
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		location += "/" + prefix
	}
	return location
}

type Snapshot struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Tags     []string  `json:"tags"`
	Paths    []string  `json:"paths"`
	Summary  struct {
		TotalBytes int64 `json:"total_bytes_processed"`
		TotalFiles int64 `json:"total_files_processed"`
		AddedBytes int64 `json:"data_added_packed"`
	} `json:"summary"`
}

type BackupRequest struct {
	// Dir is the working directory that relative Paths are resolved in.
	Dir      string
	Paths    []string
	Excludes []string
	Tags     []string
	Host     string
	// Progress receives the completed percentage.
	Progress func(percent int)
}

type BackupSummary struct {
	SnapshotID string `json:"snapshot_id"`
	TotalBytes int64  `json:"total_bytes_processed"`
	TotalFiles int64  `json:"total_files_processed"`
	AddedBytes int64  `json:"data_added_packed"`
}

// Open checks that the repository exists and that the password opens it.
func (r Repository) Open(ctx context.Context) error {
	_, err := r.output(ctx, "cat", "config", "--no-lock")
	return err
}

func (r Repository) Init(ctx context.Context) error {
	_, err := r.output(ctx, "init")
	return err
}

// Backup stores a snapshot. With ErrIncomplete the returned summary names a
// snapshot that was still created, without the files that could not be read.
func (r Repository) Backup(ctx context.Context, request BackupRequest) (BackupSummary, error) {
	args := []string{"backup", "--retry-lock", lockWait, "--host", request.Host, "--group-by", "host"}
	for _, tag := range request.Tags {
		args = append(args, "--tag", tag)
	}
	for _, pattern := range request.Excludes {
		args = append(args, "--exclude", pattern)
	}
	args = append(append(args, "--"), request.Paths...)

	var summary BackupSummary
	err := r.stream(ctx, request.Dir, func(kind string, line []byte) {
		if kind == "summary" {
			_ = json.Unmarshal(line, &summary)
			return
		}
		reportProgress(kind, line, request.Progress)
	}, args...)
	if err == nil && summary.SnapshotID == "" {
		err = errors.New("restic reported no snapshot")
	}
	return summary, err
}

// BackupAll is Backup that keeps no snapshot with files missing. A file
// removed while it is read, such as an abandoned upload, makes a snapshot
// incomplete, so one is forgotten and made once more.
func (r Repository) BackupAll(ctx context.Context, request BackupRequest) (BackupSummary, error) {
	for attempt := 1; ; attempt++ {
		summary, err := r.Backup(ctx, request)
		if !errors.Is(err, ErrIncomplete) {
			return summary, err
		}
		if summary.SnapshotID != "" {
			if forgetErr := r.Forget(ctx, summary.SnapshotID); forgetErr != nil {
				return summary, errors.Join(err, forgetErr)
			}
		}
		if attempt == 2 {
			return summary, fmt.Errorf("some files could not be read: %w", err)
		}
		slog.Warn("A backup could not read every file and starts over", "error", err)
	}
}

// Snapshots lists the snapshots that carry every given tag, oldest first.
func (r Repository) Snapshots(ctx context.Context, tags ...string) ([]Snapshot, error) {
	args := []string{"snapshots", "--no-lock"}
	if len(tags) > 0 {
		args = append(args, "--tag", strings.Join(tags, ","))
	}
	output, err := r.output(ctx, args...)
	if err != nil {
		return nil, err
	}
	var snapshots []Snapshot
	if err := json.Unmarshal(output, &snapshots); err != nil {
		return nil, fmt.Errorf("read snapshot list: %w", err)
	}
	return snapshots, nil
}

// Files lists the regular files under one directory of a snapshot, as
// slash-separated paths relative to it.
func (r Repository) Files(ctx context.Context, snapshotID, directory string) (map[string]bool, error) {
	prefix := strings.TrimSuffix(directory, "/") + "/"
	files := map[string]bool{}
	err := r.stream(ctx, "", func(_ string, line []byte) {
		var node struct {
			StructType string `json:"struct_type"`
			Type       string `json:"type"`
			Path       string `json:"path"`
		}
		if json.Unmarshal(line, &node) == nil && node.StructType == "node" && node.Type == "file" && strings.HasPrefix(node.Path, prefix) {
			files[strings.TrimPrefix(node.Path, prefix)] = true
		}
	}, "ls", "--no-lock", "--recursive", snapshotID, directory)
	return files, err
}

// SnapshotPath is where a directory of this host is kept in a snapshot. A
// Windows path keeps its drive letter as the first segment.
func SnapshotPath(path string) string {
	volume := filepath.VolumeName(path)
	slashed := filepath.ToSlash(strings.TrimPrefix(path, volume))
	if volume == "" {
		return slashed
	}
	return "/" + strings.TrimSuffix(volume, ":") + slashed
}

// Restore writes the contents of one directory of a snapshot into target.
// Files that already match are left alone and extra files are kept.
func (r Repository) Restore(ctx context.Context, snapshotID, directory, target string, progress func(percent int)) error {
	return r.stream(ctx, "", func(kind string, line []byte) {
		reportProgress(kind, line, progress)
	}, "restore", snapshotID+":"+directory, "--target", target, "--overwrite", "if-changed", "--no-lock")
}

// RestoreSize returns how many bytes Restore would write into target.
func (r Repository) RestoreSize(ctx context.Context, snapshotID, directory, target string) (int64, error) {
	var summary struct {
		TotalBytes int64 `json:"total_bytes"`
	}
	err := r.stream(ctx, "", func(kind string, line []byte) {
		if kind == "summary" {
			_ = json.Unmarshal(line, &summary)
		}
	}, "restore", snapshotID+":"+directory, "--target", target, "--overwrite", "if-changed", "--no-lock", "--dry-run")
	return summary.TotalBytes, err
}

// Forget removes snapshots. Their data stays until Prune. Snapshots that are
// already gone are ignored.
func (r Repository) Forget(ctx context.Context, snapshotIDs ...string) error {
	if len(snapshotIDs) == 0 {
		return nil
	}
	_, err := r.output(ctx, append([]string{"forget", "--retry-lock", lockWait}, snapshotIDs...)...)
	if err == nil || ctx.Err() != nil {
		return err
	}
	remaining, listErr := r.Snapshots(ctx)
	if listErr != nil {
		return err
	}
	for _, snapshot := range remaining {
		if slices.Contains(snapshotIDs, snapshot.ID) {
			return err
		}
	}
	return nil
}

// Prune deletes data no snapshot uses any more.
func (r Repository) Prune(ctx context.Context) error {
	_, err := r.output(ctx, "prune", "--retry-lock", lockWait)
	return err
}

func (r Repository) LockHosts(ctx context.Context) ([]string, error) {
	output, err := r.output(ctx, "list", "locks", "--no-lock")
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, id := range lockIDs(output) {
		output, err := r.output(ctx, "cat", "lock", id, "--no-lock")
		if err != nil {
			return nil, err
		}
		var lock struct {
			Hostname string `json:"hostname"`
		}
		if err := json.Unmarshal(output, &lock); err != nil {
			return nil, fmt.Errorf("read repository lock: %w", err)
		}
		hosts = append(hosts, lock.Hostname)
	}
	return hosts, nil
}

func lockIDs(output []byte) []string {
	var ids []string
	for _, line := range strings.Fields(string(output)) {
		// Older releases print bare IDs, newer ones a JSON value per line.
		if id := strings.Trim(line, `"`); len(id) == 64 {
			ids = append(ids, id)
		}
	}
	return ids
}

// Unlock removes locks whose owner is known to be gone, or every lock.
func (r Repository) Unlock(ctx context.Context, all bool) error {
	args := []string{"unlock"}
	if all {
		args = append(args, "--remove-all")
	}
	_, err := r.output(ctx, args...)
	return err
}

// RepairIndex records data that an interrupted command uploaded but did not
// index, so the next backup reuses it.
func (r Repository) RepairIndex(ctx context.Context) error {
	_, err := r.output(ctx, "repair", "index", "--retry-lock", lockWait)
	return err
}

// ChangePassword replaces the password that opens the repository. An empty
// password removes the protection. Stored data is not rewritten.
func (r Repository) ChangePassword(ctx context.Context, password string) error {
	args := []string{"key", "passwd", "--retry-lock", lockWait}
	if password == "" {
		args = append(args, "--new-insecure-no-password")
	} else {
		dir, err := os.MkdirTemp("", "walnutcms-key-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "password")
		if err := os.WriteFile(path, []byte(password), 0o600); err != nil {
			return err
		}
		args = append(args, "--new-password-file", path)
	}
	_, err := r.output(ctx, args...)
	return err
}

func reportProgress(kind string, line []byte, progress func(int)) {
	if kind != "status" || progress == nil {
		return
	}
	var status struct {
		PercentDone float64 `json:"percent_done"`
	}
	if json.Unmarshal(line, &status) == nil {
		progress(min(100, max(0, int(status.PercentDone*100))))
	}
}

func (r Repository) output(ctx context.Context, args ...string) ([]byte, error) {
	cmd, stderr := r.command(ctx, args)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := commandError(ctx, cmd.Run(), stderr)
	return stdout.Bytes(), err
}

func (r Repository) stream(ctx context.Context, dir string, handle func(kind string, line []byte), args ...string) error {
	cmd, stderr := r.command(ctx, args)
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return commandError(ctx, err, stderr)
	}
	reader := bufio.NewReader(stdout)
	for {
		line, readErr := reader.ReadBytes('\n')
		var message struct {
			Type string `json:"message_type"`
		}
		if json.Unmarshal(line, &message) == nil {
			handle(message.Type, line)
		}
		if readErr != nil {
			break
		}
	}
	return commandError(ctx, cmd.Wait(), stderr)
}

func (r Repository) command(ctx context.Context, args []string) (*exec.Cmd, *tailBuffer) {
	global := []string{"--json", "--repo", r.Location}
	if r.Password == "" {
		global = append(global, "--insecure-no-password")
	}
	if cache := cacheDir(); cache != "" {
		global = append(global, "--cache-dir", cache)
	} else {
		global = append(global, "--no-cache")
	}
	cmd := exec.CommandContext(ctx, Executable, append(global, args...)...)
	cmd.Env = r.environment()
	// Interrupting lets restic release its repository lock.
	cmd.Cancel = func() error {
		if runtime.GOOS == "windows" {
			return cmd.Process.Kill()
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = stopGracePeriod
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	return cmd, stderr
}

// inheritedVariables is everything restic needs from this process. The rest,
// which includes the database URL and signing keys, is kept from it.
var inheritedVariables = []string{
	"PATH", "HOME", "TMPDIR", "TEMP", "TMP", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	"SystemRoot", "SystemDrive", "USERPROFILE", "LOCALAPPDATA", "APPDATA",
}

func (r Repository) environment() []string {
	env := []string{
		"AWS_ACCESS_KEY_ID=" + r.AccessKey,
		"AWS_SECRET_ACCESS_KEY=" + r.SecretKey,
		"RESTIC_PROGRESS_FPS=1",
		// Restic runs next to the CMS on servers with little memory. Collecting
		// garbage more often lowers its peak by up to a sixth for about a tenth
		// more CPU time.
		"GOGC=20",
	}
	if r.Region != "" {
		env = append(env, "AWS_DEFAULT_REGION="+r.Region)
	}
	if r.Password != "" {
		env = append(env, "RESTIC_PASSWORD="+r.Password)
	}
	for _, name := range inheritedVariables {
		if value, found := os.LookupEnv(name); found {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// cacheDir returns a directory for restic's copy of repository metadata, or ""
// when no private one can be made. The temporary directory may be shared, so
// one that another user prepared is not used.
func cacheDir() string {
	dir := filepath.Join(os.TempDir(), "walnutcms-restic-cache")
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return ""
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	// Only the owner may change the mode.
	if err := os.Chmod(dir, 0o700); err != nil {
		return ""
	}
	return dir
}

// commandError turns a failed command into an Error with restic's own message.
func commandError(ctx context.Context, err error, stderr *tailBuffer) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("restic is not available on PATH")
		}
		return fmt.Errorf("run restic: %w", err)
	}
	failure := &Error{ExitCode: exit.ExitCode()}
	var details []string
	for _, line := range strings.Split(stderr.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var message struct {
			Type    string `json:"message_type"`
			Message string `json:"message"`
			Item    string `json:"item"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &message) != nil {
			details = append(details, line)
			continue
		}
		switch message.Type {
		case "exit_error":
			failure.Message = message.Message
		case "error":
			details = append(details, strings.TrimPrefix(message.Item+": "+message.Error.Message, ": "))
		}
	}
	if failure.Message == "" || failure.ExitCode == 3 {
		failure.Message = strings.Join(details[max(0, len(details)-5):], "; ")
	}
	failure.Message = strings.TrimPrefix(strings.TrimSpace(failure.Message), "Fatal: ")
	if failure.Message == "" {
		failure.Message = fmt.Sprintf("restic exited with status %d", failure.ExitCode)
	}
	return failure
}

type tailBuffer struct{ data []byte }

var _ io.Writer = (*tailBuffer)(nil)

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if extra := len(b.data) - maxErrorOutput; extra > 0 {
		b.data = append(b.data[:0], b.data[extra:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.data) }
