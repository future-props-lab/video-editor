"""Execute the original four-field descriptor only; no service/DB imports."""
from __future__ import annotations
import ast
import base64
from dataclasses import asdict, dataclass
import hashlib
import json
from pathlib import Path
import re
import sys
import types

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "maintenance/reference-python/python/fpl_video/runtime/files/signed_payloads.py"

def export():
    module = types.ModuleType("asset_description_source_contract")
    sys.modules[module.__name__] = module
    module.__dict__.update(dict(asdict=asdict, dataclass=dataclass, hashlib=hashlib,
                                json=json, Path=Path, re=re, base64=base64))
    nodes = [node for node in ast.parse(SOURCE.read_text()).body if isinstance(node, ast.ClassDef) and node.name == "ModelOutputDescription"]
    if len(nodes) != 1:
        raise ValueError("descriptor source drift")
    exec(compile(ast.Module(body=nodes, type_ignores=[]), str(SOURCE), "exec"), module.__dict__)
    model = module.ModelOutputDescription
    base = dict(filename="movie.mp4", mime_type="video/mp4", byte_size=24, content_sha256="a" * 64)
    changes = [
        {}, {"filename": "中文🎬.mp4"}, {"filename": 'quote".mp4'},
        {"filename": "quote\\.mp4"}, {"filename": "line\n.mp4"},
        {"filename": "../movie.mp4"}, {"filename": "."}, {"filename": ".."},
        {"filename": "é" * 255}, {"filename": "é" * 256},
        {"filename": "x\u2028y.mp4"}, {"filename": ""},
        {"mime_type": "Video/MP4"}, {"mime_type": "video/mp4; charset=utf-8"},
        {"mime_type": "application/octet-stream"}, {"mime_type": "video/x-custom+type"},
        {"byte_size": 0}, {"byte_size": -1}, {"byte_size": True},
        {"byte_size": 1.0}, {"byte_size": "24"},
        {"byte_size": 200 * 1024**2}, {"byte_size": 5 * 1024**3},
        {"byte_size": 2**40}, {"byte_size": 9007199254740993},
        {"byte_size": 2**63 - 1}, {"content_sha256": "A" * 64},
        {"content_sha256": "g" * 64}, {"content_sha256": "a" * 63},
        {"ignored": 1},
    ]
    inputs = [{**base, **change} for change in changes]
    inputs += [{key: value for key, value in base.items() if key != missing} for missing in base]
    cases = []
    for value in inputs:
        row = dict(input=value, accepted=False)
        try:
            descriptor = model(**value)
            row.update(accepted=True, encoded=descriptor.encoded().decode("ascii"), fingerprint=descriptor.fingerprint)
        except (TypeError, ValueError):
            pass
        cases.append(row)
    return dict(source=str(SOURCE.relative_to(ROOT)), source_sha256=hashlib.sha256(SOURCE.read_bytes()).hexdigest(), generator_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(), cases=cases)

if __name__ == "__main__":
    result = export()
    path = ROOT / "internal/contracts/testdata/asset-description-oracles.json"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"cases": len(result["cases"])}))
