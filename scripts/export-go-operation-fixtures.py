"""Pure legacy command/result oracles; no services or model calls."""
import copy
import json
from pathlib import Path
from fpl_video.editor.projects import default_timeline
from fpl_video.editor.schemas import VideoEditorTimelineBatchIn, VideoEditorTimelineDocument
from fpl_video.editor.rules.timeline_operations import apply_operations
from fpl_video.editor.rules.timeline_validation import validate_timeline
from fpl_video.editor.errors import VideoEditorValidationError

def clip(identity="clip", kind="color", **changes):
    return {"id":identity,"trackId":"visual-1","kind":kind,"name":"Clip","timelineStartUs":0,"durationUs":1000000,**({"color":"#123456"} if kind=="color" else {}),**changes}
def add(c): return {"type":"addClip","clip":c}
def op(name, **fields): return {"type":name, **fields}
cases=[]
def case(name, commands, document=None):
    source=document or default_timeline()
    body={"expectedRevision":0,"requestId":"synthetic-request","operations":commands}
    row={"name":name,"document":source,"body":body}
    try:
        parsed=VideoEditorTimelineBatchIn.model_validate(body)
        row["operations"]= [o.model_dump(mode="json",by_alias=True,exclude_none=True) for o in parsed.operations]
        current=VideoEditorTimelineDocument.model_validate(source).model_dump(mode="json",by_alias=True,exclude_none=True)
        row["expected"]=validate_timeline(apply_operations(current,parsed))
    except (ValueError, VideoEditorValidationError):
        row["invalid"]=True
    cases.append(row)

case("add color",[add(clip())])
case("unknown settings filtered",[op("updateSettings",patch={"fps":60,"width":999,"unknown":None})])
case("unsupported fps",[op("updateSettings",patch={"fps":24})])
case("clip fields filtered",[add(clip()),op("updateClip",clipId="clip",patch={"name":"Renamed","color":"#abcdef","durationUs":33,"unknown":None})])
case("track locking",[op("updateTrack",trackId="visual-1",patch={"locked":True}),add(clip())])
case("track unlock permitted",[op("updateTrack",trackId="visual-1",patch={"locked":True}),op("updateTrack",trackId="visual-1",patch={"locked":False}),add(clip())])
case("wrong track kind",[add(clip(trackId="audio-1"))])
case("overlapping visual clips",[add(clip()),add(clip("other",timelineStartUs=500000))])
case("duplicate clip id",[add(clip()),add(clip(timelineStartUs=1000000))])
case("duplicate track order",[op("reorderTrack",trackId="audio-1",order=0)])
case("duplicate track id",[op("addTrack",track={"id":"visual-1","kind":"visual","name":"New","order":3})])
case("new track",[op("addTrack",track={"id":"new","kind":"visual","name":"New","order":3}),op("reorderTrack",trackId="new",order=5)])
case("remove track",[op("removeTrack",trackId="mixed-1")])
case("move color",[add(clip()),op("moveClip",clipId="clip",trackId="visual-1",timelineStartUs=2000000)])
case("trim color",[add(clip()),op("trimClip",clipId="clip",timelineStartUs=200000,durationUs=600000,sourceInUs=0)])
case("duplicate color",[add(clip()),op("duplicateClip",clipId="clip",newClipId="copy")])
case("remove clip",[add(clip()),op("removeClip",clipId="clip")])
case("ripple delete",[add(clip()),add(clip("other",timelineStartUs=1000000)),op("rippleDelete",clipId="clip")])
case("split color",[add(clip()),op("splitClip",clipId="clip",atUs=400000,newClipId="right")])
case("invalid split",[add(clip()),op("splitClip",clipId="clip",atUs=1000000,newClipId="right")])
case("link and unlink",[add(clip()),add(clip("other",timelineStartUs=1000000)),op("linkClips",clipIds=["clip","other"],linkGroupId="linked"),op("unlinkClips",clipId="clip")])
case("add keyframe",[add(clip()),op("addKeyframe",clipId="clip",keyframe={"id":"key","property":"opacity","timeUs":100000,"value":0.5})])
case("missing keyframe",[add(clip()),op("addKeyframe",clipId="clip")])
case("keyframe outside",[add(clip()),op("addKeyframe",clipId="clip",keyframe={"id":"key","property":"opacity","timeUs":1000001,"value":0.5})])
case("edge transition",[add(clip()),op("setTransition",clipId="clip",edge="in",transition={"kind":"crossfade","durationUs":100000})])
case("legacy transition alias",[add(clip()),op("setTransition",clipId="clip",edge="in",transition={"kind":"wipe-right","durationUs":100000})])
case("clear edge transition",[add(clip(transitionIn={"kind":"crossfade","durationUs":100000})),op("setTransition",clipId="clip",edge="in",transition=None)])
case("speed video",[add(clip(kind="video",assetId="video")),op("setClipSpeed",clipId="clip",playbackRate=1.25)])
case("speed invalid color",[add(clip()),op("setClipSpeed",clipId="clip",playbackRate=2)])
case("split timed effect",[add(clip(kind="image",assetId="image",timedEffects=[{"id":"pulse","kind":"blur","startUs":0,"durationUs":1000000,"progressStart":0.2,"progressEnd":0.8}])),op("splitClip",clipId="clip",atUs=400000,newClipId="right")])
case("source references in folders",[op("setAssetOrganization",organization={"folders":[{"id":"folder","name":" Clips ","assetIds":["image"]}]})])
audio_pair=[add(clip("a",kind="audio",trackId="audio-1",assetId="audio")),add(clip("b",kind="audio",trackId="audio-1",assetId="audio",timelineStartUs=1000000))]
alignment=op("alignAudioSeam",fromClipId="a",toClipId="b",sourceInUs=300000,fadeDurationUs=100000,transitionId="seam")
transition=op("setAudioTransition",fromClipId="a",toClipId="b",durationUs=200000,transitionId="seam",kind="audio-equal-power")
case("align audio seam",[*audio_pair,alignment])
case("set audio transition",[*audio_pair,transition])
case("resize audio transition",[*audio_pair,transition,{**transition,"durationUs":300000,"kind":"audio-dip"}])
case("audio seam too long",[*audio_pair,{**transition,"durationUs":1000000}])
case("audio seam gap",[audio_pair[0],add(clip("b",kind="audio",trackId="audio-1",assetId="audio",timelineStartUs=1500000)),transition])
case("align other audio asset",[audio_pair[0],add(clip("b",kind="audio",trackId="audio-1",assetId="other",timelineStartUs=1000000)),alignment])
case("align looped audio",[add(clip("a",kind="audio",trackId="audio-1",assetId="audio",sourceLoop=True)),audio_pair[1],alignment])
case("align shifts linked following",[*audio_pair,add(clip("c",kind="audio",trackId="audio-1",assetId="audio",timelineStartUs=2000000,linkGroupId="following")),add(clip("visual-follower",timelineStartUs=2000000,linkGroupId="following")),alignment])
case("align locked linked following",[*audio_pair,add(clip("c",kind="audio",trackId="audio-1",assetId="audio",timelineStartUs=2000000,linkGroupId="following")),add(clip("visual-follower",timelineStartUs=2000000,linkGroupId="following")),op("updateTrack",trackId="visual-1",patch={"locked":True}),alignment])

target=Path(__file__).resolve().parents[1]/"internal/document/testdata/python-operations.json"
target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+"\n")
print(json.dumps({"cases":len(cases)}))
