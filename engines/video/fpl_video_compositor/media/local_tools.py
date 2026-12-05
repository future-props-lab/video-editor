"""Use the common owned native-tool policy without capturing ffmpeg logs."""
from __future__ import annotations
import os
from fpl_video_compositor.exporting.local_tools import subprocess as shared


input_format = ""


class MediaTools:
    @staticmethod
    def run(args, **kwargs):
        if not isinstance(args, list) or not args or args[0] != "ffmpeg":
            raise ValueError("media probing belongs to the bounded Go port")
        if input_format:
            prepared = [args[0]]
            for arg in args[1:]:
                if arg == "-i":
                    prepared += ["-f", input_format]
                prepared.append(arg)
            args = prepared
        kwargs.pop("capture_output", None)
        kwargs["stdout"], kwargs["stderr"] = shared.DEVNULL, shared.DEVNULL
        kwargs["timeout"] = min(300, max(1, float(os.environ["FPL_VIDEO_MEDIA_COMMAND_TIMEOUT"])))
        return shared.run(args, **kwargs)


subprocess = MediaTools()
