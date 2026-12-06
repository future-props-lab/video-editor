"""One-shot local compositor, schema 1. No backend, identity, SQL or network API."""
import base64
import json
import sys
from pathlib import Path

sys.path.insert(0,str(Path(__file__).resolve().parent))
from fpl_video_compositor.contracts.video_editor.timeline_document import VideoEditorTimelineDocument, VideoEditorClip
from fpl_video_compositor.rendering.local.text_layer import text_layer_png
from fpl_video_compositor.rendering.local.audio_matching import match_audio, AudioMatchError
from fpl_video_compositor.rendering.local.frame_renderer import render_plan_frame
from fpl_video_compositor.rendering.local.inputs import RenderPlan
from fpl_video_compositor.rendering.local.timeline_ranges import frame_asset_ids, timeline_duration_us

MAX_INPUT=8*1024*1024

def local_file(value):
    if not isinstance(value,str) or Path(value).name!=value or value in (".",".."):
        raise ValueError("invalid staged filename")
    path=Path.cwd()/value
    if path.is_symlink() or not path.is_file() or path.resolve().parent!=Path.cwd().resolve():
        raise ValueError("staged file unavailable")
    return path

def render(body):
    if body.get("schema_version")!=1:
        raise ValueError("unsupported protocol")
    operation=body.get("operation")
    if operation=="text":
        clip=VideoEditorClip.model_validate(body["clip"])
        files=body.get("assets",{})
        if clip.kind!="text" or set(files)!=({clip.font_asset_id} if clip.font_asset_id else set()):
            raise ValueError("text source mismatch")
        content=text_layer_png(clip,local_file(files[clip.font_asset_id]) if clip.font_asset_id else None)
        if len(content)>12*1024*1024: raise ValueError("text output limit")
        return {"content":base64.b64encode(content).decode("ascii")}
    if operation=="audio-seams":
        identity=body["asset_id"]
        if set(body["assets"])!={identity}: raise ValueError("audio source mismatch")
        result=match_audio(local_file(body["assets"][identity]),asset_id=identity,
            duration_us=body["duration_us"],reference_end_us=body["reference_end_us"],
            search_end_us=body["search_end_us"],rate=body["rate"])
        return {"result":result.model_dump(mode="json",by_alias=True)}
    if operation!="frame": raise ValueError("unsupported operation")
    document=VideoEditorTimelineDocument.model_validate(body["document"])
    time_us,width=body["time_us"],body["width"]
    if type(time_us) is not int or time_us<0 or time_us>timeline_duration_us(document) or type(width) is not int or not 320<=width<=1920:
        raise ValueError("invalid frame bounds")
    compare=body.get("without_chroma_clip_id") or None
    if compare and not any(clip.id==compare and clip.chroma_key and clip.chroma_key.enabled for track in document.tracks for clip in track.clips):
        raise ValueError("invalid comparison clip")
    files=body.get("assets",{})
    if not isinstance(files,dict) or set(files)!=frame_asset_ids(document,time_us):
        raise ValueError("frame source closure mismatch")
    paths={identity:local_file(filename) for identity,filename in files.items()}
    content=render_plan_frame(RenderPlan(document,paths),time_us=time_us,width=width,without_chroma_clip_id=compare)
    if len(content)>12*1024*1024:
        raise ValueError("frame output limit")
    return {"content":base64.b64encode(content).decode("ascii")}

try:
    raw=sys.stdin.buffer.read(MAX_INPUT+1)
    if len(raw)>MAX_INPUT:
        raise ValueError("input limit")
    result=render(json.loads(raw))
    result["schema_version"]=1
except AudioMatchError as exc:
    result={"schema_version":1,"error":{"code":exc.code}}
except (ValueError,KeyError,TypeError):
    result={"schema_version":1,"error":{"code":"frame_rejected"}}
except Exception:
    result={"schema_version":1,"error":{"code":"frame_engine_failed"}}
sys.stdout.write(json.dumps(result,separators=(",",":"),allow_nan=False))
