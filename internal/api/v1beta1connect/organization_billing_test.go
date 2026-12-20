package v1beta1connect

import (
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/core/aggregates/orgbilling"
	"github.com/raystack/frontier/internal/api/v1beta1connect/mocks"
	"github.com/raystack/frontier/internal/store/postgres"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestSearchOrganizations(t *testing.T) {
	tests := []struct {
		name      string
		searchErr error
		wantCode  connect.Code
		wantMsg   string
	}{
		{
			name:      "bad input from the store maps to invalid argument and keeps the reason",
			searchErr: fmt.Errorf("%w: value is not a valid uuid", postgres.ErrBadInput),
			wantCode:  connect.CodeInvalidArgument,
			wantMsg:   "value is not a valid uuid",
		},
		{
			name:      "any other store failure is internal",
			searchErr: fmt.Errorf("connection refused"),
			wantCode:  connect.CodeInternal,
		},
		{
			name: "a query the store accepts answers normally",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewOrgBillingService(t)
			svc.EXPECT().Search(mock.Anything, mock.Anything).Return(orgbilling.OrgBilling{}, tt.searchErr)
			handler := &ConnectHandler{orgBillingService: svc}

			resp, err := handler.SearchOrganizations(context.Background(),
				connect.NewRequest(&frontierv1beta1.SearchOrganizationsRequest{
					Query: &frontierv1beta1.RQLRequest{Limit: 10},
				}))

			if tt.wantCode == 0 {
				assert.NoError(t, err)
				assert.NotNil(t, resp)
				return
			}
			assert.Error(t, err)
			assert.Equal(t, tt.wantCode, connect.CodeOf(err))
			if tt.wantMsg != "" {
				assert.Contains(t, err.Error(), tt.wantMsg)
			}
		})
	}
}

func TestExportOrganizations(t *testing.T) {
	const rows = "Organization ID,Name\norg-1,acme\n"

	tests := []struct {
		name      string
		query     *frontierv1beta1.RQLExportRequest
		wantQuery *rql.Query
	}{
		{
			name:      "no query exports every organization",
			wantQuery: &rql.Query{Filters: []rql.Filter{}, Sort: []rql.Sort{}},
		},
		{
			name: "a filter, search and sort reach the service",
			query: &frontierv1beta1.RQLExportRequest{
				Filters: []*frontierv1beta1.RQLFilter{
					stringFilter("state", "eq", "enabled"),
					stringFilter("created_at", "gte", "2026-01-01T00:00:00Z"),
				},
				Search: "acme",
				Sort: []*frontierv1beta1.RQLSort{
					{Name: "plan_name", Order: "asc"},
					{Name: "created_at", Order: "desc"},
				},
			},
			wantQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "eq", Value: "enabled"},
					{Name: "created_at", Operator: "gte", Value: "2026-01-01T00:00:00Z"},
				},
				Search: "acme",
				Sort: []rql.Sort{
					{Name: "plan_name", Order: "asc"},
					{Name: "created_at", Order: "desc"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewOrgBillingService(t)
			svc.EXPECT().Export(mock.Anything, tt.wantQuery).Return([]byte(rows), "text/csv", nil)
			client := newExportTestClient(t, &ConnectHandler{orgBillingService: svc})

			stream, err := client.ExportOrganizations(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportOrganizationsRequest{Query: tt.query}))

			assert.Equal(t, rows, readExport(t, stream, err))
		})
	}
}

func TestExportOrganizationsErrors(t *testing.T) {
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
			exportErr: fmt.Errorf("%w: value is not a valid uuid", postgres.ErrBadInput),
			wantCode:  connect.CodeInvalidArgument,
			wantMsg:   "value is not a valid uuid",
		},
		{
			name:      "any other store failure is internal",
			exportErr: fmt.Errorf("connection refused"),
			wantCode:  connect.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewOrgBillingService(t)
			if tt.exportErr != nil {
				svc.EXPECT().Export(mock.Anything, mock.Anything).Return(nil, "", tt.exportErr)
			}
			handler := &ConnectHandler{orgBillingService: svc}

			err := handler.ExportOrganizations(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportOrganizationsRequest{Query: tt.query}), nil)

			assert.Equal(t, tt.wantCode, connect.CodeOf(err))
			if tt.wantMsg != "" {
				assert.Contains(t, err.Error(), tt.wantMsg)
			}
		})
	}
}
