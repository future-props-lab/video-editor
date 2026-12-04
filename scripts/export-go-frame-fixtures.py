"""Compare extracted compositor pixels with the archived pure provider renderer."""
import hashlib
import io
import json
import subprocess
from pathlib import Path
from PIL import Image
from fpl_video.contracts.video_editor.timeline_document import parse_timeline_document
from fpl_video.rendering.local.frame_renderer import render_plan_frame
from fpl_video.rendering.local.inputs import RenderPlan

target=Path(__file__).resolve().parents[1]/"internal/compositor/testdata"
target.mkdir(parents=True,exist_ok=True)
image=Image.new("RGB",(64,32),"#00ff00")
for x in range(32):
    for y in range(32): image.putpixel((x,y),(255,0,0))
image.save(target/"image.png")
frames=[]
for index,paint in enumerate(("#ff0000","#00ff00","#0000ff")):
    path=target/f"source-{index}.png"
    Image.new("RGB",(64,32),paint).save(path)
    frames.append(path)
subprocess.run(["/opt/homebrew/bin/ffmpeg","-hide_banner","-loglevel","error","-y","-framerate","5","-i",str(target/"source-%d.png"),"-c:v","ffv1",str(target/"video.mkv")],check=True,capture_output=True)
for path in frames: path.unlink()

def clip(kind="color",**changes):
    return {"id":"clip","trackId":"visual","name":"Clip","kind":kind,"timelineStartUs":0,"durationUs":1000000,**({"color":"#13579b"} if kind=="color" else {}),**changes}
rows=[]
def frame(name,item,time_us=100000,compare=""):
    document=parse_timeline_document({"tracks":[{"id":"visual","kind":"visual","name":"Visual","order":0,"clips":[item]}]})
    files={}
    if item.get("assetId"): files[item["assetId"]]=target/("video.mkv" if item["kind"]=="video" else "image.png")
    png=render_plan_frame(RenderPlan(document,files),time_us=time_us,width=640,without_chroma_clip_id=compare or None)
    rgba=Image.open(io.BytesIO(png)).convert("RGBA")
    rows.append({"name":name,"document":document.model_dump(mode="json",by_alias=True),"time_us":time_us,"width":640,"compare":compare,"files":{key:path.name for key,path in files.items()},"rgba_sha256":hashlib.sha256(rgba.tobytes()).hexdigest()})
frame("color",clip())
frame("opacity",clip(transform={"opacity":0.5}))
frame("text CJK",clip("text",text="原生画面 A",fontSize=72))
frame("image",clip("image",assetId="image"))
frame("chroma",clip("image",assetId="image",chromaKey={"enabled":True}))
frame("chroma comparison",clip("image",assetId="image",chromaKey={"enabled":True}),compare="clip")
frame("video first frame",clip("video",assetId="video"),time_us=100000)
frame("video selected PTS",clip("video",assetId="video"),time_us=450000)
(target/"python-frames.json").write_text(json.dumps(rows,ensure_ascii=False,indent=2)+"\n")
print(json.dumps({"frames":len(rows),"model_calls":0}))
