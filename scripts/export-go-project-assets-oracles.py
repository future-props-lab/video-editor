"""Export isolated source contracts; never imports a service or opens a DB."""
from __future__ import annotations
import ast
import hashlib
import json
import re
from pathlib import Path
from pydantic import BaseModel, ConfigDict, Field, field_validator

ROOT = Path(__file__).resolve().parents[1]
FILES = {
    "queries": ROOT / "maintenance/reference-python/python/fpl_video/contracts/asset_library/descriptions.py",
    "video": ROOT / "maintenance/reference-python/python/fpl_video/contracts/video_editor/video_assets.py",
    "public": ROOT / "maintenance/reference-python/python/fpl_video/editor/schemas/base.py",
    "types": ROOT / "maintenance/reference-python/python/fpl_video/contracts/asset_library/file_types.py",
    "sources": ROOT / "maintenance/reference-python/python/fpl_video/media/video/video_files.py",
}

def load():
    namespace = dict(__name__="project_assets_source_contract", BaseModel=BaseModel,
                     ConfigDict=ConfigDict, Field=Field, field_validator=field_validator,
                     re=re, hashlib=hashlib, json=json)
    selections = {"queries": {"ID", "LibraryAssetQuery"}, "video": {"VideoCopyQuery"},
                  "public": {"VideoEditorAssetImportIn"}}
    for source, wanted in selections.items():
        nodes = []
        for node in ast.parse(FILES[source].read_text()).body:
            name = node.name if isinstance(node, ast.ClassDef) else (
                node.targets[0].id if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name) else None)
            if name in wanted:
                nodes.append(node)
        if len(nodes) != len(wanted):
            raise ValueError("source contract selection drift")
        exec(compile(ast.Module(body=nodes, type_ignores=[]), str(FILES[source]), "exec"), namespace)
    extensions = None
    for node in ast.parse(FILES["types"].read_text()).body:
        if isinstance(node, ast.Assign) and any(isinstance(target, ast.Name) and target.id == "VIDEO_EDITABLE_EXTENSIONS" for target in node.targets):
            if not isinstance(node.value, ast.Call) or not isinstance(node.value.func, ast.Name) or node.value.func.id != "frozenset":
                raise ValueError("extension declaration changed")
            extensions = sorted(ast.literal_eval(node.value.args[0]))
    if not extensions:
        raise ValueError("missing source editable extensions")
    return namespace, extensions

def export():
    namespace, extensions = load()
    inputs = [
        {"assetIds": ["b", "a"]}, {"assetIds": ["a"], "requestId": "ignored"},
        {}, {"assetIds": None}, {"assetIds": []}, {"assetIds": ["a", "a"]},
        {"asset_ids": ["a"]}, {"assetIds": [1]}, {"assetIds": [True]},
        {"assetIds": [None]}, {"assetIds": "a"}, None, [],
        {"assetIds": ["a:b"]}, {"assetIds": ["a/b"]}, {"assetIds": ["中文"]},
        {"assetIds": [""]}, {"assetIds": ["a" * 128]}, {"assetIds": ["a" * 129]},
        {"assetIds": [f"asset_{i}" for i in range(100)]},
        {"assetIds": [f"asset_{i}" for i in range(101)]},
        {"assetIds": ["z-1", "A", "_", "-", "0"]},
    ]
    cases = []
    for value in inputs:
        result = {"input": value, "accepted": False}
        try:
            public = namespace["VideoEditorAssetImportIn"].model_validate(value)
            query = namespace["VideoCopyQuery"](asset_ids=public.asset_ids)
            result.update(accepted=True, ids=query.asset_ids, sha256=query.digest)
        except ValueError:
            pass
        cases.append(result)
    names = ["movie.MP4", "video.mkv", "audio.flac", "font.woff2", "file.svg", ".mp4", "..mp4", "folder/x.mp4", "x.mp4.", "README", "photo.JpEg", "a\\b.mov", "clip.gif"]
    return {
        "source_sha256": {str(path.relative_to(ROOT)): hashlib.sha256(path.read_bytes()).hexdigest() for path in FILES.values()},
        "generator_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        "extensions": extensions,
        "imports": cases,
        "filenames": [{"name": name, "allowed": Path(name).suffix.lower() in extensions} for name in names],
    }

if __name__ == "__main__":
    result = export()
    path = ROOT / "internal/projectassets/testdata/source-oracles.json"
    path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    rules = {key: result[key] for key in ("source_sha256", "generator_sha256", "extensions")}
    (ROOT / "internal/projectassets/rules.json").write_text(json.dumps(rules, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"imports": len(result["imports"]), "extensions": len(result["extensions"]), "filenames": len(result["filenames"])}))
