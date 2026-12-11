#!/usr/bin/env python3
"""Export only the archived Source's pure filename rule, never services/data."""
import ast
import hashlib
import json
import sys
from pathlib import Path

root=Path(__file__).resolve().parents[1]
source=root/'maintenance/reference-python/python/fpl_video/runtime/files/names.py'
raw=source.read_bytes()
tree=ast.parse(raw)
selected=ast.Module(body=[ast.ImportFrom(module='pathlib',names=[ast.alias(name='Path')],level=0),*[node for node in tree.body if isinstance(node,ast.FunctionDef) and node.name=='display_name_without_original_extension']],type_ignores=[])
namespace={}
exec(compile(ast.fix_missing_locations(selected),str(source),'exec'),namespace)
filenames=['image.png','中文新图.PNG','movie.final.MP4','source.wav','font.otf',' archive .png',' .PNG','.png','..png','...png','image.png.png','name','name.',' spaced .png','中 文\t.PNG','\u2003中文.PNG','\x1cimage.png','\x1fimage.png','\u00a0image.png','\u200bimage.png','猫🙂.WebM','a.b.c.m4a','image.PNG\t','image.png ','image.İ','image.ß','  .mp4','a..PNG','[name].png','quote"file.png']
result={'python_version':sys.version.split()[0],'source':'maintenance/reference-python/python/fpl_video/runtime/files/names.py','source_sha256':hashlib.sha256(raw).hexdigest(),'cases':[{'filename':name,'display_name':namespace['display_name_without_original_extension'](name,name)} for name in filenames]}
(root/'internal/contracts/asset_display_name_oracles.json').write_text(json.dumps(result,ensure_ascii=True,indent=2)+'\n')
