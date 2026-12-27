package dbdriver

import (
	"reflect"
	"strings"
	"testing"
)

func TestBrowseFilterClause(t *testing.T) {
	filters := []BrowseFilter{
		{Column: "description", Op: "contains", Value: "O'Reilly 100%_exact"},
		{Column: "published_at", Op: "is_null"},
		{Column: "category", Op: "eq", Value: ""},
	}
	cases := []struct {
		name     string
		postgres bool
		want     string
	}{
		{"MySQL", false, " WHERE LOCATE(?, CAST(`description` AS CHAR)) > 0 AND `published_at` IS NULL AND CAST(`category` AS CHAR) = ?"},
		{"PostgreSQL", true, ` WHERE POSITION($1 IN CAST("description" AS TEXT)) > 0 AND "published_at" IS NULL AND CAST("category" AS TEXT) = $2`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where, args, err := browseFilterClause(filters, tc.postgres)
			if err != nil || where != tc.want || !reflect.DeepEqual(args, []any{filters[0].Value, ""}) {
				t.Fatalf("filter = %q %v, %v", where, args, err)
			}
		})
	}
	for _, invalid := range []BrowseFilter{
		{Column: "column with spaces", Op: "eq"},
		{Column: "description", Op: "unknown"},
		{Column: "description", Op: "eq", Value: strings.Repeat("a", 4097)},
	} {
		if _, _, err := browseFilterClause([]BrowseFilter{invalid}, false); err == nil {
			t.Fatalf("accepted invalid filter %s/%s", invalid.Column, invalid.Op)
		}
	}
}

func TestBrowseOrderUsesAllPrimaryKeyColumns(t *testing.T) {
	primaryKey := []string{"tenant", "id"}
	order, err := browseOrder(BrowsePageReq{SortCol: "tenant", SortDir: "desc"}, primaryKey, quotePGIdent)
	if err != nil || order != ` ORDER BY "tenant" DESC, "id" ASC` {
		t.Fatalf("order = %q, %v", order, err)
	}
}
