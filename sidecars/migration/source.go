// Package migration defines source-neutral records consumed by migration
// sidecars. Platform parsers translate exports into these records.
package migration

import (
	"context"
	"io"
	"time"
)

// MediaStream describes bundled media without buffering it in memory. The
// caller owns Content and must close it on every path.
type MediaStream struct {
	Content     io.ReadCloser
	Size        int64
	Filename    string
	ContentType string
}

type Term struct {
	Taxonomy         string
	ExternalID       string
	Name             string
	Slug             string
	Description      string
	ParentExternalID string
}

type Item struct {
	Kind             string
	ID               string
	Title            string
	Slug             string
	ContentHTML      string
	ExcerptHTML      string
	Status           string
	RawStatus        string
	Date             time.Time
	AuthorKey        string
	AuthorLogin      string // deprecated WordPress compatibility alias
	TermRefs         map[string][]string
	FeaturedMediaRef string
	ThumbnailID      string // deprecated WordPress compatibility alias
	FeaturedImageURL string
	SEODesc          string
	AttachmentURL    string
	Warnings         []string
}

type ScanSink interface {
	OnTerm(Term) error
	OnItem(Item) error
}

type Source interface {
	Name() string
	Scan(context.Context, ScanSink) error
}

// SiteOriginSource is implemented by sources that know which hosts served the
// exported site. Once a scan has finished, SiteHosts lists them (lowercase
// host[:port]); an empty list means only relative URLs belong to the site. A
// media base URL override then applies to those URLs alone, so images hosted
// elsewhere (CDNs, third-party sites) are still fetched from where they live.
type SiteOriginSource interface {
	SiteHosts() []string
}
