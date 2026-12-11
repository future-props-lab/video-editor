package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
	"github.com/future-props-lab/video-editor/internal/projectassets"
)

func publishedNativeIntake(t *testing.T) (*ProjectAssetIntakes, *OwnedProjectIntake, projectassets.IntakeObservation, *ProjectAssetPublication, *assets.Store) {
	t.Helper()
	s, filesDB, _ := videoExportFixtureWithAssets(t)
	project, _ := exportProject(t, s.Projects)
	intakes := NewProjectAssetIntakes(s.Projects)
	files := s.originals.(*assets.Store)
	ctx := context.Background()
	fresh := func(context.Context) error { return nil }
	canvas := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			canvas.SetNRGBA(x, y, color.NRGBA{R: 18, G: 52, B: 86, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buffer.Bytes())
	description := contracts.OriginalDescription{Filename: "image.png", MIMEType: "image/png", ByteSize: int64(buffer.Len()), ContentSHA256: hex.EncodeToString(sum[:])}
	snapshot, h, err := intakes.Reserve(ctx, "owner", project.ID, projectassets.IntakeInput{Upload: &description}, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Issue(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "source")
	if err = os.WriteFile(path, buffer.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	lease, err := files.PrepareOriginal(ctx, assets.OriginalRequest{Owner: "owner", RequestID: snapshot.Scope.RequestID, Filename: description.Filename, MIME: description.MIMEType, ByteSize: description.ByteSize, SHA256: description.ContentSHA256, MaxBytes: 200 << 20, Placement: assets.Asset{VideoProjectID: sql.NullString{String: project.ID, Valid: true}}}, input)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	candidate := projectassets.Candidate{Record: lease.Record(), Description: description}
	fact := projectassets.OriginalFact{Original: projectassets.OriginalFrom(candidate.Record), Description: description}
	observation := projectassets.IntakeObservation{Phase: "publishing", Originals: []projectassets.OriginalFact{fact}}
	receipt, err := h.Receipt(observation)
	if err != nil {
		t.Fatal(err)
	}
	if err = intakes.Observe(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	publication, err := NewProjectAssetPublication(ctx, filesDB)
	if err != nil {
		t.Fatal(err)
	}
	originals, created, err := publication.Publish(ctx, snapshot.Scope, []projectassets.Candidate{candidate})
	if err != nil || !created || len(originals) != 1 {
		t.Fatal(originals, created, err)
	}
	if err = lease.Committed(ctx); err != nil {
		t.Fatal(err)
	}
	observation.Phase = "published"
	receipt, err = h.Receipt(observation)
	if err != nil {
		t.Fatal(err)
	}
	if err = intakes.Observe(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	return intakes, h, observation, publication, files
}
func TestProjectAssetRegistrationCommitsSourceMetadataTasksDispatchAndNativeClaims(t *testing.T) {
	s, h, observation, publication, files := publishedNativeIntake(t)
	ctx := context.Background()
	registration, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	raw := registration.Receipt()
	if !strings.Contains(string(raw), h.nonce) {
		t.Fatal("private journal proof missing nonce")
	}
	handles, err := registration.Register(ctx, publication, files, func(context.Context) error { return nil })
	if err != nil || len(handles) != 1 {
		t.Fatal(len(handles), err)
	}
	handle := handles[0]
	var state, phase, stored string
	if err = s.db.QueryRow(`SELECT i.state,n.phase,n.observation FROM video_asset_intakes i JOIN video_go_asset_intakes_v1 n ON n.intake_id=i.id WHERE i.id=?`, h.plan.ID).Scan(&state, &phase, &stored); err != nil || state != "settled" || phase != "registered" || strings.Contains(stored, h.nonce) || strings.Contains(stored, handle.nonce) {
		t.Fatal(state, phase, err)
	}
	if _, err = registration.Register(ctx, publication, files, func(context.Context) error { return nil }); err == nil {
		t.Fatal("same live registration returned handles twice")
	}
	asset := observation.Originals[0].Original.ID
	if _, err = s.db.Exec(`UPDATE video_editor_asset_metadata SET default_effects='{"chromaKey":null}',revision=revision+1 WHERE asset_id=?`, asset); err != nil {
		t.Fatal(err)
	}
	fresh := func(context.Context) error { return nil }
	outcomes := make(chan error, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { _, err := handle.Issue(ctx, fresh); outcomes <- err })
	}
	group.Wait()
	close(outcomes)
	count := 0
	for err := range outcomes {
		if err == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal("media handle issued more than once", count)
	}
	var processing, effects string
	var revision int
	if err = s.db.QueryRow(`SELECT processing_status,default_effects,revision FROM video_editor_asset_metadata WHERE asset_id=?`, asset).Scan(&processing, &effects, &revision); err != nil || processing != "processing" || effects != "{\"chromaKey\":null}" || revision != 2 {
		t.Fatal(processing, effects, revision, err)
	}
	if err = handle.Check(ctx, fresh); err != nil {
		t.Fatal(err)
	}
}
func TestProjectAssetRegistrationIgnoresNoHalfAcknowledgement(t *testing.T) {
	s, h, observation, publication, files := publishedNativeIntake(t)
	ctx := context.Background()
	registration, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER ignored_media_dispatch BEFORE INSERT ON video_media_dispatches BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	handles, err := registration.Register(ctx, publication, files, func(context.Context) error { return nil })
	if err == nil || len(handles) != 0 {
		t.Fatal("half registration returned execution power", len(handles), err)
	}
	for _, table := range []string{"video_editor_asset_metadata", "video_editor_tasks", "video_media_dispatches", "video_go_media_attempts_v1"} {
		var count int
		if err = s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	read, err := s.Get(ctx, h.plan.Owner, h.plan.Project, h.plan.ID)
	if err != nil || read.State != "pending" {
		t.Fatal(read, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER ignored_media_dispatch`); err != nil {
		t.Fatal(err)
	}
	retry, err := h.PrepareRegistration(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	handles, err = retry.Register(ctx, publication, files, func(context.Context) error { return nil })
	if err != nil || len(handles) != 1 {
		t.Fatal(len(handles), err)
	}
}
