package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/internal/store/postgres"
	"github.com/raystack/frontier/pkg/db"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/frontier/pkg/utils"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/suite"
)

const (
	defaultOffset = 0
	defaultLimit  = 50
)

type ProspectRepositoryTestSuite struct {
	suite.Suite
	ctx        context.Context
	client     *db.Client
	repository *postgres.ProspectRepository
	prospects  []prospect.Prospect
}

func (s *ProspectRepositoryTestSuite) SetupSuite() {
	var err error

	s.client, err = newTestClient()
	if err != nil {
		s.T().Fatal(err)
	}

	s.ctx = context.TODO()
	s.repository = postgres.NewProspectRepository(s.client)
}

func (s *ProspectRepositoryTestSuite) SetupTest() {
	var err error

	s.prospects, err = bootstrapProspect(s.client)
	if err != nil {
		s.T().Fatal(err)
	}
}

func bootstrapProspect(client *db.Client) ([]prospect.Prospect, error) {
	prospectRepository := postgres.NewProspectRepository(client)
	testFixtureJSON, err := os.ReadFile("./testdata/mock-prospect.json")
	if err != nil {
		return nil, err
	}

	var fixtureData []prospect.Prospect
	if err = json.Unmarshal(testFixtureJSON, &fixtureData); err != nil {
		return nil, err
	}

	var insertedData []prospect.Prospect
	for _, d := range fixtureData {
		domain, err := prospectRepository.Create(context.Background(), d, 0)
		if err != nil {
			return nil, err
		}

		insertedData = append(insertedData, domain)
	}

	return insertedData, nil
}

func (s *ProspectRepositoryTestSuite) TearDownTest() {
	if err := s.cleanup(); err != nil {
		s.T().Fatal(err)
	}
}

func (s *ProspectRepositoryTestSuite) TearDownSuite() {
	if err := closeTestClient(s.client); err != nil {
		s.T().Fatal(err)
	}
}

func (s *ProspectRepositoryTestSuite) cleanup() error {
	queries := []string{
		fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", postgres.TABLE_PROSPECTS),
	}
	return execQueries(context.TODO(), s.client, queries)
}

