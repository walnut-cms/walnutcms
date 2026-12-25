// wp-migrator migrates a WordPress site (from a WXR export file) into the CMS
// through the sidecar plugin API.
//
// The primary mode is `job`, started by the plugin runner for each import
// the admin queues: it reads its job from the CMS, streams the staged WXR,
// and runs the pipeline. The runner provides CMS_URL, CMS_TOKEN (a run token
// limited to the approved permissions), CMS_SITE_ID, and, when internet
// access was approved, CMS_EGRESS_PROXY.
//
// The other subcommands wrap the same pipeline for development. Without a
// run token only --dry-run, which never contacts the CMS, and status work:
//
//	wp-migrator run --wxr export.xml [--wxr export-2.xml] [--dry-run] \
//	  [--media-base-url https://oldsite.com] [--state ./migration.db] \
//	  [--concurrency 4] [--include-pages] \
//	  [--author-map "wplogin=editor@site.com,other=x@y.com"] [--default-author email]
//	wp-migrator job
//	wp-migrator status  --state ./migration.db
//	wp-migrator retry-failed ... (same flags as run)
//	wp-migrator verify  --state ./migration.db
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/walnut-cms/walnutcms/sidecars/migration/cli"
	"github.com/walnut-cms/walnutcms/sidecars/migration/cmsclient"
	"github.com/walnut-cms/walnutcms/sidecars/migration/pipeline"
	"github.com/walnut-cms/walnutcms/sidecars/wordpress/wxr"
)

type options struct {
	cmsURL        string
	token         string
	site          string
	wxrPaths      migrationcli.StringList
	mediaBaseURL  string
	statePath     string
	concurrency   int
	dryRun        bool
	includePages  bool
	authorMap     string
	defaultAuthor string
	typeKey       string
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: wp-migrator <job|run|status|retry-failed|verify> [flags]")
		os.Exit(2)
	}

	command := os.Args[1]
	opts, fs := parseFlags(command, os.Args[2:])

	var err error
	switch command {
	case "run":
		err = runMigration(opts, false)
	case "job":
		err = runJob(opts)
	case "retry-failed":
		err = runMigration(opts, true)
	case "status":
		err = migrationcli.ShowStatus(opts.statePath)
	case "verify":
		err = migrationcli.Verify(opts.connection(), opts.statePath, "wordpress")
	default:
		fs.Usage()
		os.Exit(2)
	}

	if err != nil {
		log.Fatalf("wp-migrator %s: %v", command, err)
	}
}

func runJob(base *options) error {
	return migrationcli.Job{
		Connection:      base.connection(),
		JobKind:         "wordpress_import",
		DefaultFileName: "export.xml",
		RunJob: func(ctx context.Context, client *cmsclient.Client, job *cmsclient.JobOffer, jobDir, wxrPath string) (migrationcli.Totals, error) {
			opts := jobOptions(base, job, jobDir, wxrPath)
			log.Printf("job %s: importing %s (type=%s, include_pages=%t)", job.ID, filepath.Base(wxrPath), opts.typeKey, opts.includePages)
			return executeMigration(ctx, client, opts, false)
		},
	}.Run()
}

func jobOptions(base *options, job *cmsclient.JobOffer, jobDir, wxrPath string) *options {
	settings := migrationcli.ParseJobSettings(job.Payload)
	opts := &options{
		cmsURL:        base.cmsURL,
		token:         base.token,
		site:          base.site,
		wxrPaths:      migrationcli.StringList{wxrPath},
		statePath:     filepath.Join(jobDir, "state.db"),
		concurrency:   8,
		typeKey:       settings.TypeKey,
		mediaBaseURL:  settings.MediaBaseURL,
		authorMap:     settings.AuthorMap,
		defaultAuthor: settings.DefaultAuthor,
	}
	if value, ok := job.Payload["include_pages"].(bool); ok {
		opts.includePages = value
	}
	return opts
}

