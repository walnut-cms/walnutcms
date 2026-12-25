package models

import "time"

const (
	APIModeREST     = "rest"
	APIModeGraphQL  = "graphql"
	APIModeBoth     = "both"
	APIModeDisabled = "disabled"
)

type APICachePolicy struct {
	ID                          string    `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID                      *string   `json:"site_id,omitempty" gorm:"index:idx_api_cache_policies_lookup,priority:1"`
	Name                        string    `json:"name" gorm:"not null"`
	Method                      string    `json:"method" gorm:"not null;default:'GET';check:chk_api_cache_policies_method,method IN ('GET', 'POST', '*');index:idx_api_cache_policies_lookup,priority:2"`
	PathPattern                 string    `json:"path_pattern" gorm:"not null;default:'*';index:idx_api_cache_policies_lookup,priority:3"`
	GraphQLOperationName        *string   `json:"graphql_operation_name,omitempty" gorm:"column:graphql_operation_name;index:idx_api_cache_policies_lookup,priority:4"`
	CacheEnabled                bool      `json:"cache_enabled" gorm:"not null"`
	BrowserMaxAgeSeconds        int       `json:"browser_max_age_seconds" gorm:"not null;check:chk_api_cache_policies_browser_age,browser_max_age_seconds >= 0"`
	SharedMaxAgeSeconds         int       `json:"shared_max_age_seconds" gorm:"not null;check:chk_api_cache_policies_shared_age,shared_max_age_seconds >= 0"`
	StaleWhileRevalidateSeconds int       `json:"stale_while_revalidate_seconds" gorm:"not null;check:chk_api_cache_policies_stale_age,stale_while_revalidate_seconds >= 0"`
	ServerTTLSeconds            int       `json:"server_ttl_seconds" gorm:"not null;check:chk_api_cache_policies_server_ttl,server_ttl_seconds >= 0"`
	Priority                    int       `json:"priority" gorm:"not null;default:0;index:idx_api_cache_policies_lookup,priority:5,sort:desc"`
	UpdatedBy                   *string   `json:"updated_by,omitempty" gorm:"type:uuid"`
	CreatedAt                   time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt                   time.Time `json:"updated_at" gorm:"not null"`

	Site    *Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Updater *User `json:"-" gorm:"foreignKey:UpdatedBy;constraint:OnDelete:SET NULL"`
}

func (APICachePolicy) TableName() string {
	return "api_cache_policies"
}
