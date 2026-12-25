// Package ghostexport reads native Ghost JSON exports and full backup ZIPs.
package ghostexport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gosimple/slug"

	"github.com/walnut-cms/walnutcms/sidecars/ghost/content"
	"github.com/walnut-cms/walnutcms/sidecars/migration"
)

const (
	maxArchiveEntries          = 100000
	maxGhostJSONBytes    int64 = 256 << 20 // 256 MiB
	maxGhostMediaBytes   int64 = 512 << 20 // 512 MiB per asset
	maxUncompressedBytes int64 = 2 << 30   // 2 GiB total uncompressed
	maxCompressionRatio  int64 = 1000
)

type Source struct{ inputs []*input }
type input struct {
	filePath     string
	data         dataBlock
	archiveMedia map[string]string
}

type dataBlock struct {
	Posts        []postRecord `json:"posts"`
	Tags         []tagRecord  `json:"tags"`
	Users        []userRecord `json:"users"`
	PostsTags    []postTag    `json:"posts_tags"`
	PostsAuthors []postAuthor `json:"posts_authors"`
	// Ghost 5+ keeps SEO fields and the email-only flag in posts_meta.
	PostsMeta []postMeta `json:"posts_meta"`
}
type envelope struct {
	Data json.RawMessage `json:"data"`
	DB   json.RawMessage `json:"db"`
}
type postRecord struct {
	ID              interface{} `json:"id"`
	UUID            string      `json:"uuid"`
	Title           string      `json:"title"`
	Slug            string      `json:"slug"`
	Lexical         string      `json:"lexical"`
	HTML            string      `json:"html"`
	Mobiledoc       string      `json:"mobiledoc"`
	Plaintext       string      `json:"plaintext"`
	CustomExcerpt   string      `json:"custom_excerpt"`
	Excerpt         string      `json:"excerpt"`
	FeatureImage    string      `json:"feature_image"`
	Status          string      `json:"status"`
	Visibility      string      `json:"visibility"`
	EmailOnly       interface{} `json:"email_only"`
	Page            interface{} `json:"page"`
	Type            string      `json:"type"`
	PublishedAt     interface{} `json:"published_at"`
	CreatedAt       interface{} `json:"created_at"`
	AuthorID        interface{} `json:"author_id"`
	MetaDescription string      `json:"meta_description"`
}
type postMeta struct {
	PostID          interface{} `json:"post_id"`
	EmailOnly       interface{} `json:"email_only"`
	MetaDescription string      `json:"meta_description"`
}
type tagRecord struct {
	ID                      interface{} `json:"id"`
	Name, Slug, Description string
}
type userRecord struct {
	ID    interface{} `json:"id"`
	Email string      `json:"email"`
}
type postTag struct {
	PostID    interface{} `json:"post_id"`
	TagID     interface{} `json:"tag_id"`
	SortOrder int         `json:"sort_order"`
}
type postAuthor struct {
	PostID    interface{} `json:"post_id"`
	AuthorID  interface{} `json:"author_id"`
	SortOrder int         `json:"sort_order"`
}

func New(paths []string) (*Source, error) {
	if len(paths) == 0 {
		return nil, errors.New("at least one Ghost export is required")
	}
	s := &Source{}
	for _, filePath := range paths {
		loaded, err := loadInput(filePath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filePath, err)
		}
		s.inputs = append(s.inputs, loaded)
	}
	return s, nil
}

func (s *Source) Name() string { return "ghost" }

// SiteHosts is empty: Ghost stores URLs of its own media with a __GHOST_URL__
// placeholder, so an absolute URL in an export points at another host.
func (s *Source) SiteHosts() []string { return nil }

