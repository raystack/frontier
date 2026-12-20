package v1beta1connect

import (
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/internal/api/v1beta1connect/mocks"
	"github.com/raystack/frontier/internal/store/postgres"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestExportUsers(t *testing.T) {
	const rows = "User ID,Name\nuser-1,jane\n"

	tests := []struct {
		name      string
		query     *frontierv1beta1.RQLExportRequest
		wantQuery *rql.Query
	}{
		{
			name:      "no query exports every user",
			wantQuery: &rql.Query{Filters: []rql.Filter{}, Sort: []rql.Sort{}},
		},
		{
			name:      "a sort alone reaches the service",
			query:     &frontierv1beta1.RQLExportRequest{Sort: []*frontierv1beta1.RQLSort{{Name: "created_at", Order: "desc"}}},
			wantQuery: &rql.Query{Filters: []rql.Filter{}, Sort: []rql.Sort{{Name: "created_at", Order: "desc"}}},
		},
		{
			name: "a filter, search and sort reach the service",
			query: &frontierv1beta1.RQLExportRequest{
				Filters: []*frontierv1beta1.RQLFilter{
					stringFilter("state", "eq", "enabled"),
					stringFilter("email", "like", "acme"),
				},
				Search: "jane",
				Sort: []*frontierv1beta1.RQLSort{
					{Name: "display_name", Order: "asc"},
					{Name: "created_at", Order: "desc"},
				},
			},
			wantQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "eq", Value: "enabled"},
					{Name: "email", Operator: "like", Value: "acme"},
				},
				Search: "jane",
				Sort: []rql.Sort{
					{Name: "display_name", Order: "asc"},
					{Name: "created_at", Order: "desc"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewUserService(t)
			svc.EXPECT().Export(mock.Anything, tt.wantQuery).Return([]byte(rows), "text/csv", nil)
			client := newExportTestClient(t, &ConnectHandler{userService: svc})

			stream, err := client.ExportUsers(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportUsersRequest{Query: tt.query}))

			assert.Equal(t, rows, readExport(t, stream, err))
		})
	}
}

func TestExportUsersErrors(t *testing.T) {
	tests := []struct {
		name      string
		query     *frontierv1beta1.RQLExportRequest
		exportErr error
		wantCode  connect.Code
		wantMsg   string
	}{
		{
			name:     "a filter on an unknown field is invalid",
			query:    &frontierv1beta1.RQLExportRequest{Filters: []*frontierv1beta1.RQLFilter{stringFilter("unknown", "eq", "x")}},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name:     "a sort on an unknown field is invalid",
			query:    &frontierv1beta1.RQLExportRequest{Sort: []*frontierv1beta1.RQLSort{{Name: "unknown", Order: "asc"}}},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name:      "bad input from the store maps to invalid argument and keeps the reason",
			exportErr: fmt.Errorf("sorting not allowed on field 'avatar': %w", postgres.ErrBadInput),
			wantCode:  connect.CodeInvalidArgument,
			wantMsg:   "sorting not allowed on field 'avatar'",
		},
		{
			name:      "any other store failure is internal",
			exportErr: fmt.Errorf("connection refused"),
			wantCode:  connect.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewUserService(t)
			if tt.exportErr != nil {
				svc.EXPECT().Export(mock.Anything, mock.Anything).Return(nil, "", tt.exportErr)
			}
			handler := &ConnectHandler{userService: svc}

			err := handler.ExportUsers(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportUsersRequest{Query: tt.query}), nil)

			assert.Equal(t, tt.wantCode, connect.CodeOf(err))
			if tt.wantMsg != "" {
				assert.Contains(t, err.Error(), tt.wantMsg)
			}
		})
	}
}
