package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/netguard"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type listTermsInput struct {
	Site     string `json:"site" jsonschema:"site id from list_sites"`
	Taxonomy string `json:"taxonomy" jsonschema:"taxonomy key from get_site_schema"`
}

type listTermsOutput struct {
	Terms []termSummary `json:"terms"`
}

func (s *Server) listTaxonomyTerms(ctx context.Context, req *mcp.CallToolRequest, input listTermsInput) (listTermsOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentRead, middleware.PermViewTaxonomies)
	if err != nil {
		return listTermsOutput{}, err
	}
	terms, err := s.contentService(ctx, c).ListTerms(c.site.ID, input.Taxonomy)
	if err != nil {
		return listTermsOutput{}, toolError(err, "taxonomy")
	}
	return listTermsOutput{Terms: summarizeTerms(terms)}, nil
}

type createTermInput struct {
	Site        string `json:"site" jsonschema:"site id from list_sites"`
	Taxonomy    string `json:"taxonomy" jsonschema:"taxonomy key from get_site_schema"`
	Name        string `json:"name"`
	Slug        string `json:"slug,omitempty" jsonschema:"leave empty to derive it from the name"`
	Description string `json:"description,omitempty"`
	ParentID    string `json:"parent_id,omitempty" jsonschema:"parent term id, for hierarchical taxonomies"`
}

func (s *Server) createTaxonomyTerm(ctx context.Context, req *mcp.CallToolRequest, input createTermInput) (termSummary, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentWrite, middleware.PermManageTaxonomies)
	if err != nil {
		return termSummary{}, err
	}
	if err := s.beginWrite(c); err != nil {
		return termSummary{}, err
	}
	var parentID *string
	if input.ParentID != "" {
		parentID = &input.ParentID
	}
	term, err := s.contentService(ctx, c).CreateTerm(c.site.ID, input.Taxonomy, services.TaxonomyTermInput{
		Name:        input.Name,
		Slug:        input.Slug,
		Description: input.Description,
		ParentID:    parentID,
	})
	if err != nil {
		return termSummary{}, toolError(err, "taxonomy")
	}
	middleware.InvalidateSiteResponseCache(c.site.ID)
	c.audit(models.AuditActionCreate, "taxonomy_term", term.ID.String(), map[string]interface{}{
		"name":     term.Name,
		"taxonomy": input.Taxonomy,
	})
	return summarizeTerms([]models.TaxonomyTerm{*term})[0], nil
}

type searchAssetsInput struct {
	Site   string `json:"site" jsonschema:"site id from list_sites"`
	Search string `json:"search,omitempty" jsonschema:"match against file name and alt text"`
	Kind   string `json:"kind,omitempty" jsonschema:"image or document"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1 to 100, default 20"`
	Offset int    `json:"offset,omitempty"`
}

