package migration

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/schema"
	"reflect"
	"strings"
)

func quote(v string) string { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
func validateSourceDatabase(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	if sqlite.Check(ctx, db, "video", schema.Registries()["video"][:sourceLedgerLength]) != nil {
		return nil, ErrSourceBusiness
	}
	var integrity string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity) != nil || integrity != "ok" {
		return nil, ErrSourceBusiness
	}
	rows, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return nil, ErrSourceBusiness
	}
	bad := rows.Next()
	e = rows.Err()
	rows.Close()
	if bad || e != nil {
		return nil, ErrSourceBusiness
	}
	return checkLegacyStructure(ctx, db)
}

// Compare every original table/column against the actual immutable provider
// registry. Ledger alone cannot attest a dropped/renamed/altered table. Extra
// tables remain preserved, but never gain selector or execution semantics.
func checkLegacyStructure(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	baseline, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		return nil, ErrSourceBusiness
	}
	defer baseline.Close()
	baseline.SetMaxOpenConns(1)
	if sqlite.Apply(ctx, baseline, "video", schema.Registries()["video"][:sourceLedgerLength]) != nil {
		return nil, ErrSourceBusiness
	}
	rows, e := baseline.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema'`)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	names := []string{}
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			rows.Close()
			return nil, ErrSourceBusiness
		}
		names = append(names, name)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, ErrSourceBusiness
	}
	known := map[string]bool{}
	for _, name := range names {
		known[name] = true
		for _, pragma := range []string{"table_info", "foreign_key_list"} {
			want, e := pragmaSignature(ctx, baseline, pragma, name)
			if e != nil {
				return nil, e
			}
			got, e := pragmaSignature(ctx, db, pragma, name)
			if e != nil || !reflect.DeepEqual(want, got) {
				return nil, ErrSourceBusiness
			}
		}
	}
	return known, nil
}
func pragmaSignature(ctx context.Context, db *sql.DB, pragma, table string) ([][]any, error) {
	rows, e := db.QueryContext(ctx, "PRAGMA "+pragma+"("+quote(table)+")")
	if e != nil {
		return nil, ErrSourceBusiness
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, ErrSourceBusiness
	}
	out := [][]any{}
	for rows.Next() {
		values := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range values {
			ptr[i] = &values[i]
		}
		if rows.Scan(ptr...) != nil {
			return nil, ErrSourceBusiness
		}
		out = append(out, values)
	}
	return out, rows.Err()
}
