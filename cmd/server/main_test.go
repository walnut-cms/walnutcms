package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestAuditSpoolFailureDoesNotAbortStartupAndRecovers(t *testing.T) {
	spoolDir := filepath.Join(t.TempDir(), "spool")
	if err := os.WriteFile(spoolDir, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	services.InitConfig(&config.Config{AuditSpoolDir: spoolDir})
	t.Cleanup(services.ResetConfigForTests)

	initializeAuditSpool()

	if err := os.Remove(spoolDir); err != nil {
		t.Fatal(err)
	}
	if _, err := services.ReplayPendingAuditEvents(context.Background(), ""); err != nil {
		t.Fatalf("audit retry storage did not recover: %v", err)
	}
}

func TestBeginHTTPShutdownStopsAcceptanceBeforeWaitingForActiveRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	var releaseRequestOnce sync.Once
	release := func() { releaseRequestOnce.Do(func() { close(releaseRequest) }) }
	mux := http.NewServeMux()
	mux.HandleFunc("/active", func(w http.ResponseWriter, _ *http.Request) {
		close(requestStarted)
		<-releaseRequest
		_, _ = w.Write([]byte("done"))
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{Handler: mux}
	t.Cleanup(func() {
		release()
		_ = server.Close()
	})
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()

	requestDone := make(chan error, 1)
	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String() + "/active")
		if requestErr != nil {
			requestDone <- requestErr
			return
		}
		defer response.Body.Close()
		_, requestErr = io.ReadAll(response.Body)
		requestDone <- requestErr
	}()
	select {
	case <-requestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("active request did not reach handler")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	shutdownDone := beginHTTPShutdown(shutdownCtx, server)

	acceptanceDeadline := time.Now().Add(time.Second)
	for {
		connection, dialErr := net.DialTimeout("tcp", listener.Addr().String(), 25*time.Millisecond)
		if dialErr != nil {
			break
		}
		_ = connection.Close()
		if time.Now().After(acceptanceDeadline) {
			t.Fatal("HTTP listener continued accepting connections during shutdown")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case shutdownErr := <-shutdownDone:
		t.Fatalf("shutdown completed before active request drained: %v", shutdownErr)
	case <-time.After(100 * time.Millisecond):
	}

	release()
	if err := <-requestDone; err != nil {
		t.Fatalf("active request failed during drain: %v", err)
	}
	if err := <-shutdownDone; err != nil {
		t.Fatalf("shutdown HTTP server: %v", err)
	}
	if err := <-serveDone; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("serve error = %v, want http.ErrServerClosed", err)
	}
}

func TestReconcileAPIProcessStateFlushesCacheAfterReconcile(t *testing.T) {
	var calls []string
	err := reconcileAPIProcessState(
		context.Background(),
		func(context.Context) error {
			calls = append(calls, "reconcile")
			return nil
		},
		func() { calls = append(calls, "flush") },
	)
	if err != nil {
		t.Fatalf("reconcile API process state: %v", err)
	}
	if want := []string{"reconcile", "flush"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestReconcileAPIProcessStateKeepsCacheUntilReconcileSucceeds(t *testing.T) {
	wantErr := errors.New("reconcile failed")
	flushed := false
	err := reconcileAPIProcessState(
		context.Background(),
		func(context.Context) error { return wantErr },
		func() { flushed = true },
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if flushed {
		t.Fatal("cache flushed even though process reconciliation failed")
	}
}

func TestReconcileInitialBuiltinPluginsCompletesInsideWorkGate(t *testing.T) {
	var calls []string
	err := reconcileInitialBuiltinPlugins(
		context.Background(),
		func() bool { return false },
		func() func() {
			calls = append(calls, "enter")
			return func() { calls = append(calls, "leave") }
		},
		func(context.Context) error {
			calls = append(calls, "reconcile")
			return nil
		},
	)
	if err != nil {
		t.Fatalf("reconcile initial built-in plugins: %v", err)
	}
	if want := []string{"enter", "reconcile", "leave"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestReconcileInitialBuiltinPluginsFailsClosed(t *testing.T) {
	wantErr := errors.New("runtime initialization failed")
	leftWork := false
	err := reconcileInitialBuiltinPlugins(
		context.Background(),
		func() bool { return false },
		func() func() { return func() { leftWork = true } },
		func(context.Context) error { return wantErr },
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if !leftWork {
		t.Fatal("initial reconciliation failure did not release maintenance work")
	}
}

func TestReconcileInitialBuiltinPluginsDefersToMaintenanceResume(t *testing.T) {
	enteredWork := false
	reconciled := false
	err := reconcileInitialBuiltinPlugins(
		context.Background(),
		func() bool { return true },
		func() func() {
			enteredWork = true
			return func() {}
		},
		func(context.Context) error {
			reconciled = true
			return nil
		},
	)
	if err != nil {
		t.Fatalf("defer initial reconciliation: %v", err)
	}
	if enteredWork || reconciled {
		t.Fatalf("maintenance-active startup entered=%t reconciled=%t, want both false", enteredWork, reconciled)
	}
}

func TestReconcileInitialBuiltinPluginsRechecksMaintenanceInsideWorkGate(t *testing.T) {
	pausedChecks := 0
	leftWork := false
	reconciled := false
	err := reconcileInitialBuiltinPlugins(
		context.Background(),
		func() bool {
			pausedChecks++
			return pausedChecks == 2
		},
		func() func() { return func() { leftWork = true } },
		func(context.Context) error {
			reconciled = true
			return nil
		},
	)
	if err != nil {
		t.Fatalf("defer raced reconciliation: %v", err)
	}
	if reconciled || !leftWork {
		t.Fatalf("raced maintenance reconciled=%t left=%t, want false/true", reconciled, leftWork)
	}
}