type assetSummary struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	URL       string `json:"url"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	AltText   string `json:"alt_text,omitempty"`
}

type searchAssetsOutput struct {
	Assets []assetSummary `json:"assets"`
	Total  int64          `json:"total"`
}

func summarizeAsset(asset models.Asset) assetSummary {
	summary := assetSummary{
		ID:        asset.ID.String(),
		Filename:  asset.Filename,
		URL:       asset.URL,
		MimeType:  asset.MimeType,
		SizeBytes: asset.SizeBytes,
		AltText:   asset.AltText,
	}
	if asset.Width != nil {
		summary.Width = *asset.Width
	}
	if asset.Height != nil {
		summary.Height = *asset.Height
	}
	return summary
}

func (s *Server) searchAssets(ctx context.Context, req *mcp.CallToolRequest, input searchAssetsInput) (searchAssetsOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeAssetsRead, middleware.PermViewAssets)
	if err != nil {
		return searchAssetsOutput{}, err
	}
	limit, offset := pageBounds(input.Limit, input.Offset)
	assets, total, err := services.ListAssets(s.db.WithContext(ctx), c.site.ID, services.AssetListFilter{
		Search: strings.TrimSpace(input.Search),
		Kind:   input.Kind,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return searchAssetsOutput{}, toolError(err, "assets")
	}
	output := searchAssetsOutput{Assets: []assetSummary{}, Total: total}
	for _, asset := range assets {
		output.Assets = append(output.Assets, summarizeAsset(asset))
	}
	return output, nil
}

// maxAgentUploadBytes caps one upload through MCP; the instance's upload
// limit applies when it is lower.
const maxAgentUploadBytes = 10 << 20

type uploadAssetInput struct {
	Site           string `json:"site" jsonschema:"site id from list_sites"`
	SourceURL      string `json:"source_url,omitempty" jsonschema:"public http or https URL to download the file from"`
	DataBase64     string `json:"data_base64,omitempty" jsonschema:"the file content, base64 encoded, instead of source_url"`
	Filename       string `json:"filename,omitempty" jsonschema:"file name to store; defaults to the URL's last path segment"`
	AltText        string `json:"alt_text,omitempty" jsonschema:"describe the image for readers who cannot see it"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"any unique string; repeating it returns the first upload"`
}

func (s *Server) uploadAsset(ctx context.Context, req *mcp.CallToolRequest, input uploadAssetInput) (assetSummary, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeAssetsWrite, middleware.PermUploadAssets)
	if err != nil {
		return assetSummary{}, err
	}
	if (input.SourceURL == "") == (input.DataBase64 == "") {
		return assetSummary{}, errors.New("pass exactly one of source_url or data_base64")
	}
	return idempotent(ctx, s, c, input.IdempotencyKey, input, func(ctx context.Context) (assetSummary, error) {
		if err := s.beginWrite(c); err != nil {
			return assetSummary{}, err
		}
		maxBytes := services.GetSettings().GetMaxUploadSizeBytes()
		if maxBytes <= 0 || maxBytes > maxAgentUploadBytes {
			maxBytes = maxAgentUploadBytes
		}
		data, filename, err := readUpload(ctx, input, maxBytes)
		if err != nil {
			return assetSummary{}, err
		}
		prepared, err := services.PrepareAssetIngestion(ctx, bytes.NewReader(data), maxBytes)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrAssetTooLarge):
				return assetSummary{}, fmt.Errorf("the file is larger than the %d MB limit for uploads through AI apps", maxBytes>>20)
			case errors.Is(err, services.ErrUnsupportedAsset):
				return assetSummary{}, errors.New("this file type is not supported")
			case errors.Is(err, services.ErrInvalidImage):
				return assetSummary{}, errors.New("the image is invalid or corrupted")
			}
			return assetSummary{}, errors.New("the file could not be read")
		}
		uploaderID := c.principal.User.ID
		asset, err := services.StoreAsset(ctx, s.db, services.StoreAssetInput{
			Site:       c.site,
			Storage:    admin.GetStorageClient(c.site),
			Prepared:   prepared,
			Filename:   filename,
			AltText:    input.AltText,
			UploadedBy: c.principal.User.Email + " via " + c.principal.Grant.ClientName,
			UploaderID: &uploaderID,
			Events:     c.events(),
		})
		if err != nil {
			return assetSummary{}, toolError(err, "asset")
		}
		middleware.InvalidateSiteResponseCache(c.site.ID)
		c.audit(models.AuditActionCreate, "asset", asset.ID.String(), map[string]interface{}{"name": asset.Filename})
		return summarizeAsset(*asset), nil
	})
}

// readUpload returns the file bytes and a file name. URL downloads go
// through the SSRF-guarded client used for imports: public addresses only,
// standard ports, bounded time and size.
func readUpload(ctx context.Context, input uploadAssetInput, maxBytes int64) ([]byte, string, error) {
	filename := strings.TrimSpace(input.Filename)
	if input.DataBase64 != "" {
		if int64(base64.StdEncoding.DecodedLen(len(input.DataBase64))) > maxBytes+3 {
			return nil, "", fmt.Errorf("the file is larger than the %d MB limit for uploads through AI apps", maxBytes>>20)
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(input.DataBase64))
		if err != nil {
			return nil, "", errors.New("data_base64 is not valid base64")
		}
		if filename == "" {
			return nil, "", errors.New("filename is required with data_base64")
		}
		return data, path.Base(filename), nil
	}

	policy := netguard.DefaultImporterPolicy()
	policy.RequestTimeout = 30 * time.Second
	if err := netguard.ValidateURL(input.SourceURL, policy); err != nil {
		return nil, "", fmt.Errorf("source_url is not allowed: %v", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, input.SourceURL, nil)
	if err != nil {
		return nil, "", errors.New("source_url is invalid")
	}
	response, err := netguard.NewClient(policy).HTTPClient().Do(request)
	if err != nil {
		return nil, "", errors.New("the file could not be downloaded from source_url")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("source_url returned status %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, "", errors.New("the file could not be downloaded from source_url")
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("the file is larger than the %d MB limit for uploads through AI apps", maxBytes>>20)
	}
	if filename == "" {
		filename = path.Base(request.URL.Path)
	}
	if filename == "" || filename == "/" || filename == "." {
		filename = "upload"
	}
	return data, path.Base(filename), nil
}
