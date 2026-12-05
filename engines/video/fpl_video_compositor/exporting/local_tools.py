"""Restrict the extracted renderer's native tools to local staged media."""
from __future__ import annotations

import os
import subprocess as native
from pathlib import Path


def command(args):
    if not isinstance(args, list) or not args or args[0] not in {"ffmpeg", "ffprobe"}:
        raise ValueError("unsupported export executable")
    executable = Path(os.environ["FPL_VIDEO_TOOL_DIRECTORY"]) / args[0]
    if not executable.is_absolute() or not executable.is_file():
        raise ValueError("export executable unavailable")
    result = [str(executable)]
    if args[0] == "ffprobe":
        result += ["-protocol_whitelist", "file,pipe"]
    for arg in args[1:]:
        if args[0] == "ffmpeg" and arg == "-i":
            result += ["-protocol_whitelist", "file,pipe"]
        result.append(arg)
    return result


class LocalSubprocess:
    PIPE, DEVNULL, TimeoutExpired = native.PIPE, native.DEVNULL, native.TimeoutExpired

    @staticmethod
    def Popen(args, **kwargs):
        kwargs["start_new_session"] = False
        return native.Popen(command(args), **kwargs)

    @staticmethod
    def run(args, **kwargs):
        kwargs.setdefault("timeout", 30)
        kwargs["start_new_session"] = False
        return native.run(command(args), **kwargs)


subprocess = LocalSubprocess()
