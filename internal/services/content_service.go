package services

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"

	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

type ContentService struct {
	db              *gorm.DB
	webhookRecorder *webhooksvc.Recorder
	// agentClient names the connected AI app acting for the user, recorded
	// on every version this service writes.
	agentClient       string
	onLifecycleChange func(title, slug string)
}

// WithLifecycleChange reports the name read under lock, even for an entry
// that no longer exists by the time the transaction commits.
func (s *ContentService) WithLifecycleChange(report func(title, slug string)) *ContentService {
	copy := *s
	copy.onLifecycleChange = report
	return &copy
}

func NewContentService(db *gorm.DB) *ContentService {
	return &ContentService{db: db}
}

// WithContext binds all service queries and transactions to the caller's lifetime.
func (s *ContentService) WithContext(ctx context.Context) *ContentService {
	copy := *s
	copy.db = s.db.WithContext(ctx)
	return &copy
}

// WithWebhookEvents returns a request-scoped service copy. The default service
// deliberately suppresses events so bootstrap and fixture creation stay quiet.
func (s *ContentService) WithWebhookEvents(eventContext webhooksvc.EventContext) *ContentService {
	copy := *s
	copy.webhookRecorder = webhooksvc.NewRecorder(s.db, eventContext)
	return &copy
}

// WithAgentClient returns a copy that records clientName as the AI app
// behind every version it writes.
func (s *ContentService) WithAgentClient(clientName string) *ContentService {
	copy := *s
	copy.agentClient = clientName
	return &copy
}

// parseResourceID parses an identifier taken from the request path. A
// malformed value is a client error, reported without parser details.
func parseResourceID(raw string, label string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, apperror.Invalidf("invalid %s id", label)
	}
	return id, nil
}
