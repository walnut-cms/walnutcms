package systemupdate

import (
	"slices"
	"testing"
)

func TestComposePluginServicesFollowTheProfile(t *testing.T) {
	agent, log := composeInstallation(t, "COMPOSE_PROFILES='mail'\n", "v1.1.0")
	if enabled, err := agent.pluginServicesEnabled(t.Context()); err != nil || enabled {
		t.Fatalf("enabled = %v, %v", enabled, err)
	}

	if err := agent.setPluginServices(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if got := environmentValue(t, agent, "COMPOSE_PROFILES"); got != "mail,plugins" {
		t.Fatalf("COMPOSE_PROFILES = %q", got)
	}
	if enabled, err := agent.pluginServicesEnabled(t.Context()); err != nil || !enabled {
		t.Fatalf("enabled = %v, %v", enabled, err)
	}
	if log.index("compose up --detach --no-deps plugin-egress plugin-runner") < 0 {
		t.Fatalf("the services were not started: %v", log.commands)
	}

	if err := agent.setPluginServices(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := environmentValue(t, agent, "COMPOSE_PROFILES"); got != "mail" {
		t.Fatalf("COMPOSE_PROFILES = %q", got)
	}
	removal := log.index("compose rm --stop --force plugin-egress plugin-runner")
	if removal < 0 || !slices.Contains(log.env[removal], "COMPOSE_PROFILES=plugins") {
		t.Fatalf("the services were not removed: %v", log.commands)
	}
}

func TestComposePluginServicesThatDoNotStart(t *testing.T) {
	for before, want := range map[string]struct {
		profiles string
		removed  bool
	}{
		"mail":          {"mail", true},
		"mail, plugins": {"mail,plugins", false},
	} {
		agent, log := composeInstallation(t, "COMPOSE_PROFILES='"+before+"'\n", "v1.1.0")
		log.failures = []string{"compose up"}
		if err := agent.setPluginServices(t.Context(), true); err == nil {
			t.Fatalf("%q: the failure was not reported", before)
		}
		if got := environmentValue(t, agent, "COMPOSE_PROFILES"); got != want.profiles {
			t.Errorf("%q: COMPOSE_PROFILES = %q", before, got)
		}
		if removed := log.index("compose rm --stop --force plugin-egress plugin-runner") >= 0; removed != want.removed {
			t.Errorf("%q: removed = %v: %v", before, removed, log.commands)
		}
	}
}

// Compose separates profiles with commas and ignores the spaces around them.
func TestComposeProfilesAreReadLikeCompose(t *testing.T) {
	for value, want := range map[string]bool{"mail, plugins": true, " plugins ,mail": true, "mail plugins": false, "": false} {
		agent, _ := composeInstallation(t, "COMPOSE_PROFILES='"+value+"'\n", "v1.1.0")
		if enabled, err := agent.pluginServicesEnabled(t.Context()); err != nil || enabled != want {
			t.Errorf("%q: enabled = %v, %v", value, enabled, err)
		}
	}
}

func TestNativePluginServicesThatDoNotStart(t *testing.T) {
	for before, disabled := range map[string]bool{"disabled": true, "enabled": false} {
		log := &commandLog{
			replies:  map[string]string{"--value walnutcms-plugin-runner.service": before + "\n"},
			failures: []string{"systemctl enable"},
		}
		agent := &Agent{config: AgentConfig{RunCommand: log.run}}
		if err := agent.setPluginServices(t.Context(), true); err == nil {
			t.Fatalf("%s: the failure was not reported", before)
		}
		if got := log.index("systemctl disable --now walnutcms-plugin-runner.service walnutcms-plugin-egress.service") >= 0; got != disabled {
			t.Errorf("%s: turned off again = %v: %v", before, got, log.commands)
		}
	}
}

func TestNativePluginServicesFollowTheUnits(t *testing.T) {
	log := &commandLog{replies: map[string]string{"--value walnutcms-plugin-runner.service": "enabled\n"}}
	agent := &Agent{config: AgentConfig{RunCommand: log.run}}
	if enabled, err := agent.pluginServicesEnabled(t.Context()); err != nil || !enabled {
		t.Fatalf("enabled = %v, %v", enabled, err)
	}
	for enabled, want := range map[bool]string{
		true:  "systemctl enable --now walnutcms-plugin-runner.service walnutcms-plugin-egress.service",
		false: "systemctl disable --now walnutcms-plugin-runner.service walnutcms-plugin-egress.service",
	} {
		if err := agent.setPluginServices(t.Context(), enabled); err != nil || log.index(want) < 0 {
			t.Fatalf("enabled=%v: %v %v", enabled, err, log.commands)
		}
	}
}
