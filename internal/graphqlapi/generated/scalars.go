package generated

import (
	"context"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/ast"
)

func (ec *executionContext) unmarshalInputDateTime(_ context.Context, v any) (time.Time, error) {
	return graphql.UnmarshalTime(v)
}

func (ec *executionContext) _DateTime(_ context.Context, _ ast.SelectionSet, v *time.Time) graphql.Marshaler {
	if v == nil {
		return graphql.Null
	}
	return graphql.MarshalTime(*v)
}

func (ec *executionContext) unmarshalInputJSON(_ context.Context, v any) (map[string]any, error) {
	return graphql.UnmarshalMap(v)
}

func (ec *executionContext) _JSON(_ context.Context, _ ast.SelectionSet, v map[string]any) graphql.Marshaler {
	if v == nil {
		return graphql.Null
	}
	return graphql.MarshalMap(v)
}
