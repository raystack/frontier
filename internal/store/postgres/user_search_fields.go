package postgres

import (
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const COLUMN_DISPLAY_NAME = "display_name"

type searchField interface {
	exp.Expression
	exp.Aliaseable
	exp.Comparable
	exp.Inable
	exp.Isable
	exp.Orderable
}

var userComputedFields = map[string]searchField{
	COLUMN_DISPLAY_NAME: goqu.L("COALESCE(NULLIF(?, ''), ?)",
		goqu.I(TABLE_USERS+"."+COLUMN_TITLE), goqu.I(TABLE_USERS+"."+COLUMN_NAME)),
}

func userField(name string) searchField {
	if field, ok := userComputedFields[name]; ok {
		return field
	}
	return goqu.I(TABLE_USERS + "." + name)
}

func buildComparisonCondition(field searchField, operator string, value any) (exp.Expression, bool) {
	switch operator {
	case "eq":
		return field.Eq(value), true
	case "neq":
		return field.Neq(value), true
	case "gt":
		return field.Gt(value), true
	case "gte":
		return field.Gte(value), true
	case "lt":
		return field.Lt(value), true
	case "lte":
		return field.Lte(value), true
	}
	return nil, false
}
