package plugins

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

type shutdownTestRuntime struct {
	stopCalls         int
	stopErr           error
	panicConfigStatus bool
	panicDetail       bool
}

func (r *shutdownTestRuntime) Descriptor() Descriptor                    { return Descriptor{ID: "test.builtin"} }
func (r *shutdownTestRuntime) Start(context.Context, GlobalConfig) error { return nil }
func (r *shutdownTestRuntime) Stop(context.Context) error {
	r.stopCalls++
	return r.stopErr
}
func (r *shutdownTestRuntime) ConfigStatus(GlobalConfig) ConfigStatus {
	if r.panicConfigStatus {
		panic("broken config status")
	}
	return ConfigStatus{}
}
func (r *shutdownTestRuntime) Detail(GlobalConfig) map[string]interface{} {
	if r.panicDetail {
		panic("broken detail")
	}
	return nil
}

func TestGuardPluginCallConvertsPanicToRuntimeFault(t *testing.T) {
	t.Parallel()

	_, err := guardPluginCall("ai.openai", "detail", func() string {
		panic("broken plugin")
	})
	if err == nil || !IsRuntimeFault(err) {
		t.Fatalf("panic must become an isolated runtime fault, got %v", err)
	}
}

func TestControlPlaneFailureIsNotHiddenByRuntimeFault(t *testing.T) {
	t.Parallel()

	err := errors.Join(
		&RuntimeError{PluginID: "ai.openai", Err: errors.New("plugin failed")},
		&ControlPlaneError{Err: errors.New("database unavailable")},
	)
	if IsRuntimeFault(err) {
		t.Fatalf("joined control-plane error must propagate: %v", err)
	}
}

func TestHydrateFailureBackoffPreservesRetryAcrossRestart(t *testing.T) {
	t.Parallel()

	nextRetry := time.Now().Add(time.Minute)
	m := &Manager{failures: make(map[string]startFailureState)}
	m.hydrateFailureBackoff("sidecar.test", "v1", models.Plugin{
		ConsecutiveFailures: 3,
		NextRetryAt:         &nextRetry,
		RetryVersion:        "v1",
	})
	if m.shouldRetryStart("sidecar.test", "v1") {
		t.Fatal("persisted retry deadline must remain in force after manager restart")
	}
	if !m.shouldRetryStart("sidecar.test", "v2") {
		t.Fatal("a changed desired version must bypass persisted backoff")
	}
}

func TestFatalBuiltinRequestFailureClearsLocalAvailability(t *testing.T) {
	t.Parallel()

	m := &Manager{local: map[string]localRuntimeState{
		OpenAIPluginID: {Running: true},
	}}
	m.quarantineBuiltinRuntime(OpenAIPluginID, ErrUnavailable)
	if m.IsAIConfigured() {
		t.Fatal("fatally unavailable runtime must not remain locally available")
	}
}

func TestBuiltinCallFailureQuarantinesOnlyServingGeneration(t *testing.T) {
	t.Parallel()

	m := &Manager{local: map[string]localRuntimeState{
		OpenAIPluginID: {Running: true, Generation: 2},
	}}
	// A call served by a stopped or replaced instance must not fail its successor.
	if err := m.builtinCallError(OpenAIPluginID, 1, nil, ErrUnavailable); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected the call error to be returned, got %v", err)
	}
	if local := m.localState(OpenAIPluginID); !local.Running || local.Generation != 2 {
		t.Fatalf("stale call failure quarantined the current runtime: %+v", local)
	}

	if err := m.builtinCallError(OpenAIPluginID, 2, nil, ErrUnavailable); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected the call error to be returned, got %v", err)
	}
	if m.IsAIConfigured() {
		t.Fatal("failure from the serving runtime must quarantine it")
	}
}

func TestBuiltinCallOrdinaryErrorKeepsRuntimeAvailable(t *testing.T) {
	t.Parallel()

	m := &Manager{local: map[string]localRuntimeState{
		OpenAIPluginID: {Running: true, Generation: 1},
	}}
	providerErr := errors.New("provider returned 500")
	if err := m.builtinCallError(OpenAIPluginID, 1, nil, providerErr); !errors.Is(err, providerErr) {
		t.Fatalf("expected provider error, got %v", err)
	}
	if !m.IsAIConfigured() {
		t.Fatal("an ordinary provider error must not quarantine the runtime")
	}
}

