package invoice

import (
	"context"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type searchInvoiceRepository struct {
	Repository
	invoices []InvoiceWithOrganization
	err      error
	query    *rql.Query
}

func (r *searchInvoiceRepository) Search(_ context.Context, query *rql.Query) ([]InvoiceWithOrganization, error) {
	r.query = query
	return r.invoices, r.err
}

func TestService_ExportInvoices(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)

	t.Run("writes the headers and one row per invoice, with the amount in major units", func(t *testing.T) {
		repo := &searchInvoiceRepository{invoices: []InvoiceWithOrganization{
			{ID: "inv-1", Amount: 123456, Currency: "usd", State: PaidState, InvoiceLink: "https://pay/1", CreatedAt: createdAt, OrgID: "org-1", OrgName: "acme", OrgTitle: "Acme, Inc."},
			{ID: "inv-2", Amount: 500, Currency: "jpy", State: OpenState, CreatedAt: createdAt, OrgID: "org-2", OrgName: "globex", OrgTitle: "Globex"},
		}}
		query := &rql.Query{Filters: []rql.Filter{{Name: "state", Operator: "eq", Value: "paid"}}, Search: "acme"}

		data, contentType, err := (&Service{repository: repo}).ExportInvoices(context.Background(), query)

		require.NoError(t, err)
		assert.Equal(t, "text/csv", contentType)
		assert.Same(t, query, repo.query)
		records, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
		require.NoError(t, err)
		assert.Equal(t, [][]string{
			csvHeaders,
			{"inv-1", "org-1", "acme", "Acme, Inc.", "1234.56", "usd", "paid", "https://pay/1", "2026-12-01T10:30:00Z"},
			{"inv-2", "org-2", "globex", "Globex", "500", "jpy", "open", "", "2026-12-01T10:30:00Z"},
		}, records)
	})

	t.Run("no matching invoices gives the headers only", func(t *testing.T) {
		data, _, err := (&Service{repository: &searchInvoiceRepository{}}).ExportInvoices(context.Background(), &rql.Query{})

		require.NoError(t, err)
		assert.Equal(t, strings.Join(csvHeaders, ",")+"\n", string(data))
	})

	t.Run("a search failure is returned", func(t *testing.T) {
		repoErr := errors.New("connection refused")

		_, _, err := (&Service{repository: &searchInvoiceRepository{err: repoErr}}).ExportInvoices(context.Background(), &rql.Query{})

		assert.ErrorIs(t, err, repoErr)
	})
}
