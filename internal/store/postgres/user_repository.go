package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/raystack/frontier/pkg/utils"
	"github.com/raystack/salt/rql"

	"github.com/pkg/errors"

	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/raystack/frontier/core/consent"
	"github.com/raystack/frontier/core/user"
	"github.com/raystack/frontier/internal/bootstrap/schema"
	"github.com/raystack/frontier/pkg/auditrecord"
	"github.com/raystack/frontier/pkg/db"
	"github.com/raystack/frontier/pkg/metadata"
)

type UserRepository struct {
	dbc         *db.Client
	consentRepo *UserConsentRepository
}

func NewUserRepository(dbc *db.Client) *UserRepository {
	return &UserRepository{
		dbc:         dbc,
		consentRepo: NewUserConsentRepository(dbc),
	}
}

var notDisabledUserExp = goqu.Or(
	goqu.Ex{
		"state": nil,
	},
	goqu.Ex{
		"state": goqu.Op{"neq": user.Disabled},
	},
)

func (r UserRepository) GetByID(ctx context.Context, id string) (user.User, error) {
	if strings.TrimSpace(id) == "" {
		return user.User{}, user.ErrInvalidID
	}

	var fetchedUser User
	userQuery, params, err := fromLive(TABLE_USERS).
		Where(goqu.Ex{
			"id": id,
		}).Where(notDisabledUserExp).ToSQL()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "GetByID", func(ctx context.Context) error {
		return r.dbc.GetContext(ctx, &fetchedUser, userQuery, params...)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, ErrDuplicateKey):
			return user.User{}, user.ErrConflict
		case errors.Is(err, sql.ErrNoRows):
			return user.User{}, user.ErrNotExist
		case errors.Is(err, ErrInvalidTextRepresentation):
			return user.User{}, user.ErrInvalidUUID
		default:
			return user.User{}, err
		}
	}

	transformedUser, err := fetchedUser.transformToUser()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errParse, err)
	}

	return transformedUser, nil
}

func (r UserRepository) GetByName(ctx context.Context, name string) (user.User, error) {
	if strings.TrimSpace(name) == "" {
		return user.User{}, user.ErrMissingName
	}

	var fetchedUser User
	query, params, err := fromLive(TABLE_USERS).
		Where(goqu.Ex{
			"name": strings.ToLower(name),
		}).ToSQL()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "GetByName", func(ctx context.Context) error {
		return r.dbc.GetContext(ctx, &fetchedUser, query, params...)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return user.User{}, user.ErrNotExist
		default:
			return user.User{}, err
		}
	}

	transformedUser, err := fetchedUser.transformToUser()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errParse, err)
	}

	return transformedUser, nil
}

// buildUserInsertQuery is shared by both create paths so they cannot drift.
func buildUserInsertQuery(usr user.User) (string, []any, error) {
	insertRow := goqu.Record{
		"name":       strings.ToLower(usr.Name),
		"email":      strings.ToLower(usr.Email),
		"title":      usr.Title,
		"avatar":     usr.Avatar,
		"created_at": goqu.L("now()"),
		"updated_at": goqu.L("now()"),
	}
	if usr.Metadata != nil {
		marshaledMetadata, err := json.Marshal(usr.Metadata)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %w", errParse, err)
		}
		insertRow["metadata"] = marshaledMetadata
	}
	if usr.State != "" {
		insertRow["state"] = usr.State
	}
	return dialect.Insert(TABLE_USERS).Rows(insertRow).Returning(&User{}).ToSQL()
}

// CreateWithConsent writes both rows in one transaction, so a user without a
// consent record is impossible.
func (r UserRepository) CreateWithConsent(ctx context.Context, usr user.User, cnst consent.Consent) (user.User, consent.Consent, error) {
	var createdUser user.User
	var createdConsent consent.Consent

	if err := r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) error {
		var txErr error
		if createdUser, txErr = r.createWithTx(ctx, tx, usr); txErr != nil {
			return txErr
		}
		// the id only exists once the row is written
		cnst.UserID = createdUser.ID
		cnst.UserEmail = createdUser.Email
		createdConsent, txErr = r.consentRepo.Create(ctx, tx, cnst)
		return txErr
	}); err != nil {
		return user.User{}, consent.Consent{}, err
	}

	return createdUser, createdConsent, nil
}

