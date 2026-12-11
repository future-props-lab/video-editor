package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// FileProjects is the owner-scoped projection; Core never infers application tables.
func (s *Projects) FileProjects(ctx context.Context, owner string) ([]protocol.FileProjectSummary, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,title FROM video_editor_projects WHERE owner_user_id=? AND id NOT IN (SELECT project_id FROM video_go_project_removals_v1) ORDER BY updated_at DESC,id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.FileProjectSummary{}
	for rows.Next() {
		var p protocol.FileProjectSummary
		if err := rows.Scan(&p.ID, &p.Title); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
