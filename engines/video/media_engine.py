"""Credential-free processing of one staged project original; no services/DB."""
from __future__ import annotations
import hashlib
import json
import os
from pathlib import Path
import re
import resource
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
from fpl_video_compositor.media.derivatives import prepare_media
from fpl_video_compositor.media import local_tools

MAX_REQUEST = 1024 * 1024


def checked_file(name):
    if not isinstance(name, str) or Path(name).name != name or name in {".", ".."}:
        raise ValueError("invalid staged media name")
    path = Path.cwd() / name
    if path.is_symlink() or not path.is_file() or path.resolve().parent != Path.cwd().resolve():
        raise ValueError("staged media unavailable")
    return path


def digest(path):
    value = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            value.update(chunk)
    return value.hexdigest()


def process(body):
    if not isinstance(body, dict) or body.get("schema_version") != 1 or body.get("operation") != "project-media":
        raise ValueError("unsupported media protocol")
    asset, kind = body["asset_id"], body["kind"]
    if not isinstance(asset, str) or not re.fullmatch(r"[A-Za-z0-9_-]{1,128}", asset) or kind not in {"video", "audio", "image", "font"}:
        raise ValueError("invalid media descriptor")
    maximum = body["max_output_bytes"]
    if type(maximum) is not int or maximum < 1 or maximum > 2 * 1024**3:
        raise ValueError("invalid media capacity")
    resource.setrlimit(resource.RLIMIT_FSIZE, (maximum, maximum))
    probe = body["probe"]
    if not isinstance(probe, dict) or not probe:
        raise ValueError("missing confirmed probe")
    hint = body["input_format"]
    if hint not in {"", "wav", "mov", "matroska", "mp3", "aac", "flac", "ogg", "png_pipe", "jpeg_pipe", "webp_pipe"}:
        raise ValueError("invalid confirmed input format")
    local_tools.input_format = hint
    original = checked_file("original")
    outputs = Path.cwd() / "outputs"
    if outputs.exists() or outputs.is_symlink():
        raise ValueError("media outputs already exist")
    outputs.mkdir(mode=0o700)
    probe, proxy, thumbnail, waveform, fingerprint = prepare_media(original, asset, kind, outputs, probe)
    result = {}
    for variant, name in (("proxy", proxy), ("thumbnail", thumbnail), ("waveform", waveform)):
        if name is None:
            continue
        if Path(name).name != name:
            raise ValueError("invalid derived name")
        path = outputs / name
        if path.is_symlink() or not path.is_file() or path.stat().st_size > maximum:
            raise ValueError("derived media unavailable")
        mime = {".mp4": "video/mp4", ".webm": "video/webm", ".m4a": "audio/mp4", ".png": "image/png"}.get(path.suffix)
        if mime is None:
            raise ValueError("unexpected derived media format")
        result[variant] = dict(filename=name, mime=mime, byte_size=path.stat().st_size, sha256=digest(path))
    return dict(probe=probe, fingerprint=fingerprint, variants=result)


try:
    raw = sys.stdin.buffer.read(MAX_REQUEST + 1)
    if len(raw) > MAX_REQUEST:
        raise ValueError("media protocol capacity")
    reply = process(json.loads(raw))
except (ValueError, KeyError, TypeError):
    reply = {"error": {"code": "media_rejected"}}
except Exception:
    reply = {"error": {"code": "media_processing_failed"}}
reply["schema_version"] = 1
sys.stdout.write(json.dumps(reply, separators=(",", ":"), allow_nan=False))
