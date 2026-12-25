package migrationcli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/walnut-cms/walnutcms/sidecars/migration/cmsclient"
	"github.com/walnut-cms/walnutcms/sidecars/migration/pipeline"
	"github.com/walnut-cms/walnutcms/sidecars/migration/state"
)

// Connection identifies the CMS site a migration writes to. Inside a plugin
// run the runner provides it as CMS_URL, CMS_TOKEN, and CMS_SITE_ID; the
// token only works while that run is active.
type Connection struct {
	CMSURL, Token, Site string
}

// RunConnectionEnv are the environment variables the plugin runner sets.
const (
	EnvCMSURL      = "CMS_URL"
	EnvCMSToken    = "CMS_TOKEN"
	EnvSiteID      = "CMS_SITE_ID"
	EnvEgressProxy = "CMS_EGRESS_PROXY"
)

func (c Connection) Validate() error {
	if c.CMSURL == "" || c.Token == "" || c.Site == "" {
		return errors.New("--cms-url, --token, and --site are required")
	}
	return nil
}

func (c Connection) Client() *cmsclient.Client {
	return cmsclient.New(c.CMSURL, c.Token, c.Site)
}

type Totals struct {
	Done, Warn, Failed int
	// MediaDone and MediaFailed count media handled by this run only;
	// media cached by an earlier run is not counted again.
	MediaDone, MediaFailed int
}

// Summary is the one-line outcome shown on the job.
func (t Totals) Summary() string {
	summary := fmt.Sprintf("%d done, %d with warnings, %d failed; media: %d imported, %d failed",
		t.Done, t.Warn, t.Failed, t.MediaDone, t.MediaFailed)
	if t.Warn > 0 || t.Failed > 0 || t.MediaFailed > 0 {
		summary += ". The run log lists each entry and media file that needs review."
	}
	return summary
}

type Run struct {
	StatePath   string
	Fingerprint func() (string, error)
	RetryFailed bool
	// Pipeline is completed with the client and checkpoint store.
	Pipeline pipeline.Config
}

// egressProxy returns the runner's egress proxy, or nil when the plugin has
// no internet access or runs outside a runner.
func egressProxy() (*url.URL, error) {
	raw := strings.TrimSpace(os.Getenv(EnvEgressProxy))
	if raw == "" {
		return nil, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("%s is not a valid proxy URL", EnvEgressProxy)
	}
	return parsed, nil
}