// createWithTx creates a user inside the transaction it is given.
func (r UserRepository) createWithTx(ctx context.Context, tx *sqlx.Tx, usr user.User) (user.User, error) {
	if tx == nil {
		return user.User{}, fmt.Errorf("%w: no transaction", errQuery)
	}
	if strings.TrimSpace(usr.Email) == "" || strings.TrimSpace(usr.Name) == "" {
		return user.User{}, user.ErrInvalidDetails
	}

	createQuery, params, err := buildUserInsertQuery(usr)
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	var userModel User
	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "createWithTx", func(ctx context.Context) error {
		return tx.QueryRowxContext(ctx, createQuery, params...).StructScan(&userModel)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, ErrDuplicateKey):
			return user.User{}, user.ErrConflict
		default:
			return user.User{}, err
		}
	}

	record := buildUserAuditRecord(ctx, auditrecord.UserCreatedEvent, userModel, userModel.CreatedAt)
	// signup runs unauthenticated, so with no caller the user created themselves
	if record.ActorType == auditrecord.SystemActor {
		record.ActorID, _ = uuid.Parse(userModel.ID)
		record.ActorType = schema.UserPrincipal
		record.ActorName = userModel.Title.String
		if record.ActorName == "" {
			record.ActorName = userModel.Email
		}
		record.ActorTitle = userModel.Title.String
	}
	if err := InsertAuditRecordInTx(ctx, tx, record); err != nil {
		return user.User{}, err
	}

	transformedUser, err := userModel.transformToUser()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errParse, err)
	}
	return transformedUser, nil
}

func buildUserAuditRecord(ctx context.Context, event auditrecord.Event, u User, occurredAt time.Time) AuditRecord {
	return BuildAuditRecord(ctx, event,
		AuditResource{ID: schema.PlatformID, Type: auditrecord.PlatformType, Name: schema.PlatformID},
		&AuditTarget{ID: u.ID, Type: auditrecord.UserType, Name: u.Name, Metadata: metadata.Metadata{"email": u.Email}},
		schema.PlatformOrgID.String(), nil, occurredAt)
}

func (r UserRepository) Create(ctx context.Context, usr user.User) (user.User, error) {
	var created user.User
	err := r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) (err error) {
		created, err = r.createWithTx(ctx, tx, usr)
		return err
	})
	switch {
	case errors.Is(err, user.ErrConflict):
		return user.User{}, user.ErrConflict
	case errors.Is(err, user.ErrInvalidDetails):
		return user.User{}, user.ErrInvalidDetails
	case err != nil:
		return user.User{}, err
	}
	return created, nil
}

func (r UserRepository) List(ctx context.Context, flt user.Filter) ([]user.User, error) {
	var defaultLimit int32 = 50
	var defaultPage int32 = 1
	if flt.Limit < 1 {
		flt.Limit = defaultLimit
	}
	if flt.Page < 1 {
		flt.Page = defaultPage
	}
	offset := (flt.Page - 1) * flt.Limit

	sqlStmt := fromLive(TABLE_USERS).
		Select("users.id", "name", "email", "title", "avatar", "users.created_at", "users.updated_at")

	if len(flt.Keyword) != 0 {
		sqlStmt = sqlStmt.Where(goqu.Or(
			goqu.C("name").ILike(fmt.Sprintf("%%%s%%", flt.Keyword)),
			goqu.C("email").ILike(fmt.Sprintf("%%%s%%", flt.Keyword)),
		))
	}
	if len(flt.State) != 0 {
		sqlStmt = sqlStmt.Where(goqu.Ex{
			"state": flt.State.String(),
		})
	} else {
		sqlStmt = sqlStmt.Where(notDisabledUserExp)
	}

	query, params, err := sqlStmt.Limit(uint(flt.Limit)).Offset(uint(offset)).ToSQL()
	if err != nil {
		return []user.User{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	var dbUsers []User
	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "List", func(ctx context.Context) error {
		return r.dbc.SelectContext(ctx, &dbUsers, query, params...)
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return []user.User{}, nil
		}
		return []user.User{}, fmt.Errorf("%w: %w", errDB, err)
	}

	var transformedUsers []user.User
	for _, dbUser := range dbUsers {
		u, err := dbUser.transformToUser()
		if err != nil {
			return nil, err
		}
		transformedUsers = append(transformedUsers, u)
	}

	return transformedUsers, nil
}

func (r UserRepository) GetByIDs(ctx context.Context, userIDs []string) ([]user.User, error) {
	return r.getByIDs(ctx, userIDs, false)
}

func (r UserRepository) GetByIDsIncludingDisabled(ctx context.Context, userIDs []string) ([]user.User, error) {
	return r.getByIDs(ctx, userIDs, true)
}

func (r UserRepository) getByIDs(ctx context.Context, userIDs []string, includeDisabled bool) ([]user.User, error) {
	if len(userIDs) == 0 {
		return []user.User{}, nil
	}
	var fetchedUsers []User

	stmt := fromLive(TABLE_USERS).Select("id", "name", "email", "title", "avatar", "state").Where(
		goqu.Ex{
			"id": goqu.Op{"in": userIDs},
		})
	if !includeDisabled {
		stmt = stmt.Where(notDisabledUserExp)
	}
	query, params, err := stmt.ToSQL()
	if err != nil {
		return []user.User{}, fmt.Errorf("%w: %w", errQuery, err)
	}

	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "GetByIDs", func(ctx context.Context) error {
		return r.dbc.SelectContext(ctx, &fetchedUsers, query, params...)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return []user.User{}, user.ErrNotExist
		case errors.Is(err, ErrInvalidTextRepresentation):
			return []user.User{}, user.ErrInvalidUUID
		default:
			return []user.User{}, err
		}
	}

	var transformedUsers []user.User
	for _, u := range fetchedUsers {
		transformedUser, err := u.transformToUser()
		if err != nil {
			return nil, err
		}
		transformedUsers = append(transformedUsers, transformedUser)
	}

	return transformedUsers, nil
}

