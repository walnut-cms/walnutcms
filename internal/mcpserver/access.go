package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/apperror"
	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

type call struct {
	principal *Principal
	site      *models.Site
	role      string
	tool      string
}

// authorize checks, in order: the site belongs to the connection, the user
// granted scope on that site, the site still accepts agents, and the user's
// current role on the site may connect agents and holds every permission the
// tool needs.
func (s *Server) authorize(ctx context.Context, req *mcp.CallToolRequest, siteID, scope string, permissions ...middleware.Permission) (*call, error) {
	principal := principalFrom(req.Extra.TokenInfo)
	if principal == nil {
		return nil, errors.New("authentication required")
	}
	if siteID == "" {
		return nil, errors.New("site is required; call list_sites to see the sites this connection can use")
	}
	if _, ok := principal.SiteScopes[siteID]; !ok {
		return nil, fmt.Errorf("site %q is not part of this connection; call list_sites to see the sites it can use", siteID)
	}
	if !principal.hasScope(siteID, scope) {
		return nil, fmt.Errorf("this connection was not granted the %q permission on site %q; reconnect the app and allow it", scope, siteID)
	}
	var site models.Site
	if err := s.db.WithContext(ctx).First(&site, "id = ?", siteID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("site %q no longer exists", siteID)
		}
		return nil, err
	}
	if !site.IsActive || !site.AgentAccessEnabled {
		return nil, fmt.Errorf("site %q does not accept AI apps right now", siteID)
	}
	role, err := middleware.ResolveSiteRole(s.db.WithContext(ctx), principal.User.ID, principal.User.Role, siteID)
	if err != nil {
		if errors.Is(err, middleware.ErrNoSiteAccess) {
			return nil, fmt.Errorf("your account no longer has access to site %q", siteID)
		}
		return nil, err
	}
	for _, permission := range append([]middleware.Permission{middleware.PermConnectAgents}, permissions...) {
		allowed, err := middleware.CheckPermission(role, permission)
		if err != nil {
			return nil, errors.New("the permission service is temporarily unavailable; try again shortly")
		}
		if !allowed {
			return nil, fmt.Errorf("your role on this site does not have the %q permission", permission)
		}
	}
	return &call{principal: principal, site: &site, role: role, tool: req.Params.Name}, nil
}

// canPublish reports whether this call may publish or schedule: the site
// allows agents to publish, the connection holds the publish scope, and the
// user's role may publish.
func (c *call) canPublish() bool {
	if !c.site.AgentPublishEnabled || !c.has(agentauth.ScopeContentPublish) {
		return false
	}
	return middleware.HasPermission(c.role, middleware.PermPublishContent)
}

func (c *call) has(scope string) bool {
	return c.principal.hasScope(c.site.ID, scope)
}

// canReadContent reports whether this call may see entry content: the
// connection holds content:read on the site and the role may view content.
// Write tools answer with a receipt otherwise, so granting write or workflow
// access never discloses documents the user chose not to share.
func (c *call) canReadContent() bool {
	return c.has(agentauth.ScopeContentRead) && middleware.HasPermission(c.role, middleware.PermViewContent)
}

func (s *Server) beginWrite(c *call) error {
	if result := s.writeLimiter.Allow(c.principal.Grant.ID); !result.Allowed {
		return fmt.Errorf("this connection reached its limit of %d changes per hour; try again in %s", writesPerHour, result.RetryAfter)
	}
	return nil
}

func (c *call) events() webhooksvc.EventContext {
	return webhooksvc.EventContext{
		ActorID:   c.principal.User.ID,
		ActorType: "user",
		Source:    "mcp",
	}
}

func (s *Server) contentService(ctx context.Context, c *call) *services.ContentService {
	return services.NewContentService(s.db).
		WithContext(ctx).
		WithWebhookEvents(c.events()).
		WithAgentClient(c.principal.Grant.ClientName)
}

// audit records a change made through MCP in the audit log, attributed to
// the user and naming the app that made it.
func (c *call) audit(action, entityType, entityID string, values map[string]interface{}) {
	if values == nil {
		values = map[string]interface{}{}
	}
	values["via"] = "mcp"
	values["tool"] = c.tool
	values["client_name"] = c.principal.Grant.ClientName
	values["client_id"] = c.principal.Grant.ClientID
	values["grant_id"] = c.principal.Grant.ID
	if err := services.NewAuditService().Log(
		c.principal.User.ID, action, entityType, entityID, c.site.ID,
		nil, values, c.principal.ClientIP, c.principal.UserAgent,
	); err != nil {
		slog.Error("MCP audit failed", "event", "mcp_audit_failed", "tool", c.tool, "error_type", fmt.Sprintf("%T", err))
	}
}

// idempotencyPendingMessage is returned while a key's first write runs, or
// when its outcome is unknown because the result could not be stored.
const idempotencyPendingMessage = "a request with this idempotency_key is still running, or its outcome is unknown; check whether the change exists (for example with search_entries or search_assets) before retrying with a new key"

// idempotentWriteTimeout bounds a write that runs under an idempotency key,
// which is detached from the request so it completes and records its result
// even when the client disconnects.
const idempotentWriteTimeout = time.Minute

