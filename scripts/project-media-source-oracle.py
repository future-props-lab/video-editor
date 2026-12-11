"""Test-only execution of original pure media functions on synthetic files."""
from __future__ import annotations
import ast
import hashlib
import json
from pathlib import Path
import sys

root, original, asset, kind, output, probe_path = map(Path, sys.argv[1:7])
input_format = sys.argv[7]
sys.path.insert(0, str(root / "engines/video"))
from fpl_video_compositor.media import local_tools
from fpl_video_compositor.media.local_tools import subprocess
local_tools.input_format = input_format

namespace = dict(__name__="project_media_source_oracle", hashlib=hashlib, json=json,
                 Path=Path, subprocess=subprocess)
for source, wanted in (
    (root / "maintenance/reference-python/python/fpl_video/runtime/files/digests.py", {"sha256_file"}),
    (root / "maintenance/reference-python/python/fpl_video/rendering/local/video_derivatives.py", {"probe_media", "_run", "prepare_media"}),
):
    nodes = [node for node in ast.parse(source.read_text()).body if isinstance(node, ast.FunctionDef) and node.name in wanted]
    if len(nodes) != len(wanted):
        raise ValueError("source media function drift")
    exec(compile(ast.Module(body=nodes, type_ignores=[]), str(source), "exec"), namespace)
output.mkdir(mode=0o700)
probe, proxy, thumbnail, waveform, fingerprint = namespace["prepare_media"](
    original, str(asset), str(kind), output, json.loads(probe_path.read_text()))
variants = {}
for key, name in (("proxy", proxy), ("thumbnail", thumbnail), ("waveform", waveform)):
    if name is not None:
        file = output / name
        variants[key] = dict(filename=name, byte_size=file.stat().st_size,
                             sha256=namespace["sha256_file"](file))
print(json.dumps(dict(probe=probe, fingerprint=fingerprint, variants=variants), separators=(",", ":")))
