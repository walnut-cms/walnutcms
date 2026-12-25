package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/systemupdate"
)

func runUpdateAgentCommand(args []string) {
	canceling := len(args) == 2 && args[0] == "cancel"
	resuming := len(args) == 2 && args[0] == "resume"
	extracting := len(args) == 3 && args[0] == "extract-recovery"
	reporting := len(args) == 1 && args[0] == "status"
	fetching := len(args) == 2 && args[0] == "fetch-recovery"
	if len(args) != 0 && !canceling && !extracting && !reporting && !fetching && !resuming {
		logging.Fatal("usage: walnutcms update-agent [status | resume OPERATION_ID | cancel OPERATION_ID | fetch-recovery OPERATION_ID | extract-recovery OPERATION_ID ABSOLUTE_DIRECTORY]")
	}

	publicKeyPath := envOrDefault("WALNUTCMS_UPDATE_PUBLIC_KEY_FILE", systemupdate.DefaultPublicKey)
	publicKeyPEM, err := os.ReadFile(publicKeyPath)
	if err != nil && !os.IsNotExist(err) {
		logging.Fatal("Failed to read update signing key", "error", err)
	}
	publicKey, keyErr := systemupdate.LoadPublicKeyPEM(publicKeyPEM)
	if err == nil && keyErr != nil {
		slog.Warn("Update signing key is unavailable", "error", keyErr)
		publicKey = nil
	}

	var deployment systemupdate.DeploymentConfig
	environmentFile := envOrDefault("WALNUTCMS_NATIVE_ENV_FILE", "/etc/walnutcms/walnutcms.env")
	if directory := strings.TrimSpace(os.Getenv("WALNUTCMS_INSTALL_DIR")); directory != "" {
		deployment = systemupdate.ComposeDeployment(directory)
		environmentFile = deployment.ComposeEnvFile
	}
	if path := os.Getenv("WALNUTCMS_CONTROLLER_CONFIG"); path != "" {
		body, err := os.ReadFile(path)
		if err != nil {
			logging.Fatal("Failed to read controller config", "path", path, "error", err)
		}
		decoder := json.NewDecoder(strings.NewReader(string(body)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&deployment); err != nil {
			logging.Fatal("Invalid controller config", "path", path, "error", err)
		}
	}
	if deployment.PublicStatusURL == "" {
		deployment.PublicStatusURL = os.Getenv("WALNUTCMS_CONTROLLER_PUBLIC_STATUS_URL")
	}
	if reporting {
		body, err := os.ReadFile(filepath.Join(envOrDefault("WALNUTCMS_UPDATE_STATE_DIR", systemupdate.DefaultStateDir), "current.json"))
		if err != nil {
			logging.Fatal("Failed to read update agent status", "error", err)
		}
		fmt.Println(string(body))
		return
	}
	agent, err := systemupdate.NewAgent(systemupdate.AgentConfig{
		Deployment:        deployment,
		CurrentVersion:    buildVersion,
		UpdateURL:         envOrDefault("WALNUTCMS_UPDATE_URL", systemupdate.DefaultUpdateURL),
		PublicKey:         publicKey,
		StateDir:          envOrDefault("WALNUTCMS_UPDATE_STATE_DIR", systemupdate.DefaultStateDir),
		InstallerPath:     envOrDefault("WALNUTCMS_INSTALLER_PATH", systemupdate.DefaultInstaller),
		InstallModeFile:   envOrDefault("WALNUTCMS_INSTALL_MODE_FILE", "/etc/walnutcms/install-mode"),
		NativeEnvFile:     environmentFile,
		InstallerLockPath: envOrDefault("WALNUTCMS_INSTALL_LOCK_PATH", "/run/lock/walnutcms-install.lock"),
	})
	if err != nil {
		logging.Fatal("Failed to initialize update agent", "error", err)
	}
	if resuming {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
		defer cancel()
		if err := agent.ResumeOperation(ctx, args[1]); err != nil {
			logging.Fatal("Operation remains fenced", "error", err)
		}
		fmt.Println("Release operation completed and verified.")
		return
	}
	if canceling {
		if os.Geteuid() != 0 && deployment.Mode != "kubernetes" {
			logging.Fatal("Canceling an operation must run as root on the controller host")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := agent.CancelOperation(ctx, args[1]); err != nil {
			logging.Fatal("The operation was not canceled", "error", err)
		}
		fmt.Println("Operation canceled. Install the release you want to run.")
		return
	}
	if extracting {
		if os.Geteuid() != 0 && deployment.Mode != "kubernetes" {
			logging.Fatal("Recovery extraction must run as root on the controller host")
		}
		if err := agent.ExtractRecoveryPoint(args[1], args[2]); err != nil {
			logging.Fatal("Recovery extraction failed", "error", err)
		}
		fmt.Println("Verified recovery archive extracted into", args[2])
		return
	}
	if fetching {
		if os.Geteuid() != 0 && deployment.Mode != "kubernetes" {
			logging.Fatal("Off-host recovery retrieval must run as root on the controller host")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		point, err := agent.FetchRecoveryPoint(ctx, args[1])
		if err != nil {
			logging.Fatal("Off-host recovery retrieval failed", "error", err)
		}
		fmt.Println("Verified off-host recovery archive saved at", point.Path)
		return
	}
	var listener net.Listener
	if address := os.Getenv("WALNUTCMS_CONTROLLER_LISTEN"); address != "" {
		config, tlsErr := systemupdate.ControllerTLS(os.Getenv("WALNUTCMS_CONTROLLER_CA_FILE"), os.Getenv("WALNUTCMS_CONTROLLER_CERT_FILE"), os.Getenv("WALNUTCMS_CONTROLLER_KEY_FILE"), true)
		if tlsErr != nil {
			logging.Fatal("Failed to configure controller TLS", "error", tlsErr)
		}
		listener, err = tls.Listen("tcp", address, config)
	} else if path := strings.TrimSpace(os.Getenv("WALNUTCMS_UPDATE_SOCKET")); path != "" && os.Getenv("LISTEN_FDS") == "" {
		listener, err = systemupdate.ListenLocal(path)
	} else {
		listener, err = systemdListener()
	}
	if err != nil {
		logging.Fatal("Failed to open the updater socket", "error", err)
	}
	defer listener.Close()
	if address := os.Getenv("WALNUTCMS_CONTROLLER_PROGRESS_LISTEN"); address != "" {
		server := &http.Server{Addr: address, Handler: agent.ProgressHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
		go func() {
			if err := server.ListenAndServe(); err != nil {
				slog.Warn("Controller progress listener stopped", "error", err)
			}
		}()
	}
	slog.Info("WalnutCMS update agent accepting local requests", "version", buildVersion)
	if err := agent.Serve(listener); err != nil {
		logging.Fatal("Update agent stopped", "error", err)
	}
}

func systemdListener() (net.Listener, error) {
	listenPID, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	if err != nil || listenPID != os.Getpid() || os.Getenv("LISTEN_FDS") != "1" {
		return nil, fmt.Errorf("exactly one systemd-activated socket is required")
	}
	file := os.NewFile(uintptr(3), "walnutcms-updater.socket")
	if file == nil {
		return nil, fmt.Errorf("systemd did not provide socket file descriptor 3")
	}
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("open systemd socket: %w", err)
	}
	return listener, nil
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
