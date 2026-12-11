package v1beta1connect

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/internal/api/v1beta1connect/mocks"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/frontier/pkg/utils"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestHandler_CreateProspectPublic(t *testing.T) {
	now := time.Now()
	args := connect.NewRequest(&frontierv1beta1.CreateProspectPublicRequest{
		Email:    "test@example.com",
		Activity: "newsletter",
		Metadata: nil,
	})
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.CreateProspectPublicRequest]
		want  *connect.Response[frontierv1beta1.CreateProspectPublicResponse]
		err   error
	}{
		{
			title: "should return internal error in if prospect service return some error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{}, errors.New("some error"))
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectPublicRequest{
				Email:    "test@example.com",
				Activity: "newsletter",
				Metadata: nil,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInternal, fmt.Errorf("CreateProspectPublic: email=%s activity=%s source=%s: %w", "test@example.com", "newsletter", "", errors.New("some error"))),
		},
		{
			title: "should return bad schema error if meta schema service gives error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(errors.New("grpcBadBodyMetaSchemaError"))
				return ctx
			},
			req:  args,
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError),
		},
		{
			title: "should return bad request error if there is no email in request",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectPublicRequest{
				Email:    "",
				Activity: "newsletter",
				Metadata: nil,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail),
		},
		{
			title: "should ignore error if prospect service returns conflict",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{}, nil)
				return ctx
			},
			req:  args,
			want: connect.NewResponse(&frontierv1beta1.CreateProspectPublicResponse{}),
			err:  nil,
		},
		{
			title: "should return success if prospect service return nil error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{
					ID:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    prospect.Subscribed,
					Metadata:  metadata.Metadata{"medium": "test"},
					Source:    "test",
					CreatedAt: now,
					UpdatedAt: now,
					ChangedAt: now,
				}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectPublicRequest{
				Email:    "test@example.com",
				Activity: "newsletter",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"medium": structpb.NewStringValue("test"),
					},
				},
			}),
			want: connect.NewResponse(&frontierv1beta1.CreateProspectPublicResponse{}),
			err:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)
			ctx := context.TODO()
			if tt.setup != nil {
				ctx = tt.setup(context.Background(), mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.CreateProspectPublic(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestHandler_CreateProspect(t *testing.T) {
	now := time.Now()
	fixedTime := timestamppb.New(now)
	args := connect.NewRequest(&frontierv1beta1.CreateProspectRequest{
		Email:    "test@example.com",
		Activity: "newsletter",
		Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
		Metadata: nil,
	})
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.CreateProspectRequest]
		want  *connect.Response[frontierv1beta1.CreateProspectResponse]
		err   error
	}{
		{
			title: "should return internal error in if prospect service return some error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{}, errors.New("some error"))
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectRequest{
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
				Metadata: nil,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInternal, fmt.Errorf("CreateProspect: email=%s activity=%s status=%s source=%s: %w", "test@example.com", "newsletter", "STATUS_SUBSCRIBED", "", errors.New("some error"))),
		},
		{
			title: "should return bad schema error if meta schema service gives error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(errors.New("grpcBadBodyMetaSchemaError"))
				return ctx
			},
			req:  args,
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError),
		},
		{
			title: "should return bad request error if there is no email in request",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{
					Email:    "",
					Activity: "newsletter",
					Status:   prospect.Status(frontierv1beta1.Prospect_STATUS_SUBSCRIBED),
					Metadata: nil}, prospect.ErrInvalidEmail)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectRequest{
				Email:    "",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
				Metadata: nil,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail),
		},
		{
			title: "should return already exist error if prospect service return error conflict",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{}, prospect.ErrEmailActivityAlreadyExists)
				return ctx
			},
			req:  args,
			want: nil,
			err:  connect.NewError(connect.CodeAlreadyExists, ErrConflictRequest),
		},
		{
			title: "should return success if prospect service return nil error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ms.On("Validate", mock.AnythingOfType("metadata.Metadata"), prospectMetaSchema).Return(nil)
				ps.On("Create", mock.Anything, mock.Anything).Return(prospect.Prospect{
					ID:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    prospect.Subscribed,
					Metadata:  metadata.Metadata{"medium": "test"},
					Source:    "test",
					CreatedAt: now,
					UpdatedAt: now,
					ChangedAt: now,
				}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.CreateProspectRequest{
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"medium": structpb.NewStringValue("test"),
					},
				},
			}),
			want: connect.NewResponse(&frontierv1beta1.CreateProspectResponse{
				Prospect: &frontierv1beta1.Prospect{
					Id:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
					ChangedAt: fixedTime,
					Metadata: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"medium": structpb.NewStringValue("test"),
						}},
					Source:    "test",
					CreatedAt: fixedTime,
					UpdatedAt: fixedTime,
				},
			}),
			err: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)
			ctx := context.TODO()
			if tt.setup != nil {
				ctx = tt.setup(context.Background(), mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.CreateProspect(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestHandler_ListProspects(t *testing.T) {
	const (
		filterUserID = "8f1c2a77-3b0e-4c55-9a7e-2f4b6d1c9e30"
		filterOrgID  = "3f2b9c1e-7a4d-4e8b-9f10-2c5d6e7f8a90"
	)
	now := time.Now()
	fixedTime := timestamppb.New(now)
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.ListProspectsRequest]
		want  *connect.Response[frontierv1beta1.ListProspectsResponse]
		err   error
	}{
		{
			title: "should return internal error in if prospect service return some error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.Anything).Return(prospect.ListProspects{Prospects: nil,
					Page: utils.Page{}, Group: nil}, errors.New("some error"))
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.ListProspectsRequest{}),
			want: nil,
			err:  connect.NewError(connect.CodeInternal, fmt.Errorf("ListProspects: %w", errors.New("some error"))),
		},
		{
			title: "should return invalid argument error for bad input",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.Anything).Return(prospect.ListProspects{}, prospect.ErrRepositoryBadInput)
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.ListProspectsRequest{}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, prospect.ErrRepositoryBadInput),
		},
		{
			title: "should return not found error if prospect not found",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.Anything).Return(prospect.ListProspects{}, prospect.ErrNotExist)
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.ListProspectsRequest{}),
			want: nil,
			err:  connect.NewError(connect.CodeNotFound, prospect.ErrNotExist),
		},
		{
			title: "should pass the user_id and org_id filters to the service",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.MatchedBy(func(q *rql.Query) bool {
					return len(q.Filters) == 2 &&
						q.Filters[0].Name == "user_id" && q.Filters[0].Operator == "eq" && q.Filters[0].Value == filterUserID &&
						q.Filters[1].Name == "org_id" && q.Filters[1].Operator == "in" && q.Filters[1].Value == filterOrgID
				})).Return(prospect.ListProspects{Group: &utils.Group{}}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.ListProspectsRequest{
				Query: &frontierv1beta1.RQLRequest{Filters: []*frontierv1beta1.RQLFilter{
					{Name: "user_id", Operator: "eq", Value: &frontierv1beta1.RQLFilter_StringValue{StringValue: filterUserID}},
					{Name: "org_id", Operator: "in", Value: &frontierv1beta1.RQLFilter_StringValue{StringValue: filterOrgID}},
				}},
			}),
			want: connect.NewResponse(&frontierv1beta1.ListProspectsResponse{
				Pagination: &frontierv1beta1.RQLQueryPaginationResponse{},
			}),
			err: nil,
		},
		{
			title: "should pass the user_id and org_id sorts to the service",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.MatchedBy(func(q *rql.Query) bool {
					return len(q.Sort) == 2 &&
						q.Sort[0] == rql.Sort{Name: "user_id", Order: "asc"} &&
						q.Sort[1] == rql.Sort{Name: "org_id", Order: "desc"}
				})).Return(prospect.ListProspects{Group: &utils.Group{}}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.ListProspectsRequest{
				Query: &frontierv1beta1.RQLRequest{Sort: []*frontierv1beta1.RQLSort{
					{Name: "user_id", Order: "asc"},
					{Name: "org_id", Order: "desc"},
				}},
			}),
			want: connect.NewResponse(&frontierv1beta1.ListProspectsResponse{
				Pagination: &frontierv1beta1.RQLQueryPaginationResponse{},
			}),
			err: nil,
		},
		{
			title: "should return success if prospect service return nil error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("List", mock.Anything, mock.Anything).
					Return(prospect.ListProspects{
						Prospects: []prospect.Prospect{
							{
								ID:        "id-1",
								Email:     "test@example.com",
								Activity:  "newsletter",
								Status:    prospect.Subscribed,
								ChangedAt: now,
								Name:      "",
								Phone:     "",
								Source:    "test",
								Verified:  true,
								CreatedAt: now,
								UpdatedAt: now,
								Metadata:  metadata.Metadata{},
							},
						},
						Page: utils.Page{
							Limit:      1,
							Offset:     0,
							TotalCount: 1,
						},
						Group: &utils.Group{
							Name: "",
							Data: []utils.GroupData{},
						}}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.ListProspectsRequest{
				Query: nil,
			}),
			want: connect.NewResponse(&frontierv1beta1.ListProspectsResponse{
				Prospects: []*frontierv1beta1.Prospect{
					{
						Id:        "id-1",
						Email:     "test@example.com",
						Activity:  "newsletter",
						Status:    frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
						ChangedAt: fixedTime,
						Name:      "",
						Phone:     "",
						Source:    "test",
						Verified:  true,
						CreatedAt: fixedTime,
						UpdatedAt: fixedTime,
						Metadata:  &structpb.Struct{Fields: map[string]*structpb.Value{}},
					},
				},
				Pagination: &frontierv1beta1.RQLQueryPaginationResponse{
					Offset:     0,
					Limit:      1,
					TotalCount: 1,
				},
				Group: nil,
			}),
			err: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)
			ctx := context.TODO()
			if tt.setup != nil {
				ctx = tt.setup(context.Background(), mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.ListProspects(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestHandler_GetProspect(t *testing.T) {
	now := time.Now()
	fixedTime := timestamppb.New(now)
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.GetProspectRequest]
		want  *connect.Response[frontierv1beta1.GetProspectResponse]
		err   error
	}{
		{
			title: "should return bad request error in if prospect ID is null",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.GetProspectRequest{}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired),
		},
		{
			title: "should return success if service returns nil error",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("Get", mock.Anything, "id-1").Return(prospect.Prospect{
					ID:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    prospect.Subscribed,
					ChangedAt: now,
					Name:      "",
					Phone:     "",
					Source:    "test",
					Verified:  true,
					CreatedAt: now,
					UpdatedAt: now,
					Metadata:  metadata.Metadata{},
				}, nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.GetProspectRequest{
				Id: "id-1",
			}),
			want: connect.NewResponse(&frontierv1beta1.GetProspectResponse{
				Prospect: &frontierv1beta1.Prospect{
					Id:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
					ChangedAt: fixedTime,
					Name:      "",
					Phone:     "",
					Source:    "test",
					Verified:  true,
					CreatedAt: fixedTime,
					UpdatedAt: fixedTime,
					Metadata:  &structpb.Struct{Fields: map[string]*structpb.Value{}},
				},
			}),
			err: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)

			ctx := context.TODO()
			if tt.setup != nil {
				ctx = tt.setup(context.Background(), mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.GetProspect(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestHandler_UpdateProspect(t *testing.T) {
	now := time.Now()
	fixedTime := timestamppb.New(now)
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.UpdateProspectRequest]
		want  *connect.Response[frontierv1beta1.UpdateProspectResponse]
		err   error
	}{
		{
			title: "should return error if prospect ID is empty",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "",
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired),
		},
		{
			title: "should return error if email is invalid",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "id-1",
				Email:    "invalid-email",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail),
		},
		{
			title: "should return error if activity is empty",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "id-1",
				Email:    "test@example.com",
				Activity: "",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrActivityRequired),
		},
		{
			title: "should return error if status is unspecified",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "id-1",
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_UNSPECIFIED,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrStatusRequired),
		},
		{
			title: "should return success if update is successful",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("Update", mock.Anything, mock.AnythingOfType("prospect.Prospect")).Return(prospect.Prospect{
					ID:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    prospect.Subscribed,
					ChangedAt: now,
					Name:      "Test User",
					Phone:     "",
					Source:    "test",
					Verified:  true,
					CreatedAt: now,
					UpdatedAt: now,
					Metadata:  metadata.Metadata{},
				}, nil)
				ms.On("Validate", mock.Anything, prospectMetaSchema).Return(nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "id-1",
				Email:    "test@example.com",
				Name:     "Test User",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
				Verified: true,
				Source:   "test",
			}),
			want: connect.NewResponse(&frontierv1beta1.UpdateProspectResponse{
				Prospect: &frontierv1beta1.Prospect{
					Id:        "id-1",
					Email:     "test@example.com",
					Activity:  "newsletter",
					Status:    frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
					ChangedAt: fixedTime,
					Name:      "Test User",
					Phone:     "",
					Source:    "test",
					Verified:  true,
					CreatedAt: fixedTime,
					UpdatedAt: fixedTime,
					Metadata:  &structpb.Struct{Fields: map[string]*structpb.Value{}},
				},
			}),
			err: nil,
		},
		{
			title: "should return not found error if prospect doesn't exist",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("Update", mock.Anything, mock.AnythingOfType("prospect.Prospect")).Return(prospect.Prospect{}, prospect.ErrNotExist)
				ms.On("Validate", mock.Anything, prospectMetaSchema).Return(nil)
				return ctx
			},
			req: connect.NewRequest(&frontierv1beta1.UpdateProspectRequest{
				Id:       "non-existent",
				Email:    "test@example.com",
				Activity: "newsletter",
				Status:   frontierv1beta1.Prospect_STATUS_SUBSCRIBED,
			}),
			want: nil,
			err:  connect.NewError(connect.CodeNotFound, ErrProspectNotFound),
		},
	}

	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)
			ctx := context.Background()

			if tt.setup != nil {
				ctx = tt.setup(ctx, mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.UpdateProspect(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestHandler_DeleteProspect(t *testing.T) {
	tests := []struct {
		title string
		setup func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context
		req   *connect.Request[frontierv1beta1.DeleteProspectRequest]
		want  *connect.Response[frontierv1beta1.DeleteProspectResponse]
		err   error
	}{
		{
			title: "should return error if prospect ID is empty",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.DeleteProspectRequest{Id: ""}),
			want: nil,
			err:  connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired),
		},
		{
			title: "should return success if delete is successful",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("Delete", mock.Anything, "id-1").Return(nil)
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.DeleteProspectRequest{Id: "id-1"}),
			want: connect.NewResponse(&frontierv1beta1.DeleteProspectResponse{}),
			err:  nil,
		},
		{
			title: "should return not found error if prospect doesn't exist",
			setup: func(ctx context.Context, ps *mocks.ProspectService, ms *mocks.MetaSchemaService) context.Context {
				ps.On("Delete", mock.Anything, "non-existent").Return(prospect.ErrNotExist)
				return ctx
			},
			req:  connect.NewRequest(&frontierv1beta1.DeleteProspectRequest{Id: "non-existent"}),
			want: nil,
			err:  connect.NewError(connect.CodeNotFound, ErrProspectNotFound),
		},
	}

	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			mockProspectSrv := new(mocks.ProspectService)
			mockMetaSchemaSvc := new(mocks.MetaSchemaService)
			ctx := context.Background()

			if tt.setup != nil {
				ctx = tt.setup(ctx, mockProspectSrv, mockMetaSchemaSvc)
			}
			mockDep := ConnectHandler{prospectService: mockProspectSrv, metaSchemaService: mockMetaSchemaSvc}
			resp, err := mockDep.DeleteProspect(ctx, tt.req)
			assert.EqualValues(t, resp, tt.want)
			assert.Equal(t, tt.err, err)
		})
	}
}
