package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func TestNativeAssetIntakeBindsSourceFingerprintAndNeverSerializesLiveAuthority(t *testing.T) {
	s := videoExportFixture(t)
	project, _ := exportProject(t, s.Projects)
	intakes := NewProjectAssetIntakes(s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	description := contracts.OriginalDescription{Filename: "中文.png", MIMEType: "image/png", ByteSize: 20, ContentSHA256: strings.Repeat("a", 64)}
	snapshot, handle, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Upload: &description}, fresh)
	if err != nil || handle == nil || !snapshot.Native || snapshot.State != "pending" {
		t.Fatal(snapshot, err)
	}
	originalFP, err := description.Fingerprint()
	if err != nil || snapshot.Scope.Fingerprint != originalFP || snapshot.Scope.Fingerprint == description.ContentSHA256 {
		t.Fatal("source descriptor/content hashes confused", snapshot, err)
	}
	if _, err = json.Marshal(handle); err == nil {
		t.Fatal("live intake serialized")
	}
	var storedNonce, assertion, target, frozen string
	if err = s.db.QueryRow(`SELECT n.nonce_sha256,i.assertion,i.target_path,n.frozen FROM video_asset_intakes i JOIN video_go_asset_intakes_v1 n ON n.intake_id=i.id WHERE i.id=?`, snapshot.Scope.RequestID).Scan(&storedNonce, &assertion, &target, &frozen); err != nil || storedNonce == handle.nonce || assertion != "" || strings.Contains(frozen, handle.nonce) {
		t.Fatal("native authority leaked or forged legacy JWT", err)
	}
	description.Filename = "changed.png"
	plan, err := handle.Issue(ctx, fresh)
	if err != nil || plan.Upload.Filename != "中文.png" {
		t.Fatal("caller mutation changed frozen intake", plan, err)
	}
	plan.Upload.Filename = "changed returned plan.png"
	if err = handle.Check(ctx, fresh); err != nil {
		t.Fatal("returned plan mutated private binding", err)
	}
	if _, err = handle.Issue(ctx, fresh); err == nil {
		t.Fatal("intake issued twice")
	}
	if _, err = intakes.Get(ctx, "other", project.ID, snapshot.Scope.RequestID); err == nil {
		t.Fatal("foreign owner read intake")
	}
}
func TestNativeIntakeAtomicReservationAndExactIssueBinding(t *testing.T) {
	for _, mode := range []string{"ignored-source", "ignored-private", "changed-source", "changed-frozen", "late-revoke"} {
		t.Run(mode, func(t *testing.T) {
			s := videoExportFixture(t)
			project, _ := exportProject(t, s.Projects)
			intakes := NewProjectAssetIntakes(s.Projects)
			ctx := context.Background()
			fresh := func(context.Context) error { return nil }
			query, _ := projectassets.CanonicalCopy([]string{"source-b", "source-a"})
			if mode == "ignored-source" {
				if _, err := s.db.Exec(`CREATE TRIGGER ignored_intake BEFORE INSERT ON video_asset_intakes BEGIN SELECT RAISE(IGNORE); END`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "ignored-private" {
				if _, err := s.db.Exec(`CREATE TRIGGER ignored_intake BEFORE INSERT ON video_go_asset_intakes_v1 BEGIN SELECT RAISE(IGNORE); END`); err != nil {
					t.Fatal(err)
				}
			}
			snapshot, handle, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Copy: &query}, fresh)
			if strings.HasPrefix(mode, "ignored-") {
				if err == nil || handle != nil {
					t.Fatal("half reservation acknowledged", err)
				}
				var source, native int
				s.db.QueryRow(`SELECT count(*) FROM video_asset_intakes`).Scan(&source)
				s.db.QueryRow(`SELECT count(*) FROM video_go_asset_intakes_v1`).Scan(&native)
				if source != 0 || native != 0 {
					t.Fatal("partial source/native admission remained", source, native)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "changed-source":
				_, err = s.db.Exec(`UPDATE video_asset_intakes SET expected_count=1 WHERE id=?`, snapshot.Scope.RequestID)
			case "changed-frozen":
				_, err = s.db.Exec(`UPDATE video_go_asset_intakes_v1 SET frozen='{}' WHERE intake_id=?`, snapshot.Scope.RequestID)
			case "late-revoke":
				fresh = func(context.Context) error { return errors.New("synthetic fresh denial") }
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = handle.Issue(ctx, fresh); err == nil {
				t.Fatal("changed intake authorization/binding issued")
			}
		})
	}
}
func TestNativeIntakeIssuesOnceAndPreservesUnknownCommit(t *testing.T) {
	s := videoExportFixture(t)
	project, _ := exportProject(t, s.Projects)
	intakes := NewProjectAssetIntakes(s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	query, _ := projectassets.CanonicalCopy([]string{"source"})
	snapshot, handle, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Copy: &query}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	outcomes := make(chan error, 8)
	for range 8 {
		group.Go(func() { _, err := handle.Issue(ctx, fresh); outcomes <- err })
	}
	group.Wait()
	close(outcomes)
	success := 0
	for err := range outcomes {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal(success)
	}
	restarted := NewProjectAssetIntakes(NewProjects(s.db, s.References, s.Files))
	read, err := restarted.Get(ctx, "owner", project.ID, snapshot.Scope.RequestID)
	if err != nil || read.State != "pending" {
		t.Fatal(read, err)
	}
	var invalid OwnedProjectIntake
	if _, err = invalid.Issue(ctx, fresh); err == nil {
		t.Fatal("queued row reconstructed execution")
	}
	_, unknown, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Copy: &query}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TABLE intake_synthetic_parent(id TEXT PRIMARY KEY);CREATE TABLE intake_synthetic_child(id TEXT REFERENCES intake_synthetic_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER intake_unknown_issue AFTER UPDATE ON video_go_asset_intakes_v1 WHEN NEW.phase='staging' BEGIN INSERT INTO intake_synthetic_child(id) VALUES('missing'); END`); err != nil {
		t.Fatal(err)
	}
	_, err = unknown.Issue(ctx, fresh)
	var uncertain *projectassets.IntakeIssueUnknown
	var commit *sqlite.CommitError
	if !errors.As(err, &uncertain) || !errors.As(err, &commit) {
		t.Fatal("unknown source COMMIT lost classification", err)
	}
	if _, err = unknown.Issue(ctx, fresh); err == nil {
		t.Fatal("unknown Issue repeated")
	}
}
func TestLegacyPendingIntakeOnlyQueriesExistingOriginalReceipt(t *testing.T) {
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	project, _ := exportProject(t, s.Projects)
	intakes := NewProjectAssetIntakes(s.Projects)
	ctx := context.Background()
	query, _ := projectassets.CanonicalCopy([]string{"old-source"})
	fingerprint, _ := query.Digest()
	id := strings.Repeat("a", 32)
	target := "/_internal/v1/video-project-assets/" + project.ID + "/writes/" + id + "/copy/" + fingerprint
	if _, err := s.db.Exec(`INSERT INTO video_asset_intakes(id,owner_user_id,project_id,target_path,assertion,expected_count,state,checked_at) VALUES(?,'owner',?,?,'legacy-opaque-assertion',1,'pending',?)`, id, project.ID, target, stamp()); err != nil {
		t.Fatal(err)
	}
	reader, err := NewProjectAssetPublication(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, originals, err := intakes.FindReceipt(ctx, "owner", project.ID, id, reader)
	if err != nil || snapshot.Native || originals != nil || snapshot.State != "pending" {
		t.Fatal(snapshot, originals, err)
	}
	raw := `[{"id":"accepted-old-original","original_filename":"old.png","mime_type":"image/png","media_kind":"image","byte_size":8,"revision":0,"display_name":"Old","created_at":"2026-12-03T12:30:00"}]`
	if _, err = filesDB.Exec(`INSERT INTO asset_video_file_write_receipts(owner_user_id,request_id,project_id,fingerprint,result) VALUES('owner',?,?,?,?)`, id, project.ID, fingerprint, raw); err != nil {
		t.Fatal(err)
	}
	snapshot, originals, err = intakes.FindReceipt(ctx, "owner", project.ID, id, reader)
	if err != nil || snapshot.Native || len(originals) != 1 || originals[0].ID != "accepted-old-original" {
		t.Fatal(snapshot, originals, err)
	}
	var state, assertion string
	var native int
	if err = s.db.QueryRow(`SELECT state,assertion FROM video_asset_intakes WHERE id=?`, id).Scan(&state, &assertion); err != nil || state != "pending" || assertion != "legacy-opaque-assertion" {
		t.Fatal("read recovery mutated original intent", state, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM video_go_asset_intakes_v1 WHERE intake_id=?`, id).Scan(&native); err != nil || native != 0 {
		t.Fatal("legacy pending adopted native authority", native, err)
	}
}

func TestNativeIntakeObservationsStoreOnlyProofHashAndNeverRecoverExecution(t *testing.T) {
	s := videoExportFixture(t)
	project, _ := exportProject(t, s.Projects)
	intakes := NewProjectAssetIntakes(s.Projects)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	query, _ := projectassets.CanonicalCopy([]string{"source"})
	snapshot, handle, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Copy: &query}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = handle.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	receipt, err := handle.Receipt(projectassets.IntakeObservation{Phase: "unknown", Problem: "素材出版结果仍待核对"})
	if err != nil {
		t.Fatal(err)
	}
	if err = intakes.Observe(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = s.db.QueryRow(`SELECT observation FROM video_go_asset_intakes_v1 WHERE intake_id=?`, snapshot.Scope.RequestID).Scan(&stored); err != nil || strings.Contains(stored, handle.nonce) || !strings.Contains(stored, assetIntakeHash(receipt)) {
		t.Fatal("SQL observation leaked raw nonce or lost proof binding", err)
	}
	var evidence intakeEvidence
	if err = json.Unmarshal(receipt, &evidence); err != nil {
		t.Fatal(err)
	}
	evidence.Nonce = strings.Repeat("f", 64)
	forged, _ := json.Marshal(evidence)
	if err = intakes.Observe(ctx, forged); err == nil {
		t.Fatal("forged receipt advanced native intent")
	}
	restarted := NewProjectAssetIntakes(NewProjects(s.db, s.References, s.Files))
	read, err := restarted.Get(ctx, "owner", project.ID, snapshot.Scope.RequestID)
	if err != nil || read.State != "pending" {
		t.Fatal("unknown became terminal after reopen", read, err)
	}
	// The recovery/read surface has no method returning a live handle. It may
	// preserve this unknown fact, but must not reset staging or stage a copy.
	if err = restarted.Observe(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	stale, _ := handle.Receipt(projectassets.IntakeObservation{Phase: "staging"})
	if err = restarted.Observe(ctx, stale); err == nil {
		t.Fatal("unknown intent reset to executable staging")
	}
}
