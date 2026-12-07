package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/raystack/frontier/core/user"
	"github.com/raystack/frontier/internal/store/postgres"
	pkgAuditRecord "github.com/raystack/frontier/pkg/auditrecord"
	"github.com/raystack/frontier/pkg/db"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
)

type UserRepositoryTestSuite struct {
	suite.Suite
	ctx        context.Context
	client     *db.Client
	repository *postgres.UserRepository
	users      []user.User
}

func (s *UserRepositoryTestSuite) SetupSuite() {
	var err error

	s.client, err = newTestClient()
	if err != nil {
		s.T().Fatal(err)
	}

	s.ctx = context.TODO()
	s.repository = postgres.NewUserRepository(s.client)
}

func (s *UserRepositoryTestSuite) SetupTest() {
	var err error

	s.users, err = bootstrapUser(s.client)
	if err != nil {
		s.T().Fatal(err)
	}
}

func (s *UserRepositoryTestSuite) TearDownSuite() {
	if err := closeTestClient(s.client); err != nil {
		s.T().Fatal(err)
	}
}

func (s *UserRepositoryTestSuite) TearDownTest() {
	if err := s.cleanup(); err != nil {
		s.T().Fatal(err)
	}
}

func (s *UserRepositoryTestSuite) cleanup() error {
	queries := []string{
		fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", postgres.TABLE_USERS),
		fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", postgres.TABLE_AUDITRECORDS),
	}
	return execQueries(context.TODO(), s.client, queries)
}

// assertAudited checks exactly one audit record of event exists for the user, written by actorID
func (s *UserRepositoryTestSuite) assertAudited(event, userID, actorID string) {
	var n int
	err := s.client.QueryRowxContext(s.ctx, fmt.Sprintf(
		"SELECT count(*) FROM %s WHERE event = $1 AND target_id = $2 AND actor_id = $3", postgres.TABLE_AUDITRECORDS),
		event, userID, actorID).Scan(&n)
	s.Require().NoError(err)
	s.Equal(1, n, "audit records for %s on %s", event, userID)
}

