package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// This oracle compiles only named pure/isolated functions from pinned Source.
// No Source package/server/import is started. It checks timeline remapping and
// actual segment settlement shapes, not all Pydantic/HTTP inputs.
func TestSourceBusinessPinnedPureSourceOracle(t *testing.T) {
	root, e := filepath.Abs("../../maintenance/reference-python/python/fpl_video")
	if e != nil {
		t.Fatal(e)
	}
	for path, want := range map[string]string{
		"editor/snapshot_queries.py":          "732970fa25d9859b8717eb1d150d126ef7cdad646f2ddef9d8047ea4697b94fd",
		"editor/snapshot_format.py":           "d148d00057940ea6b7ea3bf1eeb9d1ae447a00367d82b9cd4363a4a1959c6902",
		"editor/rules/timeline_operations.py": "8633ec3fa5bd08271f8f3b6c48a4f7e900a91342d848b9141f12f064decde24e",
		"editor/handoffs/segment_results.py":  "ea9e6e1591095da15260f026ce13c1543d0886c31f86d5d19a156f22a8ca9571",
	} {
		b, e := os.ReadFile(filepath.Join(root, path))
		if e != nil || hashString(b) != want {
			t.Fatal("Source oracle revision changed", path)
		}
	}
	script := `
import ast,asyncio,json,sys
from pathlib import Path
from copy import deepcopy
from types import SimpleNamespace as N
root=Path(sys.argv[1])
ns={"deepcopy":deepcopy,"VideoEditorAssetMetadata":N}
def load(path,name):
 tree=ast.parse((root/path).read_text())
 nodes=[n for n in tree.body if isinstance(n,(ast.FunctionDef,ast.AsyncFunctionDef)) and n.name==name]
 assert len(nodes)==1
 exec(compile(ast.Module(body=nodes,type_ignores=[]),str(path),"exec"),ns)
load("editor/snapshot_queries.py","timeline_asset_ids")
load("editor/snapshot_format.py","remap_timeline")
load("editor/handoffs/segment_results.py","settle_segments")
docs=[{}, {"tracks":[]}, {"tracks":[{"hidden":True,"clips":[{"assetId":"muted","muted":True}]}]}, {"tracks":[{"clips":[{"fontAssetId":"font"}]}]}, {"assetOrganization":{"rootAssetIds":["root"]}}, {"assetOrganization":{"folders":[{"assetIds":["folder"]}]}}, {"tracks":[{"clips":[{"assetId":"same","fontAssetId":"same"}]}]}, {"tracks":[{"clips":[{"assetId":None,"fontAssetId":""}]}]}, {"tracks":[{"clips":[{"assetId":"unicode-label-id","name":"中文素材"}]}],"assetOrganization":{"rootAssetIds":["organized"],"folders":[{"assetIds":["nested"]}]}}, {"ignored":{"assetId":"never"}}]
timelines=[]
for doc in docs:
 ids=ns["timeline_asset_ids"](doc)
 timelines.append({"document":doc,"ids":sorted(ids)})
 mapped=ns["remap_timeline"](doc,{x:"remap-"+x for x in ids})
 timelines.append({"document":mapped,"ids":sorted("remap-"+x for x in ids)})
class Session:
 async def get(self,*args):return None
 def add(self,*args):pass
segments=[]
for handoff in [None,{"project_id":"visual-project","node_ids":["node-id"]}]:
 task=N(kind="segment_export",project_id="video-project",result_detail={"segments":[{"assetId":"old-source","status":"queued","name":"片段"}]},request_payload={"segments":[{"resolution":"source","fps":"source","quality":"balanced","audioMode":"keep"}]})
 output=N(asset=N(id="published-original",original_filename="private-original.mp4"),probe={"width":1920},sha256="a"*64)
 asyncio.run(ns["settle_segments"](Session(),task,[output],handoff=handoff))
 segments.append(task.result_detail)
# Assert the original updateClip operation ignores assetId while accepting fontAssetId.
tree=ast.parse((root/"editor/rules/timeline_operations.py").read_text())
allowed=[]
for node in ast.walk(tree):
 if isinstance(node,ast.If) and isinstance(node.test,ast.Compare) and any(isinstance(v,ast.Constant) and v.value=="updateClip" for v in node.test.comparators):
  for child in node.body:
   if isinstance(child,ast.Assign) and any(isinstance(v,ast.Name) and v.id=="allowed" for v in child.targets):allowed=sorted(ast.literal_eval(child.value))
assert "fontAssetId" in allowed and "assetId" not in allowed
print(json.dumps({"timelines":timelines,"segments":segments}))
`
	cmd := exec.Command("python3", "-I", "-c", script, root)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin", "PYTHONDONTWRITEBYTECODE=1"}
	out, e := cmd.Output()
	if e != nil {
		t.Fatal("isolated Source oracle", e)
	}
	var result struct {
		Timelines []struct {
			Document map[string]any
			IDs      []string
		}
		Segments []map[string]any
	}
	d := json.NewDecoder(bytes.NewReader(out))
	d.UseNumber()
	if e = d.Decode(&result); e != nil {
		t.Fatal(e)
	}
	if len(result.Timelines) != 20 || len(result.Segments) != 2 {
		t.Fatal("missing oracle vectors")
	}
	for i, row := range result.Timelines {
		got := map[string]bool{}
		s := &sourceSelector{ctx: context.Background(), owner: "owner", project: "video-project", metadata: map[string]string{}, summary: emptySourceSummary(), yield: func(f SourceBusinessFact) error { got[f.ID] = true; return nil }, emitted: func(SourceBusinessFact) {}}
		if e = s.timeline(row.Document, "document"); e != nil {
			t.Fatal(i, e)
		}
		ids := []string{}
		for id := range got {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if !reflect.DeepEqual(ids, row.IDs) {
			t.Fatalf("Source timeline %d mismatch", i)
		}
	}
	for i, detail := range result.Segments {
		facts := []SourceBusinessFact{}
		s := &sourceSelector{ctx: context.Background(), owner: "owner", project: "video-project", row: map[string]any{"kind": "segment_export"}, metadata: map[string]string{}, summary: emptySourceSummary(), yield: func(f SourceBusinessFact) error { facts = append(facts, f); return nil }, emitted: func(SourceBusinessFact) {}}
		if e = s.task(map[string]any{}, detail, map[string]any{}); e != nil {
			t.Fatal(e)
		}
		n := 0
		for _, f := range facts {
			if f.Kind == "asset" {
				n++
				want := "video"
				if i == 1 {
					want = "visual"
				}
				if f.ID != "published-original" || f.TargetService != want {
					t.Fatal("Source settlement ownership")
				}
			}
		}
		if n != 2 {
			t.Fatal("Source both segments/results facts")
		}
	}
}
func TestSourceJSONPreservesNumbersAndRejectsUnboundedOrAmbiguousInput(t *testing.T) {
	v, e := decodeSourceJSON([]byte(`{"large":9007199254740993,"dynamic":1.0}`))
	if e != nil {
		t.Fatal(e)
	}
	m := v.(map[string]any)
	if m["large"].(json.Number).String() != "9007199254740993" || m["dynamic"].(json.Number).String() != "1.0" {
		t.Fatal("numeric conversion")
	}
	for _, raw := range []string{`{} {}`, `{"assetId":"a","assetId":"b"}`, strings.Repeat("[", 66) + strings.Repeat("]", 66), "[" + strings.Repeat("0,", 200001) + "0]"} {
		if _, e = decodeSourceJSON([]byte(raw)); e == nil {
			t.Fatal("ambiguous or unbounded JSON accepted")
		}
	}
}
