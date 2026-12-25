package services

import (
	"errors"
	"testing"
)

func TestEnsureWorkSpace(t *testing.T) {
	original := availableDiskBytes
	defer func() { availableDiskBytes = original }()

	availableDiskBytes = func(string) (int64, error) {
		return restoreMinimumReserveBytes + 1024, nil
	}
	if err := ensureWorkSpace(".", 1024); err != nil {
		t.Fatalf("expected sufficient storage: %v", err)
	}

	availableDiskBytes = func(string) (int64, error) { return 1, nil }
	var storageErr *RestoreStorageError
	if err := ensureWorkSpace(".", 1024); !errors.As(err, &storageErr) {
		t.Fatalf("expected RestoreStorageError, got %v", err)
	}
	if storageErr.Required != restoreMinimumReserveBytes+1024 || storageErr.Available != 1 {
		t.Fatalf("unexpected capacity details: %#v", storageErr)
	}
}

func TestEnsureWorkSpaceFailsWhenCapacityCannotBeChecked(t *testing.T) {
	original := availableDiskBytes
	defer func() { availableDiskBytes = original }()
	availableDiskBytes = func(string) (int64, error) { return 0, errors.New("unavailable") }
	if err := ensureWorkSpace(".", 1024); err == nil {
		t.Fatal("expected capacity query failure")
	}
}
