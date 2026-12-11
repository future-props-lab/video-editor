"""Private Video snapshot staging and publication after a source receipt."""

from fpl_video.media.motion.motion_archives import PortableProjectArchives
from fpl_video.media.storage.service_models import VideoArchiveBatch, VideoArchiveFile
from fpl_video.contracts.video_editor.video_snapshot import VideoArchiveManifest


class VideoArchives(PortableProjectArchives):
    service = "video"
    project_column = "video_editor_project_id"
    manifest_type = VideoArchiveManifest
    batch_model = VideoArchiveBatch
    file_model = VideoArchiveFile
    allowed_extensions = None
