package services

import "github.com/walnut-cms/walnutcms/internal/models"

type ContentDashboard struct {
	Total       int64                 `json:"total"`
	StageCounts map[string]int64      `json:"stage_counts"`
	Recent      []models.ContentEntry `json:"recent"`
	MyRecent    []models.ContentEntry `json:"my_recent"`
}

// ContentDashboard uses a fixed number of queries regardless of content type count.
func (s *ContentService) ContentDashboard(siteID, userID string) (*ContentDashboard, error) {
	result := &ContentDashboard{StageCounts: map[string]int64{}, Recent: []models.ContentEntry{}, MyRecent: []models.ContentEntry{}}
	var counts []struct {
		CurrentStageKey string
		Total           int64
	}
	if err := s.db.Model(&models.ContentEntry{}).Select("current_stage_key, COUNT(*) AS total").
		Where("site_id = ? AND is_archived = FALSE", siteID).Group("current_stage_key").Scan(&counts).Error; err != nil {
		return nil, err
	}
	for _, count := range counts {
		result.StageCounts[count.CurrentStageKey] = count.Total
		result.Total += count.Total
	}
	query := s.db.Where("site_id = ? AND is_archived = FALSE", siteID).Order("updated_at DESC, id DESC")
	if err := query.Limit(5).Find(&result.Recent).Error; err != nil {
		return nil, err
	}
	if userID != "" {
		if err := s.db.Where("site_id = ? AND is_archived = FALSE AND updated_by = ?", siteID, userID).
			Order("updated_at DESC, id DESC").Limit(6).Find(&result.MyRecent).Error; err != nil {
			return nil, err
		}
	}
	return result, nil
}

type ContentStats struct {
	All      int64            `json:"all"`
	Archived int64            `json:"archived"`
	Stages   map[string]int64 `json:"stages"`
	Authors  []ContentAuthor  `json:"authors"`
}

type ContentAuthor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ContentStats counts a type's entries per stage, in one locale the way the
// entry list filters them (see applyAdminLocaleFilter). Archived entries are
// counted in every locale, because the archive lists them all.
func (s *ContentService) ContentStats(siteID, typeKey, locale string) (*ContentStats, error) {
	contentType, err := s.getPublicContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}
	result := &ContentStats{Stages: map[string]int64{}}
	// Scope the picker to authors in this collection, including archived
	// entries. Listing content does not require access to the user directory.
	authors := s.db.Model(&models.ContentEntry{}).Select("DISTINCT author_id").
		Where("site_id = ? AND content_type_id = ?", siteID, contentType.ID)
	if err := s.db.Model(&models.User{}).Select("id, name").
		Where("id IN (?)", authors).Order("LOWER(name), id").Find(&result.Authors).Error; err != nil {
		return nil, err
	}
	if err := s.db.Model(&models.ContentEntry{}).
		Where("site_id = ? AND content_type_id = ? AND is_archived = TRUE", siteID, contentType.ID).
		Count(&result.Archived).Error; err != nil {
		return nil, err
	}
	var counts []struct {
		CurrentStageKey string
		Total           int64
	}
	query := s.db.Model(&models.ContentEntry{}).
		Select("current_stage_key, COUNT(*) AS total").
		Where("site_id = ? AND content_type_id = ? AND is_archived = FALSE", siteID, contentType.ID)
	if query, err = s.applyAdminLocaleFilter(query, siteID, contentType.ID, locale); err != nil {
		return nil, err
	}
	if err := query.Group("current_stage_key").Scan(&counts).Error; err != nil {
		return nil, err
	}
	for _, count := range counts {
		result.All += count.Total
		result.Stages[count.CurrentStageKey] = count.Total
	}
	return result, nil
}
