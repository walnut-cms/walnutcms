package plugins

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// A restore drains the instance; in-process runner calls must be refused
// before they touch the database, exactly like HTTP runner requests.
func TestEmbeddedRunnerCallsPauseDuringRestore(t *testing.T) {
	t.Parallel()
	draining := func() (func(), bool) { return nil, false }
	control := (&Manager{}).LocalRunnerControl(draining, nil)

	req := runnerproto.SyncRequest{Runner: runnerproto.RunnerInfo{ID: "runner-1234abcd"}}
	if _, err := control.Sync(context.Background(), "runner-1234abcd", req); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("sync during restore: %v", err)
	}
	if err := control.DownloadPackage(context.Background(), "runner-1234abcd", "run", io.Discard); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("package download during restore: %v", err)
	}
	if err := control.ReportPackageMismatch(context.Background(), "runner-1234abcd", "run", "x"); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("mismatch report during restore: %v", err)
	}
	if _, err := (LocalEgressAuthorizer{Admit: draining}).AuthorizeEgress(context.Background(), "cmsp_x"); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("egress check during restore: %v", err)
	}
}
