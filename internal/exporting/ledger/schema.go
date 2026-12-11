// Package ledger declares only Video's private native export attempt state.
// Original service migrations and public task facts remain with their owners.
package ledger

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"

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

// RemovalMigrations follows every previously shipped operational migration.
// Tombstones preserve private recovery identity after a public task is deleted.
func RemovalMigrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "go-video-export-removals-v1", SQL: `CREATE TABLE video_go_export_removals_v1 (
 task_id VARCHAR(36) PRIMARY KEY NOT NULL,
 owner_user_id VARCHAR(36) NOT NULL,
 project_id VARCHAR(36) NOT NULL,
 binding_sha256 VARCHAR(64) NOT NULL,
 nonce_sha256 VARCHAR(64) NOT NULL,
 receipt_sha256 VARCHAR(64) NOT NULL,
 removed_at DATETIME NOT NULL
);`}}
}

func SnapshotMigrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "go-video-snapshot-imports-v1", SQL: `CREATE TABLE video_go_snapshot_imports_v1 (
 owner_user_id VARCHAR(36) NOT NULL,
 batch_id VARCHAR(32) NOT NULL,
 source_sha256 VARCHAR(64) NOT NULL,
 PRIMARY KEY(owner_user_id,batch_id),
 FOREIGN KEY(owner_user_id,batch_id) REFERENCES video_import_batches(owner_user_id,batch_id) ON DELETE RESTRICT
);`}}
}

func ProjectRemovalMigrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "go-video-project-removals-v1", SQL: `CREATE TABLE video_go_project_removals_v1 (
 owner_user_id VARCHAR(36) NOT NULL,
 project_id VARCHAR(36) PRIMARY KEY NOT NULL REFERENCES video_editor_projects(id) ON DELETE RESTRICT,
 project_revision INTEGER NOT NULL,
 timeline_revision INTEGER NOT NULL,
 project_request VARCHAR(64) NOT NULL,
 timeline_request VARCHAR(64) NOT NULL,
 phase VARCHAR(16) NOT NULL CHECK(phase IN ('committed','completed')),
 removed_at DATETIME NOT NULL
);`}}
}

func SegmentHandoffMigrations() []sqlite.Migration {
	return []sqlite.Migration{{ID: "go-video-segment-handoffs-v1", SQL: `CREATE TABLE video_go_segment_handoffs_v1 (
 task_id VARCHAR(36) PRIMARY KEY NOT NULL REFERENCES video_editor_tasks(id) ON DELETE RESTRICT,
 owner_user_id VARCHAR(36) NOT NULL,
 connection_id VARCHAR(36) NOT NULL,
 scope JSON NOT NULL,
 manifest JSON NOT NULL,
 receipt JSON
);`}}
}
