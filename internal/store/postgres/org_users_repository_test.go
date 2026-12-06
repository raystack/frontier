package postgres

import (
	"context"
	"testing"

	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
)

func TestOrgUsersRepository_PrepareDataQuery(t *testing.T) {
	tests := []struct {
		name       string
		orgID      string
		rqlQuery   *rql.Query
		wantSQL    string
		wantParams []any
		wantErr    bool
	}{
		{
			name:  "basic query without filters",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL)) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "users"."id" ASC LIMIT $4`,
			wantParams: []any{"org123", "app/organization", "app/user", int64(10)},
		},
		{
			name:  "query with email filter",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{
						Name:     "email",
						Operator: "eq",
						Value:    "test@example.com",
					},
				},
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL) AND ("users"."email" = $4)) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "users"."id" ASC LIMIT $5`,
			wantParams: []any{"org123", "app/organization", "app/user", "test@example.com", int64(10)},
		},
		{
			name:  "query with role filter",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{
						Name:     "role_names",
						Operator: "eq",
						Value:    "admin",
					},
				},
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL) AND EXISTS (SELECT 1 FROM "policies" INNER JOIN "roles" ON ("roles"."id" = "policies"."role_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."principal_id" = "users"."id") AND ("policies"."resource_id" = $4) AND ("policies"."resource_type" = $5) AND ("roles"."name" = $6) AND ("roles"."deleted_at" IS NULL)) LIMIT $7)) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "users"."id" ASC LIMIT $8`,
			wantParams: []any{"org123", "app/organization", "app/user", "org123", "app/organization", "admin", int64(1), int64(10)},
		},
		{
			name:  "query with search",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Search: "john",
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL) AND ((CAST("users"."name" AS TEXT) ILIKE $4) OR (CAST("users"."title" AS TEXT) ILIKE $5) OR (CAST("users"."email" AS TEXT) ILIKE $6) OR (CAST("users"."state" AS TEXT) ILIKE $7))) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "users"."id" ASC LIMIT $8`,
			wantParams: []any{"org123", "app/organization", "app/user", "%john%", "%john%", "%john%", "%john%", int64(10)},
		},
		{
			name:  "query with sort",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Sort: []rql.Sort{
					{Name: "name", Order: "asc"},
					{Name: "email", Order: "desc"},
				},
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL)) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "name" ASC, "email" DESC, "users"."id" ASC LIMIT $4`,
			wantParams: []any{"org123", "app/organization", "app/user", int64(10)},
		},
		{
			name:  "query with display_name filter and sort",
			orgID: "org123",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "display_name", Operator: "ilike", Value: "%roh%"},
				},
				Sort: []rql.Sort{
					{Name: "display_name", Order: "asc"},
				},
				Limit:  10,
				Offset: 0,
			},
			wantSQL:    `SELECT "policies"."resource_id" AS "org_id", "users"."id" AS "id", "users"."name" AS "name", "users"."title" AS "title", COALESCE(NULLIF("users"."title", ''), "users"."name") AS "display_name", "users"."email" AS "email", "users"."state" AS "state", "users"."avatar" AS "avatar", MIN("policies"."created_at") AS "org_joined_at", ARRAY_AGG("roles"."name") FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_names", ARRAY_AGG(COALESCE("roles"."title", '')) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_titles", ARRAY_AGG(CAST("roles"."id" AS TEXT)) FILTER (WHERE "roles"."id" IS NOT NULL) AS "role_ids" FROM "policies" INNER JOIN "users" ON ("users"."id" = "policies"."principal_id") LEFT JOIN "roles" ON ("roles"."id" = "policies"."role_id") INNER JOIN "organizations" ON ("organizations"."id" = "policies"."resource_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("policies"."principal_type" = $3) AND ("users"."deleted_at" IS NULL) AND ("roles"."deleted_at" IS NULL) AND ("organizations"."deleted_at" IS NULL) AND (CAST(COALESCE(NULLIF("users"."title", ''), "users"."name") AS TEXT) ILIKE $4)) GROUP BY "policies"."resource_id", "users"."id", "users"."name", "users"."title", "users"."email", "users"."state", "users"."created_at", "users"."updated_at" ORDER BY "display_name" ASC, "users"."id" ASC LIMIT $5`,
			wantParams: []any{"org123", "app/organization", "app/user", "%roh%", int64(10)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewOrgUsersRepository(nil)
			gotSQL, gotParams, err := r.prepareDataQuery(tt.orgID, tt.rqlQuery)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.wantParams, gotParams)
			assert.Equal(t, tt.wantSQL, gotSQL)
		})
	}
}