func TestConfigStatusPanicClearsLocalAvailability(t *testing.T) {
	t.Parallel()

	const pluginID = "test.builtin"
	m := &Manager{
		builtins: map[string]Runtime{
			pluginID: &shutdownTestRuntime{panicConfigStatus: true},
		},
		local: map[string]localRuntimeState{
			pluginID: {Running: true},
		},
	}

	status, runtimeFailed, err := m.configStatus(models.Plugin{ID: pluginID})
	if err != nil {
		t.Fatalf("config status panic should remain an isolated runtime fault: %v", err)
	}
	if !runtimeFailed || status.IsConfigured {
		t.Fatalf("unexpected failed config status: status=%+v failed=%v", status, runtimeFailed)
	}
	if m.localState(pluginID).Running {
		t.Fatal("config status panic must clear local builtin availability")
	}
}

func TestDetailPanicClearsLocalAvailability(t *testing.T) {
	t.Parallel()

	const pluginID = "test.builtin"
	runtime := &shutdownTestRuntime{panicDetail: true}
	m := &Manager{local: map[string]localRuntimeState{
		pluginID: {Running: true},
	}}

	_, runtimeErr := guardPluginCall(pluginID, "detail", func() map[string]interface{} {
		return runtime.Detail(GlobalConfig{})
	})
	if runtimeErr == nil {
		t.Fatal("detail panic must become a runtime fault")
	}
	if err := m.quarantineBuiltinRuntimeChecked(pluginID, runtimeErr); err != nil {
		t.Fatalf("detail panic quarantine failed: %v", err)
	}
	if m.localState(pluginID).Running {
		t.Fatal("detail panic must clear local builtin availability")
	}
}

func TestShutdownStopsBuiltinOnlyInLocalProcessState(t *testing.T) {
	runtime := &shutdownTestRuntime{}
	m := &Manager{
		builtins: map[string]Runtime{"test.builtin": runtime},
		local: map[string]localRuntimeState{
			"test.builtin": {Running: true, Version: "v1"},
		},
	}

	if err := m.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	if runtime.stopCalls != 1 {
		t.Fatalf("builtin stop calls = %d, want 1", runtime.stopCalls)
	}
	if m.localState("test.builtin").Running {
		t.Fatal("builtin must be cleared from local running state")
	}
}

func TestStopBuiltinRuntimeClearsLocalStateOnFailure(t *testing.T) {
	runtime := &shutdownTestRuntime{stopErr: errors.New("cleanup failed")}
	m := &Manager{
		local: map[string]localRuntimeState{
			"test.builtin": {Running: true, Version: "v1"},
		},
	}

	err := m.stopBuiltinRuntime(context.Background(), "test.builtin", runtime)
	if err == nil || !IsRuntimeFault(err) {
		t.Fatalf("failed stop must return a runtime fault, got %v", err)
	}
	if m.localState("test.builtin").Running {
		t.Fatal("failed stop must clear local builtin availability")
	}
}

func TestStartRetryBackoff(t *testing.T) {
	t.Parallel()

	m := &Manager{failures: make(map[string]startFailureState)}
	const id = "ai.openai"

	if !m.shouldRetryStart(id, "v1") {
		t.Fatal("first start must be allowed without a recorded failure")
	}

	m.scheduleStartRetry(id, "v1")
	if m.shouldRetryStart(id, "v1") {
		t.Fatal("immediate retry of the same desired-state version must be blocked")
	}
	if !m.shouldRetryStart(id, "v2") {
		t.Fatal("a desired-state change must reset the backoff and retry immediately")
	}

	m.resetFailureBackoff(id)
	if !m.shouldRetryStart(id, "v1") {
		t.Fatal("reset must allow retrying the previously failed version")
	}
}

func TestStartRetryBackoffCapsAtMaxDelay(t *testing.T) {
	t.Parallel()

	m := &Manager{failures: make(map[string]startFailureState)}
	const id = "sidecar.wp-migration"

	// More attempts than startRetryMaxShift must not overflow the shift.
	for i := 0; i < startRetryMaxShift+5; i++ {
		m.scheduleStartRetry(id, "v1")
	}

	m.mu.RLock()
	failure := m.failures[id]
	m.mu.RUnlock()
	remaining := time.Until(failure.nextRetry)
	if remaining > startRetryMaxDelay {
		t.Fatalf("backoff delay %s exceeds cap %s", remaining, startRetryMaxDelay)
	}
	if remaining < time.Duration(float64(startRetryMaxDelay)*0.8)-time.Second {
		t.Fatalf("backoff delay %s should stay within the capped jitter range", remaining)
	}
}

func BenchmarkAIAvailability(b *testing.B) {
	m := &Manager{local: map[string]localRuntimeState{
		OpenAIPluginID: {Running: true},
	}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !m.IsAIConfigured() {
			b.Fatal("expected AI runtime to be available")
		}
	}
}