func (r UserRepository) UpdateByEmail(ctx context.Context, usr user.User) (user.User, error) {
	if strings.TrimSpace(usr.Email) == "" {
		return user.User{}, user.ErrInvalidEmail
	}
	marshaledMetadata, err := json.Marshal(usr.Metadata)
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %w", errParse, err)
	}
	var transformedUser user.User

	err = r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) error {
		updateQuery, params, err := dialect.Update(TABLE_USERS).Set(
			goqu.Record{
				"title":      usr.Title,
				"avatar":     usr.Avatar,
				"metadata":   marshaledMetadata,
				"updated_at": goqu.L("now()"),
			}).Where(
			goqu.Ex{
				"email": strings.ToLower(usr.Email),
			},
			live(TABLE_USERS),
		).Returning(&User{}).ToSQL()
		if err != nil {
			return fmt.Errorf("%w: %s", errQuery, err)
		}

		var userModel User
		if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "UpdateByEmail", func(ctx context.Context) error {
			return tx.QueryRowxContext(ctx, updateQuery, params...).StructScan(&userModel)
		}); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return user.ErrNotExist
			}
			return fmt.Errorf("%w: %w", errTxn, err)
		}

		transformedUser, err = userModel.transformToUser()
		if err != nil {
			return fmt.Errorf("%w: %w", errParse, err)
		}

		return nil
	})

	if err != nil {
		return user.User{}, err
	}

	return transformedUser, nil
}

func (r UserRepository) UpdateByID(ctx context.Context, usr user.User) (user.User, error) {
	if usr.ID == "" || !utils.IsValidUUID(usr.ID) {
		return user.User{}, user.ErrInvalidID
	}

	marshaledMetadata, err := json.Marshal(usr.Metadata)
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %s", errParse, err)
	}
	var transformedUser user.User
	err = r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) error {
		query, params, err := dialect.Update(TABLE_USERS).Set(
			goqu.Record{
				"title":      usr.Title,
				"avatar":     usr.Avatar,
				"metadata":   marshaledMetadata,
				"updated_at": goqu.L("now()"),
			}).Where(
			goqu.Ex{
				"id": usr.ID,
			},
			live(TABLE_USERS),
		).Returning(&User{}).ToSQL()
		if err != nil {
			return fmt.Errorf("%w: %s", errQuery, err)
		}

		var userModel User
		if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "Update", func(ctx context.Context) error {
			return tx.QueryRowxContext(ctx, query, params...).StructScan(&userModel)
		}); err != nil {
			err = checkPostgresError(err)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return user.ErrNotExist
			case errors.Is(err, ErrDuplicateKey):
				return user.ErrConflict
			default:
				return err
			}
		}

		transformedUser, err = userModel.transformToUser()
		if err != nil {
			return fmt.Errorf("%w: %w", errParse, err)
		}

		return nil
	})

	if err != nil {
		return user.User{}, err
	}

	return transformedUser, nil
}

