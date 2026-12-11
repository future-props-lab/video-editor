"""Extract the original pure media derivatives closure; no runtime/DB imports."""
from __future__ import annotations
import hashlib
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "maintenance/reference-python/python/fpl_video/rendering/local/video_derivatives.py"
DIGEST = ROOT / "maintenance/reference-python/python/fpl_video/runtime/files/digests.py"
TARGET = ROOT / "engines/video/fpl_video_compositor/media"

def export():
    TARGET.mkdir(parents=True, exist_ok=True)
    original = SOURCE.read_text()
    expected = "import subprocess\n"
    if original.count(expected) != 1:
        raise ValueError("source subprocess import changed")
    converted = original.replace(expected, "from .local_tools import subprocess\n").replace(
        "from fpl_video.runtime.files.digests import sha256_file", "from .digests import sha256_file")
    (TARGET / "__init__.py").write_text('"""Isolated pure project-media processing closure."""\n')
    (TARGET / "derivatives.py").write_text(converted)
    (TARGET / "digests.py").write_bytes(DIGEST.read_bytes())
    manifest = {
        "source": {str(path.relative_to(ROOT)): hashlib.sha256(path.read_bytes()).hexdigest() for path in (SOURCE, DIGEST)},
        "target": {str(path.relative_to(ROOT)): hashlib.sha256(path.read_bytes()).hexdigest() for path in (TARGET / "derivatives.py", TARGET / "digests.py")},
        "transform": "rewrite subprocess adapter and digest namespace only; original derivative algorithm preserved",
        "generator_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
    }
    (ROOT / "engines/video/project-media-source-manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    return manifest

if __name__ == "__main__":
    print(json.dumps({"files": len(export()["target"])}))