// writtenError is a failure that happened after a write was committed: the
// change exists although the call failed, so its idempotency key must stay
// reserved instead of being released for a second write.
type writtenError struct{ err error }

func (e *writtenError) Error() string { return e.err.Error() }
func (e *writtenError) Unwrap() error { return e.err }

func afterWrite(err error) error {
	if err == nil {
		return nil
	}
	return &writtenError{err: err}
}

// idempotent runs write at most once per key. The key is reserved before the
// write starts, so overlapping retries cannot both write, and it is bound to
// the tool, the site, and the request: repeating the same request returns
// the stored result, while reusing the key for anything else is refused.
//
// A keyed write runs on a context detached from the request: a client that
// times out and retries is the case keys exist for, and the retry can only
// get the first result if the first call finished and stored it. write must
// use the context it is given.
func idempotent[T any](ctx context.Context, s *Server, c *call, key string, request any, write func(context.Context) (T, error)) (T, error) {
	var zero T
	if key == "" {
		return write(ctx)
	}
	if len(key) > 128 {
		return zero, errors.New("idempotency_key must be at most 128 characters")
	}
	encodedRequest, err := json.Marshal(request)
	if err != nil {
		return zero, err
	}
	requestHash := cmscrypto.HashSHA256Hex(string(encodedRequest))
	db := s.db.WithContext(ctx)

	reservation := models.AgentIdempotencyKey{
		GrantID: c.principal.Grant.ID, Key: key, Tool: c.tool, SiteID: c.site.ID, RequestHash: requestHash,
	}
	reserved := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&reservation)
	if reserved.Error != nil {
		return zero, toolError(reserved.Error, "idempotency key")
	}
	if reserved.RowsAffected == 0 {
		var existing models.AgentIdempotencyKey
		if err := db.Where("grant_id = ? AND key = ?", c.principal.Grant.ID, key).First(&existing).Error; err != nil {
			return zero, toolError(err, "idempotency key")
		}
		if existing.Tool != c.tool || existing.SiteID != c.site.ID || existing.RequestHash != requestHash {
			return zero, fmt.Errorf("idempotency_key %q was already used for a different request; use a new key for a new change", key)
		}
		if existing.CompletedAt == nil {
			return zero, errors.New(idempotencyPendingMessage)
		}
		var result T
		if err := json.Unmarshal([]byte(existing.Result), &result); err != nil {
			return zero, toolError(err, "idempotency key")
		}
		return result, nil
	}

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), idempotentWriteTimeout)
	defer cancel()
	bookkeeping := s.db.WithContext(writeCtx)
	result, err := write(writeCtx)
	if err != nil {
		var written *writtenError
		if errors.As(err, &written) {
			// The change exists; a retry reports an unknown outcome
			// instead of writing a second time.
			return zero, err
		}
		// Nothing was written, so the key may be used again.
		if releaseErr := bookkeeping.Where("grant_id = ? AND key = ? AND completed_at IS NULL", c.principal.Grant.ID, key).
			Delete(&models.AgentIdempotencyKey{}).Error; releaseErr != nil {
			slog.Warn("MCP idempotency key release failed", "tool", c.tool, "error", releaseErr)
		}
		return zero, err
	}
	encoded, err := json.Marshal(result)
	if err == nil {
		err = bookkeeping.Model(&models.AgentIdempotencyKey{}).
			Where("grant_id = ? AND key = ?", c.principal.Grant.ID, key).
			Updates(map[string]interface{}{"result": string(encoded), "completed_at": time.Now()}).Error
	}
	if err != nil {
		// The change exists. The key stays reserved, so a retry reports an
		// unknown outcome instead of writing a second time.
		slog.Error("MCP idempotency result could not be stored", "event", "mcp_idempotency_store_failed", "tool", c.tool, "error", err)
	}
	return result, nil
}

// toolError turns a service error into a message an agent can act on.
// Unexpected errors are logged and reported without internal detail.
func toolError(err error, resource string) error {
	var conflict *services.ContentVersionConflictError
	var lifecycle *services.ContentLifecycleError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("%s not found", resource)
	case errors.Is(err, services.ErrPublishPermissionRequired):
		return errors.New("this transition publishes or schedules content, which this connection may not do: publishing needs the site's 'agents may publish' switch, the publish permission granted to this app, and a role that can publish")
	case errors.Is(err, services.ErrBaseVersionRequired):
		return errors.New("base_version_id is required; read it from get_entry")
	case errors.As(err, &conflict):
		return fmt.Errorf("the entry changed since you read it; its current draft version is %s (version %d). Read it again with get_entry and reapply your change", conflict.CurrentDraftVersionID, conflict.CurrentVersionNumber)
	case errors.As(err, &lifecycle):
		return errors.New(lifecycle.Message)
	}
	if appErr, ok := apperror.As(err); ok {
		return errors.New(appErr.Error())
	}
	slog.Error("MCP tool failed", "event", "mcp_tool_failed", "resource", resource, "error", err)
	return errors.New("the request failed because of a server error")
}
