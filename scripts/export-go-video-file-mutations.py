"""Pinned Source Video reference-change DTO and digest vectors; no service/data I/O."""

import __future__

import argparse
import ast
import hashlib
import json
import platform
from copy import deepcopy
from pathlib import Path

import pydantic
import pydantic_core

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    if (platform.python_version(), pydantic.__version__, pydantic_core.__version__) != (
        "3.13.15",
        "2.14.4",
        "2.50.5",
    ):
        raise RuntimeError("Source Python/Pydantic lock required")
    source = ROOT / "maintenance/reference-python/python/fpl_video/contracts/asset_library/references.py"
    raw = source.read_bytes()
    tree = ast.parse(raw)
    ns = {
        "__name__": "video_file_mutation_source",
        "VisualUpload": pydantic.BaseModel,
        "VisualEvidenceUpload": pydantic.BaseModel,
    }
    tree.body = [
        node
        for node in tree.body
        if not isinstance(node, ast.ImportFrom) or not (node.module or "").startswith("fpl_video")
    ]
    exec(compile(tree, str(source), "exec"), ns)
    for name in (
        "ReferenceUpdate",
        "VideoFileRename",
        "VideoFileRemoval",
        "GalgameFileMutation",
        "PrepareReferenceChange",
    ):
        ns[name].model_rebuild(_types_namespace=ns, force=True)
    digest_source = ROOT / "maintenance/reference-python/python/fpl_video/contracts/asset_library/retention_authority.py"
    digest_raw = digest_source.read_bytes()
    functions = [
        node
        for node in ast.parse(digest_raw).body
        if isinstance(node, ast.FunctionDef) and node.name == "change_digest"
    ]
    ns.update(hashlib=hashlib, json=json)
    exec(compile(ast.Module(body=functions, type_ignores=[]), str(digest_source), "exec"), ns)
    cases = []
    base = {
        "request_id": "request",
        "resource_kind": "file-name",
        "resource_id": "asset",
        "expected_resource_revision": 7,
        "asset_ids": [],
        "video_file_rename": {"project_id": "project", "display_name": "新名称"},
    }

    def add(name, value):
        entry = {"name": name, "input": value}
        try:
            dto = ns["PrepareReferenceChange"].model_validate(deepcopy(value))
            dto.validate_service("video")
            scope = dto.video_file_rename or dto.video_file_removal
            entry.update(
                valid=True, digest=ns["change_digest"](dto), scope=scope.model_dump(mode="json")
            )
        except (ValueError, TypeError):
            entry["valid"] = False
        cases.append(entry)

    add("rename", base)
    for name in ['中文 引号" 反斜线\\', " ", "x" * 255, "x" * 256, "", None, 1, False]:
        add(
            "display " + str(len(cases)),
            {**base, "video_file_rename": {"project_id": "project", "display_name": name}},
        )
    removal = {
        **base,
        "resource_kind": "file-removal",
        "video_file_rename": None,
        "video_file_removal": {"project_id": "project"},
    }
    for render in [
        None,
        "00000000-0000-4000-8000-000000000000",
        "00000000000040008000000000000000",
        "A0000000-0000-4000-8000-000000000000",
        False,
        1,
        "",
    ]:
        add(
            "render " + str(render),
            {**removal, "video_file_removal": {"project_id": "project", "render_id": render}},
        )
    for command in [base, removal]:
        for key in [
            "metadata_asset_ids",
            "carried_asset_ids",
            "video_file_rename",
            "video_file_removal",
            "galgame_file_mutation",
            "galgame_project_removal",
            "visual_upload",
            "visual_evidence",
            "visual_review_project",
            "visual_project_removal",
            "visual_conversation_project",
        ]:
            add("nullable " + str(len(cases)), {**command, key: None})
        for key in [
            "request_id",
            "resource_kind",
            "resource_id",
            "expected_resource_revision",
            "asset_ids",
        ]:
            value = dict(command)
            value.pop(key)
            add("missing " + key + str(len(cases)), value)
            add("null " + key + str(len(cases)), {**command, key: None})
        for value in [-1, True, 1.0, "7", 0]:
            add(
                "strict revision " + str(value) + str(len(cases)),
                {**command, "expected_resource_revision": value},
            )
        add("unknown nullable " + str(len(cases)), {**command, "unknown": None})
        add("forbidden assets " + str(len(cases)), {**command, "asset_ids": ["asset"]})
    for field in [
        "visual_upload",
        "visual_evidence",
        "visual_project_removal",
        "visual_review_project",
        "galgame_file_mutation",
    ]:
        add(
            "foreign active " + field,
            {
                **base,
                field: []
                if field == "visual_project_removal"
                else "project"
                if field == "visual_review_project"
                else {"project_id": "project"},
            },
        )
    add("both commands", {**base, "video_file_removal": {"project_id": "project"}})
    for key in ["project_id", "display_name"]:
        add(
            "nested missing " + key,
            {
                **base,
                "video_file_rename": {
                    k: v for k, v in base["video_file_rename"].items() if k != key
                },
            },
        )
    add("nested extra", {**base, "video_file_rename": {**base["video_file_rename"], "extra": None}})

    def output(target, document):
        target.parent.mkdir(exist_ok=True)
        data = json.dumps(document, ensure_ascii=False, indent=2) + "\n"
        if args.check:
            if target.read_text() != data:
                raise RuntimeError("Source fixture changed: " + str(target))
        else:
            target.write_text(data)

    metadata = {
        "python": platform.python_version(),
        "pydantic": pydantic.__version__,
        "pydantic_core": pydantic_core.__version__,
    }
    document = {
        **metadata,
        "sources": {
            str(source.relative_to(ROOT)): hashlib.sha256(raw).hexdigest(),
            str(digest_source.relative_to(ROOT)): hashlib.sha256(digest_raw).hexdigest(),
        },
        "cases": cases,
    }
    output(ROOT / "internal/project/testdata/python-file-mutations.json", document)
    dto_sources = {}

    def selected(relative, names):
        path = ROOT / relative
        data = path.read_bytes()
        dto_sources[relative] = hashlib.sha256(data).hexdigest()
        nodes = [
            n
            for n in ast.parse(data).body
            if isinstance(n, ast.ClassDef)
            and n.name in names
            or isinstance(n, ast.FunctionDef)
            and n.name in names
        ]
        exec(
            compile(
                ast.Module(body=nodes, type_ignores=[]),
                relative,
                "exec",
                flags=__future__.annotations.compiler_flag,
            ),
            ns,
        )

    selected(
        "maintenance/reference-python/python/fpl_video/contracts/video_editor/timeline_document.py", {"VideoEditorChromaKey"}
    )
    selected(
        "maintenance/reference-python/python/fpl_video/editor/schemas/base.py",
        {"VideoEditorDefaultEffects", "VideoEditorAssetPatchIn"},
    )
    for name in ["VideoEditorChromaKey", "VideoEditorDefaultEffects", "VideoEditorAssetPatchIn"]:
        ns[name].model_rebuild(_types_namespace=ns, force=True)
    patches = []

    def patch(name, value):
        case = {"name": name, "input": value}
        try:
            case.update(
                valid=True,
                expected=ns["VideoEditorAssetPatchIn"]
                .model_validate(deepcopy(value))
                .model_dump(mode="json", by_alias=True),
            )
        except (TypeError, ValueError):
            case["valid"] = False
        patches.append(case)

    base_patch = {"expectedRevision": 0, "displayName": " 名称 "}
    patch("rename", base_patch)
    patch("missing change", {"expectedRevision": 0})
    patch("unknown ignored", {**base_patch, "unknown": 1})
    patch("snake alias ignored", {"expected_revision": 0, "display_name": "name"})
    for value in [
        None,
        True,
        False,
        -1,
        0,
        1.0,
        1.5,
        "0",
        "0.0",
        "0e0",
        " 1_000 ",
        9007199254740993,
        9223372036854775808,
    ]:
        patch("expected " + str(value), {**base_patch, "expectedRevision": value})
    for value in [None, True, 1, "", " ", "\u001c", " 名称 ", "x" * 255, "x" * 256]:
        patch("name " + str(len(patches)), {**base_patch, "displayName": value})
    for value in [
        None,
        {},
        True,
        [],
        {"unknown": 1},
        {"chromaKey": None},
        {"chromaKey": {}},
        {"chromaKey": True},
    ]:
        patch("effects " + str(len(patches)), {"expectedRevision": 0, "defaultEffects": value})
    for field in ["enabled", "color", "similarity", "softness", "despill"]:
        for value in [
            None,
            True,
            False,
            "yes",
            "42.0",
            "1_0",
            "#123456",
            "#12345g",
            -1,
            0,
            0.5,
            100,
            101,
            {},
            [],
        ]:
            patch(
                "chroma " + field + str(len(patches)),
                {"expectedRevision": 0, "defaultEffects": {"chromaKey": {field: value}}},
            )
    output(
        ROOT / "internal/contracts/testdata/python-asset-patch.json",
        {**metadata, "sources": dto_sources, "cases": patches},
    )

    class RemovalError(ValueError):
        def __init__(self, message, code):
            self.code = code

    ns.update(deepcopy=deepcopy, VideoEditorValidationError=RemovalError)
    selected("maintenance/reference-python/python/fpl_video/editor/timeline_file_removal.py", {"uses_file", "without_file"})
    removals = []
    for name, document in [
        ("empty", {}),
        ("no mention", {"tracks": [], "assetOrganization": {"rootAssetIds": ["other"]}}),
        ("root", {"tracks": [], "assetOrganization": {"rootAssetIds": ["asset", "other"]}}),
        (
            "folder",
            {
                "tracks": [],
                "assetOrganization": {
                    "folders": [{"id": "folder", "assetIds": ["asset", "other"]}]
                },
            },
        ),
        (
            "both",
            {
                "tracks": [],
                "assetOrganization": {
                    "rootAssetIds": ["asset"],
                    "folders": [{"assetIds": ["asset"]}],
                },
            },
        ),
        ("clip", {"tracks": [{"clips": [{"assetId": "asset"}]}]}),
        ("font", {"tracks": [{"clips": [{"fontAssetId": "asset"}]}]}),
        ("other clip", {"tracks": [{"clips": [{"assetId": "other"}]}]}),
        (
            "unknown values preserved",
            {
                "custom": {"number": 9007199254740993, "float": 1.0},
                "assetOrganization": {"rootAssetIds": ["asset"]},
            },
        ),
    ]:
        case = {"name": name, "document": document}
        try:
            result = ns["without_file"](deepcopy(document), "asset")
            case.update(valid=True, changed=result is not None, expected=result or document)
        except RemovalError as err:
            case.update(valid=False, code=err.code)
        removals.append(case)
    output(
        ROOT / "internal/projectassets/testdata/python-asset-removal.json",
        {**metadata, "sources": dto_sources, "cases": removals},
    )
    print(json.dumps({"policy": len(cases), "patch": len(patches), "removal": len(removals)}))


if __name__ == "__main__":
    main()