func TestOrgUsersRepository_BuildNonRoleFilterCondition(t *testing.T) {
	tests := []struct {
		name     string
		filter   rql.Filter
		wantSQL  string
		wantArgs []any
		wantErr  bool
	}{
		{
			name: "eq operator",
			filter: rql.Filter{
				Name:     "email",
				Operator: "eq",
				Value:    "test@example.com",
			},
			wantSQL:  `("users"."email" = $1)`,
			wantArgs: []any{"test@example.com"},
		},
		{
			name: "like operator",
			filter: rql.Filter{
				Name:     "name",
				Operator: "like",
				Value:    "%john%",
			},
			wantSQL:  `(CAST("users"."name" AS TEXT) LIKE $1)`,
			wantArgs: []any{"%john%"},
		},
		{
			name: "notlike operator",
			filter: rql.Filter{
				Name:     "name",
				Operator: "notlike",
				Value:    "%john%",
			},
			wantSQL:  `(CAST("users"."name" AS TEXT) NOT LIKE $1)`,
			wantArgs: []any{"%john%"},
		},
		{
			name: "ilike operator",
			filter: rql.Filter{
				Name:     "title",
				Operator: "ilike",
				Value:    "%john%",
			},
			wantSQL:  `(CAST("users"."title" AS TEXT) ILIKE $1)`,
			wantArgs: []any{"%john%"},
		},
		{
			name: "notilike operator",
			filter: rql.Filter{
				Name:     "title",
				Operator: "notilike",
				Value:    "%john%",
			},
			wantSQL:  `(CAST("users"."title" AS TEXT) NOT ILIKE $1)`,
			wantArgs: []any{"%john%"},
		},
		{
			name: "in operator",
			filter: rql.Filter{
				Name:     "state",
				Operator: "in",
				Value:    "active,inactive",
			},
			wantSQL:  `("users"."state" IN ($1, $2))`,
			wantArgs: []any{"active", "inactive"},
		},
		{
			name: "empty operator",
			filter: rql.Filter{
				Name:     "title",
				Operator: "empty",
			},
			wantSQL:  `(("users"."title" IS NULL) OR ("users"."title" = $1))`,
			wantArgs: []any{""},
		},
		{
			name: "datetime gte operator",
			filter: rql.Filter{
				Name:     "org_joined_at",
				Operator: "gte",
				Value:    "2024-01-01T00:00:00Z",
			},
			wantSQL:  `("policies"."created_at" >= $1)`,
			wantArgs: []any{"2024-01-01T00:00:00Z"},
		},
		{
			name: "display_name ilike reads the title, or the name when the title is empty",
			filter: rql.Filter{
				Name:     "display_name",
				Operator: "ilike",
				Value:    "%roh%",
			},
			wantSQL:  `(CAST(COALESCE(NULLIF("users"."title", ''), "users"."name") AS TEXT) ILIKE $1)`,
			wantArgs: []any{"%roh%"},
		},
		{
			name: "display_name empty",
			filter: rql.Filter{
				Name:     "display_name",
				Operator: "empty",
			},
			wantSQL:  `((COALESCE(NULLIF("users"."title", ''), "users"."name") IS NULL) OR (COALESCE(NULLIF("users"."title", ''), "users"."name") = $1))`,
			wantArgs: []any{""},
		},
		{
			name: "ilike operator not allowed on datetime column",
			filter: rql.Filter{
				Name:     "org_joined_at",
				Operator: "ilike",
				Value:    "%2024%",
			},
			wantErr: true,
		},
		{
			name: "empty operator not allowed on datetime column",
			filter: rql.Filter{
				Name:     "org_joined_at",
				Operator: "empty",
			},
			wantErr: true,
		},
		{
			name: "invalid operator",
			filter: rql.Filter{
				Name:     "email",
				Operator: "invalid",
				Value:    "test@example.com",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewOrgUsersRepository(nil)
			got, err := r.buildNonRoleFilterCondition(tt.filter)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)
			sql, args, err := dialect.From("dummy").Prepared(true).Where(got).ToSQL()
			assert.NoError(t, err)
			// Remove the "SELECT * FROM "dummy" WHERE" part from the generated SQL
			actualSQL := strings.TrimPrefix(sql, `SELECT * FROM "dummy" WHERE `)
			assert.Equal(t, tt.wantSQL, actualSQL)
			assert.Equal(t, tt.wantArgs, args)
		})
	}
}

