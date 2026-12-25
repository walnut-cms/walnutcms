// ghost-migrator imports Ghost JSON exports and full backup ZIPs through the
// CMS sidecar plugin API. The plugin runner starts `ghost-migrator job` once
// per queued import; see wp-migrator for the environment it receives.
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

	ghostexport "github.com/walnut-cms/walnutcms/sidecars/ghost/export"
	"github.com/walnut-cms/walnutcms/sidecars/migration/cli"
	"github.com/walnut-cms/walnutcms/sidecars/migration/cmsclient"
	"github.com/walnut-cms/walnutcms/sidecars/migration/pipeline"
)

type options struct {
	cmsURL, token, site, mediaBaseURL, statePath, authorMap, defaultAuthor, typeKey string
	exports                                                                         migrationcli.StringList
	concurrency                                                                     int
	dryRun                                                                          bool
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ghost-migrator <job|run|status|retry-failed|verify> [flags]")
		os.Exit(2)
	}
	command := os.Args[1]
	opts, fs := parseFlags(command, os.Args[2:])
	var err error
	switch command {
	case "run":
		err = runMigration(opts, false)
	case "retry-failed":
		err = runMigration(opts, true)
	case "job":
		err = runJob(opts)
	case "status":
		err = migrationcli.ShowStatus(opts.statePath)
	case "verify":
		err = migrationcli.Verify(opts.connection(), opts.statePath, "ghost")
	default:
		fs.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("ghost-migrator %s: %v", command, err)
	}
}

func parseFlags(command string, args []string) (*options, *flag.FlagSet) {
	fs := flag.NewFlagSet(command, flag.ExitOnError)
	opts := &options{}
	fs.StringVar(&opts.cmsURL, "cms-url", os.Getenv(migrationcli.EnvCMSURL), "CMS base URL")
	fs.StringVar(&opts.token, "token", os.Getenv(migrationcli.EnvCMSToken), "Plugin run token (cmsp_...)")
	fs.StringVar(&opts.site, "site", os.Getenv(migrationcli.EnvSiteID), "Target site ID")
	fs.Var(&opts.exports, "export", "Ghost .json or backup .zip (repeatable)")
	fs.StringVar(&opts.mediaBaseURL, "media-base-url", "", "Base URL for media missing from the backup")
	fs.StringVar(&opts.statePath, "state", "./ghost-migration.db", "Checkpoint database")
	fs.StringVar(&opts.authorMap, "author-map", "", "Map Ghost emails to CMS emails")
	fs.StringVar(&opts.defaultAuthor, "default-author", "", "Fallback CMS author email")
	fs.StringVar(&opts.typeKey, "type-key", "article", "Target content type")
	fs.IntVar(&opts.concurrency, "concurrency", 2, "Parallel media downloads (max 4)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "Parse without CMS writes")
	_ = fs.Parse(args)
	return opts, fs
}

func (o *options) connection() migrationcli.Connection {
	return migrationcli.Connection{CMSURL: o.cmsURL, Token: o.token, Site: o.site}
}

func runJob(base *options) error {
	return migrationcli.Job{
		Connection:      base.connection(),
		JobKind:         "ghost_import",
		DefaultFileName: "ghost-export.json",
		RunJob: func(ctx context.Context, client *cmsclient.Client, job *cmsclient.JobOffer, jobDir, sourcePath string) (migrationcli.Totals, error) {
			settings := migrationcli.ParseJobSettings(job.Payload)
			opts := &options{
				cmsURL: base.cmsURL, token: base.token, site: base.site,
				exports: migrationcli.StringList{sourcePath}, statePath: filepath.Join(jobDir, "state.db"), concurrency: 8,
				typeKey: settings.TypeKey, mediaBaseURL: settings.MediaBaseURL, authorMap: settings.AuthorMap, defaultAuthor: settings.DefaultAuthor,
			}
			return executeMigration(ctx, client, opts, false)
		},
	}.Run()
}

func runMigration(opts *options, retry bool) error {
	return migrationcli.RunCommand(opts.connection(), opts.dryRun, "Run `ghost-migrator retry-failed` with the same flags to retry failures.",
		func(ctx context.Context, client *cmsclient.Client) (migrationcli.Totals, error) {
			return executeMigration(ctx, client, opts, retry)
		})
}

func executeMigration(ctx context.Context, client *cmsclient.Client, opts *options, retry bool) (migrationcli.Totals, error) {
	if len(opts.exports) == 0 {
		return migrationcli.Totals{}, errors.New("at least one --export is required")
	}
	source, err := ghostexport.New(opts.exports)
	if err != nil {
		return migrationcli.Totals{}, err
	}
	return migrationcli.Execute(ctx, client, migrationcli.Run{
		StatePath:   opts.statePath,
		Fingerprint: func() (string, error) { return fingerprint(opts) },
		RetryFailed: retry,
		Pipeline: pipeline.Config{
			Source:        source,
			TypeKey:       opts.typeKey,
			MediaBaseURL:  opts.mediaBaseURL,
			AuthorMap:     migrationcli.ParseAuthorMap(opts.authorMap, true),
			DefaultAuthor: opts.defaultAuthor,
			Concurrency:   opts.concurrency,
			DryRun:        opts.dryRun,
			MediaLoader:   source.LoadBundledMedia,
		},
	})
}

func fingerprint(opts *options) (string, error) {
	hash := sha256.New()
	fmt.Fprintf(hash, "site=%s|cms=%s|type=%s|media=%s|author=%s|default=%s|", opts.site, opts.cmsURL, opts.typeKey, opts.mediaBaseURL, migrationcli.CanonicalAuthorMap(migrationcli.ParseAuthorMap(opts.authorMap, true)), opts.defaultAuthor)
	for _, name := range opts.exports {
		fileHash, _, err := migrationcli.HashFile(name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "file=%s|sha=%s|", name, fileHash)
	}
	return hex.EncodeToString(hash.Sum(nil))[:24], nil
}