func (s *Source) Scan(ctx context.Context, sink migration.ScanSink) error {
	for _, in := range s.inputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		users := map[string]string{}
		for _, user := range in.data.Users {
			users[idString(user.ID)] = strings.ToLower(strings.TrimSpace(user.Email))
		}
		publicTags := map[string]tagRecord{}
		internalTags := map[string]bool{}
		for _, tag := range in.data.Tags {
			id := idString(tag.ID)
			if id == "" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(tag.Name), "#") || strings.HasPrefix(strings.TrimSpace(tag.Slug), "hash-") {
				internalTags[id] = true
				continue
			}
			publicTags[id] = tag
			termSlug := strings.TrimSpace(tag.Slug)
			if termSlug == "" {
				termSlug = slug.Make(tag.Name)
			}
			if err := sink.OnTerm(migration.Term{Taxonomy: "tags", ExternalID: "tag:" + id, Name: tag.Name, Slug: termSlug, Description: tag.Description}); err != nil {
				return err
			}
		}
		tagsByPost := map[string][]postTag{}
		internalTagCount := map[string]int{}
		for _, rel := range in.data.PostsTags {
			if _, ok := publicTags[idString(rel.TagID)]; ok {
				tagsByPost[idString(rel.PostID)] = append(tagsByPost[idString(rel.PostID)], rel)
			} else if internalTags[idString(rel.TagID)] {
				internalTagCount[idString(rel.PostID)]++
			}
		}
		metaByPost := map[string]postMeta{}
		for _, meta := range in.data.PostsMeta {
			metaByPost[idString(meta.PostID)] = meta
		}
		authorsByPost := map[string][]postAuthor{}
		for _, rel := range in.data.PostsAuthors {
			authorsByPost[idString(rel.PostID)] = append(authorsByPost[idString(rel.PostID)], rel)
		}
		for _, post := range in.data.Posts {
			if err := ctx.Err(); err != nil {
				return err
			}
			if isPage(post) {
				continue
			}
			id := idString(post.ID)
			if id == "" {
				id = strings.TrimSpace(post.UUID)
			}
			if id == "" {
				continue
			}
			if meta, ok := metaByPost[idString(post.ID)]; ok {
				if boolValue(meta.EmailOnly) {
					post.EmailOnly = true
				}
				if strings.TrimSpace(post.MetaDescription) == "" {
					post.MetaDescription = meta.MetaDescription
				}
			}
			htmlContent, warnings := content.Convert(post.Lexical, post.HTML, post.Mobiledoc, post.Plaintext)
			if count := internalTagCount[id]; count > 0 {
				warnings = append(warnings, fmt.Sprintf("skipped %d internal Ghost tag assignment(s)", count))
			}
			status, date, statusWarnings := mapStatus(post)
			warnings = append(warnings, statusWarnings...)
			rels := tagsByPost[id]
			sort.SliceStable(rels, func(i, j int) bool { return rels[i].SortOrder < rels[j].SortOrder })
			termRefs := map[string][]string{}
			for _, rel := range rels {
				termRefs["tags"] = append(termRefs["tags"], "tag:"+idString(rel.TagID))
			}
			authors := authorsByPost[id]
			sort.SliceStable(authors, func(i, j int) bool { return authors[i].SortOrder < authors[j].SortOrder })
			authorID := idString(post.AuthorID)
			if len(authors) > 0 {
				authorID = idString(authors[0].AuthorID)
			}
			if len(authors) > 1 {
				warnings = append(warnings, "Ghost post has multiple authors; only the primary author was retained")
			}
			excerpt := post.CustomExcerpt
			if excerpt == "" {
				excerpt = post.Excerpt
			}
			postSlug := strings.TrimSpace(post.Slug)
			if postSlug == "" {
				postSlug = slug.Make(post.Title)
			}
			item := migration.Item{Kind: "post", ID: id, Title: post.Title, Slug: postSlug, ContentHTML: htmlContent, ExcerptHTML: excerpt, Status: status, RawStatus: post.Status, Date: date, AuthorKey: users[authorID], TermRefs: termRefs, FeaturedImageURL: post.FeatureImage, SEODesc: post.MetaDescription, Warnings: warnings}
			if err := sink.OnItem(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Source) LoadBundledMedia(ctx context.Context, sourceURL string) (*migration.MediaStream, bool, error) {
	key := mediaKey(sourceURL)
	if key == "" {
		return nil, false, nil
	}
	for _, in := range s.inputs {
		entryName, ok := in.archiveMedia[key]
		if !ok {
			continue
		}
		reader, err := zip.OpenReader(in.filePath)
		if err != nil {
			return nil, false, err
		}
		for _, file := range reader.File {
			if file.Name != entryName {
				continue
			}
			if file.UncompressedSize64 > uint64(maxGhostMediaBytes) {
				reader.Close()
				return nil, false, fmt.Errorf("bundled media %q exceeds %d bytes", entryName, maxGhostMediaBytes)
			}
			opened, err := file.Open()
			if err != nil {
				reader.Close()
				return nil, false, err
			}
			select {
			case <-ctx.Done():
				opened.Close()
				reader.Close()
				return nil, false, ctx.Err()
			default:
			}
			return &migration.MediaStream{
				Content:  &archiveMediaReader{ReadCloser: opened, archive: reader},
				Size:     int64(file.UncompressedSize64),
				Filename: path.Base(key),
			}, true, nil
		}
		reader.Close()
	}
	return nil, false, nil
}

type archiveMediaReader struct {
	io.ReadCloser
	archive *zip.ReadCloser
}

func (r *archiveMediaReader) Close() error {
	entryErr := r.ReadCloser.Close()
	archiveErr := r.archive.Close()
	if entryErr != nil {
		return entryErr
	}
	return archiveErr
}

func loadInput(filePath string) (*input, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	header := make([]byte, 4)
	n, err := io.ReadFull(file, header)
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	header = header[:n]
	if bytes.HasPrefix(header, []byte("PK\x03\x04")) {
		return loadZIP(filePath)
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxGhostJSONBytes {
		return nil, fmt.Errorf("export JSON exceeds %d bytes", maxGhostJSONBytes)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	payload, err := io.ReadAll(io.LimitReader(file, maxGhostJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > maxGhostJSONBytes {
		return nil, fmt.Errorf("export JSON exceeds %d bytes", maxGhostJSONBytes)
	}
	if !json.Valid(payload) {
		return nil, errors.New("source is neither valid Ghost JSON nor a ZIP backup")
	}
	block, err := decodeGhostJSON(payload)
	if err != nil {
		return nil, err
	}
	return &input{filePath: filePath, data: block, archiveMedia: map[string]string{}}, nil
}

func loadZIP(filePath string) (*input, error) {
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if len(reader.File) > maxArchiveEntries {
		return nil, fmt.Errorf("backup contains too many entries (max %d)", maxArchiveEntries)
	}
	media := map[string]string{}
	var candidates []dataBlock
	var totalUncompressed int64
	for _, file := range reader.File {
		clean := path.Clean(strings.ReplaceAll(file.Name, "\\", "/"))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return nil, fmt.Errorf("unsafe archive path %q", file.Name)
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("archive symlinks are not allowed: %q", file.Name)
		}
		if file.CompressedSize64 > 0 && file.UncompressedSize64/file.CompressedSize64 > uint64(maxCompressionRatio) {
			return nil, fmt.Errorf("suspicious compression ratio for %q", file.Name)
		}
		totalUncompressed += int64(file.UncompressedSize64)
		if totalUncompressed > maxUncompressedBytes {
			return nil, fmt.Errorf("backup uncompressed size exceeds %d bytes", maxUncompressedBytes)
		}
		if key := mediaKey(clean); key != "" {
			if file.UncompressedSize64 > uint64(maxGhostMediaBytes) {
				return nil, fmt.Errorf("bundled media %q exceeds %d bytes", file.Name, maxGhostMediaBytes)
			}
			media[key] = file.Name
		}
		if !strings.HasSuffix(strings.ToLower(clean), ".json") {
			continue
		}
		if file.UncompressedSize64 > uint64(maxGhostJSONBytes) {
			return nil, fmt.Errorf("export JSON %q exceeds %d bytes", file.Name, maxGhostJSONBytes)
		}
		opened, err := file.Open()
		if err != nil {
			return nil, err
		}
		payload, err := io.ReadAll(io.LimitReader(opened, maxGhostJSONBytes+1))
		opened.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(payload)) > maxGhostJSONBytes {
			return nil, fmt.Errorf("export JSON %q exceeds %d bytes", file.Name, maxGhostJSONBytes)
		}
		if block, err := decodeGhostJSON(payload); err == nil {
			candidates = append(candidates, block)
		}
	}
	if len(candidates) == 0 {
		return nil, errors.New("backup contains no Ghost content JSON")
	}
	if len(candidates) > 1 {
		return nil, errors.New("backup contains multiple Ghost content JSON candidates")
	}
	return &input{filePath: filePath, data: candidates[0], archiveMedia: media}, nil
}

func decodeGhostJSON(payload []byte) (dataBlock, error) {
	var env envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return dataBlock{}, err
	}
	dataRaw := env.Data
	if len(dataRaw) == 0 && len(env.DB) > 0 {
		var list []json.RawMessage
		if env.DB[0] == '[' {
			if err := json.Unmarshal(env.DB, &list); err != nil || len(list) == 0 {
				return dataBlock{}, errors.New("invalid Ghost db wrapper")
			}
			var wrapped envelope
			if json.Unmarshal(list[0], &wrapped) != nil {
				return dataBlock{}, errors.New("invalid Ghost db wrapper")
			}
			dataRaw = wrapped.Data
		} else {
			var wrapped envelope
			if json.Unmarshal(env.DB, &wrapped) != nil {
				return dataBlock{}, errors.New("invalid Ghost db wrapper")
			}
			dataRaw = wrapped.Data
		}
	}
	if len(dataRaw) == 0 {
		return dataBlock{}, errors.New("export is missing data")
	}
	var block dataBlock
	if err := json.Unmarshal(dataRaw, &block); err != nil {
		return dataBlock{}, err
	}
	if block.Posts == nil {
		return dataBlock{}, errors.New("export is missing data.posts")
	}
	return block, nil
}

func isPage(post postRecord) bool {
	return strings.EqualFold(post.Type, "page") || boolValue(post.Page)
}
func boolValue(value interface{}) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		parsed, _ := strconv.ParseBool(typed)
		return parsed
	}
	return false
}
func idString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	}
	return ""
}

