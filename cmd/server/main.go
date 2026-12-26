package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/embed"
	"github.com/walnut-cms/walnutcms/internal/imageworker"
	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/memlimit"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/observability"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/router"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/systemupdate"
)

const (
	gracefulShutdownTimeout = 40 * time.Second
	// An update stops the CMS during maintenance. Background loops have nothing
	// in flight then, but one of them may be waiting for maintenance to end.
	drainedShutdownTimeout = 2 * time.Second
)

func main() {
	// A render job re-executes this binary as an isolated image worker. It
	// must exit before any configuration, database, or listener setup.
	imageworker.RunIfChild()
	// The plugin sandbox shim re-executes this binary the same way.
	runExecShimIfRequested()
	// Structured logging is on from the first line. config.Load validates the
	// same settings and configureLogging applies them once loaded.
	logging.Setup(logging.OptionsFromEnvironment())
	memlimit.Apply()
	systemupdate.SetApplicationVersion(buildVersion)
	systemupdate.SetApplicationCommit(buildCommit)
	database.SetRuntimeReleaseIdentity(buildVersion, buildCommit)
	if handleCommand(os.Args[1:]) {
		return
	}
	migrateOnly := flag.Bool("migrate", false, "run database migrations and exit")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		logging.Fatal("Failed to load config", "error", err)
	}
	configureLogging(cfg)
	if cfg.PluginRunnerConfigError != "" {
		slog.Error("Sidecar plugins are turned off: invalid plugin runner setting", "error", cfg.PluginRunnerConfigError)
	}
	database.SetApplicationName("walnutcms-" + cfg.ProcessRole)

	// Initialize the encryption key before any database access so that the Site
	// model hooks can decrypt stored credentials on the first read.
	crypto.Init(cfg.AppEncryptionKey)
	configureLocalStorage(cfg)

	// The database may start after this process (compose, Kubernetes, a
	// failover in progress). Wait for it instead of exiting into a restart
	// backoff that would outlast the outage.
	connectCtx, stopConnect := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err = database.ConnectWithRetry(connectCtx, func(ctx context.Context) error {
		return database.ConnectWithPool(ctx, cfg.DatabaseURL, cfg.DBMaxOpenConns, cfg.DBMaxIdleConns, cfg.DBConnMaxLifetime, cfg.DBConnMaxIdleTime)
	})
	stopConnect()
	if err != nil {
		logging.Fatal("Failed to connect to database", "error", err)
	}
	observability.Default.RegisterDBPool("main", database.SQLDB)

	if *migrateOnly {
		if err := database.RunMigrationsLocked(); err != nil {
			logging.Fatal("Failed to run migrations", "error", err)
		}
		slog.Info("Migrations completed. Exiting because -migrate was provided.")
		return
	}
	if err := database.CheckSchemaVersion(); err != nil {
		logging.Fatal("Database schema is not ready; run 'walnutcms migrate'", "error", err)
	}

	middleware.InitJWT(cfg.JWTSecret)
	services.InitConfig(cfg)
	initializeAuditSpool()
	var cacheMiddleware *middleware.CacheMiddleware
	if cfg.RunsAPI() {
		cacheMiddleware = middleware.NewCacheMiddlewareWithLocalCache(cfg.LocalResponseCacheEnabled)
	}

	// Use a one-connection pool dedicated to the session advisory lock. Shared
	// initialization continues through the application pool, so even an
	// operator-configured DB_MAX_OPEN_CONNS=1 cannot deadlock startup.
	startupLockDB, closeStartupLock, err := openCoordinationPool(cfg, 1)
	if err != nil {
		logging.Fatal("Failed to open startup coordination connection", "error", err)
	}

	sharedInitializer, currentPluginManager := newSharedInitializer(cfg)
	initializationErr := sharedInitializer.Run(startupLockDB, database.GetDB())
	pluginManager := currentPluginManager()
	if err := errors.Join(initializationErr, closeStartupLock()); err != nil {
		logging.Fatal("Failed shared startup initialization", "error", err)
	}
	// Initialization can store settings, so load them after it.
	if err := services.GetSettings().LoadAll(); err != nil {
		logging.Fatal("Failed to load settings", "error", err)
	}
	services.GetBackupCoordinator().SetSharedInitializer(sharedInitializer)
	ctx, cancel := context.WithCancel(context.Background())
	maintenanceStateDB, closeMaintenanceState, err := openCoordinationPool(cfg, 1)
	if err != nil {
		logging.Fatal("Failed to open maintenance watcher connection", "error", err)
	}

	workGateDB, closeWorkGatePool, err := openCoordinationPool(cfg, 2)
	if err != nil {
		logging.Fatal("Failed to open maintenance work coordination connections", "error", err)
	}
	beforeWorkResume := func(context.Context) error {
		return database.CheckSchemaVersion()
	}
	if cfg.RunsAPI() {
		beforeWorkResume = func(resumeCtx context.Context) error {
			if err := database.CheckSchemaVersion(); err != nil {
				return err
			}
			return reconcileAPIProcessState(
				resumeCtx,
				func(ctx context.Context) error {
					return pluginManager.Reconcile(ctx)
				},
				cacheMiddleware.Flush,
			)
		}
	}
	// One LISTEN session wakes the maintenance watcher, backup runner, image
	// renderer, email outbox and webhook loops, which otherwise only poll
	// slowly.
	notificationsDone := make(chan struct{})
	go func() {
		defer close(notificationsDone)
		database.RunNotificationListener(ctx)
	}()
	// A lost coordination session drains this process until the gate
	// re-establishes it in place; the gate logs each loss itself.
	closeWorkGate, _, err := services.InitializeMaintenanceWorkGate(ctx, workGateDB, beforeWorkResume)
	if err != nil {
		_ = closeWorkGatePool()
		logging.Fatal("Failed to initialize maintenance work drain barrier", "error", err)
	}

	leaderDB := database.GetDB()
	closeLeaderPool := func() error { return nil }
	if cfg.RunsWorkers() {
		var openErr error
		leaderDB, closeLeaderPool, openErr = openCoordinationPool(cfg, 2)
		if openErr != nil {
			logging.Fatal("Failed to open worker leadership connection", "error", openErr)
		}
	}

	if err := services.RefreshMaintenanceState(maintenanceStateDB); err != nil {
		logging.Fatal("Failed to load shared maintenance state", "error", err)
	}
	if cfg.RunsAPI() {
		if err := reconcileInitialBuiltinPlugins(
			ctx,
			services.IsMaintenanceMode,
			services.EnterMaintenanceWork,
			func(reconcileCtx context.Context) error {
				return pluginManager.Reconcile(reconcileCtx)
			},
		); err != nil {
			logging.Fatal("Failed to initialize built-in plugin runtimes", "error", err)
		}
	}
	metricsDone := make(chan struct{})
	metricsServerDone := make(chan struct{})
	if cfg.MetricsAddress != "" {
		go func() {
			defer close(metricsDone)
			observability.Default.Run(ctx, services.OperationalProbes(database.GetDB()))
		}()
		go func() {
			defer close(metricsServerDone)
			observability.Serve(ctx, cfg.MetricsAddress, observability.Default.Handler())
		}()
	} else {
		close(metricsDone)
		close(metricsServerDone)
	}
	maintenanceDone := make(chan struct{})
	auditReplayDone := make(chan struct{})
	go func() {
		defer close(auditReplayDone)
		services.RunAuditReplay(ctx)
	}()
	go func() {
		defer close(maintenanceDone)
		services.StartMaintenanceWatcher(ctx, func() *gorm.DB { return maintenanceStateDB })
	}()
	builtinPluginDone := make(chan struct{})
	emailOutboxDone := make(chan struct{})
	apiUsageDone := make(chan struct{})
	if cfg.RunsAPI() {
		go func() {
			defer close(builtinPluginDone)
			pluginManager.RunReconciler(ctx, services.IsMaintenanceMode, services.EnterMaintenanceWork, false)
		}()
		// The email plugin runtime lives in API processes, so they deliver the
		// transactional email outbox.
		go func() {
			defer close(emailOutboxDone)
			services.RunEmailOutbox(ctx)
		}()
		// Public API requests are counted in memory and added to the hourly
		// usage rollup by the process that served them.
		go func() {
			defer close(apiUsageDone)
			services.RunAPIUsageFlusher(ctx)
		}()
	} else {
		close(builtinPluginDone)
		close(emailOutboxDone)
		close(apiUsageDone)
	}
	var srv *http.Server
	if cfg.RunsAPI() {
		r := router.New(database.GetDB(), cacheMiddleware)
		r.Handle("/*", embed.StaticHandler(cfg.IsProduction()))
		srv = &http.Server{
			Addr: cfg.BindAddress + ":" + cfg.Port, Handler: r,
			ReadTimeout: 60 * time.Second, WriteTimeout: 330 * time.Second, IdleTimeout: 120 * time.Second,
		}
		go serveHTTP(srv, cfg, "API")
	}
	// Sidecar plugins run in a plugin runner. An embedded runner lives in
	// this process; a failure there never stops the core.
	var pluginRunnerDone <-chan struct{}
	if cfg.RunsAPI() {
		pluginRunnerDone = startEmbeddedPluginRunner(ctx, cfg, pluginManager)
	} else {
		closed := make(chan struct{})
		close(closed)
		pluginRunnerDone = closed
	}
	if cfg.ProcessRole == "worker" {
		srv = workerHealthServer(cfg)
		go serveHTTP(srv, cfg, "worker health")
	}

	webhookDone := make(chan struct{})
	leaderDone := make(chan struct{})
	if cfg.RunsWorkers() {
		webhookCoordinator := webhooks.NewCoordinator(database.GetDB(), cfg, services.IsBackgroundWorkPaused, services.EnterMaintenanceWork)
		go func() {
			defer close(webhookDone)
			webhookCoordinator.Run(ctx)
		}()
		go func() {
			defer close(leaderDone)
			coordination.RunLeader(ctx, leaderDB, coordination.WorkerLeaderLock, coordination.WorkerLeaderFenceLock, func(leaderCtx context.Context) {
				slog.Info("Worker leadership acquired")
				if err := services.GetBackupCoordinator().RecoverInterruptedRuns(); err != nil {
					slog.Error("Failed to recover interrupted backup jobs", "error", err)
				}
				scheduler := services.NewScheduler(database.GetDB())
				backupDone := make(chan struct{})
				retentionDone := make(chan struct{})
				go func() {
					defer close(backupDone)
					services.GetBackupCoordinator().RunPending(leaderCtx, cfg.InstanceID)
				}()
				go func() {
					defer close(retentionDone)
					services.RunRetentionCleanup(leaderCtx)
				}()
				scheduler.Start(leaderCtx)
				<-backupDone
				<-retentionDone
				slog.Info("Worker leadership released")
			})
		}()
	} else {
		close(webhookDone)
		close(leaderDone)
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("Shutting down server...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
	defer shutdownCancel()
	httpShutdownDone := beginHTTPShutdown(shutdownCtx, srv)
	workCtx := shutdownCtx
	if services.WorkIsDrained() {
		var stopWaiting context.CancelFunc
		workCtx, stopWaiting = context.WithTimeout(shutdownCtx, drainedShutdownTimeout)
		defer stopWaiting()
	}
	cancel()
	waitForShutdownComponent(workCtx, webhookDone, "Webhook drain window elapsed; outstanding leases will be recovered on startup")
	waitForShutdownComponent(workCtx, leaderDone, "Worker leadership shutdown window elapsed; job leases will be recovered after expiry")
	if err := closeLeaderPool(); err != nil {
		slog.Error("Failed to close worker leadership connection", "error", err)
	}
	waitForShutdownComponent(workCtx, builtinPluginDone, "Builtin plugin reconciler shutdown window elapsed")
	waitForShutdownComponent(shutdownCtx, pluginRunnerDone, "Embedded plugin runner shutdown window elapsed; its runs will be marked lost")
	waitForShutdownComponent(workCtx, emailOutboxDone, "Email outbox shutdown window elapsed; leased messages will be retried")
	waitForShutdownComponent(shutdownCtx, maintenanceDone, "Maintenance watcher shutdown window elapsed")
	waitForShutdownComponent(shutdownCtx, metricsDone, "Metrics collection shutdown window elapsed")
	waitForShutdownComponent(shutdownCtx, metricsServerDone, "Metrics listener shutdown window elapsed")
	waitForShutdownComponent(workCtx, auditReplayDone, "Audit replay shutdown window elapsed; queued events remain on disk")
	waitForShutdownComponent(shutdownCtx, notificationsDone, "Notification listener shutdown window elapsed")
	if err := closeMaintenanceState(); err != nil {
		slog.Error("Failed to close maintenance watcher connection", "error", err)
	}

	if err := <-httpShutdownDone; err != nil {
		slog.Error("HTTP drain did not complete cleanly", "error", err)
		if srv != nil {
			_ = srv.Close()
		}
	}
	waitForShutdownComponent(shutdownCtx, apiUsageDone, "API usage flusher shutdown window elapsed")
	if cfg.RunsAPI() {
		finalAPIUsageFlush := make(chan struct{})
		go func() {
			defer close(finalAPIUsageFlush)
			services.FlushAPIUsage()
		}()
		waitForShutdownComponent(shutdownCtx, finalAPIUsageFlush, "Final API usage flush window elapsed; unflushed counters were discarded")
	}
	if err := pluginManager.Shutdown(shutdownCtx); err != nil {
		slog.Error("Failed to stop plugin runtimes during shutdown", "error", err)
	}
	if err := errors.Join(closeWorkGate(), closeWorkGatePool()); err != nil {
		slog.Error("Failed to close maintenance work coordination connections", "error", err)
	}

	slog.Info("Server exited")
}

func configureLogging(cfg *config.Config) {
	logging.Setup(logging.Options{Level: cfg.LogLevel, Format: cfg.LogFormat})
}

func initializeAuditSpool() {
	if err := services.InitializeAuditSpool(); err != nil {
		slog.Warn("Audit retry storage is unavailable; continuing startup. Audit fallback and replay will retry spool access", "event", "audit_retry_storage_unavailable", "error", err)
	}
}

func beginHTTPShutdown(ctx context.Context, srv *http.Server) <-chan error {
	done := make(chan error, 1)
	if srv == nil {
		done <- nil
		return done
	}
	go func() {
		done <- srv.Shutdown(ctx)
	}()
	return done
}

func waitForShutdownComponent(ctx context.Context, done <-chan struct{}, timeoutMessage string) {
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn(timeoutMessage)
	}
}

