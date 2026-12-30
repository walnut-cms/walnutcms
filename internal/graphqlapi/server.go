package graphqlapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/graphqlapi/generated"
	"github.com/walnut-cms/walnutcms/internal/graphqlapi/model"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

const (
	maxQueryComplexity = 200
	// itemsPerComplexityPoint is how many listed entries cost as much as one
	// selected field, so a query's cost follows the rows it asks for.
	itemsPerComplexityPoint = 5
	defaultPageSize         = 10
	queryTimeout            = 10 * time.Second
)

// publicContentComplexity charges a listing for the entries it returns as well
// as the fields it selects.
func publicContentComplexity(childComplexity int, _ string, limit *int, _ *int, _ *string, _ *string, _ []*model.FieldFilterInput, _ []*model.TaxonomyFilterInput, _ []string, _ []string, _ *string, _ *bool) int {
	requested := defaultPageSize
	if limit != nil {
		requested = *limit
	}
	items, _ := pagination.Normalize(requested, 0, defaultPageSize, pagination.MaxLimit)
	return childComplexity + 1 + items/itemsPerComplexityPoint
}

// oneRootFieldAtATime keeps a request to one database connection, which is what
// its turn stands for (middleware.PublicAdmission). The library would otherwise
// resolve every listing of a query at once and take the whole pool.
func oneRootFieldAtATime(ctx context.Context, next graphql.RootResolver) graphql.Marshaler {
	fields := ctx.Value(rootFieldsContextKey).(*sync.Mutex)
	fields.Lock()
	defer fields.Unlock()
	return next(ctx)
}

func NewHandler(db *gorm.DB) http.Handler {
	config := generated.Config{Resolvers: &Resolver{db: db}}
	config.Complexity.Query.PublicContent = publicContentComplexity
	server := handler.NewDefaultServer(generated.NewExecutableSchema(config))
	server.Use(extension.FixedComplexityLimit(maxQueryComplexity))
	server.AroundRootFields(oneRootFieldAtATime)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
		defer cancel()
		ctx = context.WithValue(ctx, siteIDContextKey, chi.URLParam(r, "site"))
		ctx = context.WithValue(ctx, requestContextKey, r)
		ctx = context.WithValue(ctx, rootFieldsContextKey, new(sync.Mutex))
		server.ServeHTTP(w, r.WithContext(ctx))
	})
}