func mapStatus(post postRecord) (string, time.Time, []string) {
	date := parseTime(post.PublishedAt)
	if date.IsZero() {
		date = parseTime(post.CreatedAt)
	}
	restricted := boolValue(post.EmailOnly) || (post.Visibility != "" && post.Visibility != "public")
	if restricted {
		return "draft", date, []string{"restricted or email-only Ghost post imported as draft"}
	}
	switch strings.ToLower(post.Status) {
	case "published":
		return "published", date, nil
	case "draft":
		return "draft", date, nil
	case "scheduled":
		if date.IsZero() {
			return "draft", date, []string{"scheduled Ghost post had no valid date; imported as draft"}
		}
		return "scheduled", date, nil
	default:
		return "draft", date, []string{fmt.Sprintf("unknown Ghost status %q imported as draft", post.Status)}
	}
}

func parseTime(value interface{}) time.Time {
	switch typed := value.(type) {
	case float64:
		return time.UnixMilli(int64(typed)).UTC()
	case string:
		if numeric, err := strconv.ParseInt(typed, 10, 64); err == nil {
			return time.UnixMilli(numeric).UTC()
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05"} {
			if parsed, err := time.Parse(layout, typed); err == nil {
				return parsed
			}
		}
	}
	return time.Time{}
}

func mediaKey(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(value), "\\", "/")
	value = strings.TrimPrefix(value, "__GHOST_URL__")
	if parsed, err := url.Parse(value); err == nil && parsed.Path != "" {
		value = parsed.Path
	}
	value = strings.TrimPrefix(path.Clean("/"+value), "/")
	index := strings.Index(value, "content/images/")
	if index < 0 {
		return ""
	}
	return value[index:]
}
