package restic

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/restic/restictest"
)

func newRepository(t *testing.T, password string) Repository {
	t.Helper()
	restictest.Require(t)
	t.Parallel()
	repository := Repository{Location: filepath.Join(t.TempDir(), "repo"), Password: password}
	if err := repository.Open(context.Background()); !errors.Is(err, ErrNoRepository) {
		t.Fatalf("open before init: %v, want ErrNoRepository", err)
	}
	if err := repository.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}
	return repository
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBackupRestoresEachVersionAndKeepsExtraFiles(t *testing.T) {
	ctx := context.Background()
	repository := newRepository(t, "a long password")
	work := t.TempDir()
	path := filepath.Join(work, "stage", "data.txt")
	request := BackupRequest{
		Dir: work, Paths: []string{"stage"}, Excludes: []string{".upload-*"}, Tags: []string{"walnutcms", "run:1"}, Host: "walnutcms",
	}

	writeFile(t, path, "first")
	writeFile(t, filepath.Join(work, "stage", ".upload-x"), "partial")
	first, err := repository.Backup(ctx, request)
	if err != nil {
		t.Fatalf("first backup: %v", err)
	}
	writeFile(t, path, "second version")
	request.Tags = []string{"walnutcms", "run:2"}
	second, err := repository.Backup(ctx, request)
	if err != nil {
		t.Fatalf("second backup: %v", err)
	}
	if second.TotalBytes != int64(len("second version")) || second.AddedBytes <= 0 {
		t.Fatalf("unexpected summary: %+v", second)
	}

	snapshots, err := repository.Snapshots(ctx, "walnutcms", "run:1")
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != first.SnapshotID {
		t.Fatalf("snapshots = %+v, %v", snapshots, err)
	}
	if !slices.Contains(snapshots[0].Tags, "run:1") || snapshots[0].Summary.TotalBytes != first.TotalBytes {
		t.Fatalf("snapshot metadata = %+v", snapshots[0])
	}

	target := t.TempDir()
	writeFile(t, filepath.Join(target, "newer.txt"), "keep")
	size, err := repository.RestoreSize(ctx, first.SnapshotID, "/stage", target)
	if err != nil || size != int64(len("first")) {
		t.Fatalf("restore size = %d, %v", size, err)
	}
	if err := repository.Restore(ctx, first.SnapshotID, "/stage", target, nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if size, err := repository.RestoreSize(ctx, first.SnapshotID, "/stage", target); err != nil || size != 0 {
		t.Fatalf("size of an up-to-date restore = %d, %v", size, err)
	}
	for name, want := range map[string]string{"data.txt": "first", "newer.txt": "keep"} {
		if got, _ := os.ReadFile(filepath.Join(target, name)); string(got) != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(target, ".upload-x")); !os.IsNotExist(err) {
		t.Fatal("an excluded file was backed up")
	}

	if err := repository.Forget(ctx, first.SnapshotID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if err := repository.Forget(ctx, first.SnapshotID); err != nil {
		t.Fatalf("forget a missing snapshot: %v", err)
	}
	if err := repository.Prune(ctx); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if err := repository.Restore(ctx, second.SnapshotID, "/stage", target, nil); err != nil {
		t.Fatalf("restore after prune: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(target, "data.txt")); string(got) != "second version" {
		t.Fatalf("data.txt = %q", got)
	}
	hosts, err := repository.LockHosts(ctx)
	if err != nil || len(hosts) != 0 {
		t.Fatalf("locks = %v, %v", hosts, err)
	}
	for _, step := range []error{repository.Unlock(ctx, true), repository.RepairIndex(ctx)} {
		if step != nil {
			t.Fatal(step)
		}
	}
}

func TestPasswordCanBeAddedChangedAndRemoved(t *testing.T) {
	ctx := context.Background()
	repository := newRepository(t, "")
	for _, password := range []string{"first password", "second password", ""} {
		if err := repository.ChangePassword(ctx, password); err != nil {
			t.Fatalf("change password to %q: %v", password, err)
		}
		if err := repository.Open(ctx); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("old password: %v, want ErrWrongPassword", err)
		}
		repository.Password = password
		if err := repository.Open(ctx); err != nil {
			t.Fatalf("open with %q: %v", password, err)
		}
	}
}

func TestBackupReportsWhatItCouldNotRead(t *testing.T) {
	repository := newRepository(t, "")
	work := t.TempDir()
	writeFile(t, filepath.Join(work, "present.txt"), "data")
	summary, err := repository.Backup(context.Background(), BackupRequest{
		Dir: work, Paths: []string{"present.txt", "absent.txt"}, Host: "walnutcms",
	})
	if err == nil {
		t.Fatalf("a missing path was not reported: %+v", summary)
	}
	if !strings.Contains(err.Error(), "absent.txt") {
		t.Fatalf("error does not name the file: %v", err)
	}
}

func TestCanceledCommandReturnsContextError(t *testing.T) {
	repository := newRepository(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := repository.Open(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestEnvironmentExcludesApplicationSecrets(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://secret")
	t.Setenv("APP_ENCRYPTION_KEY", "secret")
	env := strings.Join(Repository{AccessKey: "key", Password: "pass"}.environment(), "\n")
	if strings.Contains(env, "DATABASE_URL") || strings.Contains(env, "APP_ENCRYPTION_KEY") {
		t.Fatalf("application secrets reach restic:\n%s", env)
	}
	for _, want := range []string{"AWS_ACCESS_KEY_ID=key", "RESTIC_PASSWORD=pass", "PATH="} {
		if !strings.Contains(env, want) {
			t.Fatalf("environment lacks %s", want)
		}
	}
}

func TestErrorsAreExplained(t *testing.T) {
	missingBucket := &Error{ExitCode: 10, Message: "repository does not exist: the specified bucket does not exist"}
	if errors.Is(missingBucket, ErrNoRepository) || !errors.Is(missingBucket, ErrNoBucket) {
		t.Fatal("a missing bucket must not look like an empty location")
	}
	denied := &Error{ExitCode: 1, Message: "Stat: Access Denied"}
	if !strings.Contains(denied.Error(), "bucket name") {
		t.Fatalf("access denied is not explained: %v", denied)
	}
	if err := commandError(context.Background(), &exec.Error{Name: Executable, Err: exec.ErrNotFound}, &tailBuffer{}); !strings.Contains(err.Error(), "PATH") {
		t.Fatalf("missing executable: %v", err)
	}
}

func TestS3Location(t *testing.T) {
	if got := S3Location("https://s3.example.com/", "bucket", "/a/b/"); got != "s3:https://s3.example.com/bucket/a/b" {
		t.Fatalf("location = %q", got)
	}
}

func TestCheckVersion(t *testing.T) {
	t.Parallel()
	restictest.Require(t)
	if err := CheckVersion(context.Background()); err != nil {
		t.Fatalf("installed restic: %v", err)
	}
	for output, ok := range map[string]bool{
		"restic 0.20.0 compiled with go1.24.5 on linux/amd64": true,
		"restic 0.17.0 compiled with go1.22.5 on linux/arm64": true,
		"restic 0.16.4 compiled with go1.22.2 on linux/amd64": false,
		"restic 0.9.6 compiled with go1.13 on linux/amd64":    false,
		"something else": false,
	} {
		if err := checkVersionOutput([]byte(output)); (err == nil) != ok {
			t.Errorf("%q: %v", output, err)
		}
	}
}
