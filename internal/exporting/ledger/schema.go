// Package ledger declares only Video's private native export attempt state.
// Original service migrations and public task facts remain with their owners.
package ledger

import "github.com/future-props-lab/fpl-kit/sqlite"

const Version = "go-video-export-attempts-v1"
const statement = `CREATE TABLE video_go_export_attempts_v1 (
 task_id VARCHAR(36) PRIMARY KEY NOT NULL REFERENCES video_editor_tasks(id) ON DELETE CASCADE,
 owner_user_id VARCHAR(36) NOT NULL,
 project_id VARCHAR(36) NOT NULL,
 nonce_sha256 VARCHAR(64) NOT NULL,
 binding_sha256 VARCHAR(64) NOT NULL,
 phase VARCHAR(16) NOT NULL,
 observation JSON,
 created_at DATETIME NOT NULL,
 updated_at DATETIME NOT NULL
);
CREATE INDEX ix_go_video_export_attempt_phase ON video_go_export_attempts_v1(phase, updated_at);
`

func Migrations() []sqlite.Migration { return []sqlite.Migration{{ID: Version, SQL: statement}} }
