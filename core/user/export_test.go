package user_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/raystack/frontier/core/user"
	"github.com/raystack/frontier/core/user/mocks"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestService_Export(t *testing.T) {
	const headers = "User ID,Name,Title,Email,State,Joined At\n"

	t.Run("searches with the given query and writes one row per user", func(t *testing.T) {
		query := &rql.Query{Search: "jane", Sort: []rql.Sort{{Name: "created_at", Order: "desc"}}}
		repo := mocks.NewRepository(t)
		repo.EXPECT().Search(context.Background(), query).Return(user.SearchUserResponse{Users: []user.User{
			{ID: "user-1", Name: "jane", Title: "Jane Doe", Email: "jane@acme.org", State: user.Enabled, CreatedAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)},
		}}, nil)

		data, contentType, err := user.NewService(repo, nil, nil, nil).Export(context.Background(), query)

		require.NoError(t, err)
		assert.Equal(t, user.CSVContentType, contentType)
		assert.Equal(t, headers+"user-1,jane,Jane Doe,jane@acme.org,enabled,2026-12-01T10:30:00Z\n", string(data))
	})

	t.Run("no matching users gives the headers only", func(t *testing.T) {
		repo := mocks.NewRepository(t)
		repo.EXPECT().Search(context.Background(), &rql.Query{Search: "nobody"}).Return(user.SearchUserResponse{}, nil)

		data, _, err := user.NewService(repo, nil, nil, nil).Export(context.Background(), &rql.Query{Search: "nobody"})

		require.NoError(t, err)
		assert.Equal(t, headers, string(data))
	})

	t.Run("a search failure is returned", func(t *testing.T) {
		repoErr := errors.New("connection refused")
		repo := mocks.NewRepository(t)
		repo.EXPECT().Search(context.Background(), &rql.Query{}).Return(user.SearchUserResponse{}, repoErr)

		_, _, err := user.NewService(repo, nil, nil, nil).Export(context.Background(), &rql.Query{})

		assert.ErrorIs(t, err, repoErr)
	})
}
