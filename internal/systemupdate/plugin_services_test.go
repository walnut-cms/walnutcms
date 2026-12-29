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

func TestComposePluginServicesThatDoNotStartStayOff(t *testing.T) {
	agent, log := composeInstallation(t, "COMPOSE_PROFILES=''\n", "v1.1.0")
	log.failures = []string{"compose up"}
	if err := agent.setPluginServices(t.Context(), true); err == nil {
		t.Fatal("the failure was not reported")
	}
	if got := environmentValue(t, agent, "COMPOSE_PROFILES"); got != "" {
		t.Fatalf("COMPOSE_PROFILES = %q", got)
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
