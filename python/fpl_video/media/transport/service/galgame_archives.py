"""Stage files in the Galgame-only portable snapshot trust domain."""

from fpl_video.media.clients.archive_transfer import SnapshotFileDescription
from fpl_video.media.galgame.galgame_archives import GalgameArchives
from fpl_video.media.transport.service.archive_http import archive_router
from fpl_video.contracts.galgame_workshop.galgame_snapshot import (
    ARCHIVE_PREFIX,
    GalgameArchiveManifest,
    archive_target,
)

router = archive_router(
    prefix=ARCHIVE_PREFIX,
    archive_target=archive_target,
    auth_field="galgame_archive_auth",
    archive_factory=GalgameArchives,
    descriptor_type=SnapshotFileDescription,
    manifest_type=GalgameArchiveManifest,
    max_manifest_bytes=2 * 1024 * 1024,
)
