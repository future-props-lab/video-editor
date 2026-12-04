"""Explicit maintenance extraction of the credential-free rendering closure."""
import ast
import hashlib
import json
from pathlib import Path

root=Path(__file__).resolve().parents[1]
source=root/"python"
engine=root/"engines/video"
target=engine/"fpl_video_compositor"
queue=["fpl_video.rendering.local.frame_renderer"]
modules={}
while queue:
    module=queue.pop()
    if module in modules:
        continue
    if not (module.startswith("fpl_video.rendering.local.") or module=="fpl_video.contracts.video_editor.timeline_document"):
        raise ValueError("renderer cannot import an application backend: "+module)
    path=source/Path(*module.split(".")).with_suffix(".py")
    text=path.read_text()
    modules[module]=(path,text)
    for node in ast.walk(ast.parse(text)):
        if isinstance(node,ast.ImportFrom) and node.module and node.module.startswith("fpl_video."):
            queue.append(node.module)
        if isinstance(node,ast.Import):
            queue.extend(item.name for item in node.names if item.name.startswith("fpl_video."))
manifest={"source":"python-baseline-2026-12-03","purpose":"deterministic compositor only; no HTTP, database, identity, task queue or model execution","files":{}}
for module,(path,text) in sorted(modules.items()):
    relative=Path(*module.split(".")[1:]).with_suffix(".py")
    destination=target/relative
    destination.parent.mkdir(parents=True,exist_ok=True)
    for parent in (target,*destination.parents):
        if parent==engine:
            break
        parent.joinpath("__init__.py").touch()
    copied=text.replace("fpl_video.","fpl_video_compositor.")
    if relative.as_posix()=="rendering/local/frame_renderer.py":
        copied=copied.replace('"-ss",','"-protocol_whitelist",\n            "file,pipe",\n            "-ss",')
    destination.write_text(copied)
    manifest["files"][relative.as_posix()]={"source":str(path.relative_to(root)),"source_sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"engine_sha256":hashlib.sha256(destination.read_bytes()).hexdigest()}
for name in ("NotoSansSC-Regular.ttf","OFL.txt"):
    path=source/"fpl_video/rendering/local/assets"/name
    destination=target/"rendering/local/assets"/name
    destination.parent.mkdir(parents=True,exist_ok=True)
    destination.write_bytes(path.read_bytes())
    manifest["files"][str(destination.relative_to(target))]={"source":str(path.relative_to(root)),"source_sha256":hashlib.sha256(path.read_bytes()).hexdigest(),"engine_sha256":hashlib.sha256(destination.read_bytes()).hexdigest()}
engine.joinpath("source-manifest.json").write_text(json.dumps(manifest,indent=2)+"\n")
print(json.dumps({"modules":len(modules),"assets":2}))
