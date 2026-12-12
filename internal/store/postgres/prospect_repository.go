package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/pkg/db"
	"github.com/raystack/frontier/pkg/utils"
	"github.com/raystack/salt/rql"
)

var (
	rqlFilerSupportedColumns  = []string{"id", "name", "email", "phone", "activity", "status", "changed_at", "source", "verified", "user_id", "org_id", "created_at", "updated_at"}
	rqlSearchSupportedColumns = []string{"id", "name", "email", "phone", "activity", "status", "source", "verified"}
	rqlGroupSupportedColumns  = []string{"activity", "status", "source", "verified"}
)

func wrapBadInput(err error) error {
	return fmt.Errorf("%w: %s", prospect.ErrRepositoryBadInput, err.Error())
}

type ProspectBillingGroup struct {
	Name sql.NullString             `db:"name"`
	Data []ProspectBillingGroupData `db:"data"`
}

type ProspectBillingGroupData struct {
	Name  string `db:"values"`
	Count int    `db:"count"`
}

func (p ProspectBillingGroupData) toGroupData() utils.GroupData {
	return utils.GroupData{
		Name:  p.Name,
		Count: p.Count,
	}
}

type ProspectRepository struct {
	dbc *db.Client
}

func NewProspectRepository(dbc *db.Client) *ProspectRepository {
	return &ProspectRepository{
		dbc: dbc,
	}
}

// Create saves the prospect. A window of 0 turns off the repeat check. Two
// requests at once can both pass the check and both save a row (a TOCTOU race);
// this is accepted.
func (r ProspectRepository) Create(ctx context.Context, prspct prospect.Prospect, window time.Duration) (prospect.Prospect, error) {
	createQuery, params, err := insertQuery(prspct, window)
	if err != nil {
		return prospect.Prospect{}, err
	}

	var prospectModel Prospect
	if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "Create", func(ctx context.Context) error {
		return r.dbc.QueryRowxContext(ctx, createQuery, params...).StructScan(&prospectModel)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return prospect.Prospect{}, prospect.ErrRecentProspectExists
		case errors.Is(err, ErrDuplicateKey):
			return prospect.Prospect{}, prospect.ErrEmailActivityAlreadyExists
		case errors.Is(err, ErrInvalidTextRepresentation):
			return prospect.Prospect{}, prospect.ErrInvalidUUID
		default:
			return prospect.Prospect{}, err
		}
	}
	transformedProspect, err := prospectModel.transformToProspect()
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errParse, err)
	}
	return transformedProspect, nil
}

func insertQuery(prspct prospect.Prospect, window time.Duration) (string, []any, error) {
	marshaledMetadata, err := json.Marshal(prspct.Metadata)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errParse, err)
	}

	row := dialect.Select(
		goqu.V(prspct.Name),
		goqu.V(prspct.Email),
		goqu.V(prspct.Phone),
		goqu.V(prspct.Activity),
		goqu.Cast(goqu.V(string(prspct.Status)), "subscription_status"),
		goqu.V(prspct.Source),
		goqu.Cast(goqu.V(prspct.Verified), "BOOLEAN"),
		goqu.Cast(goqu.V(toNullString(prspct.UserID)), "UUID"),
		goqu.Cast(goqu.V(toNullString(prspct.OrgID)), "UUID"),
		goqu.Cast(goqu.V(string(marshaledMetadata)), "JSONB"),
	)
	if window > 0 {
		recent := dialect.From(TABLE_PROSPECTS).Select(goqu.L("1")).Where(
			goqu.Ex{"email": prspct.Email, "activity": prspct.Activity},
			goqu.C("created_at").Gt(goqu.L("NOW() - make_interval(secs => ?)", window.Seconds())),
		)
		row = row.Where(goqu.L("NOT EXISTS ?", recent))
	}

	query, params, err := dialect.Insert(TABLE_PROSPECTS).
		Cols("name", "email", "phone", "activity", "status", "source", "verified", "user_id", "org_id", "metadata").
		FromQuery(row).
		Returning(&Prospect{}).
		Prepared(true).
		ToSQL()
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errQuery, err)
	}
	return query, params, nil
}

func (r ProspectRepository) Get(ctx context.Context, id string) (prospect.Prospect, error) {
	stmt := dialect.From(TABLE_PROSPECTS).Where(goqu.Ex{"id": id})
	query, params, err := stmt.ToSQL()
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	var prospectModel Prospect
	if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "Get", func(ctx context.Context) error {
		return r.dbc.GetContext(ctx, &prospectModel, query, params...)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return prospect.Prospect{}, prospect.ErrNotExist
		case errors.Is(err, ErrInvalidTextRepresentation):
			return prospect.Prospect{}, prospect.ErrInvalidUUID
		default:
			return prospect.Prospect{}, err
		}
	}

	transformedProspect, err := prospectModel.transformToProspect()
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errParse, err)
	}
	return transformedProspect, nil
}

