package systemupdate

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testComposeImage = "registry.walnutcms.com/walnutcms"

// composeInstallation lays out an installation directory and returns an agent
// for it, running as the updater of release controllerVersion.
func composeInstallation(t *testing.T, env, controllerVersion string) (*Agent, *commandLog) {
	t.Helper()
	directory := t.TempDir()
	env = "COMPOSE_FILE='compose.yml:compose.updater.yml'\n" + env
	for name, body := range map[string]string{".env": env, "compose.yml": "", "compose.updater.yml": ""} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := &commandLog{}
	deployment := ComposeDeployment(directory)
	return &Agent{controllerVersion: controllerVersion, config: AgentConfig{
		StateDir: t.TempDir(), Deployment: deployment, NativeEnvFile: deployment.ComposeEnvFile, RunCommand: log.run,
	}}, log
}

// commandLog records commands, answers them from replies by their last words,
// and fails those named in failures.
type commandLog struct {
	commands []string
	env      [][]string
	replies  map[string]string
	failures []string
}

func (l *commandLog) run(_ context.Context, env []string, _ []byte, name string, args ...string) ([]byte, error) {
	// The global Compose options are the same for every command.
	if len(args) > 0 && args[0] == "compose" {
		for i, arg := range args {
			if arg == "--file" && (i+2 >= len(args) || args[i+2] != "--file") {
				args = append([]string{"compose"}, args[i+2:]...)
				break
			}
		}
	}
	command := strings.Join(append([]string{name}, args...), " ")
	l.commands, l.env = append(l.commands, command), append(l.env, env)
	for _, failure := range l.failures {
		if strings.Contains(command, failure) {
			return nil, errors.New("command failed")
		}
	}
	for suffix, reply := range l.replies {
		if strings.HasSuffix(command, suffix) {
			return []byte(reply), nil
		}
	}
	return nil, nil
}

func (l *commandLog) index(fragment string) int {
	return slices.IndexFunc(l.commands, func(command string) bool { return strings.Contains(command, fragment) })
}

func environmentValue(t *testing.T, a *Agent, key string) string {
	t.Helper()
	value, err := readEnvironmentValue(a.config.NativeEnvFile, key)
	if err != nil {
		return ""
	}
	return value
}

func TestComposeDeploymentDescribesTheInstallation(t *testing.T) {
	directory := t.TempDir()
	write := func(env string) DeploymentConfig {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, ".env"), []byte(env), 0o600); err != nil {
			t.Fatal(err)
		}
		return ComposeDeployment(directory)
	}

	config := write("COMPOSE_FILE='/srv/cms/compose.yml:compose.postgres.yml:own.yml'\nWALNUTCMS_IMAGE='mirror.example.com/walnutcms'\nAPP_URL='https://cms.example.com/'\n")
	if config.ImageRepository != "mirror.example.com/walnutcms" || config.PublicStatusURL != "https://cms.example.com/_release" {
		t.Fatalf("config = %+v", config)
	}

	config = write("APP_URL='http://192.0.2.1'\n")
	if config.ImageRepository != testComposeImage || config.PublicStatusURL != "" {
		t.Fatalf("an HTTP site must not publish status links: %+v", config)
	}
}

