package graphqlapi

import "gorm.io/gorm"

type contextKey string

const (
	siteIDContextKey  contextKey = "graphql_site_id"
	requestContextKey contextKey = "graphql_request"
)

type Resolver struct {
	db *gorm.DB
}
