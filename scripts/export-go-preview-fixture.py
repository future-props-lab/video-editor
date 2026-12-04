"""Run the old pure preflight over injected synthetic facts, without a database."""
import asyncio
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace
from uuid import NAMESPACE_URL, uuid5
from fpl_video.editor.render_preflight import VideoRenderPreflight
from fpl_video.editor.schemas import VideoEditorRenderPreviewIn

owner="owner"
project=str(uuid5(NAMESPACE_URL,"video-project\0owner\0read-project"))
document={"tracks":[{"id":"track","kind":"visual","name":"颜色🧭","order":0,"clips":[{"id":"clip","trackId":"track","kind":"color","name":"颜色🧭","timelineStartUs":0,"durationUs":1000000,"color":"#123456"}]}]}
class Fixture(VideoRenderPreflight):
    async def _timeline(self,identity):
        assert identity==project
        return SimpleNamespace(document=document,revision=0)
    async def _asset_fingerprints(self,*_):return []
preview=asyncio.run(Fixture(None,owner).preview(project,VideoEditorRenderPreviewIn(expectedRevision=0,preset="720p30")))
fingerprint=hashlib.sha256(f"{owner}:{project}:2:{preview.fingerprint}".encode()).hexdigest()
destination=Path(__file__).resolve().parents[1]/"internal/storage/testdata/python-preview.json"
destination.parent.mkdir(parents=True,exist_ok=True)
destination.write_text(json.dumps({"project":project,"document":document,"fingerprint":fingerprint,"ready":preview.ready},ensure_ascii=False,indent=2)+"\n")
print(json.dumps({"cases":1,"ready":preview.ready}))
