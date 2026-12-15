package prospect_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/raystack/frontier/core/audit"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/core/prospect/mocks"
	"github.com/raystack/frontier/core/webhook"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var errSample = errors.New("sample error")

func mockService(t *testing.T) *mocks.Repository {
	t.Helper()

	return mocks.NewRepository(t)
}

func TestService_Get(t *testing.T) {
	ctx := context.Background()
	prospectId := "123"

	type args struct {
		ctx        context.Context
		prospectID string
	}
	tests := []struct {
		name    string
		args    args
		want    prospect.Prospect
		wantErr error
		setup   func() *prospect.Service
	}{
		{
			name: "return error if repository.Get returns error",
			args: args{
				ctx:        ctx,
				prospectID: prospectId,
			},
			wantErr: errSample,
			want:    prospect.Prospect{},
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Get", ctx, prospectId).Return(prospect.Prospect{}, errSample).Once()
				return service
			},
		},
		{
			name: "return prospect object if repository.Get returns success",
			args: args{
				ctx:        ctx,
				prospectID: prospectId,
			},
			want:    prospect.Prospect{ID: "123"},
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Get", ctx, prospectId).Return(prospect.Prospect{ID: "123"}, nil).Once()
				return service
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			_, err := s.Get(ctx, tt.args.prospectID)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestService_Delete(t *testing.T) {
	ctx := context.Background()
	prospectId := "123"

	type args struct {
		ctx        context.Context
		prospectID string
	}
	tests := []struct {
		name    string
		args    args
		wantErr error
		setup   func() *prospect.Service
	}{
		{
			name: "return error if repository.Delete returns error",
			args: args{
				ctx:        ctx,
				prospectID: prospectId,
			},
			wantErr: errSample,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Delete", ctx, prospectId).Return(errSample).Once()
				return service
			},
		},
		{
			name: "return nil if repository.Delete returns success",
			args: args{
				ctx:        ctx,
				prospectID: prospectId,
			},
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Delete", ctx, prospectId).Return(nil).Once()
				return service
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			err := s.Delete(ctx, tt.args.prospectID)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestService_Create(t *testing.T) {
	ctx := context.Background()
	testProspect := prospect.Prospect{
		Name:  "John Doe",
		Email: "john@example.com",
	}
	memberProspect := prospect.Prospect{
		Name:   "John Doe",
		Email:  "john@example.com",
		UserID: "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30",
		OrgID:  "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
	}

	type args struct {
		ctx      context.Context
		prospect prospect.Prospect
	}
	tests := []struct {
		name    string
		args    args
		want    prospect.Prospect
		wantErr error
		setup   func() *prospect.Service
	}{
		{
			name: "pass the user and org ids to the repository",
			args: args{
				ctx:      ctx,
				prospect: memberProspect,
			},
			want:    memberProspect,
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Create", ctx, memberProspect, time.Duration(0)).Return(memberProspect, nil).Once()
				return service
			},
		},
		{
			name: "return error if repository.Create returns error",
			args: args{
				ctx:      ctx,
				prospect: testProspect,
			},
			want:    prospect.Prospect{},
			wantErr: errSample,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Create", ctx, testProspect, time.Duration(0)).Return(prospect.Prospect{}, errSample).Once()
				return service
			},
		},
		{
			name: "return prospect if repository.Create returns success",
			args: args{
				ctx:      ctx,
				prospect: testProspect,
			},
			want:    testProspect,
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Create", ctx, testProspect, time.Duration(0)).Return(testProspect, nil).Once()
				return service
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.Create(tt.args.ctx, tt.args.prospect)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

type auditLogStore struct {
	logs   []audit.Log
	events []webhook.Event
	err    error
}

func (s *auditLogStore) Create(ctx context.Context, l *audit.Log) error {
	if s.err != nil {
		return s.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.logs = append(s.logs, *l)
	return nil
}

func (s *auditLogStore) Publish(_ context.Context, e webhook.Event) error {
	s.events = append(s.events, e)
	return nil
}

func (s *auditLogStore) List(context.Context, audit.Filter) ([]audit.Log, error) {
	return nil, nil
}

func (s *auditLogStore) GetByID(context.Context, string) (audit.Log, error) {
	return audit.Log{}, nil
}

func contextWithAuditLogStore() (context.Context, *auditLogStore) {
	store := &auditLogStore{}
	ctx := audit.SetContextWithService(context.Background(), audit.NewService("frontier", store, store))
	return ctx, store
}

func TestService_CreatedEvent(t *testing.T) {
	saved := prospect.Prospect{
		ID:       "5d1e7c6a-3b1f-4c55-9a7e-2f4b6d1c9e30",
		Name:     "Test User",
		Email:    "test@example.com",
		Phone:    "+15550100",
		Activity: "signup",
		Source:   "website",
		Status:   prospect.Subscribed,
		UserID:   "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30",
		OrgID:    "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
		Metadata: metadata.Metadata{"referrer": "blog", "tags": []any{"a", "b"}},
	}

	t.Run("a prospect with a user writes app.user.prospect.created", func(t *testing.T) {
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(saved, nil).Once()

		_, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, saved)
		require.NoError(t, err)

		wantMetadata := map[string]string{
			"email":             "test@example.com",
			"name":              "Test User",
			"phone":             "+15550100",
			"activity":          "signup",
			"source":            "website",
			"status":            "subscribed",
			"user_id":           saved.UserID,
			"org_id":            saved.OrgID,
			"metadata.referrer": "blog",
			"metadata.tags":     `["a","b"]`,
		}
		require.Len(t, store.logs, 1)
		got := store.logs[0]
		assert.Equal(t, audit.UserProspectCreatedEvent.String(), got.Action)
		assert.Equal(t, saved.OrgID, got.OrgID)
		assert.Equal(t, audit.Target{ID: saved.ID, Type: "prospect", Name: saved.Email}, got.Target)
		assert.Equal(t, wantMetadata, got.Metadata)

		require.Len(t, store.events, 1)
		sent := store.events[0]
		wantSentMetadata := map[string]any{}
		for key, value := range wantMetadata {
			wantSentMetadata[key] = value
		}
		assert.Equal(t, audit.UserProspectCreatedEvent.String(), sent.Action)
		assert.Equal(t, saved.OrgID, sent.Data["org_id"])
		assert.Equal(t, map[string]any{"id": saved.ID, "type": "prospect", "name": saved.Email}, sent.Data["target"])
		assert.Equal(t, wantSentMetadata, sent.Data["metadata"])
	})

	t.Run("a prospect with a user and no org writes app.user.prospect.created, with an empty org_id", func(t *testing.T) {
		noOrg := saved
		noOrg.OrgID = ""
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(noOrg, nil).Once()

		_, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, noOrg)
		require.NoError(t, err)

		require.Len(t, store.logs, 1)
		assert.Equal(t, audit.UserProspectCreatedEvent.String(), store.logs[0].Action)
		assert.Equal(t, "", store.logs[0].OrgID)
		require.Len(t, store.events, 1)
		assert.Equal(t, audit.UserProspectCreatedEvent.String(), store.events[0].Action)
		sentMetadata, ok := store.events[0].Data["metadata"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, noOrg.UserID, sentMetadata["user_id"])
		assert.Equal(t, "", sentMetadata["org_id"])
	})

	t.Run("a prospect with no user writes app.prospect.created, with an empty user_id and org_id", func(t *testing.T) {
		guest := saved
		guest.UserID, guest.OrgID = "", ""
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(guest, nil).Once()

		_, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, guest)
		require.NoError(t, err)

		require.Len(t, store.logs, 1)
		assert.Equal(t, audit.ProspectCreatedEvent.String(), store.logs[0].Action)
		assert.Equal(t, "", store.logs[0].OrgID)
		require.Len(t, store.events, 1)
		assert.Equal(t, audit.ProspectCreatedEvent.String(), store.events[0].Action)
		sentMetadata, ok := store.events[0].Data["metadata"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "", sentMetadata["user_id"])
		assert.Equal(t, "", sentMetadata["org_id"])
	})

	t.Run("a request cancelled after the save still writes the event", func(t *testing.T) {
		base, store := contextWithAuditLogStore()
		ctx, cancel := context.WithCancel(base)
		cancel()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(saved, nil).Once()

		_, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, saved)
		require.NoError(t, err)
		assert.Len(t, store.logs, 1)
		assert.Len(t, store.events, 1)
	})

	t.Run("an audit log that cannot be written still returns the saved prospect", func(t *testing.T) {
		store := &auditLogStore{err: errors.New("audit store down")}
		ctx := audit.SetContextWithService(context.Background(), audit.NewService("frontier", store, store))
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(saved, nil).Once()

		got, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, saved)
		require.NoError(t, err)
		assert.Equal(t, saved, got)
		assert.Empty(t, store.events)
	})

	t.Run("a failed create writes nothing", func(t *testing.T) {
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, mock.Anything, time.Duration(0)).Return(prospect.Prospect{}, prospect.ErrEmailActivityAlreadyExists).Once()

		_, err := prospect.NewService(repository, prospect.Config{}).Create(ctx, saved)
		require.ErrorIs(t, err, prospect.ErrEmailActivityAlreadyExists)
		assert.Empty(t, store.logs)
		assert.Empty(t, store.events)
	})
}

