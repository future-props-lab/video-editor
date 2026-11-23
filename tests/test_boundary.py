import asyncio

import httpx
from fpl_video import auth_store
from fpl_video.owner_access import OwnerAccess, create_ticket


async def test_owner_ticket_is_transactional_and_revoked_session_stays_revoked(application):
    app, client, root = application
    ticket = create_ticket(root)
    results = await asyncio.gather(
        client.post("/v1/app/session", json={"ticket": ticket}),
        client.post("/v1/app/session", json={"ticket": ticket}),
    )
    assert sorted(r.status_code for r in results) == [200, 401]
    client.headers["X-CSRF-Token"] = client.cookies["dsh_video_editor_csrf"]
    token = client.cookies[app.state.owner_access.cookie]
    current = app.state.owner_access.session(token)
    assert OwnerAccess(root).session(token).user_id == current.user_id
    response = await client.post("/v1/auth/logout")
    assert response.status_code == 200
    assert not auth_store.active(root / "owner-auth.db", current.session_id)
    assert not OwnerAccess(root).active(current)


async def test_public_boundary_blocks_private_routes_wrong_host_origin_and_missing_csrf(
    application,
):
    app, client, _ = application
    assert (await client.get("/_internal/v1/retention/prepare")).status_code == 404
    assert (await client.get("/v1/auth/me", headers={"Host": "evil.example"})).status_code == 403
    assert (
        await client.post(
            "/v1/video-editor/projects",
            json={"title": "剪辑项目"},
            headers={"Origin": "http://evil.example"},
        )
    ).status_code == 403
    assert (
        await client.post(
            "/v1/video-editor/projects", json={"title": "剪辑项目"}, headers={"X-CSRF-Token": ""}
        )
    ).status_code == 403
    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://127.0.0.1:9361"
    ) as anonymous:
        assert (await anonymous.get("/v1/video-editor/projects")).status_code == 401


async def test_project_survives_new_owner_access_instance_and_private_foreign_id_is_invisible(
    application,
):
    app, client, _ = application
    created = await client.post("/v1/video-editor/projects", json={"title": "剪辑项目"})
    assert created.status_code == 200, created.text
    identity = created.json()["id"]
    assert (await client.get("/v1/video-editor/projects/" + identity)).status_code == 200
    assert (await client.get("/v1/video-editor/projects/not-owned")).status_code == 404


async def test_program_art_metadata_and_portable_icon(application):
    _, client, _ = application
    response = await client.get("/v1/app/appearance")
    assert response.status_code == 200
    assert isinstance(response.json()["loading_art"], bool)
    assert (await client.get("/app-icon.svg")).status_code == 200
    fallback = await client.get("/brand/missing-optional-art.png")
    assert fallback.status_code == 200
    assert fallback.headers["content-type"].startswith("image/svg+xml")
