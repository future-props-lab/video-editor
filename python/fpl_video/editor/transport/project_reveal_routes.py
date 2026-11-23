"""Open the verified project folder using the original local browser authority."""

from fastapi import APIRouter, Request

from fpl_video.media.clients.project_reveal_http import (
    open_verified_project_folder,
    require_local_project_request,
)
from fpl_video.editor.errors import VideoEditorNotFoundError
from fpl_video.editor.projects import VideoEditorProjects
from fpl_video.editor.transport.website.errors import _error
from fpl_video.http_dependencies import SessionDep, StudioAuth
from fpl_video.contracts.asset_library.project_snapshots import ProjectFolderOpenOut

router = APIRouter()


@router.post("/projects/{project_id}/open-folder", response_model=ProjectFolderOpenOut)
async def reveal_project_folder(
    request: Request,
    principal: StudioAuth,
    session: SessionDep,
    project_id: str,
) -> ProjectFolderOpenOut:
    require_local_project_request(request, principal)
    try:
        await VideoEditorProjects(session, principal.user_id).row(project_id)
    except VideoEditorNotFoundError as exc:
        raise _error(exc) from None
    return await open_verified_project_folder(request, session, "video-editor", project_id)
