import shutil

import pytest


async def test_timeline_idempotency_conflict_and_real_ffmpeg_preview(application):
    app, client, _ = application
    if not shutil.which("ffmpeg"):
        pytest.skip("FFmpeg must be installed for render verification")
    created = await client.post("/v1/video-editor/projects", json={"title": "实际预览验收"})
    assert created.status_code == 200, created.text
    project = "/v1/video-editor/projects/" + created.json()["id"]
    body = {
        "expectedRevision": 0,
        "requestId": "seed-preview",
        "operations": [
            {
                "type": "addClip",
                "clip": {
                    "id": "color",
                    "name": "Color",
                    "trackId": "visual-1",
                    "kind": "color",
                    "color": "#123456",
                    "timelineStartUs": 0,
                    "durationUs": 100000,
                },
            }
        ],
    }
    edited = await client.post(project + "/timeline/operations", json=body)
    assert edited.status_code == 200, edited.text
    repeated = await client.post(project + "/timeline/operations", json=body)
    assert repeated.status_code == 200 and repeated.json() == edited.json()
    conflict = await client.post(
        project + "/timeline/operations", json={**body, "requestId": "stale-edit"}
    )
    assert conflict.status_code == 409, conflict.text
    route = project + "/preview/renders"
    submitted = await client.post(
        route, json={"expectedRevision": 1, "requestId": "preview-render"}
    )
    assert submitted.status_code == 200, submitted.text
    video = app.state.components["video"].state
    renderer = app.state.components["rendering"].state
    await video.render_delivery.process_once()
    await renderer.video_exports.process_once()
    await video.render_delivery.process_once()
    status = await client.get(route)
    assert status.status_code == 200, status.text
    item = status.json()["items"][0]
    assert item["valid"], item
    output = await client.get(item["mediaUrl"], headers={"Range": "bytes=0-31"})
    assert output.status_code == 206, output.text[:500]
    assert len(output.content) == 32 and b"ftyp" in output.content[:16]
