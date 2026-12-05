"""Explicit maintenance extraction of the local movie closure; no backend imports."""
import argparse
import ast
import hashlib
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--source", type=Path, required=True)
    args = parser.parse_args()
    source = args.source / "backend/studio/apps/media_rendering/local"
    target = Path(__file__).resolve().parents[1] / "engines/video/fpl_video_compositor/exporting"
    target.mkdir(parents=True, exist_ok=True)
    entries = []
    for name in ("render_engine.py", "presets.py", "render_errors.py"):
        raw = (source / name).read_bytes()
        value = raw.decode().replace("studio.apps.media_rendering.local", "fpl_video_compositor.rendering.local").replace("studio.contracts.video_editor.timeline_document", "fpl_video_compositor.contracts.video_editor.timeline_document")
        value = value.replace("fpl_video_compositor.rendering.local.presets", "fpl_video_compositor.exporting.presets").replace("fpl_video_compositor.rendering.local.render_errors", "fpl_video_compositor.exporting.render_errors")
        if name == "render_engine.py":
            value = value.replace("import subprocess\n", "from fpl_video_compositor.exporting.local_tools import subprocess\n")
            start = value.index("def _terminate_process_group(")
            stop = value.index("\n\ndef _read_exact(", start)
            # Children deliberately remain in the one Kit-owned session group.
            # Only their direct Popen handle is used for early decoder release;
            # Go's private group supervisor owns final descendant cleanup.
            value = value[:start] + '''def _terminate_process_group(process: subprocess.Popen[bytes]) -> None:
    if process.poll() is not None:
        return
    try:
        process.terminate()
    except ProcessLookupError:
        return
    try:
        process.wait(timeout=2)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait(timeout=2)
''' + value[stop:]
        tree = ast.parse(value)
        for node in ast.walk(tree):
            if isinstance(node, ast.ImportFrom) and node.module and (node.module.startswith("studio") or node.module.startswith("fpl_video.")):
                raise ValueError("movie closure retained a backend import")
        out = target / name
        out.write_text(value)
        entries.append(dict(source=str((source / name).relative_to(args.source)), target=str(out.relative_to(target.parent.parent)), source_sha256=hashlib.sha256(raw).hexdigest(), target_sha256=hashlib.sha256(value.encode()).hexdigest()))
    manifest = target.parent.parent / "export-source-manifest.json"
    manifest.write_text(json.dumps(dict(schema_version=1, modifications=["namespace imports", "trusted local tool/protocol wrapper", "Kit-owned process group; direct-child early release"], files=entries), ensure_ascii=False, indent=2) + "\n")
    print(json.dumps(dict(files=len(entries))))


if __name__ == "__main__":
    main()
