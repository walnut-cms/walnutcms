package systemupdate

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

func TestCancelReopensAnInstallationAfterAStoppedOperation(t *testing.T) {
	connection := testdatabase.IsolatedURL(t)
	if err := database.RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenWithPool(context.Background(), connection, 2, 1, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	fenced := func() bool {
		t.Helper()
		var marker models.RestoreRecoveryState
		if err := db.First(&marker, "id = 'global'").Error; err != nil {
			t.Fatal(err)
		}
		return marker.RecoveryRequired
	}

	agent, record := transitionFixture(t)
	agent.config.NativeEnvFile = writeAgentEnv(t, fmt.Sprintf("DATABASE_URL=%q\n", connection)).config.NativeEnvFile
	id := record.Plan.ID
	if err := agent.saveTransition(&record, "verifying"); err != nil {
		t.Fatal(err)
	}
	agent.status.Phase, agent.status.OperationID = PhaseFailed, id

	// Another operation's fence is not this one's to open.
	if err := services.ClaimControllerFence(db, "release:other"); err != nil {
		t.Fatal(err)
	}
	if err := agent.cancelStoppedOperation(id); err == nil || !fenced() {
		t.Fatalf("canceled over another operation's fence: %v", err)
	}
	if err := services.ClearMaintenanceRecoveryForOwner(db, "release:other"); err != nil {
		t.Fatal(err)
	}

	if err := services.ClaimControllerFence(db, "release:"+id); err != nil {
		t.Fatal(err)
	}
	if err := agent.cancelStoppedOperation(id); err != nil || fenced() {
		t.Fatalf("the installation stayed closed: %v", err)
	}
	if got, err := agent.loadTransition(id); err != nil || got.Phase != "canceled" {
		t.Fatalf("checkpoint = %q, %v", got.Phase, err)
	}
	if agent.status.Phase != PhaseIdle || agent.status.OperationID != "" {
		t.Fatalf("status = %+v", agent.status)
	}
	if err := agent.cancelStoppedOperation(id); err == nil {
		t.Fatal("a closed operation was canceled again")
	}
}

func TestCancelRefusesARestoreThatIsAlreadySelected(t *testing.T) {
	for _, phase := range []string{"restore_activating", "restore_verifying", "restore_verified", "complete"} {
		agent, record := transitionFixture(t)
		if err := agent.saveTransition(&record, phase); err != nil {
			t.Fatal(err)
		}
		if err := agent.cancelStoppedOperation(record.Plan.ID); err == nil {
			t.Errorf("an operation at %s was canceled", phase)
		}
	}
}

func TestOnlyAnOperationThatChangedSomethingHoldsTheInstallation(t *testing.T) {
	agent, record := transitionFixture(t)
	if agent.holdsInstallation(record.Plan.ID) {
		t.Fatal("an operation without a checkpoint holds the installation")
	}
	for phase, want := range map[string]bool{"planned": false, "staged": false, "fenced": true, "migrated": true, "verifying": true, "canceled": false} {
		if err := agent.saveTransition(&record, phase); err != nil {
			t.Fatal(err)
		}
		if got := agent.holdsInstallation(record.Plan.ID); got != want {
			t.Errorf("%s: holds = %v", phase, got)
		}
	}
}
