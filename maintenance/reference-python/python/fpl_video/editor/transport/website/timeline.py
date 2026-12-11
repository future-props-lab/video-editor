"""Publish the timeline editing operation in both site assemblies."""

from fastapi import APIRouter, Request

from fpl_video.editor.errors import (
    VideoEditorNotFoundError,
    VideoEditorUnavailableError,
    VideoEditorValidationError,
)
from fpl_video.editor.schemas import VideoEditorTimelineBatchIn, VideoEditorTimelineOut
from fpl_video.editor.timeline import VideoEditorTimelines
from fpl_video.editor.transport.website.errors import _error
from fpl_video.http_dependencies import OwnerDep, SessionDep

router = APIRouter()


@router.post("/projects/{project_id}/timeline/operations", response_model=VideoEditorTimelineOut)
async def apply_timeline_operations(
    request: Request,
    session: SessionDep,
    owner_user_id: OwnerDep,
    project_id: str,
    body: VideoEditorTimelineBatchIn,
) -> VideoEditorTimelineOut:
    try:
        assets = request.app.state.video_assets(request, session, owner_user_id)
        return await VideoEditorTimelines(session, owner_user_id).apply(
            project_id, body, assets=assets
        )
    except (
        VideoEditorNotFoundError,
        VideoEditorValidationError,
        VideoEditorUnavailableError,
    ) as exc:
        raise _error(exc) from None