func (r UserRepository) UpdateByName(ctx context.Context, usr user.User) (user.User, error) {
	if usr.Name == "" {
		return user.User{}, user.ErrMissingName
	}

	updateRecord := goqu.Record{
		"title":      usr.Title,
		"avatar":     usr.Avatar,
		"updated_at": goqu.L("now()"),
	}
	if len(usr.Metadata) > 0 {
		marshaledMetadata, err := json.Marshal(usr.Metadata)
		if err != nil {
			return user.User{}, fmt.Errorf("%w: %s", errParse, err)
		}
		updateRecord["metadata"] = marshaledMetadata
	}

	query, params, err := dialect.Update(TABLE_USERS).Set(updateRecord).Where(
		goqu.Ex{
			"name": strings.ToLower(usr.Name),
		},
		live(TABLE_USERS),
	).Returning(&User{}).ToSQL()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %s", errQuery, err)
	}

	var userModel User
	err = r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) error {
		if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "UpdateByName", func(ctx context.Context) error {
			return tx.QueryRowxContext(ctx, query, params...).StructScan(&userModel)
		}); err != nil {
			err = checkPostgresError(err)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return user.ErrNotExist
			case errors.Is(err, ErrDuplicateKey):
				return user.ErrConflict
			default:
				return err
			}
		}

		return nil
	})
	if err != nil {
		return user.User{}, err
	}

	return userModel.transformToUser()
}

func (r UserRepository) GetByEmail(ctx context.Context, email string) (user.User, error) {
	if strings.TrimSpace(email) == "" {
		return user.User{}, user.ErrInvalidEmail
	}

	var fetchedUser User
	query, params, err := fromLive(TABLE_USERS).Where(
		goqu.Ex{
			"email": strings.ToLower(email),
		}).Where(notDisabledUserExp).ToSQL()

	if err != nil {
		return user.User{}, fmt.Errorf("%w: %s", errQuery, err)
	}

	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "GetByEmail", func(ctx context.Context) error {
		return r.dbc.GetContext(ctx, &fetchedUser, query, params...)
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return user.User{}, user.ErrNotExist
		}
		return user.User{}, fmt.Errorf("%w: %s", errDB, err)
	}

	transformedUser, err := fetchedUser.transformToUser()
	if err != nil {
		return user.User{}, fmt.Errorf("%w: %s", errParse, err)
	}

	return transformedUser, nil
}

func (r UserRepository) SetState(ctx context.Context, id string, state user.State) error {
	query, params, err := dialect.Update(TABLE_USERS).Set(
		goqu.Record{
			"state": state.String(),
		}).Where(
		goqu.Ex{
			"id": id,
		},
		live(TABLE_USERS),
	).Returning(&User{}).ToSQL()
	if err != nil {
		return fmt.Errorf("%w: %s", errQuery, err)
	}

	var userModel User
	if err = r.dbc.WithTimeout(ctx, TABLE_USERS, "SetState", func(ctx context.Context) error {
		return r.dbc.QueryRowxContext(ctx, query, params...).StructScan(&userModel)
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return user.ErrNotExist
		default:
			return err
		}
	}
	return nil
}

func (r UserRepository) Delete(ctx context.Context, id string) error {
	query, params, err := softDelete(TABLE_USERS).Where(
		goqu.Ex{
			"id": id,
		},
	).Returning(&User{}).ToSQL()
	if err != nil {
		return fmt.Errorf("%w: %s", errQuery, err)
	}

	if err = r.dbc.WithTxn(ctx, sql.TxOptions{}, func(tx *sqlx.Tx) error {
		var userModel User
		if err := r.dbc.WithTimeout(ctx, TABLE_USERS, "Delete", func(ctx context.Context) error {
			return tx.QueryRowxContext(ctx, query, params...).StructScan(&userModel)
		}); err != nil {
			return err
		}
		return InsertAuditRecordInTx(ctx, tx, buildUserAuditRecord(ctx, auditrecord.UserDeletedEvent, userModel, userModel.DeletedAt.Time))
	}); err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return user.ErrNotExist
		default:
			return err
		}
	}
	return nil
}

