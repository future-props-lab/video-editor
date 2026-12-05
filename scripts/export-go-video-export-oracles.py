"""Run selected original pure export checks over synthetic fixtures only."""
import argparse
import ast
import asyncio
from copy import deepcopy
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--source", type=Path, required=True)
    args = parser.parse_args()
    studio = args.source / "backend/studio"
    repo = Path(__file__).resolve().parents[1]
    import sys
    sys.path.insert(0, str(repo / "engines/video"))
    from fpl_video_compositor.contracts.video_editor.timeline_document import VideoEditorTimelineDocument
    from fpl_video_compositor.rendering.local.timeline_ranges import timeline_duration_us, visual_gaps
    from fpl_video_compositor.exporting.presets import RENDER_PRESETS
    namespace = dict(__name__="fpl_video_export_source_oracles", Literal=Literal, BaseModel=BaseModel, ConfigDict=ConfigDict, Field=Field, model_validator=model_validator, ID=r"[A-Za-z0-9_-]{1,128}", DIGEST=r"[a-f0-9]{64}", hashlib=hashlib, json=json)
    sources = {}

    def selected(relative, names):
        raw = (studio / relative).read_bytes()
        sources[relative] = hashlib.sha256(raw).hexdigest()
        nodes = [node for node in ast.parse(raw).body if isinstance(node, (ast.ClassDef, ast.FunctionDef)) and node.name in names]
        if {node.name for node in nodes} != names:
            raise ValueError("original selection changed")
        tree = ast.Module(body=nodes, type_ignores=[])
        # Only Path is a known local pure validator import. No service imports.
        for node in ast.walk(tree):
            if isinstance(node, ast.Import) or isinstance(node, ast.ImportFrom) and node.module != "pathlib":
                raise ValueError("selected code gained a runtime import")
        exec(compile(tree, relative, "exec", flags=__import__("__future__").annotations.compiler_flag), namespace)

    selected("contracts/video_editor/video_exports.py", {"ExportInput", "VideoExportRequest"})
    selected("apps/video_editor/schemas/base.py", {"VideoEditorRenderPreviewIn", "VideoEditorRenderIssue", "VideoEditorRenderPreviewOut"})
    namespace["VideoEditorPreset"] = Literal["720p30", "720p60", "1080p30", "1080p60"]
    for name in ("ExportInput", "VideoExportRequest", "VideoEditorRenderPreviewIn", "VideoEditorRenderIssue", "VideoEditorRenderPreviewOut"):
        namespace[name].model_rebuild(_types_namespace=namespace, force=True)
    namespace.update(RENDER_PRESETS=RENDER_PRESETS, parse_timeline_document=VideoEditorTimelineDocument.model_validate, timeline_duration_us=timeline_duration_us, visual_gaps=visual_gaps)
    class Expr:
        def where(self, *_): return self
        def in_(self, *_): return self
        def scalars(self): return self
        def all(self): return self.rows
        def __iter__(self): return iter(self.rows)
        def __eq__(self, _): return self
    namespace["select"] = lambda *_: Expr()
    namespace["VideoEditorAssetMetadata"] = type("Metadata", (), {"project_id": Expr(), "asset_id": Expr()})
    selected("apps/video_editor/render_preflight.py", {"VideoRenderPreflight"})
    source_type = namespace["VideoRenderPreflight"]
    cases = []
    default = json.loads((repo / "internal/project/default-timeline.json").read_text())
    documents = []
    for name, duration, hidden in [("color", 100000, False), ("gap", 1000000, True), ("round-tie", 150000, False)]:
        doc = deepcopy(default)
        doc["tracks"][0]["hidden"] = hidden
        doc["tracks"][0]["clips"] = [dict(id="clip", kind="color", trackId="visual-1", name="Color", timelineStartUs=0, durationUs=duration, color="#123456")]
        documents.append((name, doc, []))
    doc = deepcopy(documents[0][1]);doc["tracks"][0]["clips"][0].update(kind="image", assetId="image")
    documents += [("ready-asset", doc, [dict(id="image", fingerprint="a"*64, revision=2, processing="ready")]), ("unready-asset", doc, [dict(id="image", fingerprint="a"*64, revision=2, processing="pending")]), ("missing-fingerprint", doc, [dict(id="image", fingerprint=None, revision=2, processing="ready")])]
    async def run():
        for name, doc, assets in documents:
            for preset in ("720p30", "1080p60"):
                for bounds in ("all", "invalid-range"):
                    value = dict(expectedRevision=3, preset=preset, startUs=0)
                    if bounds == "invalid-range": value["endUs"] = 9999999
                    snapshot = SimpleNamespace(document=doc, revision=3)
                    rows = [SimpleNamespace(asset_id=row["id"], fingerprint=row["fingerprint"], revision=row["revision"], processing_status=row["processing"]) for row in assets]
                    class Session:
                        async def execute(self, *_): result=Expr();result.rows=rows;return result
                    class Service(source_type):
                        async def _timeline(self, _): return snapshot
                    output = await Service(Session(), "owner").preview("project", namespace["VideoEditorRenderPreviewIn"].model_validate(value))
                    cases.append(dict(name=name+" "+preset+" "+bounds, snapshot=dict(document=doc, revision=3, assets=assets), input=value, expected=output.model_dump(mode="json", by_alias=True)))
    asyncio.run(run())
    requests = []
    for mode in ("valid", "transparent", "mixed-variant", "preview-transparent", "traversal", "backslash", "bad-digest", "duplicate", "unsorted", "null-document"):
        value=dict(document=default,preset="720p30",start_us=0,end_us=1,filename="成片.mp4",files=[])
        if mode=="transparent": value.update(transparent=True,filename="成片.mov")
        if mode=="mixed-variant": value.update(transparent=True,video_bake=True,filename="成片.mov")
        if mode=="preview-transparent": value.update(transparent=True,preview=True,filename="成片.mov")
        if mode=="traversal": value["filename"]="../movie.mp4"
        if mode=="backslash": value["filename"]="dir\\movie.mp4"
        if mode=="bad-digest": value["files"]=[dict(id="a",sha256="bad")]
        if mode=="duplicate": value["files"]=[dict(id="a",sha256="a"*64)]*2
        if mode=="unsorted": value["files"]=[dict(id=x,sha256="a"*64) for x in ("b","a")]
        if mode=="null-document": value["document"]=None
        try:
            output=namespace["VideoExportRequest"].model_validate(value)
            requests.append(dict(name=mode,input=value,valid=True,expected=output.model_dump(mode="json")))
        except ValueError: requests.append(dict(name=mode,input=value,valid=False))
    target=repo/"internal/exporting/testdata/python-video-export.json";target.parent.mkdir(parents=True,exist_ok=True)
    target.write_text(json.dumps(dict(sources=sources,preflight=cases,requests=requests),ensure_ascii=False,indent=2)+"\n")
    print(json.dumps(dict(preflight=len(cases),requests=len(requests))))

if __name__=="__main__": main()
