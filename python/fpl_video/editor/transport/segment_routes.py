"""Preserve public Video segment creation, cancellation and ZIP download."""

from fastapi import APIRouter, Request
from fastapi.responses import FileResponse

from fpl_video.editor.errors import (
    VideoEditorNotFoundError,
    VideoEditorUnavailableError,
    VideoEditorValidationError,
)
from fpl_video.editor.handoffs.segment_downloads import segment_download
from fpl_video.editor.handoffs.segment_requests import SegmentRequests
from fpl_video.editor.schemas import VideoEditorSegmentExportCreateIn, VideoEditorTaskOut
from fpl_video.editor.transport.website.errors import _error
from fpl_video.http_dependencies import OwnerDep, SessionDep
from fpl_video.contracts.asset_library.errors import AssetError

router = APIRouter()
PATH = "/projects/{project_id}/segment-exports"


@router.post(PATH, response_model=VideoEditorTaskOut)
async def create_segment_export(
    request: Request,
    session: SessionDep,
    owner_user_id: OwnerDep,
    project_id: str,
    body: VideoEditorSegmentExportCreateIn,
) -> VideoEditorTaskOut:
    if request.app.state.render_delivery is None:
        raise _error(VideoEditorUnavailableError("分段导出暂不可用"))
    try:
        media = request.app.state.video_assets(request, session, owner_user_id)
        return await SegmentRequests(session, owner_user_id, request).create(
            project_id, body, media=media
        )
    except (
        VideoEditorNotFoundError,
        VideoEditorUnavailableError,
        VideoEditorValidationError,
    ) as exc:
        raise _error(exc) from None


@router.post(PATH + "/{task_id}/cancel", response_model=VideoEditorTaskOut)
async def cancel_segment_export(
    session: SessionDep, owner_user_id: OwnerDep, project_id: str, task_id: str
) -> VideoEditorTaskOut:
    try:
        return await SegmentRequests(session, owner_user_id).cancel(project_id, task_id)
    except VideoEditorNotFoundError as exc:
        raise _error(exc) from None


@router.get(
    PATH + "/{task_id}/download",
    response_class=FileResponse,
    responses={200: {"content": {"application/zip": {}}}},
)
async def download_segment_export(
    request: Request,
    session: SessionDep,
    owner_user_id: OwnerDep,
    project_id: str,
    task_id: str,
) -> FileResponse:
    try:
        return await segment_download(request, session, owner_user_id, project_id, task_id)
    except (VideoEditorNotFoundError, VideoEditorUnavailableError, AssetError) as exc:
        raise _error(exc) from None
