package scripts

import (
	"os"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type releaseJob struct {
	Needs       any `yaml:"needs"`
	Concurrency struct {
		Group  string `yaml:"group"`
		Cancel bool   `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Steps []struct {
		Uses string         `yaml:"uses"`
		With map[string]any `yaml:"with"`
	} `yaml:"steps"`
}

// Check the dependency graph, not YAML line order or human-facing step names.
func TestReleasePublicationGates(t *testing.T) {
	data, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]releaseJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	var dependsOn func(string, string, map[string]bool) bool
	dependsOn = func(jobID, required string, seen map[string]bool) bool {
		if seen[jobID] {
			return false
		}
		seen[jobID] = true
		job, exists := workflow.Jobs[jobID]
		if !exists {
			t.Fatalf("missing job %q", jobID)
		}
		var needs []string
		switch value := job.Needs.(type) {
		case string:
			needs = []string{value}
		case []any:
			for _, item := range value {
				id, ok := item.(string)
				if !ok {
					t.Fatalf("invalid dependency for %s: %v", jobID, item)
				}
				needs = append(needs, id)
			}
		}
		for _, id := range needs {
			if id == required || dependsOn(id, required, seen) {
				return true
			}
		}
		return false
	}
	publicationJobs := 0
	for id, job := range workflow.Jobs {
		for _, step := range job.Steps {
			if strings.HasPrefix(step.Uses, "softprops/action-gh-release@") {
				publicationJobs++
				for _, required := range []string{"artifacts", "upload", "verify"} {
					if !dependsOn(id, required, map[string]bool{}) {
						t.Errorf("release job %s must wait for %s", id, required)
					}
				}
				if !dependsOn("promote", id, map[string]bool{}) {
					t.Errorf("release promotion must wait for GitHub release job %s", id)
				}
			}
			if strings.HasPrefix(step.Uses, "docker/metadata-action@") {
				tags, ok := step.With["tags"].(string)
				if !ok {
					t.Fatal("release image tags must be explicitly configured")
				}
				if strings.Contains(strings.ToLower(tags), "latest") {
					t.Error("latest must be selected at promotion time, not generated as a release tag")
				}
			}
		}
	}
	if publicationJobs != 1 {
		t.Errorf("want one GitHub release publisher, got %d", publicationJobs)
	}
	// Promotion reads and rewrites the release list, so runs must not overlap.
	concurrency := workflow.Jobs["promote"].Concurrency
	if concurrency.Group == "" || strings.Contains(concurrency.Group, "${{") || concurrency.Cancel {
		t.Error("promote requires a global, non-cancelling concurrency group")
	}
}

func TestUpdaterSocketAccess(t *testing.T) {
	readUnit := func(path string) map[string]string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]string{}
		section := ""
		for _, raw := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(raw)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = strings.Trim(line, "[]")
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if ok {
				values[section+"."+strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
		return values
	}
	socket := readUnit("../deploy/systemd/walnutcms-updater.socket")
	api := readUnit("../deploy/systemd/walnutcms-api.service")
	worker := readUnit("../deploy/systemd/walnutcms-worker.service")
	group := socket["Socket.SocketGroup"]
	if group == "" || socket["Socket.SocketMode"] != "0660" || socket["Socket.SocketUser"] != "root" {
		t.Fatal("updater socket must be restricted to root and its access group")
	}
	hasGroup := func(groups string) bool {
		for _, item := range strings.Fields(groups) {
			if item == group {
				return true
			}
		}
		return false
	}
	if !hasGroup(api["Service.SupplementaryGroups"]) {
		t.Error("API cannot access the updater socket")
	}
	if hasGroup(worker["Service.SupplementaryGroups"]) || worker["Service.Group"] == group {
		t.Error("worker must not receive privileged updater access")
	}
}
