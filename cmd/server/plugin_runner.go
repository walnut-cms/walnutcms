package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/pluginegress"
	"github.com/walnut-cms/walnutcms/internal/pluginrunner"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// runExecShimIfRequested turns this process into the plugin sandbox shim.
// It runs before any configuration or logging so the shim touches nothing
// but its spec.
func runExecShimIfRequested() {
	if len(os.Args) > 1 && os.Args[1] == pluginrunner.ExecShimCommand {
		os.Exit(pluginrunner.RunExecShim())
	}
}

// runPluginRunnerCommand runs a standalone plugin runner. It reads only its
// own settings; it never loads CMS configuration, so it holds no database
// URL or signing keys.
func runPluginRunnerCommand() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cmsURL := strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_CMS_URL"))
	secret := strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_SECRET"))
	// Keep the secret out of the environment the process could leak.
	_ = os.Unsetenv("PLUGIN_RUNNER_SECRET")
	if cmsURL == "" {
		idleUntilStopped(ctx, "PLUGIN_RUNNER_CMS_URL is required")
		return
	}
	if len(secret) < runnerproto.MinSecretLength {
		idleUntilStopped(ctx, fmt.Sprintf("PLUGIN_RUNNER_SECRET must be at least %d characters", runnerproto.MinSecretLength))
		return
	}

	memoryMB, memoryErr := envInt("PLUGIN_RUNNER_MEMORY_MB", 256)
	maxRuns, maxRunsErr := envInt("PLUGIN_RUNNER_MAX_RUNS", 2)
	diskMB, diskErr := envInt("PLUGIN_RUNNER_DISK_MB", runnerproto.DefaultRunnerDiskMB)
	networkFence, fenceErr := pluginrunner.ParseNetworkFence(os.Getenv("PLUGIN_RUNNER_NETWORK_FENCE"))
	if err := errors.Join(memoryErr, maxRunsErr, diskErr, fenceErr); err != nil {
		idleUntilStopped(ctx, err.Error())
		return
	}
	pluginCMSURL := strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_PLUGIN_CMS_URL"))
	if pluginCMSURL == "" {
		pluginCMSURL = cmsURL
	}
	cfg := pluginrunner.Config{
		Name:           strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_NAME")),
		Mode:           runnerproto.ModeContainer,
		Version:        buildVersion,
		Dir:            envOr("PLUGIN_RUNNER_DIR", "/var/lib/walnutcms-runner"),
		MemoryMB:       memoryMB,
		MaxRuns:        maxRuns,
		DiskMB:         diskMB,
		PluginCMSURL:   pluginCMSURL,
		EgressProxyURL: strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_EGRESS_PROXY")),
		NetworkFence:   networkFence,
		CgroupDir:      strings.TrimSpace(os.Getenv("PLUGIN_RUNNER_CGROUP_DIR")),
	}
	// New checks every limit against the range the CMS accepts, so a bad
	// value is reported here instead of by a CMS that rejects each sync.
	runner, err := pluginrunner.New(cfg, pluginrunner.NewHTTPControl(cmsURL, secret))
	if err != nil {
		idleUntilStopped(ctx, "plugin runner cannot start: "+err.Error())
		return
	}
	if err := runner.Run(ctx); err != nil {
		logging.Fatal("Plugin runner failed", "error", err)
	}
}

// idleUntilStopped keeps a misconfigured runner or egress proxy alive
// without running anything, so a supervisor does not restart it in a loop.
// The CMS keeps running and the Plugins page reports that no runner is
// connected (or that plugins have no internet access).
func idleUntilStopped(ctx context.Context, reason string) {
	slog.Error("Plugin service is not configured; sidecar plugins are limited until it is fixed", "reason", reason)
	<-ctx.Done()
}

// runPluginEgressCommand runs the egress proxy. It asks the CMS about each
// plugin token and holds no secret of its own.
func runPluginEgressCommand() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cmsURL := strings.TrimSpace(os.Getenv("PLUGIN_EGRESS_CMS_URL"))
	if cmsURL == "" {
		idleUntilStopped(ctx, "PLUGIN_EGRESS_CMS_URL is required")
		return
	}
	listen := envOr("PLUGIN_EGRESS_LISTEN", ":3128")
	proxy := pluginegress.New(pluginegress.NewHTTPAuthorizer(cmsURL), pluginegress.Config{})
	server := pluginegress.Server(listen, proxy)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("Plugin egress proxy listening", "address", listen)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logging.Fatal("Plugin egress proxy failed", "error", err)
	}
}

// startEmbeddedPluginRunner runs a runner and an egress proxy inside this
// process for single-container installs and development. It returns a
// channel closed once both have stopped.
func startEmbeddedPluginRunner(ctx context.Context, cfg *config.Config, manager *plugins.Manager) <-chan struct{} {
	done := make(chan struct{})
	if cfg.PluginRunnerMode != config.PluginRunnerEmbedded || manager == nil {
		close(done)
		return done
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		slog.Error("Embedded plugin egress proxy unavailable; plugins will have no internet access", "error", err)
	}
	egressURL := ""
	var egressServer *http.Server
	if listener != nil {
		egressURL = "http://" + listener.Addr().String()
		egressServer = pluginegress.Server(listener.Addr().String(), pluginegress.New(plugins.LocalEgressAuthorizer{Admit: services.TryEnterAPIRequest}, pluginegress.Config{}))
		go func() {
			if err := egressServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("Embedded plugin egress proxy stopped", "error", err)
			}
		}()
	}

	host := cfg.BindAddress
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	runner, err := pluginrunner.New(pluginrunner.Config{
		Name:           "embedded",
		Mode:           runnerproto.ModeEmbedded,
		Version:        buildVersion,
		Dir:            cfg.PluginRunnerDir,
		MemoryMB:       cfg.PluginRunnerMemoryMB,
		MaxRuns:        cfg.PluginRunnerMaxRuns,
		DiskMB:         cfg.PluginRunnerDiskMB,
		PluginCMSURL:   "http://" + net.JoinHostPort(host, cfg.Port),
		EgressProxyURL: egressURL,
	}, manager.LocalRunnerControl(services.TryEnterAPIRequest, services.IsBackgroundWorkPaused))
	if err != nil {
		// The core keeps running without sidecars; the plugins page shows
		// that no runner is connected.
		slog.Error("Embedded plugin runner failed to start; sidecar plugins will not run", "error", err)
		if egressServer != nil {
			_ = egressServer.Close()
		}
		close(done)
		return done
	}
	slog.Warn("Sidecar plugins run inside the CMS process (PLUGIN_RUNNER_MODE=embedded). Use a separate plugin-runner service for stronger isolation.")
	go func() {
		defer close(done)
		if err := runner.Run(ctx); err != nil {
			slog.Error("Embedded plugin runner stopped", "error", err)
		}
		if egressServer != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = egressServer.Shutdown(shutdownCtx)
		}
	}()
	return done
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number, got %q", key, raw)
	}
	return value, nil
}