func TestService_CreateUnlessRecent(t *testing.T) {
	window := 10 * time.Minute
	request := prospect.Prospect{
		Name:     "Test User",
		Email:    "Test@Example.com",
		Activity: "signup",
		Source:   "website",
		Status:   prospect.Subscribed,
		UserID:   "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30",
		OrgID:    "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90",
	}
	stored := request
	stored.Email = "test@example.com"

	t.Run("passes the configured window and a lowercase email to the repository", func(t *testing.T) {
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, stored, window).Return(stored, nil).Once()

		got, err := prospect.NewService(repository, prospect.Config{RepeatWindow: window}).CreateUnlessRecent(ctx, request)
		require.NoError(t, err)
		assert.Equal(t, stored, got)
		assert.Len(t, store.logs, 1)
	})

	t.Run("a recent repeat returns ErrRecentProspectExists and writes no event", func(t *testing.T) {
		ctx, store := contextWithAuditLogStore()
		repository := mockService(t)
		repository.EXPECT().Create(ctx, stored, window).Return(prospect.Prospect{}, prospect.ErrRecentProspectExists).Once()

		_, err := prospect.NewService(repository, prospect.Config{RepeatWindow: window}).CreateUnlessRecent(ctx, request)
		assert.ErrorIs(t, err, prospect.ErrRecentProspectExists)
		assert.Empty(t, store.logs)
	})
}