type UserGroup struct {
	Name sql.NullString  `db:"name"`
	Data []UserGroupData `db:"data"`
}

type UserGroupData struct {
	Name  sql.NullString `db:"values"`
	Count int            `db:"count"`
}

// Transform method
func (ug *UserGroup) transformToUserGroup() user.Group {
	userGroupData := make([]user.GroupData, 0)
	for _, groupDataItem := range ug.Data {
		userGroupData = append(userGroupData, user.GroupData{
			Name:  groupDataItem.Name.String,
			Count: groupDataItem.Count,
		})
	}
	return user.Group{
		Name: ug.Name.String,
		Data: userGroupData,
	}
}

func (r UserRepository) Search(ctx context.Context, input *rql.Query) (user.SearchUserResponse, error) {
	dataQuery, params, err := r.PrepareDataQuery(input)
	if err != nil {
		return user.SearchUserResponse{}, err
	}

	var dbUsers []User
	var groupData []UserGroupData
	var group user.Group

	txOpts := sql.TxOptions{
		Isolation: sql.LevelReadCommitted,
		ReadOnly:  true,
	}

	err = r.dbc.WithTxn(ctx, txOpts, func(tx *sqlx.Tx) error {
		err = r.dbc.WithTimeout(ctx, TABLE_USERS, "SearchUsers", func(ctx context.Context) error {
			return tx.SelectContext(ctx, &dbUsers, dataQuery, params...)
		})

		if err != nil {
			return err
		}

		if len(input.GroupBy) > 0 {
			groupByKey := input.GroupBy[0]

			groupQuery, groupParams, err := r.PrepareGroupByQuery(input)
			if err != nil {
				return err
			}

			// Use UserGroupData for scanning
			err = r.dbc.WithTimeout(ctx, TABLE_USERS, "SearchUsersGroup", func(ctx context.Context) error {
				return tx.SelectContext(ctx, &groupData, groupQuery, groupParams...)
			})

			if err != nil {
				return err
			}

			userGroup := UserGroup{
				Name: sql.NullString{String: groupByKey, Valid: true},
				Data: groupData,
			}
			group = userGroup.transformToUserGroup()
		}
		return nil
	})

	if err != nil {
		err = checkPostgresError(err)
		switch {
		case errors.Is(err, ErrInvalidTextRepresentation):
			return user.SearchUserResponse{}, fmt.Errorf("%w: value is not a valid uuid", ErrBadInput)
		default:
			return user.SearchUserResponse{}, err
		}
	}

	var transformedUsers []user.User
	for _, dbUser := range dbUsers {
		u, err := dbUser.transformToUser()
		if err != nil {
			return user.SearchUserResponse{}, err
		}
		transformedUsers = append(transformedUsers, u)
	}

	return user.SearchUserResponse{
		Users: transformedUsers,
		Group: group,
		Pagination: user.Page{
			Limit:  input.Limit,
			Offset: input.Offset,
		},
	}, nil
}

func (r UserRepository) PrepareDataQuery(input *rql.Query) (string, []any, error) {
	query := r.buildBaseQuery()

	for _, filter := range input.Filters {
		var err error
		if query, err = r.addFilter(query, filter); err != nil {
			return "", nil, err
		}
	}

	if input.Search != "" {
		query = r.addSearch(query, input.Search)
	}

	query, err := r.addSort(query, input)
	if err != nil {
		return "", nil, err
	}

	return query.Offset(uint(input.Offset)).Limit(uint(input.Limit)).ToSQL()
}

func (r UserRepository) buildBaseQuery() *goqu.SelectDataset {
	return fromLive(TABLE_USERS).Prepared(true).Select(
		goqu.I(COLUMN_ID),
		goqu.I(COLUMN_NAME),
		goqu.I(COLUMN_EMAIL),
		goqu.I(COLUMN_STATE),
		goqu.I(COLUMN_AVATAR),
		goqu.I(COLUMN_TITLE),
		goqu.I(COLUMN_CREATED_AT),
		goqu.I(COLUMN_UPDATED_AT),
	)
}