func TestOrgUsersRepository_BuildRoleFilterCondition(t *testing.T) {
	tests := []struct {
		name     string
		orgID    string
		filter   rql.Filter
		wantSQL  string
		wantArgs []any
		wantErr  bool
	}{
		{
			name:  "eq operator",
			orgID: "org123",
			filter: rql.Filter{
				Name:     "role_names",
				Operator: "eq",
				Value:    "admin",
			},
			wantSQL:  `EXISTS (SELECT 1 FROM "policies" INNER JOIN "roles" ON ("roles"."id" = "policies"."role_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."principal_id" = "users"."id") AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("roles"."name" = $3) AND ("roles"."deleted_at" IS NULL)) LIMIT $4)`,
			wantArgs: []any{"org123", "app/organization", "admin", int64(1)},
		},
		{
			name:  "neq operator",
			orgID: "org123",
			filter: rql.Filter{
				Name:     "role_names",
				Operator: "neq",
				Value:    "admin",
			},
			wantSQL:  `(NOT EXISTS (SELECT 1 FROM "policies" INNER JOIN "roles" ON ("roles"."id" = "policies"."role_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."principal_id" = "users"."id") AND ("policies"."resource_id" = $1) AND ("policies"."resource_type" = $2) AND ("roles"."name" = $3) AND ("roles"."deleted_at" IS NULL)) LIMIT $4) AND EXISTS (SELECT 1 FROM "policies" INNER JOIN "roles" ON ("roles"."id" = "policies"."role_id") WHERE (("policies"."deleted_at" IS NULL) AND ("policies"."principal_id" = "users"."id") AND ("policies"."resource_id" = $5) AND ("policies"."resource_type" = $6) AND ("roles"."deleted_at" IS NULL)) LIMIT $7))`,
			wantArgs: []any{"org123", "app/organization", "admin", int64(1), "org123", "app/organization", int64(1)},
		},
		{
			name:  "invalid operator",
			orgID: "org123",
			filter: rql.Filter{
				Name:     "role_names",
				Operator: "like",
				Value:    "admin",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewOrgUsersRepository(nil)
			got, err := r.buildRoleFilterCondition(tt.orgID, tt.filter)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)
			sql, args, err := dialect.From("dummy").Prepared(true).Where(goqu.And(got...)).ToSQL()
			assert.NoError(t, err)
			// Remove the "SELECT * FROM "dummy" WHERE" part from the generated SQL
			actualSQL := strings.TrimPrefix(sql, `SELECT * FROM "dummy" WHERE `)
			assert.Equal(t, tt.wantSQL, actualSQL)
			assert.Equal(t, tt.wantArgs, args)
		})
	}
}

func TestOrgUsersRepository_Search(t *testing.T) {
	t.Run("should return error when the transaction cannot start", func(t *testing.T) {
		repo := NewOrgUsersRepository(txnFailClient(t))
		_, err := repo.Search(context.Background(), "org-id", &rql.Query{Limit: 10})
		assert.Error(t, err)
	})
}
