package v1beta1connect

import (
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/billing/invoice"
	"github.com/raystack/frontier/internal/api/v1beta1connect/mocks"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestExportInvoices(t *testing.T) {
	const rows = "Invoice ID,Amount\ninv-1,12.00\n"

	tests := []struct {
		name      string
		query     *frontierv1beta1.RQLExportRequest
		wantQuery *rql.Query
	}{
		{
			name:      "no query exports every invoice",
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
					stringFilter("state", "eq", "paid"),
					stringFilter("created_at", "gte", "2026-01-01T00:00:00Z"),
					{Name: "amount", Operator: "gte", Value: &frontierv1beta1.RQLFilter_NumberValue{NumberValue: 1000}},
				},
				Search: "acme",
				Sort: []*frontierv1beta1.RQLSort{
					{Name: "amount", Order: "desc"},
					{Name: "created_at", Order: "asc"},
				},
			},
			wantQuery: &rql.Query{
				Filters: []rql.Filter{
					{Name: "state", Operator: "eq", Value: "paid"},
					{Name: "created_at", Operator: "gte", Value: "2026-01-01T00:00:00Z"},
					{Name: "amount", Operator: "gte", Value: float32(1000)},
				},
				Search: "acme",
				Sort: []rql.Sort{
					{Name: "amount", Order: "desc"},
					{Name: "created_at", Order: "asc"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewInvoiceService(t)
			svc.EXPECT().ExportInvoices(mock.Anything, tt.wantQuery).Return([]byte(rows), "text/csv", nil)
			client := newExportTestClient(t, &ConnectHandler{invoiceService: svc})

			stream, err := client.ExportInvoices(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportInvoicesRequest{Query: tt.query}))

			assert.Equal(t, rows, readExport(t, stream, err))
		})
	}
}

func TestExportInvoicesErrors(t *testing.T) {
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
			exportErr: fmt.Errorf("%w: value is not a valid uuid", invoice.ErrBadInput),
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
			svc := mocks.NewInvoiceService(t)
			if tt.exportErr != nil {
				svc.EXPECT().ExportInvoices(mock.Anything, mock.Anything).Return(nil, "", tt.exportErr)
			}
			handler := &ConnectHandler{invoiceService: svc}

			err := handler.ExportInvoices(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportInvoicesRequest{Query: tt.query}), nil)

			assert.Equal(t, tt.wantCode, connect.CodeOf(err))
			if tt.wantMsg != "" {
				assert.Contains(t, err.Error(), tt.wantMsg)
			}
		})
	}
}
