"""Schema-1 local movie render. Staged inputs only; no SQL, secrets or network."""
from __future__ import annotations

import hashlib
import json
import signal
import sys
import threading
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from fpl_video_compositor.contracts.video_editor.timeline_document import VideoEditorTimelineDocument, VideoEditorChromaKey
from fpl_video_compositor.rendering.local.inputs import RenderPlan
from fpl_video_compositor.rendering.local.chroma_key import bake_image
from fpl_video_compositor.exporting.render_engine import render_plan, render_document, RenderCancelled
from fpl_video_compositor.exporting.local_tools import subprocess
from fpl_video_compositor.exporting.presets import RENDER_PRESETS
from fpl_video_compositor.exporting.segment_encode import encode_segment, validate_segment_output

MAX_INPUT = 16 * 1024 * 1024
cancel = threading.Event()


def local_file(name):
    if not isinstance(name, str) or Path(name).name != name or name in {".", ".."}:
        raise ValueError("invalid staged name")
    path = Path.cwd() / name
    if path.is_symlink() or not path.is_file() or path.resolve().parent != Path.cwd().resolve():
        raise ValueError("staged input unavailable")
    return path


def probe_movie(path):
    result = subprocess.run(["ffprobe", "-v", "error", "-show_entries", "format=duration,format_name:stream=index,codec_type,codec_name,width,height,avg_frame_rate,pix_fmt,nb_frames,sample_rate,channels", "-of", "json", str(path)], check=True, capture_output=True)
    if len(result.stdout) > 1024 * 1024:
        raise ValueError("probe limit")
    probe = json.loads(result.stdout)
    probe["durationUs"] = max(0, round(float((probe.get("format") or {}).get("duration") or 0) * 1_000_000))
    return probe


def render(body):
    if not isinstance(body, dict) or body.get("schema_version") != 1 or body.get("operation") != "export":
        raise ValueError("unsupported export protocol")
    if body.get("segments"):
        return render_segments(body)
    document = VideoEditorTimelineDocument.model_validate(body["document"])
    preset, start, end = body["preset"], body["start_us"], body["end_us"]
    if preset not in RENDER_PRESETS or type(start) is not int or type(end) is not int or start < 0 or end <= start:
        raise ValueError("invalid export bounds")
    identities = {identity for track in document.tracks for clip in track.clips for identity in (clip.asset_id, clip.font_asset_id) if identity}
    files = body["assets"]
    if not isinstance(files, dict) or set(files) != identities:
        raise ValueError("export source closure mismatch")
    paths = {identity: local_file(name) for identity, name in files.items()}
    transparent=body.get("transparent",False)
    image_bake=body.get("image_bake")
    output = Path.cwd() / ("output.png" if image_bake else "output.mov" if transparent else "output.mp4")
    if output.exists() or output.is_symlink():
        raise ValueError("output already exists")
    if image_bake:
        if len(paths)!=1: raise ValueError("image source mismatch")
        probe=bake_image(next(iter(paths.values())),output,VideoEditorChromaKey.model_validate(image_bake))
    elif transparent:
        render_document(document,paths,output,preset=preset,start_us=start,end_us=end,cancel=cancel,progress=lambda _:None,transparent=True)
    else:
        render_plan(RenderPlan(document, paths), output, preset=preset, start_us=start, end_us=end, cancel=cancel, progress=lambda _: None)
    if not image_bake: probe = probe_movie(output)
    digest = hashlib.sha256()
    with output.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return dict(sha256=digest.hexdigest(), byte_size=output.stat().st_size, probe=probe)


def render_segments(body):
    segments=body["segments"]
    if not 1<=len(segments)<=100 or set(body["assets"])!={s["asset_id"] for s in segments}: raise ValueError("segment closure")
    sources={k:local_file(v) for k,v in body["assets"].items()}
    outputs=[]
    with zipfile.ZipFile("output.zip","x",compression=zipfile.ZIP_STORED) as archive:
        for index,item in enumerate(segments):
            if cancel.is_set(): raise RenderCancelled()
            original=sources[item["asset_id"]];source_probe=probe_movie(original)
            output=Path.cwd()/f"segment-{index}.mp4"
            encode_segment(original,output,source_in_us=item["source_in_us"],duration_us=item["duration_us"],playback_rate=item["playback_rate"],resolution=item["resolution"],fps=item["fps"],quality=item["quality"],audio_mode=item["audio_mode"],probe=source_probe,cancel_event=cancel)
            probe=probe_movie(output);validate_segment_output(probe,source_probe,{"audioMode":item["audio_mode"]})
            digest=hashlib.sha256()
            with output.open("rb") as source:
                for chunk in iter(lambda:source.read(1024*1024),b""):digest.update(chunk)
            outputs.append(dict(filename=item["filename"],sha256=digest.hexdigest(),byte_size=output.stat().st_size,probe=probe))
            archive.write(output,f"{index+1:03d}_"+item["filename"])
    result=Path.cwd()/"output.zip";digest=hashlib.sha256()
    with result.open("rb") as source:
        for chunk in iter(lambda:source.read(1024*1024),b""):digest.update(chunk)
    return dict(sha256=digest.hexdigest(),byte_size=result.stat().st_size,probe={"segments":outputs})


for event in (signal.SIGTERM, signal.SIGINT):
    signal.signal(event, lambda *_: cancel.set())
try:
    raw = sys.stdin.buffer.read(MAX_INPUT + 1)
    if len(raw) > MAX_INPUT:
        raise ValueError("export input limit")
    result = render(json.loads(raw))
except RenderCancelled:
    result = {"error": {"code": "export_cancelled"}}
except (ValueError, KeyError, TypeError):
    result = {"error": {"code": "export_rejected"}}
except Exception:
    result = {"error": {"code": "export_failed"}}
result["schema_version"] = 1
sys.stdout.write(json.dumps(result, separators=(",", ":"), allow_nan=False))
