package systemupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// CancelOperation ends an operation that stopped and cannot be resumed, such
// as an update to a release that does not start, so that the operator can
// install another release. It reopens the CMS but changes neither the
// application nor the data: whichever release starts next still checks the
// database first.
func (a *Agent) CancelOperation(ctx context.Context, id string) error {
	// A running operation holds this lock.
	lock, err := acquireInstallerLock(ctx, a.config.InstallerLockPath)
	if err != nil {
		return fmt.Errorf("wait for the running operation: %w", err)
	}
	defer lock.Close()
	return a.cancelStoppedOperation(id)
}

func (a *Agent) cancelStoppedOperation(id string) error {
	record, err := a.loadTransition(id)
	if err != nil {
		return err
	}
	switch record.Phase {
	case "complete", "canceled":
		return errors.New("operation is already closed")
	case "restore_activating", "restore_verifying", "restore_verified":
		return errors.New("the restored data is already selected; resume this operation instead")
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return err
	}
	defer closeDB()
	if err := clearOperationFence(db, "release:"+id); err != nil {
		return err
	}
	record.CanceledBy = "operator"
	if err := a.saveTransition(&record, "canceled"); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status = Status{Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: a.config.CurrentVersion,
		Phase: PhaseIdle, Message: "The stopped operation was canceled"}
	return a.persistLocked()
}

// holdsInstallation reports whether an operation that did not complete still
// has to be resumed or canceled. Until its fence it changes nothing, and the
// operator can go on without it.
func (a *Agent) holdsInstallation(operationID string) bool {
	record, err := a.loadTransition(operationID)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return record.Phase != "planned" && record.Phase != "staged" && record.Phase != "canceled"
}
