// Package ledger declares only Go-owned project-original intake and media
// observation state. It never creates tables during normal open/read/serve.
package ledger

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"

const Version = "go-video-project-assets-v1"
const statement = `CREATE TABLE video_go_asset_intakes_v1 (
 intake_id VARCHAR(32) PRIMARY KEY NOT NULL REFERENCES video_asset_intakes(id) ON DELETE CASCADE,
 nonce_sha256 VARCHAR(64) NOT NULL,
 binding_sha256 VARCHAR(64) NOT NULL,
 operation VARCHAR(8) NOT NULL,
 phase VARCHAR(24) NOT NULL,
 frozen JSON NOT NULL,
 observation JSON,
 created_at DATETIME NOT NULL,
 updated_at DATETIME NOT NULL
);
CREATE INDEX ix_go_video_asset_intake_phase ON video_go_asset_intakes_v1(phase,updated_at);
CREATE TABLE video_go_media_attempts_v1 (
 task_id VARCHAR(36) PRIMARY KEY NOT NULL REFERENCES video_editor_tasks(id) ON DELETE CASCADE,
 intake_id VARCHAR(32),
 nonce_sha256 VARCHAR(64) NOT NULL,
 binding_sha256 VARCHAR(64) NOT NULL,
 phase VARCHAR(24) NOT NULL,
 frozen JSON NOT NULL,
 observation JSON,
 created_at DATETIME NOT NULL,
 updated_at DATETIME NOT NULL
);
CREATE INDEX ix_go_video_media_attempt_phase ON video_go_media_attempts_v1(phase,updated_at);
`

func Migrations() []sqlite.Migration { return []sqlite.Migration{{ID: Version, SQL: statement}} }
