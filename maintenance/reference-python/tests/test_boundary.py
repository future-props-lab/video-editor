import httpx
from fpl_video.owner_access import create_ticket


async def test_native_original_download_is_account_scoped(paired_application):
    import hashlib
    import hmac
    import io
    import wave

    app, clients, _, _ = paired_application
    data = io.BytesIO()
    with wave.open(data, "wb") as stream:
        stream.setnchannels(1); stream.setsampwidth(2); stream.setframerate(16000)
        stream.writeframes(b"\0\0" * 1600)
    files = {"upload": ("sample.wav", data.getvalue(), "audio/wav")}
    first = await clients[0].post("/v1/files", files=files)
    other = await clients[1].post("/v1/files", files=files)
    assert first.status_code == other.status_code == 200
    token = hmac.new(app.state.owner_access.state["session_secret"].encode(), b"dsh-plugin-v1", hashlib.sha256).hexdigest()
    async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://127.0.0.1:9361",
        headers={"Authorization": "Bearer " + token}) as plugin:
        response = await plugin.get("/v1/files/" + first.json()["id"] + "/content")
        assert response.status_code == 200 and response.content == data.getvalue()
        assert (await plugin.get("/v1/files/" + other.json()["id"] + "/content")).status_code == 404
        assert (await plugin.post("/v1/auth/logout")).status_code == 403


async def test_core_session_revocation_is_checked_on_each_request(paired_application):
    app, clients, root, authority = paired_application
    client = clients[0]
    assert (await client.get("/v1/auth/me")).status_code == 200
    authority.tokens.pop("alpha-token")
    assert (await client.get("/v1/auth/me")).status_code == 401
    # Legacy owner tickets are no longer a browser authentication bypass.
    response = await client.post(
        "/v1/app/session", json={"ticket": create_ticket(root), "state": "no-core-state"}
    )
    assert response.status_code in {401, 403}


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
