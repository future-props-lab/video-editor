"""Pure source compatibility examples, with no services, files or model calls."""
import copy
import hashlib
import json
from pathlib import Path
from fpl_video.contracts.video_editor.timeline_document import parse_timeline_document
from fpl_video.rendering.local.evaluator import TimelineFrameRenderer, FrameSource
from PIL import Image

def clip(kind="color", **changes):
    return {"id":"clip","trackId":"track","kind":kind,"name":"Clip","timelineStartUs":0,"durationUs":1000000,**({"color":"#ff0000"} if kind=="color" else {}),**changes}
def document(items=(), **changes):
    return {"tracks":[{"id":"track","kind":"visual","name":"Track","order":0,"clips":list(items)}],**changes}

inputs = [{}, document(), document([clip()]), document([clip("image",assetId="image")]), document([clip("text",text="中文🧭")]), document([clip("video",assetId="video",playbackRate=1.25)]),
 document([clip(transitionIn={"kind":"wipe-right","durationUs":100000})]),
 document([clip()],transitions=[{"placement":"in","toClipId":"clip","kind":"wipe-right","durationUs":200000},{"placement":"unknown","kind":"bad"}]),
 document([clip(transitionOut={"kind":"page-curl","durationUs":1000,"direction":"up"})]),
 document([clip("image")]),document([clip("text",text=" \u001c")]),document([clip("color",timedEffects=[{"id":"effect","kind":"blur","startUs":0,"durationUs":1}])]),
 document([clip("image",assetId="image",timedEffects=[{"id":"effect","kind":"blur","startUs":0,"durationUs":500000,"progressStart":0.2,"progressEnd":0.8}])]),
 document([clip(keyframes=[{"id":"key","property":"x","timeUs":1000001,"value":4}])]),
 {"assetOrganization":{"folders":[{"id":"one","name":"Straße"},{"id":"two","name":"STRASSE"}]}},
 {"assetOrganization":{"folders":[{"id":"one","name":" Name ","assetIds":["a"]}],"rootAssetIds":["a"]}},
 {"tracks":[{"id":"audio","kind":"audio","name":"Audio","order":0,"clips":[clip("audio",id="left",trackId="audio",assetId="audio"),clip("audio",id="right",trackId="audio",assetId="audio",timelineStartUs=750000)]}],"transitions":[{"id":"seam","kind":"audio-equal-power","placement":"between","fromClipId":"left","toClipId":"right","durationUs":20}]},
 document([clip("color",playbackRate=2)]), document([clip("audio",assetId="audio",chromaKey={})]), document([clip("image",assetId="image",timedEffects=[{"id":"effect","kind":"blur","startUs":0,"durationUs":2,"progressStart":0.8,"progressEnd":0.2}])])]
inputs.append(document([clip()],transitions=[{"id":"same","kind":"crossfade","placement":"between","fromClipId":"clip","toClipId":"clip","durationUs":10}]))
cases=[]
for value in inputs:
    try: cases.append({"input":value,"expected":parse_timeline_document(copy.deepcopy(value)).model_dump(mode="json",by_alias=True)})
    except ValueError: cases.append({"input":value,"invalid":True})
frames=[]
for paint,width in [("#000000",960),("#12aBeF",321),("#FFFFFF",1920)]:
    doc=parse_timeline_document({"settings":{"backgroundColor":paint}})
    image=TimelineFrameRenderer(doc,FrameSource(image_for_clip=lambda *_:None,font_for_clip=lambda *_:None)).render(0).resize((width,width*9//16),Image.Resampling.LANCZOS)
    frames.append({"color":paint,"width":width,"height":image.height,"rgba_sha256":hashlib.sha256(image.convert("RGBA").tobytes()).hexdigest()})
destination=Path(__file__).resolve().parents[1]/"internal/document/testdata/python-timeline.json"
destination.parent.mkdir(parents=True,exist_ok=True)
destination.write_text(json.dumps({"cases":cases,"frames":frames},ensure_ascii=False,indent=2)+"\n")
print(json.dumps({"cases":len(cases),"frames":len(frames)}))
