package models

import "time"

const (
	APIUsageProtocolREST    = "rest"
	APIUsageProtocolGraphQL = "graphql"
)

// APIUsageHourly is an additive hourly rollup of public API traffic. API
// processes count requests in memory and periodically add their deltas, so the
// table grows with distinct dimensions per hour, never with request volume.
// TypeKey is set only for successful REST reads of a real content type and
// APIKeyID only for authenticated requests; both are empty otherwise so arbitrary
// request paths cannot create rows.
type APIUsageHourly struct {
	SiteID      string    `json:"site_id" gorm:"primaryKey"`
	Hour        time.Time `json:"hour" gorm:"primaryKey;index:idx_api_usage_hourly_hour"`
	Protocol    string    `json:"protocol" gorm:"primaryKey;type:varchar(8);check:chk_api_usage_hourly_protocol,protocol IN ('rest','graphql')"`
	TypeKey     string    `json:"type_key" gorm:"primaryKey;default:''"`
	APIKeyID    string    `json:"api_key_id" gorm:"column:api_key_id;primaryKey;type:varchar(36);default:''"`
	StatusClass int16     `json:"status_class" gorm:"primaryKey;check:chk_api_usage_hourly_status_class,status_class BETWEEN 1 AND 5"`
	Requests    int64     `json:"requests" gorm:"not null;default:0;check:chk_api_usage_hourly_requests,requests >= 0"`
	CacheHits   int64     `json:"cache_hits" gorm:"not null;default:0;check:chk_api_usage_hourly_cache_hits,cache_hits >= 0"`
	DurationMS  int64     `json:"duration_ms" gorm:"column:duration_ms;not null;default:0;check:chk_api_usage_hourly_duration_ms,duration_ms >= 0"`

	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (APIUsageHourly) TableName() string { return "api_usage_hourly" }
