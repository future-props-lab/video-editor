package segmenthandoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func TestExplicitConnectionBindsOwnerOriginAndPreservesOriginalTransportWithoutRedirectOrRetry(t *testing.T) {
	ctx := context.Background()
	owner := "independent-video-account"
	id := uuid.NewString()
	credential := id + "." + strings.Repeat("a", 43)
	data := []byte("isolated transport bytes")
	sum := sha256.Sum256(data)
	writes, redirected := 0, 0
	var revoked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected++; w.Write([]byte(`{}`)) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() {
			w.WriteHeader(403)
			w.Write([]byte(`{"code":"application_connection_required"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+credential || r.Header.Get("X-FPL-Source-Account") != owner || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			t.Error("foreign credentials/headers")
		}
		switch {
		case r.URL.Path == "/_internal/v1/video-segment-targets":
			w.Write([]byte(`{"items":[{"project_id":"chosen","title":"Target"}]}`))
		case strings.HasSuffix(r.URL.Path, "targets/chosen"):
			w.Write([]byte(`{"project_id":"chosen","revision":7}`))
		case strings.HasSuffix(r.URL.Path, "/files/0"):
			body, _ := io.ReadAll(r.Body)
			if string(body) != string(data) || r.ContentLength != int64(len(data)) || r.Header.Get("Content-Type") != "video/mp4" || r.Header.Get("X-FPL-Segment-Scope") == "" || r.Header.Get("X-FPL-Segment-Manifest") == "" {
				t.Error("original transport changed")
			}
			writes++
			w.Write([]byte(`{"state":"sealed"}`))
		case strings.HasSuffix(r.URL.Path, "/commit"):
			writes++
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	c, e := New(root, "http://127.0.0.1:18455")
	if e != nil {
		t.Fatal(e)
	}
	receipt := apphost.ConnectionReceipt{ID: id, Credential: credential, Endpoint: server.URL, Application: "dsh-visual-workshop", Expires: time.Now().Add(time.Hour).Unix(), ConnectionApproval: apphost.ConnectionApproval{Name: "Explicit target", SourceApplication: "dsh-video-editor", SourceOrigin: c.Origin, SourceAccount: owner, Scope: json.RawMessage(`{"purpose":"video.segment-handoff","project_ids":["chosen"],"allow_new":true}`)}}
	fresh := func(context.Context) error { return nil }
	foreign := receipt
	foreign.SourceAccount = "other"
	if e = c.Import(ctx, owner, foreign, fresh); e == nil {
		t.Fatal("foreign account accepted")
	}
	if e = c.Import(ctx, owner, receipt, fresh); e != nil {
		t.Fatal(e)
	}
	list, e := c.List(ctx, owner)
	if e != nil || !list.Connected || len(list.Items) != 1 {
		t.Fatal(list, e)
	}
	if _, e = c.Plan(ctx, owner, json.RawMessage(`{"projectId":"forbidden"}`), fresh); e == nil {
		t.Fatal("scope escape")
	}
	if _, e = c.Plan(ctx, owner, json.RawMessage(`{"newProjectTitle":"Allowed"}`), fresh); e != nil {
		t.Fatal("allowed new target denied", e)
	}
	plan, e := c.Plan(ctx, owner, json.RawMessage(`{"projectId":"chosen"}`), fresh)
	if e != nil || plan.Target.Expected == nil || *plan.Target.Expected != 7 {
		t.Fatal(plan, e)
	}
	manifest := protocol.SegmentManifest{Files: []protocol.SegmentDescription{{Filename: "A.mp4", MIME: "video/mp4", Bytes: int64(len(data)), SHA: hex.EncodeToString(sum[:])}}, Target: &plan.Target, Labels: []string{"A"}}
	digest, _ := manifest.Digest()
	scope := protocol.SegmentHandoff{SourceProject: "source", Task: uuid.NewString(), ManifestSHA: digest, Target: plan.Target}
	file, e := os.CreateTemp(root, "original")
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	file.Write(data)
	if e = c.Stage(ctx, owner, id, scope, manifest, 0, file, fresh); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Operation(ctx, owner, id, scope, "commit"); e == nil {
		t.Fatal("redirect accepted")
	}
	if writes != 2 || redirected != 0 {
		t.Fatal("redirected or repeated writes", writes, redirected)
	}
	revoked.Store(true)
	if _, e = c.Plan(ctx, owner, json.RawMessage(`{"newProjectTitle":"Revoked"}`), fresh); e == nil {
		t.Fatal("revoked new target admitted without live check")
	}
	receipt.Expires = time.Now().Add(-time.Second).Unix()
	if e = c.Import(ctx, owner, receipt, fresh); e == nil {
		t.Fatal("expired connection accepted")
	}
}