func (s *UserRepositoryTestSuite) TestGetByID() {
	type testCase struct {
		Description  string
		SelectedID   string
		ExpectedUser user.User
		ErrString    string
	}

	var testCases = []testCase{
		{
			Description: "should get a user",
			SelectedID:  s.users[0].ID,
			ExpectedUser: user.User{
				ID:       s.users[0].ID,
				Name:     s.users[0].Name,
				Email:    s.users[0].Email,
				Title:    s.users[0].Title,
				Metadata: s.users[0].Metadata,
				State:    user.Enabled,
			},
		},
		{
			Description: "should return error if id is empty",
			SelectedID:  "",
			ErrString:   user.ErrInvalidID.Error(),
		},
		{
			Description: "should return error no exist if can't found user",
			SelectedID:  uuid.NewString(),
			ErrString:   user.ErrNotExist.Error(),
		},
		{
			Description: "should return error if id is not uuid",
			SelectedID:  "not-uuid",
			ErrString:   user.ErrInvalidUUID.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.GetByID(s.ctx, tc.SelectedID)
			if tc.ErrString != "" {
				if err.Error() != tc.ErrString {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.ErrString)
				}
			}
			if !cmp.Equal(got, tc.ExpectedUser, cmpopts.IgnoreFields(user.User{}, "ID", "Metadata", "CreatedAt", "UpdatedAt")) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestGetByEmail() {
	type testCase struct {
		Description   string
		SelectedEmail string
		ExpectedUser  user.User
		ErrString     string
	}

	var testCases = []testCase{
		{
			Description:   "should get a user",
			SelectedEmail: s.users[0].Email,
			ExpectedUser: user.User{
				ID:       s.users[0].ID,
				Name:     s.users[0].Name,
				Email:    s.users[0].Email,
				Title:    s.users[0].Title,
				Metadata: s.users[0].Metadata,
				State:    user.Enabled,
			},
		},
		{
			Description:   "should return error if email is empty",
			SelectedEmail: "",
			ErrString:     user.ErrInvalidEmail.Error(),
		},
		{
			Description:   "should return error no exist if can't found user",
			SelectedEmail: "random",
			ErrString:     user.ErrNotExist.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.GetByEmail(s.ctx, tc.SelectedEmail)
			if tc.ErrString != "" {
				if err.Error() != tc.ErrString {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.ErrString)
				}
			}
			if !cmp.Equal(got, tc.ExpectedUser, cmpopts.IgnoreFields(user.User{}, "ID", "Metadata", "CreatedAt", "UpdatedAt")) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestCreate() {
	type testCase struct {
		Description   string
		UserToCreate  user.User
		ExpectedEmail string
		ErrString     string
	}

	var testCases = []testCase{
		{
			Description: "should create a user",
			UserToCreate: user.User{
				Title: "new user",
				Email: "new.user@raystack.org",
				Name:  "test_user_slug",
				Metadata: metadata.Metadata{
					"key": "value",
				},
			},
			ExpectedEmail: "new.user@raystack.org",
		},
		{
			Description: "should return error if user already exist",
			UserToCreate: user.User{
				Title:    "new user",
				Email:    "new.user@raystack.org",
				Name:     "test_user_slug",
				Metadata: nil,
			},
			ErrString: user.ErrConflict.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.Create(s.ctx, tc.UserToCreate)
			if err != nil && tc.ErrString != "" {
				if err.Error() != tc.ErrString {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.ErrString)
				}
			}
			if tc.ExpectedEmail != "" && (got.Email != tc.ExpectedEmail) {
				s.T().Fatalf("got result %+v, expected was %+v", got.ID, tc.ExpectedEmail)
			}
			if tc.ErrString == "" {
				// no caller in the context, so the user is their own actor
				s.assertAudited(pkgAuditRecord.UserCreatedEvent.String(), got.ID, got.ID)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestList() {
	type testCase struct {
		Description   string
		Filter        user.Filter
		ExpectedUsers []user.User
		ErrString     string
	}

	var testCases = []testCase{
		{
			Description:   "should get all users",
			ExpectedUsers: s.users,
		},
		{
			Description: "should return empty users if keyword not match any",
			Filter: user.Filter{
				Keyword: "some-keyword",
			},
		},
		{
			Description: "should return 1 if filter with page",
			Filter: user.Filter{
				Limit: 1,
				Page:  1,
				State: user.Enabled,
			},
			ExpectedUsers: []user.User{
				{
					Name:  s.users[0].Name,
					Email: s.users[0].Email,
				},
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.List(s.ctx, tc.Filter)
			if tc.ErrString != "" {
				if err.Error() != tc.ErrString {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.ErrString)
				}
			}
			if !(len(got) == len(tc.ExpectedUsers)) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUsers)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestGetByIDs() {
	type testCase struct {
		Description   string
		IDs           []string
		ExpectedUsers []user.User
		ErrString     string
	}

	var testCases = []testCase{
		{
			Description:   "should get all users with ids",
			IDs:           []string{s.users[0].ID, s.users[0].ID},
			ExpectedUsers: []user.User{s.users[0]},
		},
		{
			Description: "should return empty users if ids not exist",
			IDs:         []string{uuid.NewString(), uuid.NewString()},
		},
		{
			Description:   "should return error if ids not uuid",
			IDs:           []string{"a", "b"},
			ExpectedUsers: []user.User{},
			ErrString:     user.ErrInvalidUUID.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.GetByIDs(s.ctx, tc.IDs)
			if tc.ErrString != "" {
				if err.Error() != tc.ErrString {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.ErrString)
				}
			}
			if !cmp.Equal(got, tc.ExpectedUsers, cmpopts.IgnoreFields(user.User{}, "ID", "Metadata", "CreatedAt", "UpdatedAt")) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUsers)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestGetByIDsIncludingDisabled() {
	enabled, disabled := s.users[0], s.users[1]
	s.Require().NoError(s.repository.SetState(s.ctx, disabled.ID, user.Disabled))
	deleted, err := s.repository.Create(s.ctx, user.User{Name: "deleted_user_slug", Email: "deleted-user@raystack.org"})
	s.Require().NoError(err)
	execSQL(s.T(), s.ctx, s.client, "UPDATE users SET deleted_at = now() WHERE id = $1", deleted.ID)
	lookup := []string{enabled.ID, disabled.ID, deleted.ID}

	ids := func(users []user.User) []string {
		out := make([]string, 0, len(users))
		for _, u := range users {
			out = append(out, u.ID)
		}
		return out
	}

	got, err := s.repository.GetByIDs(s.ctx, lookup)
	s.Require().NoError(err)
	s.Assert().ElementsMatch([]string{enabled.ID}, ids(got))

	got, err = s.repository.GetByIDsIncludingDisabled(s.ctx, lookup)
	s.Require().NoError(err)
	s.Assert().ElementsMatch([]string{enabled.ID, disabled.ID}, ids(got))
}

func (s *UserRepositoryTestSuite) TestUpdateByEmail() {
	type testCase struct {
		Description  string
		UserToUpdate user.User
		ExpectedUser user.User
		Err          error
	}

	var testCases = []testCase{
		{
			Description: "should update a user",
			UserToUpdate: user.User{
				Title: "Doe John",
				Email: s.users[0].Email,
				Name:  s.users[0].Name,
				Metadata: metadata.Metadata{
					"label":       "Label",
					"description": "Description",
				},
				State: user.Enabled,
			},
			ExpectedUser: user.User{
				Title: "Doe John",
				Email: s.users[0].Email,
				Name:  s.users[0].Name,
				Metadata: metadata.Metadata{
					"label":       "Label",
					"description": "Description",
				},
				State: user.Enabled,
			},
		},
		{
			Description: "should return error if user not found",
			UserToUpdate: user.User{
				Email: "random@email.com",
			},
			Err: user.ErrNotExist,
		},
		{
			Description: "should return error if user email is empty",
			UserToUpdate: user.User{
				Email: "",
			},
			Err: user.ErrInvalidEmail,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.UpdateByEmail(s.ctx, tc.UserToUpdate)
			if tc.Err != nil && tc.Err.Error() != "" {
				if !errors.Is(err, tc.Err) {
					s.T().Fatalf("got error %v, expected was %v", err, tc.Err)
				}
			}

			// TODO(kushsharma): remove metadata field from ignore once metadata is refactored
			if !cmp.Equal(got, tc.ExpectedUser, cmpopts.IgnoreFields(user.User{},
				"ID", "CreatedAt", "UpdatedAt", "Metadata")) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestUpdateByID() {
	type testCase struct {
		Description  string
		UserToUpdate user.User
		ExpectedUser user.User
		Err          error
	}

	var testCases = []testCase{
		{
			Description: "should update a user",
			UserToUpdate: user.User{
				ID:    s.users[0].ID,
				Title: "Doe John",
				Email: s.users[0].Email,
				Name:  s.users[0].Name,
				Metadata: metadata.Metadata{
					"label":       "Label",
					"description": "Description",
				},
			},
			ExpectedUser: user.User{
				ID:    s.users[0].ID,
				Title: "Doe John",
				Email: s.users[0].Email,
				Name:  s.users[0].Name,
				Metadata: metadata.Metadata{
					"label":       "Label",
					"description": "Description",
				},
				State: user.Enabled,
			},
		},
		{
			Description: "should return error if user not found",
			UserToUpdate: user.User{
				ID:    uuid.NewString(),
				Title: "Doe John",
				Email: s.users[0].Email,
				Name:  s.users[0].Name,
			},
			Err: user.ErrNotExist,
		},
		{
			Description: "should not update the user email",
			UserToUpdate: user.User{
				ID:       s.users[0].ID,
				Title:    "Doe John",
				Email:    s.users[1].Email,
				Name:     s.users[0].Name,
				Metadata: s.users[0].Metadata,
			},
			ExpectedUser: user.User{
				ID:       s.users[0].ID,
				Title:    "Doe John",
				Email:    s.users[0].Email,
				Name:     s.users[0].Name,
				Metadata: s.users[0].Metadata,
				State:    user.Enabled,
			},
		},
		{
			Description: "should return error if user id is empty",
			Err:         user.ErrInvalidID,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.UpdateByID(s.ctx, tc.UserToUpdate)
			if tc.Err != nil && tc.Err.Error() != "" {
				if !errors.Is(err, tc.Err) {
					s.T().Fatalf("got error %v, expected was %v", err, tc.Err)
				}
			}
			// TODO(kushsharma): remove metadata field from ignore once metadata is refactored
			if !cmp.Equal(got, tc.ExpectedUser, cmpopts.IgnoreFields(user.User{},
				"ID", "CreatedAt", "UpdatedAt", "Metadata")) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestDelete() {
	type testCase struct {
		Description string
		User        string
		Err         error
	}

	var testCases = []testCase{
		{
			Description: "should delete a user",
			User:        s.users[0].ID,
		},
		{
			Description: "should return error if user not found",
			User:        uuid.NewString(),
			Err:         user.ErrNotExist,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			err := s.repository.Delete(s.ctx, tc.User)
			if tc.Err != nil && tc.Err.Error() != "" {
				if err != tc.Err {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.Err)
				}
			}
			if tc.Err == nil {
				s.assertAudited(pkgAuditRecord.UserDeletedEvent.String(), tc.User, uuid.Nil.String())
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestDeleteKeepsTheRow() {
	deleted := s.users[0]

	s.Require().NoError(s.repository.Delete(s.ctx, deleted.ID))

	var deletedAt sql.NullTime
	s.Require().NoError(s.client.GetContext(s.ctx, &deletedAt, "SELECT deleted_at FROM users WHERE id = $1", deleted.ID))
	s.Require().True(deletedAt.Valid)

	var occurredAt time.Time
	s.Require().NoError(s.client.GetContext(s.ctx, &occurredAt,
		"SELECT occurred_at FROM audit_records WHERE event = $1 AND target_id = $2",
		pkgAuditRecord.UserDeletedEvent.String(), deleted.ID))
	s.Assert().WithinDuration(deletedAt.Time, occurredAt, 0)

	_, err := s.repository.GetByID(s.ctx, deleted.ID)
	s.Assert().ErrorIs(err, user.ErrNotExist)

	s.Assert().ErrorIs(s.repository.Delete(s.ctx, deleted.ID), user.ErrNotExist)
	s.assertAudited(pkgAuditRecord.UserDeletedEvent.String(), deleted.ID, uuid.Nil.String())

	again, err := s.repository.Create(s.ctx, user.User{Name: deleted.Name, Email: deleted.Email})
	s.Require().NoError(err)
	s.Assert().NotEqual(deleted.ID, again.ID)
}

func (s *UserRepositoryTestSuite) TestSetState() {
	type testCase struct {
		Description string
		User        string
		State       user.State
		Err         error
	}

	var testCases = []testCase{
		{
			Description: "should set state to enabled",
			User:        s.users[0].ID,
			State:       user.Enabled,
		},
		{
			Description: "should error if user not found",
			User:        uuid.NewString(),
			State:       user.Enabled,
			Err:         user.ErrNotExist,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			err := s.repository.SetState(s.ctx, tc.User, tc.State)
			if tc.Err != nil && tc.Err.Error() != "" {
				if err != tc.Err {
					s.T().Fatalf("got error %s, expected was %s", err.Error(), tc.Err)
				}
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestGetByName() {
	type testCase struct {
		Description  string
		Name         string
		ExpectedUser user.User
		Err          error
	}

	var testCases = []testCase{
		{
			Description:  "should get a user by name",
			Name:         s.users[0].Name,
			ExpectedUser: s.users[0],
		},
		{
			Description: "should return error if user not found",
			Name:        "John Doe",
			Err:         user.ErrNotExist,
		},
		{
			Description: "should return error if name is empty",
			Name:        "",
			Err:         user.ErrMissingName,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.GetByName(s.ctx, tc.Name)
			if tc.Err != nil && tc.Err.Error() != "" {
				if !errors.Is(err, tc.Err) {
					s.T().Fatalf("got error %v, expected was %v", err, tc.Err)
				}
			}
			if !cmp.Equal(got, tc.ExpectedUser) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestUpdateByName() {
	type testCase struct {
		Description  string
		UserToUpdate user.User
		ExpectedUser user.User
		Err          error
	}

	var testCases = []testCase{
		{
			Description: "should update a user",
			UserToUpdate: user.User{
				Name: s.users[0].Name, Title: "Doe John", Email: s.users[0].Email,
			},
			ExpectedUser: user.User{
				ID:        s.users[0].ID,
				Title:     "Doe John",
				Email:     s.users[0].Email,
				Name:      s.users[0].Name,
				Metadata:  s.users[0].Metadata,
				CreatedAt: s.users[0].CreatedAt,
				State:     s.users[0].State,
			},
		},
		{
			Description:  "should return error if user not found",
			UserToUpdate: user.User{Name: "John Doe", Title: "Doe John", Email: "test@raystack.org"},
			Err:          user.ErrNotExist,
		},
		{
			Description:  "should return error if name is empty",
			UserToUpdate: user.User{Name: ""},
			Err:          user.ErrMissingName,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.UpdateByName(s.ctx, tc.UserToUpdate)
			if tc.Err != nil && tc.Err.Error() != "" {
				if !errors.Is(err, tc.Err) {
					s.T().Fatalf("got error %v, expected was %v", err, tc.Err)
				}
			}

			// ignore ID, UpdatedAt fields
			if diff := cmp.Diff(got, tc.ExpectedUser, cmpopts.IgnoreFields(user.User{},
				"ID", "UpdatedAt")); diff != "" {
				s.T().Errorf("mismatch (-got +want):\n%s", diff)
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.ExpectedUser)
			}
		})
	}
}

func (s *UserRepositoryTestSuite) TestUpdateMetadataHandling() {
	type updateFn func(usr user.User) (user.User, error)
	updaters := map[string]updateFn{
		"by email": func(usr user.User) (user.User, error) {
			return s.repository.UpdateByEmail(s.ctx, usr)
		},
		"by id": func(usr user.User) (user.User, error) {
			return s.repository.UpdateByID(s.ctx, usr)
		},
		"by name": func(usr user.User) (user.User, error) {
			return s.repository.UpdateByName(s.ctx, usr)
		},
	}

	for name, update := range updaters {
		s.Run(name, func() {
			suffix := uuid.NewString()[:8]
			created, err := s.repository.Create(s.ctx, user.User{
				Name:     "meta-handling-" + suffix,
				Email:    "meta-handling-" + suffix + "@raystack.org",
				Title:    "before",
				Metadata: metadata.Metadata{"team": "core", "size": "10"},
			})
			s.Require().NoError(err)

			s.Run("keeps stored metadata when metadata is nil", func() {
				got, err := update(user.User{ID: created.ID, Name: created.Name, Email: created.Email, Title: "after"})
				s.Require().NoError(err)
				s.Equal("after", got.Title)
				s.Equal(metadata.Metadata{"team": "core", "size": "10"}, got.Metadata)
			})

			s.Run("replaces stored metadata when metadata is set", func() {
				got, err := update(user.User{ID: created.ID, Name: created.Name, Email: created.Email, Title: "after", Metadata: metadata.Metadata{"size": "20"}})
				s.Require().NoError(err)
				s.Equal(metadata.Metadata{"size": "20"}, got.Metadata)
			})

			s.Run("clears stored metadata when metadata is empty", func() {
				got, err := update(user.User{ID: created.ID, Name: created.Name, Email: created.Email, Title: "after", Metadata: metadata.Metadata{}})
				s.Require().NoError(err)
				s.Equal(metadata.Metadata{}, got.Metadata)
			})
		})
	}
}

func TestUserRepository(t *testing.T) {
	suite.Run(t, new(UserRepositoryTestSuite))
}

func TestUserRepository_PrepareDataQuery(t *testing.T) {
	tests := []struct {
		name       string
		rqlQuery   *rql.Query
		wantSQL    string
		wantParams []any
		wantErr    bool
	}{
		{
			name: "basic query with filters and search",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "id", Operator: "eq", Value: int64(123)},
					{Name: "state", Operator: "like", Value: "active"},
					{Name: "email", Operator: "empty"},
				},
				Search: "john",
				Sort: []rql.Sort{
					{Name: "name", Order: "asc"},
					{Name: "created_at", Order: "desc"},
				},
				Offset: 10,
				Limit:  20,
			},
			wantSQL:    `SELECT "id", "name", "email", "state", "avatar", "title", "created_at", "updated_at" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND ("users"."id" = $1) AND (CAST("users"."state" AS TEXT) ILIKE $2) AND ((CAST("users"."email" AS TEXT) IS NULL) OR (CAST("users"."email" AS TEXT) = $3)) AND ((CAST("id" AS TEXT) ILIKE $4) OR ("title" ILIKE $5) OR ("name" ILIKE $6) OR ("state" ILIKE $7))) ORDER BY "users"."name" ASC, "users"."created_at" DESC, "users"."id" ASC LIMIT $8 OFFSET $9`,
			wantParams: []any{int64(123), "%active%", "", "%john%", "%john%", "%john%", "%john%", int64(20), int64(10)},
		},
		{
			name: "in splits a comma list",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "in", Value: "enabled,disabled"},
				},
				Limit: 10,
			},
			wantSQL:    `SELECT "id", "name", "email", "state", "avatar", "title", "created_at", "updated_at" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND ("users"."state" IN ($1, $2))) ORDER BY "users"."id" ASC LIMIT $3`,
			wantParams: []any{"enabled", "disabled", int64(10)},
		},
		{
			name: "query with group by",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "eq", Value: "active"},
				},
				GroupBy: []string{"state"},
				Sort: []rql.Sort{
					{Name: "name", Order: "asc"},
				},
				Offset: 5,
				Limit:  15,
			},
			wantSQL: `SELECT "id", "name", "email", "state", "avatar", "title", "created_at", "updated_at" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND ("users"."state" = $1)) ORDER BY "state" ASC, "users"."name" ASC, "users"."id" ASC LIMIT $2 OFFSET $3`,
			wantParams: []any{
				"active",
				int64(15),
				int64(5),
			},
		},
		{
			name: "display_name filters and sorts on the title, or the name when the title is empty",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "display_name", Operator: "ilike", Value: "%roh%"},
				},
				Sort: []rql.Sort{
					{Name: "display_name", Order: "asc"},
				},
				Limit: 10,
			},
			wantSQL:    `SELECT "id", "name", "email", "state", "avatar", "title", "created_at", "updated_at" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND (CAST(COALESCE(NULLIF("users"."title", ''), "users"."name") AS TEXT) ILIKE $1)) ORDER BY COALESCE(NULLIF("users"."title", ''), "users"."name") ASC, "users"."id" ASC LIMIT $2`,
			wantParams: []any{"%roh%", int64(10)},
		},
		{
			name: "an unsupported operator is an error",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "title", Operator: "regex", Value: "roh"},
				},
				Limit: 10,
			},
			wantErr: true,
		},
		{
			name: "grouping by a field other than state is an error",
			rqlQuery: &rql.Query{
				GroupBy: []string{"display_name"},
				Limit:   10,
			},
			wantErr: true,
		},
		{
			name: "a filter on a field that is not a column is an error",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "displayname", Operator: "ilike", Value: "%roh%"},
				},
				Limit: 10,
			},
			wantErr: true,
		},
		{
			name: "a filter on createdat is an error",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "createdat", Operator: "gt", Value: "2026-01-01T00:00:00Z"},
				},
				Limit: 10,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := postgres.UserRepository{}
			gotSQL, gotParams, err := r.PrepareDataQuery(tt.rqlQuery)

			if tt.wantErr {
				assert.ErrorIs(t, err, postgres.ErrBadInput)
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.wantParams, gotParams)
			assert.Equal(t, tt.wantSQL, gotSQL)
		})
	}
}

func TestUserRepository_PrepareGroupByQuery(t *testing.T) {
	tests := []struct {
		name       string
		rqlQuery   *rql.Query
		wantSQL    string
		wantParams []any
		wantErr    bool
	}{
		{
			name: "group by state with filters",
			rqlQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "eq", Value: "active"},
					{Name: "id", Operator: "eq", Value: int64(123)},
				},
				GroupBy: []string{"state"},
				Search:  "test",
			},
			wantSQL:    `SELECT COUNT(*) AS "count", "users"."state" AS "values" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND ("users"."state" = $1) AND ("users"."id" = $2) AND ((CAST("id" AS TEXT) ILIKE $3) OR ("title" ILIKE $4) OR ("name" ILIKE $5) OR ("state" ILIKE $6))) GROUP BY "users"."state"`,
			wantParams: []any{"active", int64(123), "%test%", "%test%", "%test%", "%test%"},
		},
		{
			name: "group by state with search only",
			rqlQuery: &rql.Query{
				GroupBy: []string{"state"},
				Search:  "pending",
			},
			wantSQL:    `SELECT COUNT(*) AS "count", "users"."state" AS "values" FROM "users" WHERE (("users"."deleted_at" IS NULL) AND ((CAST("id" AS TEXT) ILIKE $1) OR ("title" ILIKE $2) OR ("name" ILIKE $3) OR ("state" ILIKE $4))) GROUP BY "users"."state"`,
			wantParams: []any{"%pending%", "%pending%", "%pending%", "%pending%"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := postgres.UserRepository{}
			gotSQL, gotParams, err := r.PrepareGroupByQuery(tt.rqlQuery)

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

func (s *UserRepositoryTestSuite) TestSkipsSoftDeletedUsers() {
	deleted := s.users[0]
	_, err := s.client.ExecContext(s.ctx, "UPDATE users SET deleted_at = now() WHERE id = $1", deleted.ID)
	if err != nil {
		s.T().Fatal(err)
	}

	_, err = s.repository.GetByID(s.ctx, deleted.ID)
	s.Assert().ErrorIs(err, user.ErrNotExist)

	_, err = s.repository.GetByName(s.ctx, deleted.Name)
	s.Assert().ErrorIs(err, user.ErrNotExist)

	_, err = s.repository.GetByEmail(s.ctx, deleted.Email)
	s.Assert().ErrorIs(err, user.ErrNotExist)

	byIDs, err := s.repository.GetByIDs(s.ctx, []string{deleted.ID})
	s.Assert().NoError(err)
	s.Assert().Empty(byIDs)

	got, err := s.repository.List(s.ctx, user.Filter{})
	s.Assert().NoError(err)
	s.Assert().Len(got, len(s.users)-1)
	for _, u := range got {
		s.Assert().NotEqual(deleted.ID, u.ID)
	}

	_, err = s.repository.UpdateByEmail(s.ctx, user.User{Email: deleted.Email, Title: "changed"})
	s.Assert().ErrorIs(err, user.ErrNotExist)

	_, err = s.repository.UpdateByName(s.ctx, user.User{Name: deleted.Name, Title: "changed"})
	s.Assert().ErrorIs(err, user.ErrNotExist)

	byID := deleted
	byID.Title = "changed"
	_, err = s.repository.UpdateByID(s.ctx, byID)
	s.Assert().ErrorIs(err, user.ErrNotExist)

	err = s.repository.SetState(s.ctx, deleted.ID, user.Disabled)
	s.Assert().ErrorIs(err, user.ErrNotExist)
}

func (s *UserRepositoryTestSuite) TestSearchFiltersByID() {
	target, other := s.users[0], s.users[1]

	type testCase struct {
		Description string
		Filter      rql.Filter
		ExpectedIDs []string
		ErrIs       error
	}

	var testCases = []testCase{
		{
			Description: "eq matches the user with that id",
			Filter:      rql.Filter{Name: "id", Operator: "eq", Value: target.ID},
			ExpectedIDs: []string{target.ID},
		},
		{
			Description: "neq matches every other user",
			Filter:      rql.Filter{Name: "id", Operator: "neq", Value: target.ID},
			ExpectedIDs: []string{other.ID},
		},
		{
			Description: "like matches part of the id",
			Filter:      rql.Filter{Name: "id", Operator: "like", Value: target.ID[:8]},
			ExpectedIDs: []string{target.ID},
		},
		{
			Description: "notlike skips the user whose id has that part",
			Filter:      rql.Filter{Name: "id", Operator: "notlike", Value: target.ID[:8]},
			ExpectedIDs: []string{other.ID},
		},
		{
			Description: "ilike matches an id pattern",
			Filter:      rql.Filter{Name: "id", Operator: "ilike", Value: target.ID[:8] + "%"},
			ExpectedIDs: []string{target.ID},
		},
		{
			Description: "notilike skips the user whose id matches the pattern",
			Filter:      rql.Filter{Name: "id", Operator: "notilike", Value: target.ID[:8] + "%"},
			ExpectedIDs: []string{other.ID},
		},
		{
			Description: "in matches each id in a comma list",
			Filter:      rql.Filter{Name: "id", Operator: "in", Value: target.ID + "," + other.ID},
			ExpectedIDs: []string{target.ID, other.ID},
		},
		{
			Description: "notin skips each id in a comma list",
			Filter:      rql.Filter{Name: "id", Operator: "notin", Value: target.ID + "," + uuid.NewString()},
			ExpectedIDs: []string{other.ID},
		},
		{
			Description: "empty matches no user, since every user has an id",
			Filter:      rql.Filter{Name: "id", Operator: "empty"},
		},
		{
			Description: "notempty matches every user",
			Filter:      rql.Filter{Name: "id", Operator: "notempty"},
			ExpectedIDs: []string{target.ID, other.ID},
		},
		{
			Description: "a value that is not a uuid is bad input",
			Filter:      rql.Filter{Name: "id", Operator: "eq", Value: "not-a-uuid"},
			ErrIs:       postgres.ErrBadInput,
		},
		{
			Description: "a list with a value that is not a uuid is bad input",
			Filter:      rql.Filter{Name: "id", Operator: "in", Value: target.ID + ",not-a-uuid"},
			ErrIs:       postgres.ErrBadInput,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.Search(s.ctx, &rql.Query{Filters: []rql.Filter{tc.Filter}, Limit: 50})
			if tc.ErrIs != nil {
				s.Assert().ErrorIs(err, tc.ErrIs)
				return
			}
			s.Require().NoError(err)

			var gotIDs []string
			for _, u := range got.Users {
				gotIDs = append(gotIDs, u.ID)
			}
			s.Assert().ElementsMatch(tc.ExpectedIDs, gotIDs)
		})
	}
}

func (s *UserRepositoryTestSuite) TestSearchByDisplayName() {
	titled, untitled := s.users[0], s.users[1]
	_, err := s.client.ExecContext(s.ctx, "UPDATE users SET title = 'abc' WHERE id = $1", titled.ID)
	s.Require().NoError(err)
	_, err = s.client.ExecContext(s.ctx, "UPDATE users SET title = '' WHERE id = $1", untitled.ID)
	s.Require().NoError(err)

	searchIDs := func(query *rql.Query) []string {
		query.Limit = 50
		got, err := s.repository.Search(s.ctx, query)
		s.Require().NoError(err)
		var ids []string
		for _, u := range got.Users {
			ids = append(ids, u.ID)
		}
		return ids
	}

	filterCases := []struct {
		Description string
		Filter      rql.Filter
		ExpectedIDs []string
	}{
		{
			Description: "ilike matches the name of a user without a title",
			Filter:      rql.Filter{Name: "display_name", Operator: "ilike", Value: "%dee_slug%"},
			ExpectedIDs: []string{untitled.ID},
		},
		{
			Description: "like matches the name of a user without a title",
			Filter:      rql.Filter{Name: "display_name", Operator: "like", Value: "dee_slug"},
			ExpectedIDs: []string{untitled.ID},
		},
		{
			Description: "ilike matches the title of a user with one",
			Filter:      rql.Filter{Name: "display_name", Operator: "ilike", Value: "%abc%"},
			ExpectedIDs: []string{titled.ID},
		},
		{
			Description: "eq matches the title of a user with one",
			Filter:      rql.Filter{Name: "display_name", Operator: "eq", Value: "abc"},
			ExpectedIDs: []string{titled.ID},
		},
		{
			Description: "notempty matches every user",
			Filter:      rql.Filter{Name: "display_name", Operator: "notempty"},
			ExpectedIDs: []string{titled.ID, untitled.ID},
		},
		{
			Description: "title still checks only the title",
			Filter:      rql.Filter{Name: "title", Operator: "ilike", Value: "%dee_slug%"},
		},
	}

	for _, tc := range filterCases {
		s.Run(tc.Description, func() {
			got := searchIDs(&rql.Query{Filters: []rql.Filter{tc.Filter}})
			s.Assert().ElementsMatch(tc.ExpectedIDs, got)
		})
	}

	s.Run("sort orders by the title, or the name when the title is empty", func() {
		s.Assert().Equal([]string{titled.ID, untitled.ID},
			searchIDs(&rql.Query{Sort: []rql.Sort{{Name: "display_name", Order: "asc"}}}))
		s.Assert().Equal([]string{untitled.ID, titled.ID},
			searchIDs(&rql.Query{Sort: []rql.Sort{{Name: "display_name", Order: "desc"}}}))
	})
}