func reconcileInitialBuiltinPlugins(
	ctx context.Context,
	paused func() bool,
	enterWork func() func(),
	reconcile func(context.Context) error,
) error {
	if paused != nil && paused() {
		return nil
	}
	leaveWork := func() {}
	if enterWork != nil {
		leaveWork = enterWork()
	}
	defer leaveWork()
	// Maintenance may have started while this process waited to enter the work
	// gate. In that case the gate's before-resume callback owns reconciliation.
	if paused != nil && paused() {
		return nil
	}
	return reconcile(ctx)
}

func reconcileAPIProcessState(ctx context.Context, reconcile func(context.Context) error, flushCache func()) error {
	if err := reconcile(ctx); err != nil {
		return err
	}
	flushCache()
	return nil
}

func openCoordinationPool(cfg *config.Config, maxConnections int) (*gorm.DB, func() error, error) {
	db, err := database.OpenWithPool(
		context.Background(),
		cfg.DatabaseURL, maxConnections, maxConnections, cfg.DBConnMaxLifetime, cfg.DBConnMaxIdleTime,
	)
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	return db, sqlDB.Close, nil
}

func serveHTTP(srv *http.Server, cfg *config.Config, name string) {
	slog.Info("Server starting", "server", name, "address", srv.Addr, "role", cfg.ProcessRole, "env", cfg.Env)
	if !cfg.IsProduction() && cfg.ProcessRole != "worker" {
		slog.Info("Development mode: Access frontend at http://localhost:5173")
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logging.Fatal("Server failed", "server", name, "error", err)
	}
}

func workerHealthServer(cfg *config.Config) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) {
		systemupdate.WriteProbeIdentity(w, r, "worker")
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if services.IsMaintenanceMode() || database.Ping() != nil || database.CheckRuntimeCompatibility() != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("OK"))
	})
	return &http.Server{
		Addr: cfg.BindAddress + ":" + cfg.WorkerHealthPort, Handler: mux,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
	}
}

// newSharedInitializer builds the initialization that startup and every
// database restore run. The plugin manager is created the first time it runs.
func newSharedInitializer(cfg *config.Config) (services.SharedInitializer, func() *plugins.Manager) {
	var pluginManager *plugins.Manager
	initializer := services.SharedInitializer{
		EnsureSystemRoles: middleware.EnsureSystemRoles,
		SyncPlugins: func() error {
			if pluginManager != nil {
				return pluginManager.SyncRegistry()
			}
			var err error
			pluginManager, err = plugins.Init(cfg)
			return err
		},
	}
	return initializer, func() *plugins.Manager { return pluginManager }
}