func (r UserRepository) addFilter(query *goqu.SelectDataset, filter rql.Filter) (*goqu.SelectDataset, error) {
	allowedFilterFields := []string{
		COLUMN_ID, COLUMN_NAME, COLUMN_EMAIL, COLUMN_STATE, COLUMN_AVATAR, COLUMN_TITLE,
		"metadata", COLUMN_DISPLAY_NAME, COLUMN_CREATED_AT, COLUMN_UPDATED_AT,
	}
	if !slices.Contains(allowedFilterFields, filter.Name) {
		return nil, fmt.Errorf("filtering not allowed on field '%s': %w", filter.Name, ErrBadInput)
	}

	field := userField(filter.Name)
	asText := goqu.Cast(field, "TEXT")

	switch filter.Operator {
	case "empty":
		return query.Where(goqu.Or(asText.IsNull(), asText.Eq(""))), nil
	case "notempty":
		return query.Where(goqu.And(asText.IsNotNull(), asText.Neq(""))), nil
	case "in":
		return query.Where(field.In(strings.Split(filter.Value.(string), ","))), nil
	case "notin":
		return query.Where(field.NotIn(strings.Split(filter.Value.(string), ","))), nil
	case "like":
		value := "%" + filter.Value.(string) + "%"
		return query.Where(asText.ILike(value)), nil
	case "notlike":
		value := "%" + filter.Value.(string) + "%"
		return query.Where(asText.NotILike(value)), nil
	case "ilike":
		return query.Where(asText.ILike(filter.Value)), nil
	case "notilike":
		return query.Where(asText.NotILike(filter.Value)), nil
	}

	condition, ok := buildComparisonCondition(field, filter.Operator, filter.Value)
	if !ok {
		return nil, wrapBadOperatorError(filter.Operator, filter.Name)
	}
	return query.Where(condition), nil
}

func (r UserRepository) addSearch(query *goqu.SelectDataset, search string) *goqu.SelectDataset {
	searchPattern := "%" + search + "%"
	return query.Where(
		goqu.Or(
			goqu.Cast(goqu.I(COLUMN_ID), "TEXT").ILike(searchPattern),
			goqu.I(COLUMN_TITLE).ILike(searchPattern),
			goqu.I(COLUMN_NAME).ILike(searchPattern),
			goqu.I(COLUMN_STATE).ILike(searchPattern),
		),
	)
}

func (r UserRepository) addSort(query *goqu.SelectDataset, input *rql.Query) (*goqu.SelectDataset, error) {
	allowedSortFields := []string{COLUMN_TITLE, COLUMN_NAME, COLUMN_DISPLAY_NAME, COLUMN_STATE, COLUMN_CREATED_AT, COLUMN_UPDATED_AT}
	allowedGroupFields := []string{COLUMN_STATE}

	// If groupBy is present, sort by that field first
	if len(input.GroupBy) > 0 {
		if !slices.Contains(allowedGroupFields, input.GroupBy[0]) {
			return nil, fmt.Errorf("grouping not allowed on field '%s': %w", input.GroupBy[0], ErrBadInput)
		}
		query = query.OrderAppend(goqu.I(input.GroupBy[0]).Asc())
	}

	for _, sort := range input.Sort {
		if !slices.Contains(allowedSortFields, sort.Name) {
			return nil, fmt.Errorf("sorting not allowed on field '%s': %w", sort.Name, ErrBadInput)
		}

		switch sort.Order {
		case "asc":
			query = query.OrderAppend(userField(sort.Name).Asc())
		case "desc":
			query = query.OrderAppend(userField(sort.Name).Desc())
		}
	}

	return query.OrderAppend(goqu.I(TABLE_USERS + "." + COLUMN_ID).Asc()), nil
}

func (r UserRepository) PrepareGroupByQuery(input *rql.Query) (string, []any, error) {
	// Start with base query that includes COUNT and group by field
	query := fromLive(TABLE_USERS).Prepared(true).
		Select(
			goqu.COUNT("*").As("count"),
			goqu.I(TABLE_USERS+"."+input.GroupBy[0]).As("values"),
		)

	// Apply the same filters as the main query
	for _, filter := range input.Filters {
		var err error
		if query, err = r.addFilter(query, filter); err != nil {
			return "", nil, err
		}
	}

	// Apply the same search as the main query
	if input.Search != "" {
		query = r.addSearch(query, input.Search)
	}

	// Add group by
	query = query.GroupBy(TABLE_USERS + "." + input.GroupBy[0])

	return query.ToSQL()
}
