package postgres_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/raystack/frontier/core/metaschema"
	"github.com/raystack/frontier/internal/store/postgres"
	"github.com/raystack/frontier/pkg/db"
	"github.com/stretchr/testify/suite"
)

type MetaSchemaRepositoryTestSuite struct {
	suite.Suite
	ctx        context.Context
	client     *db.Client
	repository *postgres.MetaSchemaRepository
}

func (s *MetaSchemaRepositoryTestSuite) SetupSuite() {
	var err error

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s.client, err = newTestClient()
	if err != nil {
		s.T().Fatal(err)
	}

	s.ctx = context.TODO()
	s.repository = postgres.NewMetaSchemaRepository(logger, s.client)
}

func (s *MetaSchemaRepositoryTestSuite) TearDownSuite() {
	if err := closeTestClient(s.client); err != nil {
		s.T().Fatal(err)
	}
}

func (s *MetaSchemaRepositoryTestSuite) TearDownTest() {
	if err := s.cleanup(); err != nil {
		s.T().Fatal(err)
	}
}

func (s *MetaSchemaRepositoryTestSuite) cleanup() error {
	queries := []string{
		fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", postgres.TABLE_METASCHEMA),
	}
	return execQueries(context.TODO(), s.client, queries)
}

func (s *MetaSchemaRepositoryTestSuite) TestCreateReturnsConflictForATakenName() {
	_, err := s.repository.Create(s.ctx, metaschema.MetaSchema{Name: "app/test", Schema: `{"type":"object"}`})
	s.Require().NoError(err)

	_, err = s.repository.Create(s.ctx, metaschema.MetaSchema{Name: "app/test", Schema: `{"type":"object"}`})
	s.Assert().ErrorIs(err, metaschema.ErrConflict)
}

func (s *MetaSchemaRepositoryTestSuite) TestCreateKeepsOtherErrors() {
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()

	_, err := s.repository.Create(ctx, metaschema.MetaSchema{Name: "app/test", Schema: `{"type":"object"}`})
	s.Assert().ErrorIs(err, context.Canceled)
	s.Assert().NotErrorIs(err, metaschema.ErrConflict)
}

func (s *MetaSchemaRepositoryTestSuite) TestCreateDoesNotChangeErrDuplicateKey() {
	before := postgres.ErrDuplicateKey
	_, err := s.repository.Create(s.ctx, metaschema.MetaSchema{Name: "app/test", Schema: `{"type":"object"}`})
	s.Require().NoError(err)

	_, err = s.repository.Create(s.ctx, metaschema.MetaSchema{Name: "app/test", Schema: `{"type":"object"}`})
	s.Require().Error(err)
	s.Assert().Same(before, postgres.ErrDuplicateKey)
}

func (s *MetaSchemaRepositoryTestSuite) TestMigrateDefaultsCanRunTwice() {
	s.Require().NoError(s.repository.MigrateDefaults(s.ctx))
	s.Assert().NoError(s.repository.MigrateDefaults(s.ctx))
}

func (s *MetaSchemaRepositoryTestSuite) TestMigrateDefaultsReturnsOtherErrors() {
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()

	s.Assert().ErrorIs(s.repository.MigrateDefaults(ctx), context.Canceled)
}

func TestMetaSchemaRepository(t *testing.T) {
	suite.Run(t, new(MetaSchemaRepositoryTestSuite))
}
