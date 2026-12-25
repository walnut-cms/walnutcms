package services

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type APIKeyInfo struct {
	ID     string
	SiteID string
	Name   string
}

// apiKeyUseResolution bounds how often a key's last_used_at is written, so
// public reads do not all queue behind one row lock.
const apiKeyUseResolution = time.Minute

var ErrInvalidAPIKey = errors.New("invalid API key")

func SiteRequiresAPIKey(siteID string) (bool, error) {
	var site models.Site
	if err := database.GetDB().Select("id", "api_access_mode").First(&site, "id = ?", siteID).Error; err != nil {
		return false, err
	}
	return SiteRequiresAPIKeyFromSite(&site), nil
}

func SiteRequiresAPIKeyFromSite(site *models.Site) bool {
	if site == nil {
		return false
	}
	return site.APIAccessMode == string(models.APIAccessKeyRequired)
}

func ValidateAPIKey(siteID string, key string) (*APIKeyInfo, error) {
	if !strings.HasPrefix(key, models.KeyPrefix) {
		return nil, ErrInvalidAPIKey
	}

	keyHash := models.HashAPIKey(key)
	var apiKey models.SiteAPIKey
	if err := database.GetDB().Where("key_hash = ? AND site_id = ?", keyHash, siteID).First(&apiKey).Error; err != nil {
		return nil, ErrInvalidAPIKey
	}
	if !apiKey.IsActive() {
		return nil, ErrInvalidAPIKey
	}

	recordAPIKeyUse(&apiKey, time.Now())

	return &APIKeyInfo{
		ID:     apiKey.ID,
		SiteID: apiKey.SiteID,
		Name:   apiKey.Name,
	}, nil
}

// recordAPIKeyUse keeps last_used_at current to within apiKeyUseResolution.
// The condition lets one of several concurrent requests write; a failure only
// leaves the date stale, so it never fails the request.
func recordAPIKeyUse(key *models.SiteAPIKey, now time.Time) {
	stale := now.Add(-apiKeyUseResolution)
	if key.LastUsedAt != nil && key.LastUsedAt.After(stale) {
		return
	}
	if err := database.GetDB().Model(&models.SiteAPIKey{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at <= ?)", key.ID, stale).
		Update("last_used_at", now).Error; err != nil {
		slog.Warn("Failed to record API key use", "api_key_id", key.ID, "error", err)
	}
}
