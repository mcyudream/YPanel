package dbdriver

import (
	"fmt"
	"strings"

	"github.com/ypanel/shared/errs"
)

func browseFilterClause(filters []BrowseFilter, postgres bool) (string, []any, error) {
	if len(filters) == 0 {
		return "", nil, nil
	}
	if len(filters) > 8 {
		return "", nil, errs.Wrap(errs.ErrBadRequest, "最多支持 8 个筛选条件")
	}
	conditions := make([]string, 0, len(filters))
	args := make([]any, 0, len(filters))
	for _, filter := range filters {
		if err := ValidateIdent(filter.Column); err != nil {
			return "", nil, err
		}
		column := quoteMySQLIdent(filter.Column)
		placeholder := "?"
		cast := "CHAR"
		if postgres {
			column = quotePGIdent(filter.Column)
			placeholder = fmt.Sprintf("$%d", len(args)+1)
			cast = "TEXT"
		}
		value := fmt.Sprintf("CAST(%s AS %s)", column, cast)
		switch filter.Op {
		case "is_null":
			conditions = append(conditions, column+" IS NULL")
		case "is_not_null":
			conditions = append(conditions, column+" IS NOT NULL")
		case "eq", "contains":
			if len(filter.Value) > 4096 {
				return "", nil, errs.Wrap(errs.ErrBadRequest, "筛选值过长")
			}
			if filter.Op == "eq" {
				conditions = append(conditions, value+" = "+placeholder)
			} else if postgres {
				conditions = append(conditions, "POSITION("+placeholder+" IN "+value+") > 0")
			} else {
				conditions = append(conditions, "LOCATE("+placeholder+", "+value+") > 0")
			}
			args = append(args, filter.Value)
		default:
			return "", nil, errs.Wrap(errs.ErrBadRequest, "不支持的筛选条件")
		}
	}
	return " WHERE " + strings.Join(conditions, " AND "), args, nil
}

func quoteMySQLIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func browseOrder(req BrowsePageReq, primaryKey []string, quote func(string) string) (string, error) {
	columns := make([]string, 0, len(primaryKey)+1)
	if req.SortCol != "" {
		if err := ValidateIdent(req.SortCol); err != nil {
			return "", err
		}
		direction := " ASC"
		if req.SortDir == "desc" {
			direction = " DESC"
		}
		columns = append(columns, quote(req.SortCol)+direction)
	}
	for _, column := range primaryKey {
		if column != req.SortCol {
			columns = append(columns, quote(column)+" ASC")
		}
	}
	if len(columns) == 0 {
		return "", nil
	}
	return " ORDER BY " + strings.Join(columns, ", "), nil
}