func parseFlags(command string, args []string) (*options, *flag.FlagSet) {
	fs := flag.NewFlagSet(command, flag.ExitOnError)
	opts := &options{}

	fs.StringVar(&opts.cmsURL, "cms-url", os.Getenv(migrationcli.EnvCMSURL), "Base URL of the CMS")
	fs.StringVar(&opts.token, "token", os.Getenv(migrationcli.EnvCMSToken), "Plugin run token (cmsp_...)")
	fs.StringVar(&opts.site, "site", os.Getenv(migrationcli.EnvSiteID), "Target site ID")
	fs.Var(&opts.wxrPaths, "wxr", "Path to a WXR export file (repeatable for split exports)")
	fs.StringVar(&opts.mediaBaseURL, "media-base-url", "", "Override scheme+host for media downloads (when the old site moved)")
	fs.StringVar(&opts.statePath, "state", "./wp-migration.db", "Path to the local checkpoint database")
	fs.IntVar(&opts.concurrency, "concurrency", 2, "Parallel media downloads (max 4)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "Parse and convert without writing to the CMS")
	fs.BoolVar(&opts.includePages, "include-pages", false, "Also migrate WordPress pages (as articles)")
	fs.StringVar(&opts.authorMap, "author-map", "", "Map WP logins to CMS emails: \"login=email,login2=email2\"")
	fs.StringVar(&opts.defaultAuthor, "default-author", "", "Fallback CMS author email for unmapped WP authors")
	fs.StringVar(&opts.typeKey, "type-key", "article", "Target content type key")

	_ = fs.Parse(args)
	return opts, fs
}

func (o *options) connection() migrationcli.Connection {
	return migrationcli.Connection{CMSURL: o.cmsURL, Token: o.token, Site: o.site}
}

// fingerprint identifies a run by its inputs and behavior-affecting options so
// a state file is never resumed against a different migration.
func fingerprint(opts *options) (string, error) {
	hash := sha256.New()
	fmt.Fprintf(
		hash,
		"site=%s|cms=%s|type=%s|include_pages=%t|media_base=%s|default_author=%s|author_map=%s|",
		opts.site,
		opts.cmsURL,
		opts.typeKey,
		opts.includePages,
		opts.mediaBaseURL,
		opts.defaultAuthor,
		migrationcli.CanonicalAuthorMap(migrationcli.ParseAuthorMap(opts.authorMap, false)),
	)
	for index, path := range opts.wxrPaths {
		fileHash, size, err := migrationcli.HashFile(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "file[%d]=%s|size=%d|sha256=%s|", index, path, size, fileHash)
	}
	return hex.EncodeToString(hash.Sum(nil))[:24], nil
}

func runMigration(opts *options, retryFailed bool) error {
	return migrationcli.RunCommand(opts.connection(), opts.dryRun, "Run `wp-migrator retry-failed` with the same flags to retry failures.",
		func(ctx context.Context, client *cmsclient.Client) (migrationcli.Totals, error) {
			return executeMigration(ctx, client, opts, retryFailed)
		})
}

func executeMigration(ctx context.Context, client *cmsclient.Client, opts *options, retryFailed bool) (migrationcli.Totals, error) {
	if len(opts.wxrPaths) == 0 {
		return migrationcli.Totals{}, errors.New("at least one --wxr file is required")
	}
	return migrationcli.Execute(ctx, client, migrationcli.Run{
		StatePath:   opts.statePath,
		Fingerprint: func() (string, error) { return fingerprint(opts) },
		RetryFailed: retryFailed,
		Pipeline: pipeline.Config{
			Source:        wxr.New(opts.wxrPaths, opts.includePages),
			TypeKey:       opts.typeKey,
			MediaBaseURL:  opts.mediaBaseURL,
			AuthorMap:     migrationcli.ParseAuthorMap(opts.authorMap, false),
			DefaultAuthor: opts.defaultAuthor,
			Concurrency:   opts.concurrency,
			DryRun:        opts.dryRun,
		},
	})
}
