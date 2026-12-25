package services

import (
	"context"
	"testing"
	"time"
)

func TestTryEnterAPIRequestRejectsPendingDrainWithoutBlocking(t *testing.T) {
	gate := installTestAPITrafficGate(t)

	leaveRequest, admitted := TryEnterAPIRequest()
	if !admitted {
		t.Fatal("initial API request was unexpectedly rejected")
	}

	drainDone := make(chan error, 1)
	go func() { drainDone <- gate.drain(context.Background()) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gate.stateMu.Lock()
		pending := gate.drainPending
		gate.stateMu.Unlock()
		if pending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	gate.stateMu.Lock()
	pending := gate.drainPending
	gate.stateMu.Unlock()
	if !pending {
		leaveRequest()
		t.Fatal("timed out waiting for the API traffic drain")
	}

	type admission struct {
		leave    func()
		admitted bool
	}
	admissionDone := make(chan admission, 1)
	go func() {
		leave, admitted := TryEnterAPIRequest()
		admissionDone <- admission{leave: leave, admitted: admitted}
	}()
	var result admission
	select {
	case result = <-admissionDone:
	case <-time.After(time.Second):
		leaveRequest()
		t.Fatal("new API request blocked behind the pending drain")
	}
	leaveRejected, admitted := result.leave, result.admitted
	if admitted {
		leaveRejected()
		leaveRequest()
		t.Fatal("new API request was admitted while the drain was pending")
	}

	leaveRequest()
	select {
	case err := <-drainDone:
		if err != nil {
			t.Fatalf("complete API traffic drain: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("API traffic drain did not complete")
	}
}

func TestTryEnterAPIRequestRechecksMaintenanceAfterAdmission(t *testing.T) {
	gate := installTestAPITrafficGate(t)
	maintenanceMode.Store(true)

	leaveRequest, admitted := TryEnterAPIRequest()
	if admitted {
		leaveRequest()
		t.Fatal("API request was admitted while maintenance was active")
	}
	if !gate.requests.TryLock() {
		t.Fatal("rejected API request leaked its read lock")
	}
	gate.requests.Unlock()
}

func TestWorkIsDrainedOnlyAfterAdmittedWorkFinished(t *testing.T) {
	gate := installTestAPITrafficGate(t)
	if WorkIsDrained() {
		t.Fatal("an open gate reported drained work")
	}
	// The gate closes behind the last admitted work, as drain does.
	gate.requests.Lock()
	gate.stateMu.Lock()
	gate.draining = true
	if WorkIsDrained() {
		t.Fatal("a changing gate reported drained work")
	}
	gate.stateMu.Unlock()
	if !WorkIsDrained() {
		t.Fatal("a closed gate did not report drained work")
	}
}

func installTestAPITrafficGate(t *testing.T) *apiTrafficDrainGate {
	t.Helper()
	gate := &apiTrafficDrainGate{}

	apiTrafficGateMu.Lock()
	previousGate := apiTrafficGate
	previousUnhealthy := apiTrafficGateUnhealthy.Load()
	previousMaintenance := maintenanceMode.Load()
	apiTrafficGate = gate
	apiTrafficGateUnhealthy.Store(false)
	maintenanceMode.Store(false)
	apiTrafficGateMu.Unlock()

	t.Cleanup(func() {
		gate.stateMu.Lock()
		if gate.draining {
			gate.draining = false
			gate.requests.Unlock()
		}
		gate.stateMu.Unlock()

		apiTrafficGateMu.Lock()
		if apiTrafficGate == gate {
			apiTrafficGate = previousGate
		}
		apiTrafficGateUnhealthy.Store(previousUnhealthy)
		maintenanceMode.Store(previousMaintenance)
		apiTrafficGateMu.Unlock()
	})
	return gate
}