func TestService_List(t *testing.T) {
	ctx := context.Background()

	type args struct {
		ctx   context.Context
		query *rql.Query
	}
	testQuery := &rql.Query{}

	tests := []struct {
		name    string
		args    args
		want    prospect.ListProspects
		wantErr error
		setup   func() *prospect.Service
	}{
		{
			name: "return error if repository.List returns error",
			args: args{
				ctx:   ctx,
				query: testQuery,
			},
			wantErr: errSample,
			want:    prospect.ListProspects{},
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("List", ctx, testQuery).Return(prospect.ListProspects{}, errSample).Once()
				return service
			},
		},
		{
			name: "return list of prospects if repository.List returns success",
			args: args{
				ctx:   ctx,
				query: testQuery,
			},
			want: prospect.ListProspects{
				Prospects: []prospect.Prospect{
					{ID: "123", Name: "John Doe", Email: "john@example.com"},
					{ID: "456", Name: "Jane Doe", Email: "jane@example.com"}},
			},
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("List", ctx, testQuery).Return(prospect.ListProspects{
					Prospects: []prospect.Prospect{
						{ID: "123", Name: "John Doe", Email: "john@example.com"},
						{ID: "456", Name: "Jane Doe", Email: "jane@example.com"}},
				}, nil).Once()
				return service
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.List(tt.args.ctx, tt.args.query)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestService_Update(t *testing.T) {
	ctx := context.Background()
	testProspect := prospect.Prospect{
		ID:    "123",
		Name:  "John Doe",
		Email: "john@example.com",
	}

	type args struct {
		ctx      context.Context
		prospect prospect.Prospect
	}
	tests := []struct {
		name    string
		args    args
		want    prospect.Prospect
		wantErr error
		setup   func() *prospect.Service
	}{
		{
			name: "return error if repository.Update returns error",
			args: args{
				ctx:      ctx,
				prospect: testProspect,
			},
			want:    prospect.Prospect{},
			wantErr: errSample,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Update", ctx, testProspect).Return(prospect.Prospect{}, errSample).Once()
				return service
			},
		},
		{
			name: "return updated prospect if repository.Update returns success",
			args: args{
				ctx:      ctx,
				prospect: testProspect,
			},
			want:    testProspect,
			wantErr: nil,
			setup: func() *prospect.Service {
				repository := mockService(t)
				service := prospect.NewService(repository, prospect.Config{})

				repository.On("Update", ctx, testProspect).Return(testProspect, nil).Once()
				return service
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.Update(tt.args.ctx, tt.args.prospect)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}