func (s *ProspectRepositoryTestSuite) TestCreate() {
	type testCase struct {
		Description      string
		ProspectToCreate prospect.Prospect
		Expected         prospect.Prospect
		ErrString        string
	}

	var testCases = []testCase{
		{
			Description: "should create a prospect successfully",
			ProspectToCreate: prospect.Prospect{
				Email:    "test@example.com",
				Name:     "Test User",
				Phone:    "+1234567890",
				Activity: "signup",
				Status:   prospect.Subscribed,
				Source:   "website",
				Verified: true,
				Metadata: metadata.Metadata{},
			},
			Expected: prospect.Prospect{
				Email:    "test@example.com",
				Name:     "Test User",
				Phone:    "+1234567890",
				Activity: "signup",
				Status:   prospect.Subscribed,
				Source:   "website",
				Verified: true,
				Metadata: metadata.Metadata{},
			},
		},
		{
			Description: "should return error when creating prospect with duplicate email and activity",
			ProspectToCreate: prospect.Prospect{
				Email:    "test@example.com",
				Activity: "signup",
				Status:   prospect.Subscribed,
				Metadata: metadata.Metadata{},
			},
			ErrString: prospect.ErrEmailActivityAlreadyExists.Error(),
		},
		{
			Description: "should create prospect with different activity for same email",
			ProspectToCreate: prospect.Prospect{
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   prospect.Subscribed,
				Metadata: metadata.Metadata{},
			},
			Expected: prospect.Prospect{
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   prospect.Subscribed,
				Metadata: metadata.Metadata{},
			},
		},
		{
			Description: "should save the user and org ids",
			ProspectToCreate: prospect.Prospect{
				Email:    "member@example.com",
				Activity: "signup",
				Status:   prospect.Subscribed,
				UserID:   "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30",
				OrgID:    "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
				Metadata: metadata.Metadata{},
			},
			Expected: prospect.Prospect{
				Email:    "member@example.com",
				Activity: "signup",
				Status:   prospect.Subscribed,
				UserID:   "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30",
				OrgID:    "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
				Metadata: metadata.Metadata{},
			},
		},
		{
			Description: "should return error if user id is not uuid",
			ProspectToCreate: prospect.Prospect{
				Email:    "bad-user-id@example.com",
				Activity: "signup",
				Status:   prospect.Subscribed,
				UserID:   "not-a-uuid",
				Metadata: metadata.Metadata{},
			},
			ErrString: prospect.ErrInvalidUUID.Error(),
		},
		{
			Description: "should return error if org id is not uuid",
			ProspectToCreate: prospect.Prospect{
				Email:    "bad-org-id@example.com",
				Activity: "signup",
				Status:   prospect.Subscribed,
				OrgID:    "not-a-uuid",
				Metadata: metadata.Metadata{},
			},
			ErrString: prospect.ErrInvalidUUID.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.Create(s.ctx, tc.ProspectToCreate, 0)
			if tc.ErrString != "" {
				s.Assert().Error(err)
				s.Assert().Equal(tc.ErrString, err.Error())
				return
			} else {
				s.Assert().NoError(err)
				if diff := cmp.Diff(tc.Expected, got, cmpopts.IgnoreFields(prospect.Prospect{}, "ID", "CreatedAt", "UpdatedAt", "ChangedAt")); diff != "" {
					s.T().Fatalf("mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func (s *ProspectRepositoryTestSuite) TestGet() {
	type testCase struct {
		Description string
		SelectedID  string
		Expected    prospect.Prospect
		ErrString   string
	}

	var testCases = []testCase{
		{
			Description: "should get a prospect",
			SelectedID:  s.prospects[0].ID,
			Expected: prospect.Prospect{
				ID:        s.prospects[0].ID,
				Name:      s.prospects[0].Name,
				Email:     s.prospects[0].Email,
				Phone:     s.prospects[0].Phone,
				Activity:  s.prospects[0].Activity,
				Status:    s.prospects[0].Status,
				ChangedAt: s.prospects[0].ChangedAt,
				Source:    s.prospects[0].Source,
				Verified:  s.prospects[0].Verified,
				CreatedAt: s.prospects[0].CreatedAt,
				UpdatedAt: s.prospects[0].UpdatedAt,
				Metadata:  s.prospects[0].Metadata,
			},
		},
		{
			Description: "should return error no exist if can't found prospect",
			SelectedID:  uuid.NewString(),
			ErrString:   prospect.ErrNotExist.Error(),
		},
		{
			Description: "should return error if id is not uuid",
			SelectedID:  "not-uuid",
			ErrString:   prospect.ErrInvalidUUID.Error(),
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.Get(s.ctx, tc.SelectedID)
			if tc.ErrString != "" {
				s.Assert().Error(err)
				s.Assert().Equal(tc.ErrString, err.Error())
				return
			}
			if !cmp.Equal(got, tc.Expected) {
				s.T().Fatalf("got result %+v, expected was %+v", got, tc.Expected)
			}
		})
	}

	s.Run("should return error when stored metadata cannot be parsed", func() {
		// a top-level JSON array is valid JSONB but does not fit the metadata map
		query := fmt.Sprintf("UPDATE %s SET metadata = '[1,2,3]'::jsonb WHERE id = '%s'", postgres.TABLE_PROSPECTS, s.prospects[0].ID)
		s.Require().NoError(execQueries(s.ctx, s.client, []string{query}))

		_, err := s.repository.Get(s.ctx, s.prospects[0].ID)
		s.Assert().Error(err)
	})
}

func (s *ProspectRepositoryTestSuite) TestList() {
	type testCase struct {
		Description string
		Setup       func(t *testing.T) *rql.Query
		Expected    prospect.ListProspects
		Err         error
	}

	testCases := []testCase{
		{
			Description: "should list all prospects with default pagination",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("", defaultOffset, defaultLimit, []rql.Filter{}, []rql.Sort{}, []string{})
			},
			Expected: prospect.ListProspects{
				Prospects: s.prospects,
				Page: utils.Page{
					Limit:      defaultLimit,
					Offset:     defaultOffset,
					TotalCount: int64(len(s.prospects)),
				},
			},
		},
		{
			Description: "should return paginated results",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("", 1, 1, []rql.Filter{}, []rql.Sort{}, []string{})
			},
			Expected: prospect.ListProspects{
				Prospects: s.prospects[1:2],
				Page: utils.Page{
					Limit:      1,
					Offset:     1,
					TotalCount: int64(len(s.prospects)),
				},
			},
		},
		{
			Description: "should handle filtering",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("", defaultOffset, defaultLimit, []rql.Filter{{
					Name:     "email",
					Operator: "eq",
					Value:    "test1@example.com",
				},
				}, []rql.Sort{}, []string{})
			},
			Expected: prospect.ListProspects{
				Prospects: []prospect.Prospect{s.prospects[0]},
				Page: utils.Page{
					Limit:      defaultLimit,
					Offset:     defaultOffset,
					TotalCount: 1,
				},
			},
		},
		{
			Description: "should handle search",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("test", defaultOffset, defaultLimit, []rql.Filter{}, []rql.Sort{}, []string{})
			},
			Expected: prospect.ListProspects{
				Prospects: []prospect.Prospect{s.prospects[0], s.prospects[1]},
				Page: utils.Page{
					Limit:      defaultLimit,
					Offset:     defaultOffset,
					TotalCount: 2,
				},
			},
		},
		{
			Description: "should handle sorting",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("", defaultOffset, defaultLimit, []rql.Filter{}, []rql.Sort{
					{Name: "created_at", Order: "desc"},
				}, []string{})
			},
			Expected: prospect.ListProspects{
				Prospects: []prospect.Prospect{s.prospects[1], s.prospects[0]},
				Page: utils.Page{
					Limit:      defaultLimit,
					Offset:     defaultOffset,
					TotalCount: 2,
				},
			},
		},
		{
			Description: "should handle groups",
			Setup: func(t *testing.T) *rql.Query {
				t.Helper()
				return utils.NewRQLQuery("", defaultOffset, defaultLimit, []rql.Filter{}, []rql.Sort{}, []string{"activity"})
			},
			Expected: prospect.ListProspects{
				Prospects: []prospect.Prospect{s.prospects[0], s.prospects[1]},
				Page: utils.Page{
					Limit:      defaultLimit,
					Offset:     defaultOffset,
					TotalCount: 2,
				},
				Group: &utils.Group{
					Name: "activity",
					Data: []utils.GroupData{
						{
							Name:  "activity-1",
							Count: 1,
						},
						{
							Name:  "activity-2",
							Count: 1,
						},
					},
				},
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			query := tc.Setup(s.T())
			got, err := s.repository.List(s.ctx, query)

			if tc.Err != nil {
				s.Assert().Error(err)
				s.Assert().Equal(tc.Err.Error(), err.Error())
				return
			}

			s.Assert().NoError(err)
			s.Assert().Equal(tc.Expected.Page.TotalCount, got.Page.TotalCount)
			s.Assert().Equal(tc.Expected.Page.Limit, got.Page.Limit)
			s.Assert().Equal(tc.Expected.Page.Offset, got.Page.Offset)

			if diff := cmp.Diff(tc.Expected.Prospects, got.Prospects, cmpopts.IgnoreFields(prospect.Prospect{},
				"ID", "CreatedAt", "UpdatedAt", "ChangedAt")); diff != "" {
				s.T().Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func (s *ProspectRepositoryTestSuite) TestUpdate() {
	type testCase struct {
		Description   string
		ProspectID    string
		UpdatedFields prospect.Prospect
		Expected      prospect.Prospect
		ErrString     string
	}

	testCases := []testCase{
		{
			Description: "should update prospect successfully",
			ProspectID:  s.prospects[0].ID,
			UpdatedFields: prospect.Prospect{
				ID:       s.prospects[0].ID,
				Email:    "updated@example.com",
				Name:     "Updated Name",
				Phone:    "+9876543210",
				Activity: s.prospects[0].Activity,
				Status:   prospect.Unsubscribed,
				Source:   "mobile",
				Verified: false,
				Metadata: metadata.Metadata{"medium": "updated-value"},
			},
			Expected: prospect.Prospect{
				ID:       s.prospects[0].ID,
				Email:    "updated@example.com",
				Name:     "Updated Name",
				Phone:    "+9876543210",
				Activity: s.prospects[0].Activity,
				Status:   prospect.Unsubscribed,
				Source:   "mobile",
				Verified: false,
				Metadata: metadata.Metadata{"medium": "updated-value"},
			},
		},
		{
			Description: "should return error when updating to existing email and activity combination",
			ProspectID:  s.prospects[0].ID,
			UpdatedFields: prospect.Prospect{
				ID:       s.prospects[0].ID,
				Email:    s.prospects[1].Email,
				Activity: s.prospects[1].Activity,
				Status:   prospect.Subscribed,
				Source:   "",
				Verified: false,
				Metadata: metadata.Metadata{},
			},
			ErrString: prospect.ErrEmailActivityAlreadyExists.Error(),
		},
		{
			Description: "should allow updating email with same activity",
			ProspectID:  s.prospects[0].ID,
			UpdatedFields: prospect.Prospect{
				ID:       s.prospects[0].ID,
				Email:    "new-email@example.com",
				Activity: s.prospects[0].Activity,
				Status:   s.prospects[0].Status,
				Source:   s.prospects[0].Source,
				Verified: s.prospects[0].Verified,
				Metadata: s.prospects[0].Metadata,
			},
			Expected: prospect.Prospect{
				ID:       s.prospects[0].ID,
				Email:    "new-email@example.com",
				Activity: s.prospects[0].Activity,
				Status:   s.prospects[0].Status,
				Source:   s.prospects[0].Source,
				Verified: s.prospects[0].Verified,
				Metadata: s.prospects[0].Metadata,
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			got, err := s.repository.Update(s.ctx, tc.UpdatedFields)
			if tc.ErrString != "" {
				s.Assert().Error(err)
				s.Assert().Equal(tc.ErrString, err.Error())
				return
			}

			s.Assert().NoError(err)
			if diff := cmp.Diff(tc.Expected, got, cmpopts.IgnoreFields(prospect.Prospect{},
				"CreatedAt", "UpdatedAt", "ChangedAt")); diff != "" {
				s.T().Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func (s *ProspectRepositoryTestSuite) TestDelete() {
	type testCase struct {
		Description string
		ProspectID  string
		SetupFn     func(t *testing.T)
		ValidateFn  func(t *testing.T, err error)
	}

	testCases := []testCase{
		{
			Description: "should delete prospect successfully",
			ProspectID:  s.prospects[0].ID,
			ValidateFn: func(t *testing.T, err error) {
				t.Helper()
				s.Assert().NoError(err)
				// Verify prospect is deleted
				_, err = s.repository.Get(s.ctx, "00000000-0000-0000-0000-000000000001") // hardcode the UUID which we deleted, don't use s.prospects[0].ID,
				s.Assert().Equal(prospect.ErrNotExist.Error(), err.Error())
			},
		},
		{
			Description: "should return error when deleting with invalid uuid",
			ProspectID:  "invalid-uuid",
			ValidateFn: func(t *testing.T, err error) {
				t.Helper()
				s.Assert().Error(err)
				s.Assert().Equal(prospect.ErrInvalidUUID.Error(), err.Error())
			},
		},
		{
			Description: "should be idempotent when deleting already deleted prospect",
			ProspectID:  s.prospects[0].ID,
			SetupFn: func(t *testing.T) {
				t.Helper()
				err := s.repository.Delete(s.ctx, "00000000-0000-0000-0000-000000000001") // hardcode the UUID which we deleted, don't use s.prospects[0].ID,
				s.Assert().NoError(err)
			},
			ValidateFn: func(t *testing.T, err error) {
				t.Helper()
				s.Assert().NoError(err)
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			// Reset the test data for each test case
			s.Require().NoError(s.cleanup())
			s.SetupTest()

			if tc.SetupFn != nil {
				tc.SetupFn(s.T())
			}

			err := s.repository.Delete(s.ctx, tc.ProspectID)
			if tc.ValidateFn != nil {
				tc.ValidateFn(s.T(), err)
			}
		})
	}
}
func (s *ProspectRepositoryTestSuite) TestFailedWritesReturnTheirConnection() {
	first, err := s.repository.Create(s.ctx, prospect.Prospect{Email: "dup@example.com", Activity: "signup", Status: prospect.Subscribed, Metadata: metadata.Metadata{}}, 0)
	s.Require().NoError(err)
	second, err := s.repository.Create(s.ctx, prospect.Prospect{Email: "dup@example.com", Activity: "newsletter", Status: prospect.Subscribed, Metadata: metadata.Metadata{}}, 0)
	s.Require().NoError(err)
	inUse := s.client.DB.Stats().InUse

	_, err = s.repository.Create(s.ctx, first, 0)
	s.Require().ErrorIs(err, prospect.ErrEmailActivityAlreadyExists)
	second.Activity = first.Activity
	_, err = s.repository.Update(s.ctx, second)
	s.Require().ErrorIs(err, prospect.ErrEmailActivityAlreadyExists)
	_, err = s.repository.Update(s.ctx, prospect.Prospect{ID: uuid.NewString(), Email: "missing@example.com", Activity: "signup", Status: prospect.Subscribed, Metadata: metadata.Metadata{}})
	s.Require().ErrorIs(err, prospect.ErrNotExist)
	_, err = s.repository.Update(s.ctx, prospect.Prospect{ID: "not-a-uuid", Email: "bad@example.com", Activity: "signup", Status: prospect.Subscribed, Metadata: metadata.Metadata{}})
	s.Require().ErrorIs(err, prospect.ErrInvalidUUID)

	s.Equal(inUse, s.client.DB.Stats().InUse, "a failed write must give its connection back to the pool")
}

func (s *ProspectRepositoryTestSuite) TestEmailActivityIsUniqueOnlyForRowsWithoutUser() {
	withUser := prospect.Prospect{Email: "repeat@example.com", Activity: "signup", Status: prospect.Subscribed, UserID: uuid.NewString(), Metadata: metadata.Metadata{}}
	withoutUser := prospect.Prospect{Email: "repeat@example.com", Activity: "signup", Status: prospect.Subscribed, Metadata: metadata.Metadata{}}

	_, err := s.repository.Create(s.ctx, withUser, 0)
	s.Require().NoError(err)
	_, err = s.repository.Create(s.ctx, withUser, 0)
	s.Require().NoError(err, "rows with a user can share an email and activity")
	_, err = s.repository.Create(s.ctx, withoutUser, 0)
	s.Require().NoError(err, "rows with a user do not count against a row without one")
	_, err = s.repository.Create(s.ctx, withoutUser, 0)
	s.Require().ErrorIs(err, prospect.ErrEmailActivityAlreadyExists)
}

func (s *ProspectRepositoryTestSuite) TestListFiltersByUserAndOrg() {
	userA, userB, org := uuid.NewString(), uuid.NewString(), uuid.NewString()
	ids := map[string]string{}
	for name, p := range map[string]prospect.Prospect{
		"a":      {Email: "a@example.com", Activity: "signup", Status: prospect.Subscribed, UserID: userA, OrgID: org, Metadata: metadata.Metadata{}},
		"b":      {Email: "b@example.com", Activity: "signup", Status: prospect.Subscribed, UserID: userB, Metadata: metadata.Metadata{}},
		"public": {Email: "c@example.com", Activity: "signup", Status: prospect.Subscribed, Metadata: metadata.Metadata{}},
	} {
		created, err := s.repository.Create(s.ctx, p, 0)
		s.Require().NoError(err)
		ids[name] = created.ID
	}

	type testCase struct {
		Description string
		Filter      rql.Filter
		Want        []string
		ErrIs       error
	}
	var testCases = []testCase{
		{Description: "user_id eq", Filter: rql.Filter{Name: "user_id", Operator: "eq", Value: userA}, Want: []string{"a"}},
		{Description: "user_id eq an upper-case uuid", Filter: rql.Filter{Name: "user_id", Operator: "eq", Value: strings.ToUpper(userA)}, Want: []string{"a"}},
		{Description: "user_id neq", Filter: rql.Filter{Name: "user_id", Operator: "neq", Value: userA}, Want: []string{"b"}},
		{Description: "user_id in", Filter: rql.Filter{Name: "user_id", Operator: "in", Value: userA + "," + userB}, Want: []string{"a", "b"}},
		{Description: "user_id notin", Filter: rql.Filter{Name: "user_id", Operator: "notin", Value: userA}, Want: []string{"b"}},
		{Description: "user_id like a prefix", Filter: rql.Filter{Name: "user_id", Operator: "like", Value: userA[:8] + "%"}, Want: []string{"a"}},
		{Description: "user_id notlike a prefix", Filter: rql.Filter{Name: "user_id", Operator: "notlike", Value: userA[:8] + "%"}, Want: []string{"b"}},
		{Description: "org_id eq", Filter: rql.Filter{Name: "org_id", Operator: "eq", Value: org}, Want: []string{"a"}},
		{Description: "user_id eq a value that is not a uuid", Filter: rql.Filter{Name: "user_id", Operator: "eq", Value: "not-a-uuid"}, ErrIs: prospect.ErrRepositoryBadInput},
		{Description: "user_id in a list with a value that is not a uuid", Filter: rql.Filter{Name: "user_id", Operator: "in", Value: userA + ",not-a-uuid"}, ErrIs: prospect.ErrRepositoryBadInput},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			query := utils.NewRQLQuery("", defaultOffset, defaultLimit, []rql.Filter{tc.Filter}, []rql.Sort{}, []string{})
			got, err := s.repository.List(s.ctx, query)
			if tc.ErrIs != nil {
				s.Require().ErrorIs(err, tc.ErrIs)
				return
			}
			s.Require().NoError(err)
			var want, gotIDs []string
			for _, name := range tc.Want {
				want = append(want, ids[name])
			}
			for _, p := range got.Prospects {
				if p.Activity == "signup" {
					gotIDs = append(gotIDs, p.ID)
				}
			}
			s.ElementsMatch(want, gotIDs)
		})
	}
}

func (s *ProspectRepositoryTestSuite) TestCreateWithRepeatWindow() {
	const (
		email    = "repeat@example.com"
		activity = "signup"
		userID   = "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30"
	)
	request := prospect.Prospect{
		Name:     "Test User",
		Email:    email,
		Activity: activity,
		Source:   "website",
		Status:   prospect.Subscribed,
		Verified: true,
		UserID:   userID,
		OrgID:    "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
		Metadata: metadata.Metadata{"medium": "web"},
	}
	day := 24 * time.Hour

	type testCase struct {
		Description        string
		Window             time.Duration
		EarlierActivity    string        // activity of an earlier request from the same email; empty means none
		EarlierAge         time.Duration // how long ago the earlier request was saved
		EarlierWithoutUser bool          // the earlier request has no user
		RequestWithoutUser bool          // the new request has no user
		WantErr            error
		WantRows           int // rows for the email and activity afterwards
	}
	var testCases = []testCase{
		{Description: "saves the first request", Window: time.Hour, WantRows: 1},
		{Description: "saves nothing for a repeat inside the window", Window: time.Hour, EarlierActivity: activity, EarlierAge: 30 * time.Minute, WantErr: prospect.ErrRecentProspectExists, WantRows: 1},
		{Description: "saves a repeat once the window has passed", Window: time.Hour, EarlierActivity: activity, EarlierAge: 61 * time.Minute, WantRows: 2},
		{Description: "saves nothing for a repeat inside a seven day window", Window: 7 * day, EarlierActivity: activity, EarlierAge: 6 * day, WantErr: prospect.ErrRecentProspectExists, WantRows: 1},
		{Description: "saves a repeat once a seven day window has passed", Window: 7 * day, EarlierActivity: activity, EarlierAge: 8 * day, WantRows: 2},
		{Description: "saves every repeat when the window is zero", Window: 0, EarlierActivity: activity, EarlierAge: time.Minute, WantRows: 2},
		{Description: "saves every repeat when the window is negative", Window: -time.Hour, EarlierActivity: activity, EarlierAge: time.Minute, WantRows: 2},
		{Description: "does not count an earlier request for another activity", Window: time.Hour, EarlierActivity: "newsletter", EarlierAge: time.Minute, WantRows: 1},
		{Description: "counts an earlier request with no user inside the window", Window: time.Hour, EarlierActivity: activity, EarlierAge: 30 * time.Minute, EarlierWithoutUser: true, WantErr: prospect.ErrRecentProspectExists, WantRows: 1},
		{Description: "refuses a repeat with no user after the window, by the unique index", Window: time.Hour, EarlierActivity: activity, EarlierAge: 61 * time.Minute, EarlierWithoutUser: true, RequestWithoutUser: true, WantErr: prospect.ErrEmailActivityAlreadyExists, WantRows: 1},
	}

	for _, tc := range testCases {
		s.Run(tc.Description, func() {
			s.Require().NoError(s.cleanup())
			if tc.EarlierActivity != "" {
				var earlierUserID any = userID
				if tc.EarlierWithoutUser {
					earlierUserID = nil
				}
				execSQL(s.T(), s.ctx, s.client, `INSERT INTO prospects (email, activity, status, source, user_id, created_at)
					VALUES ($1, $2, 'subscribed', '', $3, NOW() - make_interval(secs => $4))`,
					email, tc.EarlierActivity, earlierUserID, tc.EarlierAge.Seconds())
			}

			req := request
			if tc.RequestWithoutUser {
				req.UserID, req.OrgID = "", ""
			}
			got, err := s.repository.Create(s.ctx, req, tc.Window)
			if tc.WantErr != nil {
				s.Require().ErrorIs(err, tc.WantErr)
			} else {
				s.Require().NoError(err)
				if diff := cmp.Diff(req, got, cmpopts.IgnoreFields(prospect.Prospect{}, "ID", "CreatedAt", "UpdatedAt", "ChangedAt")); diff != "" {
					s.T().Fatalf("mismatch (-want +got):\n%s", diff)
				}
			}
			s.Equal(tc.WantRows, s.countProspects(email, activity))
		})
	}
}

func (s *ProspectRepositoryTestSuite) countProspects(email, activity string) int {
	var count int
	s.Require().NoError(s.client.DB.QueryRowContext(s.ctx, "SELECT COUNT(*) FROM prospects WHERE email = $1 AND activity = $2", email, activity).Scan(&count))
	return count
}

func TestProspectRepository(t *testing.T) {
	suite.Run(t, new(ProspectRepositoryTestSuite))
}
