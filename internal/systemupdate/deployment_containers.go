package systemupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/textproto"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type managedProcess struct{ ID, Role, Image string }

type kubeDeployment struct {
	Metadata struct {
		Name        string
		Annotations map[string]string
		Generation  int64
	} `json:"metadata"`
	Spec struct {
		Replicas int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template struct {
			Metadata map[string]any `json:"metadata"`
			Spec     map[string]any `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

func (a *Agent) kubectl(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	return a.command(ctx, nil, input, "kubectl", append([]string{"--namespace", a.config.Deployment.Namespace}, args...)...)
}

func (a *Agent) managedHelmValues(ctx context.Context) ([]byte, error) {
	body, err := a.command(ctx, nil, nil, "helm", "get", "values", a.config.Deployment.HelmRelease, "--namespace", a.config.Deployment.Namespace, "--all", "--output", "json")
	if err != nil {
		return nil, err
	}
	var values struct {
		PostgreSQL struct {
			Enabled bool `json:"enabled"`
		} `json:"postgresql"`
	}
	if err := json.Unmarshal(body, &values); err != nil {
		return nil, errors.New("cannot inspect application Helm values")
	}
	if values.PostgreSQL.Enabled {
		return nil, errors.New("controller-managed transitions require PostgreSQL in a separate Helm release or external service; migrate the database deployment lifecycle before enabling transitions")
	}
	return body, nil
}

func (a *Agent) kubeDeployment(ctx context.Context, name string) (kubeDeployment, error) {
	body, err := a.kubectl(ctx, nil, "get", "deployment", name, "-o", "json")
	if err != nil {
		return kubeDeployment{}, err
	}
	var d kubeDeployment
	if err = json.Unmarshal(body, &d); err != nil {
		return d, err
	}
	if d.Metadata.Annotations["meta.helm.sh/release-name"] != a.config.Deployment.HelmRelease || d.Metadata.Annotations["meta.helm.sh/release-namespace"] != a.config.Deployment.Namespace {
		return d, errors.New("registered deployment belongs to a different Helm release")
	}
	return d, nil
}

func (a *Agent) rejectAutoscaling(ctx context.Context) error {
	body, err := a.kubectl(ctx, nil, "get", "hpa", "-o", "json")
	if err != nil {
		return err
	}
	var list struct {
		Items []struct {
			Spec struct{ ScaleTargetRef struct{ Name string } }
		}
	}
	if err = json.Unmarshal(body, &list); err != nil {
		return err
	}
	for _, item := range list.Items {
		if item.Spec.ScaleTargetRef.Name == a.config.Deployment.APIDeployment || item.Spec.ScaleTargetRef.Name == a.config.Deployment.WorkerDeployment {
			return errors.New("disable autoscaling for controller-managed transitions before review")
		}
	}
	return nil
}

func (a *Agent) kubernetesProcesses(ctx context.Context) ([]managedProcess, error) {
	var processes []managedProcess
	for role, name := range map[string]string{"api": a.config.Deployment.APIDeployment, "worker": a.config.Deployment.WorkerDeployment} {
		d, err := a.kubeDeployment(ctx, name)
		if err != nil {
			return nil, err
		}
		var selectors []string
		for key, value := range d.Spec.Selector.MatchLabels {
			selectors = append(selectors, key+"="+value)
		}
		if len(selectors) == 0 {
			return nil, errors.New("deployment selector is empty")
		}
		body, err := a.kubectl(ctx, nil, "get", "pods", "-l", strings.Join(selectors, ","), "-o", "json")
		if err != nil {
			return nil, err
		}
		var list struct {
			Items []struct {
				Metadata struct {
					Name              string
					DeletionTimestamp *string
				}
				Spec struct {
					Containers []struct{ Name, Image string }
				}
				Status struct{ Phase string }
			}
		}
		if err = json.Unmarshal(body, &list); err != nil {
			return nil, err
		}
		for _, pod := range list.Items {
			if pod.Metadata.DeletionTimestamp != nil || pod.Status.Phase != "Running" {
				return nil, errors.New("application pods are still terminating or starting")
			}
			for _, container := range pod.Spec.Containers {
				if container.Name == role {
					processes = append(processes, managedProcess{ID: pod.Metadata.Name, Role: role, Image: container.Image})
				}
			}
		}
	}
	return processes, nil
}

func (a *Agent) processCommand(ctx context.Context, p managedProcess, args ...string) ([]byte, error) {
	if a.deploymentMode() == "compose" {
		return a.command(ctx, nil, nil, "docker", append([]string{"exec", p.ID}, args...)...)
	}
	return a.kubectl(ctx, nil, append([]string{"exec", p.ID, "-c", p.Role, "--"}, args...)...)
}

func (a *Agent) containerIdentity(ctx context.Context) (DeploymentSnapshot, error) {
	snapshot := DeploymentSnapshot{Mode: a.deploymentMode()}
	var processes []managedProcess
	var err error
	if a.deploymentMode() == "compose" {
		processes, err = a.composeProcesses(ctx)
	} else {
		if _, err = a.managedHelmValues(ctx); err != nil {
			return snapshot, err
		}
		if err = a.rejectAutoscaling(ctx); err != nil {
			return snapshot, err
		}
		processes, err = a.kubernetesProcesses(ctx)
	}
	if err != nil {
		return snapshot, err
	}
	for _, p := range processes {
		body, err := a.processCommand(ctx, p, "walnutcms", "version")
		if err != nil {
			return snapshot, err
		}
		version, commit, err := parseInstalledApplicationIdentity(body)
		if err != nil {
			return snapshot, err
		}
		if snapshot.Version != "" && (snapshot.Version != version || snapshot.Commit != commit || snapshot.Image != p.Image) {
			return snapshot, errors.New("mixed application versions or images block release transitions")
		}
		snapshot.Version = version
		snapshot.Commit = commit
		snapshot.Image = p.Image
		if p.Role == "api" {
			snapshot.APIReplicas++
		} else {
			snapshot.WorkerReplicas++
		}
	}
	if snapshot.APIReplicas < 1 || snapshot.WorkerReplicas < 1 {
		return snapshot, errors.New("at least one healthy API and worker are required")
	}
	if a.deploymentMode() == "kubernetes" {
		api, err := a.kubeDeployment(ctx, a.config.Deployment.APIDeployment)
		if err != nil {
			return snapshot, err
		}
		worker, err := a.kubeDeployment(ctx, a.config.Deployment.WorkerDeployment)
		if err != nil {
			return snapshot, err
		}
		if snapshot.APIReplicas != api.Spec.Replicas || snapshot.WorkerReplicas != worker.Spec.Replicas {
			return snapshot, errors.New("deployment replica counts are not stable")
		}
	}
	return snapshot, nil
}

func (a *Agent) stopKubernetes(ctx context.Context) error {
	if err := a.rejectAutoscaling(ctx); err != nil {
		return err
	}
	for _, name := range []string{a.config.Deployment.APIDeployment, a.config.Deployment.WorkerDeployment} {
		d, err := a.kubeDeployment(ctx, name)
		if err != nil {
			return err
		}
		if _, err := a.kubectl(ctx, nil, "scale", "deployment", name, "--replicas=0"); err != nil {
			return err
		}
		var selector []string
		for key, value := range d.Spec.Selector.MatchLabels {
			selector = append(selector, key+"="+value)
		}
		if len(selector) == 0 {
			return errors.New("cannot stop a deployment with an empty selector")
		}
		sort.Strings(selector)
		if err := a.waitForNoPods(ctx, strings.Join(selector, ",")); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) kubernetesMigration(ctx context.Context, payload ReleasePayload, operationID string) error {
	d, err := a.kubeDeployment(ctx, a.config.Deployment.APIDeployment)
	if err != nil {
		return err
	}
	spec := d.Spec.Template.Spec
	containers, ok := spec["containers"].([]any)
	if !ok || len(containers) != 1 {
		return errors.New("controller migration requires the registered single-container API deployment")
	}
	container, ok := containers[0].(map[string]any)
	if !ok {
		return errors.New("invalid API container specification")
	}
	container["name"] = "migrate"
	container["image"] = payload.Image
	container["args"] = []string{"migrate"}
	delete(container, "command")
	delete(container, "livenessProbe")
	delete(container, "readinessProbe")
	delete(container, "startupProbe")
	delete(container, "ports")
	env, _ := container["env"].([]any)
	env = append(env, map[string]any{"name": "WALNUTCMS_OPERATION_ID", "value": operationID})
	container["env"] = env
	delete(spec, "initContainers")
	spec["restartPolicy"] = "Never"
	spec["automountServiceAccountToken"] = false
	// Failed attempts remain as evidence. A retry is permitted only after the
	// coordinator has proved a clean database cursor and retained checkpoint.
	listBody, err := a.kubectl(ctx, nil, "get", "jobs", "-l", "walnutcms.com/operation="+operationID, "-o", "json")
	if err != nil {
		return err
	}
	var jobs struct {
		Items []struct {
			Metadata struct{ Name string }
			Status   struct{ Failed, Succeeded int }
		}
	}
	if err := json.Unmarshal(listBody, &jobs); err != nil {
		return err
	}
	jobName := ""
	for _, existing := range jobs.Items {
		if existing.Status.Failed == 0 {
			if jobName != "" {
				return errors.New("ambiguous migration jobs require operator inspection")
			}
			jobName = existing.Metadata.Name
		}
	}
	if jobName == "" {
		jobName = "walnutcms-migrate-" + operationID + "-" + strconv.Itoa(len(jobs.Items)+1)
		job := map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": jobName, "labels": map[string]string{"walnutcms.com/operation": operationID}},
			"spec": map[string]any{"backoffLimit": 0, "activeDeadlineSeconds": 3600, "template": map[string]any{"spec": spec}}}
		body, _ := json.Marshal(job)
		if _, err := a.kubectl(ctx, body, "create", "-f", "-"); err != nil {
			return err
		}
	}
	_, err = a.kubectl(ctx, nil, "wait", "--for=condition=complete", "--timeout=3600s", "job/"+jobName)
	return err
}

func (a *Agent) activateKubernetes(ctx context.Context, payload ReleasePayload, snapshot DeploymentSnapshot, databaseURL string) error {
	if databaseURL != "" {
		if !deploymentName.MatchString(a.config.Deployment.RecoverySecret) {
			return errors.New("register the recovery database Secret")
		}
		// Create/update only the separately registered recovery Secret. The old
		// connection Secret remains intact for the abandoned timeline.
		secret := map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": a.config.Deployment.RecoverySecret}, "type": "Opaque", "stringData": map[string]string{"DATABASE_URL": databaseURL}}
		body, _ := json.Marshal(secret)
		if _, err := a.kubectl(ctx, body, "apply", "-f", "-"); err != nil {
			return err
		}
		if err := a.setEnvironmentValue("DATABASE_URL", databaseURL); err != nil {
			return err
		}
	}
	repository, digest, _ := strings.Cut(payload.Image, "@")
	args := []string{"upgrade", a.config.Deployment.HelmRelease, payload.Chart, "--namespace", a.config.Deployment.Namespace, "--reuse-values", "--no-hooks", "--timeout", "10m",
		"--set-string", "image.repository=" + repository, "--set-string", "image.digest=" + digest,
		"--set", "api.replicas=" + strconv.Itoa(snapshot.APIReplicas), "--set", "worker.replicas=" + strconv.Itoa(snapshot.WorkerReplicas),
		"--set", "migrationJob.enabled=false", "--set", "postgresql.enabled=false", "--set", "releaseController.managed=true",
		"--set-string", "releaseController.operationID=" + payload.OperationID}
	if databaseURL != "" {
		args = append(args, "--set-string", "releaseController.databaseSecret="+a.config.Deployment.RecoverySecret)
	}
	_, err := a.command(ctx, nil, nil, "helm", args...)
	return err
}

func (a *Agent) verifyContainers(ctx context.Context, payload ReleasePayload, snapshot DeploymentSnapshot) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		var processes []managedProcess
		var err error
		if a.deploymentMode() == "compose" {
			processes, err = a.composeProcesses(ctx)
		} else {
			processes, err = a.kubernetesProcesses(ctx)
		}
		counts := map[string]int{}
		if err == nil {
			for _, p := range processes {
				if p.Image != payload.Image {
					err = errors.New("a workload is running an unexpected image")
					break
				}
				port := "8080"
				if p.Role == "worker" {
					port = "8081"
				}
				body, probeErr := a.processCommand(ctx, p, "curl", "--fail", "--silent", "--max-time", "3", "--dump-header", "-", "http://127.0.0.1:"+port+"/livez")
				if probeErr != nil {
					err = probeErr
					break
				}
				reader := textproto.NewReader(bufio.NewReader(strings.NewReader(string(body))))
				line, lineErr := reader.ReadLine()
				headers, headerErr := reader.ReadMIMEHeader()
				if lineErr != nil || headerErr != nil || !strings.Contains(line, " 200 ") || http.Header(headers).Get("X-WalnutCMS-Version") != payload.Version ||
					http.Header(headers).Get("X-WalnutCMS-Commit") != payload.Commit || http.Header(headers).Get("X-WalnutCMS-Role") != p.Role {
					err = errors.New("workload private probe differs from selected release")
					break
				}
				counts[p.Role]++
			}
		}
		if err == nil && counts["api"] == snapshot.APIReplicas && counts["worker"] == snapshot.WorkerReplicas {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("selected API and worker replicas did not pass private verification")
		case <-time.After(2 * time.Second):
		}
	}
}

func (a *Agent) deploymentConfigurationDigest(ctx context.Context) (string, error) {
	hash := sha256.New()
	body, _ := json.Marshal(a.config.Deployment)
	_, _ = hash.Write(body)
	paths := []string{a.config.NativeEnvFile}
	if a.deploymentMode() == "compose" {
		paths = append(paths, a.composeFiles()...)
		paths = append(paths, a.config.Deployment.ComposeEnvFile)
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		_, _ = hash.Write(body)
	}
	if a.deploymentMode() == "kubernetes" {
		values, err := a.managedHelmValues(ctx)
		if err != nil {
			return "", err
		}
		_, _ = hash.Write(values)
		for _, name := range []string{a.config.Deployment.APIDeployment, a.config.Deployment.WorkerDeployment} {
			d, err := a.kubeDeployment(ctx, name)
			if err != nil {
				return "", err
			}
			body, _ := json.Marshal(d.Spec)
			_, _ = hash.Write(body)
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (a *Agent) waitForNoPods(ctx context.Context, selector string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for {
		body, err := a.kubectl(ctx, nil, "get", "pods", "-l", selector, "-o", "json")
		if err != nil {
			return err
		}
		var list struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return err
		}
		if len(list.Items) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("application pods did not stop before recovery snapshot")
		case <-time.After(time.Second):
		}
	}
}