func (r ProspectRepository) List(ctx context.Context, rqlQuery *rql.Query) (prospect.ListProspects, error) {
	baseStmt := dialect.From(TABLE_PROSPECTS).Prepared(true)

	// apply filters
	baseStmt, err := utils.AddRQLFiltersInQuery(baseStmt, rqlQuery, rqlFilerSupportedColumns, prospect.Prospect{})
	if err != nil {
		return prospect.ListProspects{}, wrapBadInput(err)
	}

	// apply search
	baseStmt, err = utils.AddRQLSearchInQuery(baseStmt, rqlQuery, rqlSearchSupportedColumns)
	if err != nil {
		return prospect.ListProspects{}, wrapBadInput(err)
	}

	listStmt := baseStmt
	countStmt := baseStmt
	groupStmt := baseStmt

	// Get total row count
	countQuery, countParams, err := countStmt.Select(goqu.L("COUNT(*) as total")).ToSQL()
	if err != nil {
		return prospect.ListProspects{}, fmt.Errorf("%w: %w", errQuery, err)
	}
	var totalCount int64
	if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "Count", func(ctx context.Context) error {
		return r.dbc.GetContext(ctx, &totalCount, countQuery, countParams...)
	}); err != nil {
		if errors.Is(checkPostgresError(err), ErrInvalidTextRepresentation) {
			return prospect.ListProspects{}, wrapBadInput(err)
		}
		return prospect.ListProspects{}, err
	}

	// Get group by results
	var groupResults []ProspectBillingGroupData

	if len(rqlQuery.GroupBy) > 0 {
		groupStmt, err = utils.AddGroupInQuery(groupStmt, rqlQuery, rqlGroupSupportedColumns)
		if err != nil {
			return prospect.ListProspects{}, wrapBadInput(err)
		}

		query, params, err := groupStmt.ToSQL()
		if err != nil {
			return prospect.ListProspects{}, fmt.Errorf("%w: %w", errQuery, err)
		}

		if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "groupCount", func(ctx context.Context) error {
			return r.dbc.SelectContext(ctx, &groupResults, query, params...)
		}); err != nil {
			err = checkPostgresError(err)
			if errors.Is(err, sql.ErrNoRows) {
				return prospect.ListProspects{}, prospect.ErrNotExist
			}
			return prospect.ListProspects{}, err
		}
	}

	// List prospects with pagination and sorting
	listStmt, err = utils.AddRQLSortInQuery(listStmt, rqlQuery)
	if err != nil {
		return prospect.ListProspects{}, wrapBadInput(err)
	}
	listStmt, pagination := utils.AddRQLPaginationInQuery(listStmt, rqlQuery)

	query, params, err := listStmt.ToSQL()
	if err != nil {
		return prospect.ListProspects{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	var prospectModel []Prospect
	if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "List", func(ctx context.Context) error {
		return r.dbc.SelectContext(ctx, &prospectModel, query, params...)
	}); err != nil {
		err = checkPostgresError(err)
		if errors.Is(err, sql.ErrNoRows) {
			return prospect.ListProspects{}, prospect.ErrNotExist
		}
		return prospect.ListProspects{}, err
	}

	page := utils.Page{
		Limit:      pagination.Limit,
		Offset:     pagination.Offset,
		TotalCount: totalCount,
	}

	var transformedProspects []prospect.Prospect
	for _, p := range prospectModel {
		transformedProspect, err := p.transformToProspect()
		if err != nil {
			return prospect.ListProspects{}, fmt.Errorf("%w: %w", errParse, err)
		}
		transformedProspects = append(transformedProspects, transformedProspect)
	}

	groupData := make([]utils.GroupData, len(groupResults))
	for i, result := range groupResults {
		groupData[i] = result.toGroupData()
	}

	return prospect.ListProspects{
		Prospects: transformedProspects,
		Group: &utils.Group{
			Name: strings.Join(rqlQuery.GroupBy, ","),
			Data: groupData,
		},
		Page: page,
	}, nil
}

func (r ProspectRepository) Update(ctx context.Context, prspct prospect.Prospect) (prospect.Prospect, error) {
	marshaledMetadata, err := json.Marshal(prspct.Metadata)
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errParse, err)
	}

	updateRow := goqu.Record{
		"name":     prspct.Name,
		"email":    prspct.Email, // todo check if we can update email (maybe not after validation?)
		"phone":    prspct.Phone,
		"activity": prspct.Activity,
		"status":   string(prspct.Status),
		"source":   prspct.Source,
		"verified": prspct.Verified,
		"metadata": marshaledMetadata,
	}
	updateQuery, params, err := dialect.Update(TABLE_PROSPECTS).
		Set(updateRow).
		Where(goqu.Ex{"id": prspct.ID}).
		Returning(&Prospect{}).
		ToSQL()
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	var prospectModel Prospect
	if err = r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "Update",
		func(ctx context.Context) error {
			return r.dbc.QueryRowxContext(ctx, updateQuery, params...).StructScan(&prospectModel)
		}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return prospect.Prospect{}, prospect.ErrNotExist
		case errors.Is(err, ErrDuplicateKey):
			return prospect.Prospect{}, prospect.ErrEmailActivityAlreadyExists
		case errors.Is(err, ErrInvalidTextRepresentation):
			return prospect.Prospect{}, prospect.ErrInvalidUUID
		default:
			return prospect.Prospect{}, err
		}
	}
	transformedProspect, err := prospectModel.transformToProspect()
	if err != nil {
		return prospect.Prospect{}, fmt.Errorf("%w: %w", errParse, err)
	}
	return transformedProspect, nil
}

func (r ProspectRepository) Delete(ctx context.Context, id string) error {
	query, params, err := dialect.Delete(TABLE_PROSPECTS).Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return fmt.Errorf("%w: %w", errQuery, err)
	}
	return r.dbc.WithTimeout(ctx, TABLE_PROSPECTS, "Delete", func(ctx context.Context) error {
		_, err := r.dbc.ExecContext(ctx, query, params...)
		if err != nil {
			err = checkPostgresError(err)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return prospect.ErrNotExist
			case errors.Is(err, ErrInvalidTextRepresentation):
				return prospect.ErrInvalidUUID
			default:
				return err
			}
		}
		return nil
	})
}
