package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strings"
)

type sourceScope struct{ owner, project, kind, status string }
type sourceSelector struct {
	ctx            context.Context
	owner          string
	projects       map[string]string
	tasks          map[string]sourceScope
	metadata       map[string]string
	summary        SourceBusinessSummary
	yield          func(SourceBusinessFact) error
	emitted        func(SourceBusinessFact)
	row            map[string]any
	table, project string
	historical     bool
}

func sourceText(v any) string {
	s, _ := v.(string)
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return s
}
func (s *sourceSelector) emit(kind, id, field, targetService, targetProject string) error {
	if id == "" {
		return nil
	}
	if kind != "derivative_file" && kind != "output_locator" && !sourceID(id) {
		return ErrSourceBusiness
	}
	if len(id) > 1024 {
		return ErrSourceBusiness
	}
	f := SourceBusinessFact{OwnerID: s.owner, ProjectID: s.project, TargetService: targetService, TargetProjectID: targetProject, Kind: kind, ID: id, Table: s.table, Field: field, Historical: s.historical}
	// Current metadata is evidence of Video project ownership, not a global
	// assertion about all historical Assets. Shared/cross-app facts remain external.
	if kind == "asset" && targetService == "video" {
		if p, ok := s.metadata[id]; ok && s.projects[p] != s.owner {
			return ErrSourceBusiness
		}
	}
	if err := s.ctx.Err(); err != nil {
		return ErrSourceBusiness
	}
	if err := s.yield(f); err != nil {
		return err
	}
	s.summary.References++
	if targetService != "video" {
		s.summary.ExternalReferences++
	}
	if s.historical {
		s.summary.HistoricalReferences++
	}
	s.emitted(f)
	return nil
}
func (s *sourceSelector) asset(v any, field string) error {
	if v == nil {
		return nil
	}
	id, ok := v.(string)
	if !ok {
		return ErrSourceBusiness
	}
	return s.emit("asset", id, field, "video", s.project)
}
func (s *sourceSelector) unresolved(code string) {
	for _, v := range s.summary.Unresolved {
		if v == code {
			return
		}
	}
	s.summary.Unresolved = append(s.summary.Unresolved, code)
}
func selectSourceBusiness(ctx context.Context, db *sql.DB, owner string, yield func(SourceBusinessFact) error) (SourceBusinessSummary, error) {
	known, e := validateSourceDatabase(ctx, db)
	if e != nil {
		return SourceBusinessSummary{}, sourceFailure("database_schema")
	}
	s := &sourceSelector{ctx: ctx, owner: owner, projects: map[string]string{}, tasks: map[string]sourceScope{}, metadata: map[string]string{}, summary: emptySourceSummary(), yield: yield}
	h := sha256.New()
	s.emitted = func(f SourceBusinessFact) { h.Write(factDigest(f)) }
	// Fixed, bounded identity indexes permit checking cross-account references
	// without yielding another account's rows or storing JSON/large histories.
	for _, spec := range []struct {
		table, query string
		use          func([]string) error
	}{
		{"projects", `SELECT id,owner_user_id FROM video_editor_projects ORDER BY id`, func(v []string) error { s.projects[v[0]] = v[1]; return nil }},
		{"tasks", `SELECT id,owner_user_id,project_id,kind,status FROM video_editor_tasks ORDER BY id`, func(v []string) error {
			if o, ok := s.projects[v[2]]; ok && o != v[1] {
				return ErrSourceBusiness
			}
			s.tasks[v[0]] = sourceScope{v[1], v[2], v[3], v[4]}
			return nil
		}},
		{"metadata", `SELECT asset_id,project_id FROM video_editor_asset_metadata ORDER BY asset_id`, func(v []string) error {
			if _, ok := s.projects[v[1]]; !ok {
				return ErrSourceBusiness
			}
			s.metadata[v[0]] = v[1]
			return nil
		}},
	} {
		queryParts := strings.SplitN(strings.TrimPrefix(spec.query, "SELECT "), " FROM ", 2)
		fields := strings.Split(queryParts[0], ",")
		table := strings.Fields(queryParts[1])[0]
		invalid := []string{}
		for _, field := range fields {
			invalid = append(invalid, "length(CAST("+quote(field)+" AS BLOB))>128")
		}
		var oversized int
		if db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(table)+" WHERE "+strings.Join(invalid, " OR ")+")").Scan(&oversized) != nil || oversized != 0 {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		rows, err := db.QueryContext(ctx, spec.query)
		if err != nil {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		cols, _ := rows.Columns()
		n := 0
		for rows.Next() {
			n++
			if n > maxSourceIdentities {
				rows.Close()
				return SourceBusinessSummary{}, ErrSourceBusiness
			}
			vals := make([]string, len(cols))
			ptr := make([]any, len(cols))
			for i := range vals {
				ptr[i] = &vals[i]
			}
			if rows.Scan(ptr...) != nil {
				rows.Close()
				return SourceBusinessSummary{}, ErrSourceBusiness
			}
			for i, v := range vals {
				if i < 2 && !sourceID(v) || len(v) > 128 {
					rows.Close()
					return SourceBusinessSummary{}, ErrSourceBusiness
				}
			}
			if err = spec.use(vals); err != nil {
				rows.Close()
				return SourceBusinessSummary{}, err
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
	}
	rows, e := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema' ORDER BY name`)
	if e != nil {
		return SourceBusinessSummary{}, ErrSourceBusiness
	}
	names := []string{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) != nil || len(names) >= 1024 {
			rows.Close()
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		names = append(names, n)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return SourceBusinessSummary{}, ErrSourceBusiness
	}
	var total int64
	for _, table := range names {
		var count int64
		if db.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(table)).Scan(&count) != nil {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		total += count
		if total > maxSourceRows {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		if !known[table] {
			s.summary.ArchiveTables[table] = count
			continue
		}
		if e = s.scanTable(db, table); e != nil {
			return SourceBusinessSummary{}, e
		}
	}
	sort.Strings(s.summary.Unresolved)
	s.summary.SHA256 = hex.EncodeToString(h.Sum(nil))
	s.summary.DatabaseReferencesComplete = len(s.summary.Unresolved) == 0
	return s.summary, nil
}
func (s *sourceSelector) scanTable(db *sql.DB, table string) error {
	// Check text lengths in SQLite before loading any potentially huge JSON cell.
	columns, e := db.QueryContext(s.ctx, "PRAGMA table_info("+quote(table)+")")
	if e != nil {
		return ErrSourceBusiness
	}
	var names []string
	for columns.Next() {
		var pos, nn, pk int
		var n, t string
		var def any
		if columns.Scan(&pos, &n, &t, &nn, &def, &pk) != nil {
			columns.Close()
			return ErrSourceBusiness
		}
		names = append(names, n)
	}
	e = columns.Err()
	columns.Close()
	if e != nil {
		return ErrSourceBusiness
	}
	checks := []string{}
	rowSizes := []string{}
	for _, n := range names {
		checks = append(checks, "length(CAST("+quote(n)+" AS BLOB))>16777216")
		rowSizes = append(rowSizes, "coalesce(length(CAST("+quote(n)+" AS BLOB)),0)")
	}
	checks = append(checks, "("+strings.Join(rowSizes, "+")+")>33554432")
	var tooBig int
	if db.QueryRowContext(s.ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(table)+" WHERE "+strings.Join(checks, " OR ")+")").Scan(&tooBig) != nil || tooBig != 0 {
		return ErrSourceBusiness
	}
	rows, e := db.QueryContext(s.ctx, "SELECT * FROM "+quote(table)+" ORDER BY rowid")
	if e != nil {
		return ErrSourceBusiness
	}
	defer rows.Close()
	for rows.Next() {
		vals := make([]any, len(names))
		ptr := make([]any, len(names))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if rows.Scan(ptr...) != nil {
			return ErrSourceBusiness
		}
		row := map[string]any{}
		for i, n := range names {
			row[n] = vals[i]
		}
		project := sourceText(row["project_id"])
		if _, has := row["project_id"]; has && !sourceID(project) {
			return ErrSourceBusiness
		}
		owner := sourceText(row["owner_user_id"])
		if _, has := row["owner_user_id"]; has && !sourceID(owner) {
			return ErrSourceBusiness
		}
		if table == "video_editor_projects" {
			project = sourceText(row["id"])
		}
		if project != "" {
			if !sourceID(project) {
				return ErrSourceBusiness
			}
			if actual, ok := s.projects[project]; ok {
				if owner != "" && owner != actual {
					return ErrSourceBusiness
				}
				owner = actual
			} else if owner == "" {
				return ErrSourceBusiness
			}
		}
		if owner != s.owner {
			continue
		}
		s.table, s.row, s.project = table, row, project
		s.historical = table != "video_editor_projects" && table != "video_editor_timelines" && table != "video_editor_asset_metadata"
		s.summary.Rows[table]++
		if e = s.selectRow(); e != nil {
			return e
		}
	}
	if rows.Err() != nil {
		return ErrSourceBusiness
	}
	return nil
}
func (s *sourceSelector) value(column string) (any, error) {
	raw := sourceText(s.row[column])
	if raw == "" {
		if s.row[column] == nil {
			return nil, nil
		}
		return nil, ErrSourceBusiness
	}
	if len(raw) > maxSourceCell {
		return nil, ErrSourceBusiness
	}
	return decodeSourceJSON([]byte(raw))
}
func (s *sourceSelector) object(column string) (map[string]any, error) {
	v, e := s.value(column)
	if e != nil {
		return nil, e
	}
	return object(v)
}
func object(v any) (map[string]any, error) {
	if v == nil {
		return map[string]any{}, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrSourceBusiness
	}
	return m, nil
}
func array(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	a, ok := v.([]any)
	if !ok {
		return nil, ErrSourceBusiness
	}
	return a, nil
}

// UseNumber preserves dynamic Source numbers. Duplicate keys cannot silently
// change which asset survives a historical document's interpretation.
func decodeSourceJSON(raw []byte) (any, error) {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	budget := 200000
	v, e := readSourceValue(d, 0, &budget)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, ErrSourceBusiness
	}
	return v, nil
}
