package integration

import (
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/coordination"
)

func TestAdvisoryLockSerializesSharedStartupWork(t *testing.T) {
	env, _ := setupSeed(t)
	const testLock int64 = 0x57414c4e54455354 // "WALNTEST"

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondEntered := make(chan struct{})
	errors := make(chan error, 2)
	var closeOnce sync.Once

	go func() {
		errors <- coordination.WithAdvisoryLock(env.DB, testLock, func() error {
			close(firstEntered)
			<-releaseFirst
			return nil
		})
	}()
	<-firstEntered

	go func() {
		errors <- coordination.WithAdvisoryLock(env.DB, testLock, func() error {
			close(secondEntered)
			return nil
		})
	}()

	select {
	case <-secondEntered:
		closeOnce.Do(func() { close(releaseFirst) })
		t.Fatal("second startup writer entered before the first released its advisory lock")
	case <-time.After(100 * time.Millisecond):
	}
	closeOnce.Do(func() { close(releaseFirst) })

	select {
	case <-secondEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("second startup writer did not enter after advisory lock release")
	}
	for range 2 {
		if err := <-errors; err != nil {
			t.Fatalf("coordinated startup work: %v", err)
		}
	}
}
