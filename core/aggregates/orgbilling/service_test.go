package orgbilling

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/raystack/frontier/core/organization"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRepository struct {
	result OrgBilling
	err    error
	query  *rql.Query
}

func (r *fakeRepository) Search(_ context.Context, query *rql.Query) (OrgBilling, error) {
	r.query = query
	return r.result, r.err
}

func TestService_Export(t *testing.T) {
	headers := strings.Join(CSVExport{}.GetHeaders(), ",") + "\n"

	t.Run("searches with the given query and writes one row per organization", func(t *testing.T) {
		createdAt := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
		repo := &fakeRepository{result: OrgBilling{Organizations: []AggregatedOrganization{
			{ID: "org-1", Name: "acme", Title: "Acme", State: organization.Enabled, CreatedAt: createdAt, UpdatedAt: createdAt, SubscriptionCycleEndAt: createdAt},
		}}}
		query := &rql.Query{Search: "acme"}

		data, contentType, err := NewService(repo).Export(context.Background(), query)

		require.NoError(t, err)
		assert.Equal(t, CSVContentType, contentType)
		assert.Same(t, query, repo.query)
		assert.Equal(t, headers+"org-1,acme,Acme,,,,,enabled,2026-12-01T10:30:00Z,2026-12-01T10:30:00Z,2026-12-01T10:30:00Z,,\n", string(data))
	})

	t.Run("no matching organizations gives the headers only", func(t *testing.T) {
		data, _, err := NewService(&fakeRepository{}).Export(context.Background(), &rql.Query{Search: "nothing"})

		require.NoError(t, err)
		assert.Equal(t, headers, string(data))
	})

	t.Run("a search failure is returned", func(t *testing.T) {
		repoErr := errors.New("connection refused")

		_, _, err := NewService(&fakeRepository{err: repoErr}).Export(context.Background(), &rql.Query{})

		assert.ErrorIs(t, err, repoErr)
	})
}
