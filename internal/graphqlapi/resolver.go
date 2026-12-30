package graphqlapi

import "gorm.io/gorm"

type contextKey string

const (
	siteIDContextKey     contextKey = "graphql_site_id"
	requestContextKey    contextKey = "graphql_request"
	rootFieldsContextKey contextKey = "graphql_root_fields"
)

type Resolver struct {
	db *gorm.DB
}