func TestComposeFilesFollowTheEnvironmentFile(t *testing.T) {
	directory := t.TempDir()
	agent := &Agent{config: AgentConfig{Deployment: ComposeDeployment(directory)}}
	if err := agent.validateDeployment(); err == nil || !strings.Contains(err.Error(), "COMPOSE_FILE") {
		t.Fatalf("an installation without named Compose files: %v", err)
	}
	// The operator adds a manifest while the updater is running.
	env := "COMPOSE_FILE='/srv/cms/compose.yml:compose.postgres.yml:own.yml'\n"
	if err := os.WriteFile(filepath.Join(directory, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{"/srv/cms/compose.yml", path.Join(directory, "compose.postgres.yml"), path.Join(directory, "own.yml")}
	if files := agent.composeFiles(); !slices.Equal(files, want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
}

func TestComposeImageIsIdentifiedByItsRegistryDigest(t *testing.T) {
	digest := testComposeImage + "@sha256:" + strings.Repeat("a", 64)
	for name, tc := range map[string]struct{ digests, want string }{
		"pulled from the registry": {`["other.example.com/walnutcms@sha256:` + strings.Repeat("b", 64) + `","` + digest + `"]`, digest},
		"built on this server":     {`[]`, testComposeImage + ":v1.2.0"},
		"never pushed":             {`null`, testComposeImage + ":v1.2.0"},
	} {
		t.Run(name, func(t *testing.T) {
			agent, log := composeInstallation(t, "", "v1.2.0")
			log.replies = map[string]string{"sha256:id": tc.digests}
			got, err := agent.composeImage(context.Background(), "sha256:id", testComposeImage+":v1.2.0")
			if err != nil || got != tc.want {
				t.Fatalf("image = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestComposeUpgradeRecordsTheReleaseAndMovesTheUpdater(t *testing.T) {
	agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\nDATABASE_URL='postgres://cms@db/cms'\n", "v1.2.0")
	log.replies = map[string]string{
		"config --services": "api\ncaddy\nmigrate\nplugin-egress\nplugin-runner\npostgres\nupdater\nworker\n",
		"running caddy":     "0123456789ab\n",
	}
	payload := ReleasePayload{Version: "v1.3.0", DeployBundle: writeDeployBundle(t, t.TempDir(), "#!/usr/bin/env bash\n")}
	snapshot := DeploymentSnapshot{Version: "v1.2.0", APIReplicas: 2, WorkerReplicas: 1}
	if err := agent.activateCompose(context.Background(), payload, snapshot, "", heldInstallerLock(t)); err != nil {
		t.Fatal(err)
	}
	if got := environmentValue(t, agent, "WALNUTCMS_VERSION"); got != "v1.3.0" {
		t.Fatalf("recorded release = %q", got)
	}
	if got := environmentValue(t, agent, "WALNUTCMS_UPDATER_VERSION"); got != "v1.2.0" {
		t.Fatalf("the updater moved to %q before the release was verified", got)
	}
	if got := environmentValue(t, agent, "DATABASE_URL"); got != "postgres://cms@db/cms" {
		t.Fatalf("an upgrade changed the database to %q", got)
	}
	sync, core := log.index(deploySyncCommand), log.index("up --detach --no-deps --force-recreate --scale api=2 --scale worker=1 api worker")
	optional, reload := log.index("up --detach --no-deps plugin-egress plugin-runner"), log.index("caddy reload")
	if sync < 0 || core < sync || optional < core || reload < optional {
		t.Fatalf("commands ran out of order: %v", log.commands)
	}
	for _, command := range log.commands {
		if strings.Contains(command, " up ") && (strings.Contains(command, composeUpdaterService) || strings.Contains(command, "postgres") || strings.Contains(command, "migrate")) {
			t.Fatalf("activation touched a service it must leave alone: %s", command)
		}
	}

	// An operation that fails verification leaves the updater alone.
	commands := len(log.commands)
	agent.restartIfControllerReplaced()
	if len(log.commands) != commands {
		t.Fatalf("an unverified release replaced the updater: %v", log.commands[commands:])
	}

	if err := agent.completeTransition(TransitionRecord{Plan: RollbackPlan{TargetVersion: "v1.3.0"}}, "job"); err != nil {
		t.Fatal(err)
	}
	if got := environmentValue(t, agent, "WALNUTCMS_UPDATER_VERSION"); got != "" {
		t.Fatalf("a verified upgrade kept the updater on %q", got)
	}
	agent.restartIfControllerReplaced()
	replacement := log.commands[len(log.commands)-1]
	if !strings.HasPrefix(replacement, "docker run --detach --rm --network=none") || !strings.Contains(replacement, testComposeImage+":v1.3.0") || !strings.HasSuffix(replacement, "up --detach --no-deps updater") {
		t.Fatalf("the updater was not replaced: %s", replacement)
	}
}

func TestComposeRollbackKeepsTheNewerUpdater(t *testing.T) {
	agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.3.0'\nDATABASE_URL='postgres://cms@db/cms'\n", "v1.3.0")
	bundle := writeDeployBundle(t, t.TempDir(), "#!/usr/bin/env bash\n")
	activate := func(target, source, databaseURL string) {
		t.Helper()
		payload := ReleasePayload{Version: target, DeployBundle: bundle}
		snapshot := DeploymentSnapshot{Version: source, APIReplicas: 1, WorkerReplicas: 1}
		if err := agent.activateCompose(context.Background(), payload, snapshot, databaseURL, heldInstallerLock(t)); err != nil {
			t.Fatal(err)
		}
		if err := agent.completeTransition(TransitionRecord{Plan: RollbackPlan{TargetVersion: target}}, "job"); err != nil {
			t.Fatal(err)
		}
	}

	restored := "postgres://cms:it's&more@db/restored"
	activate("v1.2.0", "v1.3.0", restored)
	if version, updater := environmentValue(t, agent, "WALNUTCMS_VERSION"), environmentValue(t, agent, "WALNUTCMS_UPDATER_VERSION"); version != "v1.2.0" || updater != "v1.3.0" {
		t.Fatalf("application %q with updater %q, want v1.2.0 with v1.3.0", version, updater)
	}
	if got := environmentValue(t, agent, "DATABASE_URL"); got != restored {
		t.Fatalf("restored database = %q", got)
	}
	agent.restartIfControllerReplaced()
	if log.index("docker run") >= 0 {
		t.Fatal("a rollback replaced the updater")
	}

	// The next upgrade brings both back to one release.
	activate("v1.3.0", "v1.2.0", "")
	if version, updater := environmentValue(t, agent, "WALNUTCMS_VERSION"), environmentValue(t, agent, "WALNUTCMS_UPDATER_VERSION"); version != "v1.3.0" || updater != "" {
		t.Fatalf("application %q with updater %q, want v1.3.0 for both", version, updater)
	}
	if got := environmentValue(t, agent, "DATABASE_URL"); got != restored {
		t.Fatalf("the upgrade dropped the restored database: %q", got)
	}
}

func TestComposeUpdateSurvivesOptionalServices(t *testing.T) {
	agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\n", "v1.2.0")
	log.replies = map[string]string{"config --services": "api\nplugin-runner\n", "running caddy": "0123456789ab\n"}
	log.failures = []string{"--no-deps plugin-runner", "caddy reload"}
	snapshot := DeploymentSnapshot{Version: "v1.2.0", APIReplicas: 1, WorkerReplicas: 1}
	if err := agent.activateCompose(context.Background(), ReleasePayload{Version: "v1.3.0"}, snapshot, "", nil); err != nil {
		t.Fatalf("a failing optional service blocked the update: %v", err)
	}

	log.failures = []string{"--force-recreate"}
	if err := agent.activateCompose(context.Background(), ReleasePayload{Version: "v1.3.0"}, snapshot, "", nil); err == nil {
		t.Fatal("a failing API start was reported as an update")
	}
}

func TestComposeUpdateLeavesAStoppedProxyStopped(t *testing.T) {
	agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\n", "v1.2.0")
	if err := agent.updateComposeProxy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if log.index(" up ") >= 0 || log.index("reload") >= 0 {
		t.Fatalf("the stopped proxy was started: %v", log.commands)
	}
}

func TestComposeMigrationUsesTheNewReleaseBeforeItIsRecorded(t *testing.T) {
	agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\n", "v1.2.0")
	if err := agent.migrateCompose(context.Background(), ReleasePayload{Version: "v1.3.0"}, "operation"); err != nil {
		t.Fatal(err)
	}
	migration := log.index("migrate migrate")
	if migration < 0 || !slices.Contains(log.env[migration], "WALNUTCMS_VERSION=v1.3.0") {
		t.Fatalf("migration environment = %v", log.env)
	}
	if got := environmentValue(t, agent, "WALNUTCMS_VERSION"); got != "v1.2.0" {
		t.Fatalf("migration already recorded %q", got)
	}
}

func TestComposeRunsTheVerifiedImageWhateverTheTagNames(t *testing.T) {
	image := testComposeImage + "@sha256:" + strings.Repeat("a", 64)
	payload, tag := ReleasePayload{Version: "v1.3.0", Image: image}, "docker tag "+image+" "+testComposeImage+":v1.3.0"
	snapshot := DeploymentSnapshot{Version: "v1.2.0", APIReplicas: 1, WorkerReplicas: 1}
	for name, run := range map[string]func(*Agent) error{
		"migration":  func(a *Agent) error { return a.migrateCompose(context.Background(), payload, "operation") },
		"activation": func(a *Agent) error { return a.activateCompose(context.Background(), payload, snapshot, "", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			agent, log := composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\n", "v1.2.0")
			if err := run(agent); err != nil {
				t.Fatal(err)
			}
			if log.commands[0] != tag {
				t.Fatalf("commands = %v", log.commands)
			}

			// A cleanup removed the image while the operation was interrupted.
			agent, log = composeInstallation(t, "WALNUTCMS_VERSION='v1.2.0'\n", "v1.2.0")
			pulled := false
			agent.config.RunCommand = func(ctx context.Context, env []string, input []byte, name string, args ...string) ([]byte, error) {
				pulled = pulled || args[0] == "pull"
				if args[0] == "tag" && !pulled {
					return nil, errors.New("no such image")
				}
				return log.run(ctx, env, input, name, args...)
			}
			if err := run(agent); err != nil {
				t.Fatal(err)
			}
			if log.commands[0] != "docker pull "+image || log.commands[1] != tag {
				t.Fatalf("commands = %v", log.commands)
			}
		})
	}
}

func TestComposeInstalledVersionComesFromTheInstallation(t *testing.T) {
	for env, want := range map[string]string{
		"WALNUTCMS_VERSION='v1.2.0-beta.1'\n": "v1.2.0-beta.1",
		"WALNUTCMS_VERSION=latest\n":          "",
		"":                                    "",
	} {
		agent, _ := composeInstallation(t, env, "v1.3.0")
		if got := agent.composeInstalledVersion(); got != want {
			t.Errorf("installed version for %q = %q, want %q", env, got, want)
		}
	}
}

func TestScratchDatabaseNeedsNoConfigurationInCompose(t *testing.T) {
	const id = "0198c5a2-7a4e-7cc3-9d7e-1f2a3b4c5d6e"
	agent, _ := composeInstallation(t, "DATABASE_URL='postgres://cms:secret@postgres:5432/walnutcms?sslmode=disable'\n", "v1.2.0")
	got, err := agent.scratchDatabaseURL(id)
	want := "postgres://cms:secret@postgres:5432/walnutcms_recovery_0198c5a27a4e7cc39d7e1f2a3b4c5d6e?sslmode=disable"
	if err != nil || got != want {
		t.Fatalf("scratch database = %q, %v; want %q", got, err, want)
	}
	if err := agent.setEnvironmentValue("WALNUTCMS_RECOVERY_TEST_DATABASE_URL", "postgres://cms@other/scratch"); err != nil {
		t.Fatal(err)
	}
	if got, err := agent.scratchDatabaseURL(id); err != nil || got != "postgres://cms@other/scratch" {
		t.Fatalf("configured scratch database = %q, %v", got, err)
	}

	agent.config.Deployment.Mode = "native"
	agent.config.NativeEnvFile = filepath.Join(t.TempDir(), "walnutcms.env")
	if err := os.WriteFile(agent.config.NativeEnvFile, []byte("DATABASE_URL=\"postgres://cms@db/cms\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.scratchDatabaseURL(id); err == nil {
		t.Fatal("a native installation without a scratch database was accepted")
	}
}

func TestEnvironmentValuesSurviveARoundTrip(t *testing.T) {
	for _, value := range []string{"plain", "with space", "it's", `say "hi"`, "a&b=c#d", "$HOME ${X}"} {
		compose, _ := composeInstallation(t, "KEY='old'\nOTHER=kept\n", "v1.2.0")
		native := writeAgentEnv(t, "KEY=\"old\"\nOTHER=kept\n")
		for mode, agent := range map[string]*Agent{"compose": compose, "native": native} {
			if err := agent.setEnvironmentValue("KEY", value); err != nil {
				t.Fatal(err)
			}
			if got := environmentValue(t, agent, "KEY"); got != value {
				t.Errorf("%s value %q came back as %q", mode, value, got)
			}
			if got := environmentValue(t, agent, "OTHER"); got != "kept" {
				t.Errorf("%s changed another value to %q", mode, got)
			}
		}
	}
	agent, _ := composeInstallation(t, "KEY='old'\n", "v1.2.0")
	if err := agent.setEnvironmentValue("KEY", "two\nlines"); err == nil {
		t.Fatal("a value with a line break was accepted")
	}
}
