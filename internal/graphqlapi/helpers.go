package graphqlapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/graphqlapi/model"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// Helpers live outside schema.resolvers.go because gqlgen regenerates that
// file and comments out any non-resolver code it finds there.

var (
	errSiteRequired = apperror.Invalid("site is required")
	errFormNotFound = apperror.Invalid("form not found")
)

// errInternal replaces resolver errors whose message is not client-facing.
var errInternal = errors.New("internal server error")

// resolverError returns err unchanged when its message is written for API
// clients (package apperror). Any other error is logged and replaced with a
// generic message so database and driver details never reach clients.
// gqlgen's own parse, validation, and argument errors never pass through here.
func resolverError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := apperror.As(err); ok {
		return err
	}
	slog.ErrorContext(ctx, "graphql resolver failed", "error", err)
	return errInternal
}

func siteIDFromContext(ctx context.Context) string {
	siteID, _ := ctx.Value(siteIDContextKey).(string)
	return siteID
}

func requestFromContext(ctx context.Context) *http.Request {
	req, _ := ctx.Value(requestContextKey).(*http.Request)
	return req
}

func requireContentAPIKey(ctx context.Context, siteID string) error {
	if siteID == "" {
		return errSiteRequired
	}
	req := requestFromContext(ctx)
	if req == nil {
		return apperror.Forbidden("api key required for this site")
	}
	// The route middleware already validated the key this request presented.
	if key, ok := req.Context().Value(middleware.APIKeyContextKey).(*middleware.APIKeyInfo); ok && key.SiteID == siteID {
		return nil
	}
	if _, _, err := middleware.AuthenticatePublicAPIRequest(siteID, req); err != nil {
		if errors.Is(err, middleware.ErrAPIKeyRequired) || errors.Is(err, middleware.ErrInvalidOrExpiredAPIKey) {
			return apperror.Forbidden("invalid or expired api key")
		}
		return err
	}
	return nil
}

func toGraphQLPublicContentItem(item services.PublicContentItem) *model.PublicContentItem {
	return &model.PublicContentItem{
		ID:           item.ID,
		TypeKey:      item.TypeKey,
		Slug:         item.Slug,
		DisplayTitle: item.DisplayTitle,
		Fields:       map[string]any(item.Fields),
		Taxonomies:   taxonomyMap(item.Taxonomies),
		PublishedAt:  item.PublishedAt,
		UpdatedAt:    item.UpdatedAt,
		Locale:       item.Locale,
		RequestedLocale: func() *string {
			if item.RequestedLocale == "" {
				return nil
			}
			return &item.RequestedLocale
		}(),
		TranslationGroupID: item.TranslationGroupID,
		Author:             toGraphQLAuthor(item.Author),
		Localizations:      toGraphQLLocalizations(item.Localizations),
		Preview:            toGraphQLPreviewInfo(item.Preview),
	}
}

func toGraphQLAuthor(author *services.PublicAuthor) *model.Author {
	if author == nil {
		return nil
	}
	return &model.Author{ID: author.ID, Name: author.Name, AvatarURL: author.AvatarURL, Bio: author.Bio}
}

// itemIncludes adds the includes a single-item query asks for by selecting
// their fields.
func itemIncludes(ctx context.Context, include []string) []string {
	for _, name := range []string{"localizations", "author"} {
		if selectsField(ctx, name) {
			include = withInclude(include, name)
		}
	}
	return include
}

func itemResult(ctx context.Context, item *services.PublicContentItem, err error) (*model.PublicContentItem, error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, resolverError(ctx, err)
	}
	return toGraphQLPublicContentItem(*item), nil
}

func toGraphQLLocalizations(items []services.PublicLocalization) []*model.Localization {
	if items == nil {
		return nil
	}
	result := make([]*model.Localization, 0, len(items))
	for _, item := range items {
		result = append(result, &model.Localization{Locale: item.Locale, Slug: item.Slug})
	}
	return result
}

func toGraphQLPreviewInfo(info *services.PublicPreviewInfo) *model.PreviewInfo {
	if info == nil {
		return nil
	}
	return &model.PreviewInfo{VersionID: info.VersionID, VersionNumber: info.VersionNumber, StageKey: info.StageKey, ExpiresAt: info.ExpiresAt}
}

func toGraphQLPublicForm(definition *services.PublicFormDefinition) *model.PublicForm {
	form := &model.PublicForm{
		ID: definition.ID, Slug: definition.Slug, Name: definition.Name, Locale: definition.Locale,
		AcceptingSubmissions: definition.AcceptingSubmissions,
		Fields:               make([]*model.PublicFormField, 0, len(definition.Fields)),
	}
	if definition.HoneypotField != "" {
		form.HoneypotField = &definition.HoneypotField
	}
	for _, field := range definition.Fields {
		item := &model.PublicFormField{Key: field.Key, Type: field.Type, Required: field.Required, Label: field.Label}
		if field.Placeholder != "" {
			placeholder := field.Placeholder
			item.Placeholder = &placeholder
		}
		for _, option := range field.Options {
			item.Options = append(item.Options, &model.PublicFormOption{Label: option.Label, Value: option.Value})
		}
		form.Fields = append(form.Fields, item)
	}
	return form
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func withInclude(include []string, name string) []string {
	for _, item := range include {
		if item == name {
			return include
		}
	}
	return append(append([]string(nil), include...), name)
}

// neededFields returns the content fields a query reads. A query that does not
// select the fields JSON reads none, so their documents are never loaded.
func neededFields(requested []string, selected bool) []string {
	if !selected {
		return []string{}
	}
	return requested
}

func previewGrantFromContext(ctx context.Context) *services.PreviewGrant {
	req := requestFromContext(ctx)
	if req == nil {
		return nil
	}
	return middleware.GetPreviewGrant(req.Context())
}

// selectsNestedField reports whether the operation selects name under the
// parent field of the field being resolved, such as items.localizations.
func selectsNestedField(ctx context.Context, parent string, name string) bool {
	opCtx := graphql.GetOperationContext(ctx)
	for _, field := range graphql.CollectFieldsCtx(ctx, nil) {
		if field.Name != parent {
			continue
		}
		for _, child := range graphql.CollectFields(opCtx, field.Selections, nil) {
			if child.Name == name {
				return true
			}
		}
	}
	return false
}

func taxonomyMap(value map[string][]models.TaxonomyTerm) map[string]any {
	if value == nil {
		return nil
	}
	result := make(map[string]any, len(value))
	for key, terms := range value {
		result[key] = terms
	}
	return result
}

func requestMeta(ctx context.Context) map[string]any {
	req := requestFromContext(ctx)
	now := time.Now().UTC().Format(time.RFC3339)
	if req == nil {
		return map[string]any{"submitted_at": now}
	}
	return map[string]any{
		"ip":           clientip.FromRequest(req),
		"user_agent":   req.UserAgent(),
		"referer":      req.Referer(),
		"origin":       req.Header.Get("Origin"),
		"submitted_at": now,
	}
}

// selectsField reports whether the operation selects a field directly under
// the field being resolved, following fragments. Resolvers use it to skip
// work, such as a count, that only an unselected field needs.
func selectsField(ctx context.Context, name string) bool {
	for _, field := range graphql.CollectFieldsCtx(ctx, nil) {
		if field.Name == name {
			return true
		}
	}
	return false
}
