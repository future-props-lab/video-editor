"""Archive original provider text pixels and audio candidates for native parity."""
import hashlib,io,json,math,struct,wave
from pathlib import Path
from PIL import Image
from fpl_video.contracts.video_editor.timeline_document import VideoEditorClip
from fpl_video.rendering.local.text_layer import text_layer_png
from fpl_video.rendering.local.audio_matching import match_audio
root=Path(__file__).resolve().parents[1]
out=root/'internal/compositor/testdata'
wav=out/'seam.wav'
with wave.open(str(wav),'wb') as f:
    f.setnchannels(1);f.setsampwidth(2);f.setframerate(11025)
    f.writeframes(b''.join(struct.pack('<h',round(13000*math.sin(2*math.pi*220*n/11025)*(0.7+0.3*math.sin(2*math.pi*n/11025)))) for n in range(11025*10)))
clip=VideoEditorClip.model_validate(dict(id='text',trackId='visual',kind='text',name='字幕',timelineStartUs=0,durationUs=1000000,text='迁移验收\nText layer',fontSize=36,textMaxWidth=400,textStyle=dict(align='center',backgroundColor='#112233',backgroundOpacity=0.5,strokeColor='#ffffff',strokeWidth=1)))
with Image.open(io.BytesIO(text_layer_png(clip,None))) as im:
    text=dict(clip=clip.model_dump(mode='json',by_alias=True),width=im.width,height=im.height,rgba_sha256=hashlib.sha256(im.convert('RGBA').tobytes()).hexdigest())
result=match_audio(wav,asset_id='audio',duration_us=10_000_000,reference_end_us=3_000_000,search_end_us=9_000_000,rate=1)
manifest=dict(text=text,audio=result.model_dump(mode='json',by_alias=True),sources={str(p.relative_to(root)):hashlib.sha256(p.read_bytes()).hexdigest() for p in [root/'maintenance/reference-python/python/fpl_video/rendering/local/text_layer.py',root/'maintenance/reference-python/python/fpl_video/rendering/local/audio_matching.py']})
(out/'python-analysis.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n')
