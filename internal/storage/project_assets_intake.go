package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/projectassets"
	"github.com/google/uuid"
)

type ProjectAssetIntakes struct{ *Projects }

func NewProjectAssetIntakes(projects *Projects) *ProjectAssetIntakes {
	return &ProjectAssetIntakes{projects}
}

type ProjectIntake struct {
	Scope         projectassets.PublicationScope
	Action, State string
	Native        bool
}
type OwnedProjectIntake struct {
	store  *ProjectAssetIntakes
	plan   projectassets.IntakePlan
	frozen []byte
	nonce  string
	mu     sync.Mutex
	issued bool
}

func (*OwnedProjectIntake) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("private live project intake cannot be serialized")
}
func assetIntakeHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func (s *ProjectAssetIntakes) Reserve(ctx context.Context, owner, project string, input projectassets.IntakeInput, fresh func(context.Context) error) (ProjectIntake, *OwnedProjectIntake, error) {
	if fresh == nil {
		return ProjectIntake{}, nil, fault.New(403, "forbidden", "需要当前账号素材写入授权")
	}
	if err := fresh(ctx); err != nil {
		return ProjectIntake{}, nil, err
	}
	plan := projectassets.IntakePlan{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), Owner: owner, Project: project, Upload: input.Upload, Copy: input.Copy}
	if input.Upload != nil {
		plan.Action = "upload"
	} else {
		plan.Action = "copy"
		if input.Copy != nil {
			query, err := projectassets.CanonicalCopy(input.Copy.IDs)
			if err != nil {
				return ProjectIntake{}, nil, err
			}
			plan.Copy = &query
		}
	}
	scope, err := plan.Publication()
	if err != nil {
		return ProjectIntake{}, nil, err
	}
	target, err := plan.Target()
	if err != nil {
		return ProjectIntake{}, nil, err
	}
	frozen, err := plan.Bytes()
	if err != nil {
		return ProjectIntake{}, nil, err
	}
	// Freeze a defensive copy before any caller mutation can affect later work.
	var immutable projectassets.IntakePlan
	if err = json.Unmarshal(frozen, &immutable); err != nil {
		return ProjectIntake{}, nil, err
	}
	plan = immutable
	nonceBytes := make([]byte, 32)
	if _, err = rand.Read(nonceBytes); err != nil {
		return ProjectIntake{}, nil, err
	}
	nonce := hex.EncodeToString(nonceBytes)
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := load(ctx, tx, owner, project); err != nil {
			return err
		}
		now := stamp()
		// A native intake carries no legacy JWT. Its private nonce/binding record
		// is written with this original intent, never inferred from target_path.
		if err := projectAssetWriteOne(ctx, tx, `INSERT INTO video_asset_intakes(id,owner_user_id,project_id,target_path,assertion,expected_count,state,checked_at) VALUES(?,?,?,?,'',?,'pending',?)`, plan.ID, owner, project, target, scope.ExpectedCount, now); err != nil {
			return err
		}
		return projectAssetWriteOne(ctx, tx, `INSERT INTO video_go_asset_intakes_v1(intake_id,nonce_sha256,binding_sha256,operation,phase,frozen,created_at,updated_at) VALUES(?,?,?,?, 'reserved',?,?,?)`, plan.ID, assetIntakeHash([]byte(nonce)), assetIntakeHash(frozen), plan.Action, string(frozen), now, now)
	})
	if err != nil {
		return ProjectIntake{}, nil, err
	}
	snapshot := ProjectIntake{Scope: scope, Action: plan.Action, State: "pending", Native: true}
	return snapshot, &OwnedProjectIntake{store: s, plan: plan, frozen: frozen, nonce: nonce}, nil
}
func (s *ProjectAssetIntakes) Get(ctx context.Context, owner, project, id string) (ProjectIntake, error) {
	if _, err := load(ctx, s.db, owner, project); err != nil {
		return ProjectIntake{}, err
	}
	var target, state string
	var count int
	var native bool
	err := s.db.QueryRowContext(ctx, `SELECT target_path,expected_count,state,EXISTS(SELECT 1 FROM video_go_asset_intakes_v1 n WHERE n.intake_id=i.id) FROM video_asset_intakes i WHERE id=? AND owner_user_id=? AND project_id=?`, id, owner, project).Scan(&target, &count, &state, &native)
	if err == sql.ErrNoRows {
		return ProjectIntake{}, fault.New(404, "not_found", "素材摄取意图不存在")
	}
	if err != nil {
		return ProjectIntake{}, err
	}
	scope, action, err := projectassets.ExistingIntakeScope(owner, project, id, target, count)
	if err != nil {
		return ProjectIntake{}, err
	}
	return ProjectIntake{scope, action, state, native}, nil
}

type ProjectAssetReceiptReader interface {
	Prior(context.Context, projectassets.PublicationScope) ([]projectassets.Original, error)
}

// FindReceipt is a read-only handoff observation for native or legacy pending
// intents. A 404/no receipt never causes Stage/Copy or returns execution power.
func (s *ProjectAssetIntakes) FindReceipt(ctx context.Context, owner, project, id string, reader ProjectAssetReceiptReader) (ProjectIntake, []projectassets.Original, error) {
	snapshot, err := s.Get(ctx, owner, project, id)
	if err != nil {
		return snapshot, nil, err
	}
	if reader == nil {
		return snapshot, nil, fault.New(503, "assets_unavailable", "素材写入回执端口未连接")
	}
	originals, err := reader.Prior(ctx, snapshot.Scope)
	return snapshot, originals, err
}