// signalContext stops on Ctrl-C and on the SIGTERM the runner sends when
// it stops a run.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func Execute(ctx context.Context, client *cmsclient.Client, run Run) (Totals, error) {
	store, err := state.Open(run.StatePath)
	if err != nil {
		return Totals{}, fmt.Errorf("open state %s: %w", run.StatePath, err)
	}
	defer store.Close()

	fingerprint, err := run.Fingerprint()
	if err != nil {
		return Totals{}, err
	}
	if err := store.CheckFingerprint(fingerprint); err != nil {
		return Totals{}, err
	}

	if run.RetryFailed {
		count, err := store.ResetFailedItems()
		if err != nil {
			return Totals{}, err
		}
		log.Printf("reset %d failed items to pending", count)
	}

	dryRun := run.Pipeline.DryRun
	progress := &pipeline.Progress{}
	heartbeatDone := make(chan struct{})
	if !dryRun {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				_, _ = client.Heartbeat(ctx, progress.Snapshot(), "")
				select {
				case <-ticker.C:
				case <-heartbeatDone:
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	config := run.Pipeline
	config.Client = client
	config.Store = store
	if config.MediaProxy == nil && config.MediaHTTP == nil {
		proxy, err := egressProxy()
		if err != nil {
			close(heartbeatDone)
			return Totals{}, err
		}
		config.MediaProxy = proxy
	}
	runErr := pipeline.New(config, progress).Run(ctx)
	close(heartbeatDone)

	if !dryRun {
		// ctx may already be canceled by a stop signal.
		finalCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		message := "Migration finished"
		if runErr != nil {
			message = "Migration failed: " + runErr.Error()
		}
		_, _ = client.Heartbeat(finalCtx, progress.Snapshot(), message)
	}
	if runErr != nil {
		return Totals{}, runErr
	}

	done, warned, failed, mediaDone, mediaFailed := progress.Totals()
	if dryRun {
		// A dry run writes nothing to the checkpoint store, so its counts
		// come from the run itself.
		return Totals{Done: done - warned, Warn: warned, Failed: failed}, nil
	}
	counts, err := store.CountItems()
	if err != nil {
		return Totals{}, err
	}
	return Totals{
		Done:        counts[state.StatusDone],
		Warn:        counts[state.StatusWarn],
		Failed:      counts[state.StatusFailed],
		MediaDone:   mediaDone,
		MediaFailed: mediaFailed,
	}, nil
}

// RunCommand executes a direct CLI run until it finishes or is interrupted.
func RunCommand(conn Connection, dryRun bool, retryHint string, execute func(context.Context, *cmsclient.Client) (Totals, error)) error {
	if !dryRun {
		if err := conn.Validate(); err != nil {
			return err
		}
	}
	ctx, stop := signalContext()
	defer stop()

	totals, err := execute(ctx, conn.Client())
	if err != nil {
		return err
	}
	fmt.Printf("\nMigration finished.\n  done: %d\n  done-with-warnings: %d\n  failed: %d\n  media imported: %d\n  media failed: %d\n",
		totals.Done, totals.Warn, totals.Failed, totals.MediaDone, totals.MediaFailed)
	if totals.Failed > 0 {
		fmt.Println(retryHint)
	}
	return nil
}

// JobSettings are the import options shared by every managed job kind.
type JobSettings struct {
	TypeKey, MediaBaseURL, AuthorMap, DefaultAuthor string
}

func ParseJobSettings(payload map[string]interface{}) JobSettings {
	settings := JobSettings{TypeKey: "article"}
	if value, ok := payload["type_key"].(string); ok && strings.TrimSpace(value) != "" {
		settings.TypeKey = strings.TrimSpace(value)
	}
	if value, ok := payload["media_base_url"].(string); ok {
		settings.MediaBaseURL = value
	}
	if value, ok := payload["author_map"].(string); ok {
		settings.AuthorMap = value
	}
	if value, ok := payload["default_author"].(string); ok {
		settings.DefaultAuthor = value
	}
	return settings
}

// Job is the plugin runner entrypoint. The runner starts one process per
// import job; the process asks the CMS which job it owns, claims it, fetches
// the staged export, runs the pipeline, reports the outcome on the job, and
// exits. A stop from the admin arrives as SIGTERM and cancels the import.
type Job struct {
	Connection      Connection
	JobKind         string
	DefaultFileName string
	// RunJob imports sourcePath. Each job runs in its own jobDir with its own
	// checkpoint db, so successive jobs never trip the state fingerprint check.
	RunJob func(ctx context.Context, client *cmsclient.Client, job *cmsclient.JobOffer, jobDir, sourcePath string) (Totals, error)
}

// Run executes the run's job. The returned error makes the process exit
// non-zero, so the run is recorded as failed as well as the job.
func (j Job) Run() error {
	if err := j.Connection.Validate(); err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()

	client := j.Connection.Client()
	run, err := client.Run(ctx)
	if err != nil {
		return fmt.Errorf("load run context: %w", err)
	}
	if run.Job == nil {
		return errors.New("this run has no import job")
	}
	return j.execute(ctx, client, run.Job)
}

func (j Job) execute(ctx context.Context, client *cmsclient.Client, job *cmsclient.JobOffer) error {
	// Reports outlive a canceled ctx so a stopped import still says why. A
	// report that never lands is returned, so the plugin exits with an error
	// and its run fails along with the job the CMS then settles; exiting
	// cleanly would record a successful run for a job that failed.
	report := func(status, message string) error {
		reportCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := client.UpdateJobStatus(reportCtx, job.ID, status, message); err != nil {
			log.Printf("job %s: report %s: %v", job.ID, status, err)
			return fmt.Errorf("report job %s %s: %w", job.ID, status, err)
		}
		return nil
	}
	if job.Kind != j.JobKind {
		err := fmt.Errorf("unsupported job kind %q", job.Kind)
		return errors.Join(err, report("failed", err.Error()))
	}
	// Claim before touching anything; a 409 means the job was canceled or
	// another run owns it.
	if err := client.UpdateJobStatus(ctx, job.ID, "running", ""); err != nil {
		return fmt.Errorf("claim job %s: %w", job.ID, err)
	}
	fail := func(err error) error {
		log.Printf("job %s failed: %v", job.ID, err)
		return errors.Join(err, report("failed", err.Error()))
	}

	jobDir := filepath.Join("jobs", job.ID)
	if err := os.MkdirAll(jobDir, 0o700); err != nil {
		return fail(err)
	}
	fileName := filepath.Base(strings.TrimSpace(job.FileName))
	if fileName == "" || fileName == "." || fileName == string(filepath.Separator) {
		fileName = j.DefaultFileName
	}
	sourcePath := filepath.Join(jobDir, fileName)
	if err := client.DownloadJobFile(ctx, job.ID, sourcePath); err != nil {
		return fail(fmt.Errorf("download export: %w", err))
	}

	totals, err := j.RunJob(ctx, client, job, jobDir, sourcePath)
	_ = os.Remove(sourcePath)
	if err != nil {
		return fail(err)
	}

	message := "Import finished: " + totals.Summary()
	log.Printf("job %s: %s", job.ID, message)
	return report("completed", message)
}

func ShowStatus(statePath string) error {
	store, err := state.Open(statePath)
	if err != nil {
		return err
	}
	defer store.Close()

	counts, err := store.CountItems()
	if err != nil {
		return err
	}
	fmt.Printf("state file: %s\n", statePath)
	for _, status := range []string{state.StatusDone, state.StatusWarn, state.StatusFailed, state.StatusPending} {
		fmt.Printf("  %-20s %d\n", status+":", counts[status])
	}
	return nil
}

// Verify compares locally completed entries with the import refs the CMS
// recorded for source.
func Verify(conn Connection, statePath, source string) error {
	if err := conn.Validate(); err != nil {
		return err
	}
	store, err := state.Open(statePath)
	if err != nil {
		return err
	}
	defer store.Close()

	counts, err := store.CountItems()
	if err != nil {
		return err
	}
	localDone := counts[state.StatusDone] + counts[state.StatusWarn]

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	refs, err := conn.Client().ListRefs(ctx, source, "entry")
	if err != nil {
		return err
	}

	fmt.Printf("local done entries:  %d\n", localDone)
	fmt.Printf("server entry refs:   %d\n", len(refs))
	if len(refs) >= localDone {
		fmt.Println("OK: server has at least as many entries as completed locally.")
		return nil
	}
	fmt.Println("MISMATCH: server has fewer entries than local state claims; re-run the migration.")
	return errors.New("verification mismatch")
}
