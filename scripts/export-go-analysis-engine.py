"""Extract only deterministic audio matching and source-segment encoding."""
from pathlib import Path
import hashlib,json
ROOT=Path(__file__).resolve().parents[1]
FILES={
'maintenance/reference-python/python/fpl_video/rendering/local/audio_matching.py':'engines/video/fpl_video_compositor/rendering/local/audio_matching.py',
'maintenance/reference-python/python/fpl_video/contracts/video_editor/audio_seam_results.py':'engines/video/fpl_video_compositor/contracts/video_editor/audio_seam_results.py',
'maintenance/reference-python/python/fpl_video/rendering/local/video_segment_encode.py':'engines/video/fpl_video_compositor/exporting/segment_encode.py',
}
def export():
    manifest={'source':{},'target':{},'transform':'namespace imports and bounded local subprocess adapter only','generator_sha256':hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}
    for source,target in FILES.items():
        original=ROOT/source;output=ROOT/target;text=original.read_text()
        if source.endswith('video_segment_encode.py'):
            text=text.replace('import subprocess','from .local_tools import subprocess').replace('from fpl_video.rendering.local.render_engine','from .render_engine').replace('from fpl_video.rendering.local.speed','from ..rendering.local.speed')
        else:text=text.replace('from fpl_video.','from fpl_video_compositor.')
        output.parent.mkdir(parents=True,exist_ok=True);output.write_text(text)
        manifest['source'][source]=hashlib.sha256(original.read_bytes()).hexdigest();manifest['target'][target]=hashlib.sha256(output.read_bytes()).hexdigest()
    (ROOT/'engines/video/analysis-source-manifest.json').write_text(json.dumps(manifest,indent=2)+'\n')
if __name__=='__main__':export()
