"""Pinned native Core+Video API/CLI acceptance; generated data, zero models."""

import argparse
import hashlib
import http.client
import io
import json
import random
import secrets
import socket
import subprocess
import sys
import tarfile
import time
from http.cookies import SimpleCookie
from pathlib import Path
from urllib.parse import parse_qs, quote, urlsplit

from PIL import Image

WORKSPACE = Path(__file__).resolve().parents[3]
REPO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(WORKSPACE / "scripts"))
from go_page_fixture import Fixture  # noqa: E402
from go_sources import PROVIDERS, snapshot_go_sources  # noqa: E402

CORE_REVISION = "a0977272cc1b2f9f3420fe2e23b38ddc7d3602b6"


class NativeFixture(Fixture):
    development_local = False

    def snapshot_sources(self):
        revisions = {
            name: subprocess.check_output(
                ["git", "rev-parse", "HEAD"],
                cwd=WORKSPACE / "repos" / name,
                text=True,
            ).strip()
            for name in PROVIDERS
        }
        revisions["fpl-core"] = CORE_REVISION
        if self.reuse:
            self.versions = json.loads((self.reuse / "go-versions.json").read_text())
            if getattr(self, "browser_reuse", False):
                if self.versions["fpl-core"] != CORE_REVISION:
                    raise RuntimeError("Browser binary input differs from the fixed Core contract")
                subprocess.run(
                    [
                        "git",
                        "diff",
                        "--exit-code",
                        self.versions["video-editor"],
                        "HEAD",
                        "--",
                        "go.mod",
                        "go.sum",
                        "cmd",
                        "internal",
                        "engines",
                        "python",
                        "contracts",
                    ],
                    cwd=REPO,
                    check=True,
                    capture_output=True,
                )
                prior = json.loads((self.reuse / "report.json").read_text())
                if prior.get("error") or not prior.get("checks"):
                    raise RuntimeError("Browser requires a passing immutable native binary input")
                for name, executable in (("core", "fpl-core"), ("video", "fpl-video")):
                    if (
                        hashlib.sha256((self.reuse / executable).read_bytes()).hexdigest()
                        != prior["binary_sha256"][name]
                    ):
                        raise RuntimeError("Native binary input hash changed")
            else:
                for name in ("fpl-core", "fpl-kit", "video-editor"):
                    if self.versions[name] != revisions[name]:
                        raise RuntimeError(
                            "Cannot reuse binaries from different provider revisions"
                        )
            self.source = self.reuse / "source"
        else:
            self.source = self.directory / "source"
            self.versions = snapshot_go_sources(WORKSPACE, self.source, revisions)
            # Source-oracle tests deliberately execute archived pure Python and
            # extraction scripts. Include those from the exact same Video revision.
            archive = subprocess.check_output(
                [
                    "git",
                    "archive",
                    "--format=tar",
                    revisions["video-editor"],
                    "scripts",
                    "python",
                    "contracts",
                    "tests",
                ],
                cwd=REPO,
            )
            with tarfile.open(fileobj=io.BytesIO(archive)) as bundle:
                bundle.extractall(self.source / "video-editor", filter="data")
        self.env["GOWORK"] = str(self.source / "go.work")
        self.env.update(
            {
                "FPL_VIDEO_ENGINE_PYTHON": str(REPO / ".runtime/engines/video/.venv/bin/python"),
                "FPL_VIDEO_ENGINE_TOOL_DIRECTORY": "/opt/homebrew/bin",
                "FPL_VIDEO_ENGINE_SCRIPT": str(
                    self.source / "video-editor/engines/video/engine.py"
                ),
                "FPL_VIDEO_EXPORT_ENGINE_SCRIPT": str(
                    self.source / "video-editor/engines/video/export_engine.py"
                ),
                "FPL_VIDEO_MEDIA_ENGINE_SCRIPT": str(
                    self.source / "video-editor/engines/video/media_engine.py"
                ),
            }
        )
        (self.directory / "go-versions.json").write_text(json.dumps(self.versions, indent=2))


def request(origin, cookies, method, path, data=None, raw=None, kind=None, extra=None):
    headers = {"Origin": origin, "Cookie": "; ".join(f"{k}={v}" for k, v in cookies.items())}
    headers["X-Core-CSRF"] = cookies.get("core_csrf", "")
    headers["X-CSRF-Token"] = next((v for k, v in cookies.items() if k.endswith("_csrf")), "")
    if data is not None:
        raw, kind = json.dumps(data).encode(), "application/json"
    if kind:
        headers["Content-Type"] = kind
    headers.update(extra or {})
    if headers.get("Authorization", "").startswith("Bearer "):
        for browser_header in ("Origin", "Cookie", "X-Core-CSRF", "X-CSRF-Token"):
            headers.pop(browser_header, None)
    connection = http.client.HTTPConnection("127.0.0.1", urlsplit(origin).port, timeout=90)
    try:
        connection.request(method, path, raw, headers)
        response = connection.getresponse()
        payload = response.read()
        for key, value in response.getheaders():
            if key.lower() == "set-cookie":
                parsed = SimpleCookie(value)
                for name, cookie in parsed.items():
                    if cookie["max-age"] == "0" or cookie.value == "":
                        cookies.pop(name, None)
                    else:
                        cookies[name] = cookie.value
        parsed = (
            json.loads(payload)
            if payload and response.getheader("Content-Type", "").startswith("application/json")
            else payload
        )
        return response.status, parsed, dict(response.getheaders())
    finally:
        connection.close()


def expect(origin, cookies, method, path, data=None, status=200, **kwargs):
    actual, body, headers = request(origin, cookies, method, path, data, **kwargs)
    if actual != status:
        # Never put credential-bearing response bodies or cookies into reports.
        raise RuntimeError(f"{method} {path.split('?')[0]}: expected {status}, got {actual}")
    return body, headers


def multipart(data, filename):
    boundary = "native-proof-" + secrets.token_hex(12)
    head = (
        f'--{boundary}\r\nContent-Disposition: form-data; name="upload"; '
        f"filename*=UTF-8''{quote(filename)}\r\nContent-Type: image/png\r\n\r\n"
    ).encode()
    return (
        head + data + f"\r\n--{boundary}--\r\n".encode(),
        "multipart/form-data; boundary=" + boundary,
    )


def cli(fixture, binary, action, data, *args):
    result = subprocess.run(
        [str(binary), action, "--data-root", str(data), *map(str, args)],
        env=fixture.env,
        check=True,
        capture_output=True,
        text=True,
        timeout=60,
    )
    return json.loads(result.stdout) if result.stdout.strip().startswith("{") else None


def sso(core, core_cookies, video, cookies):
    login, _ = expect(video, cookies, "POST", "/v1/app/login", {})
    link = urlsplit(login["url"])
    _, headers = expect(core, core_cookies, "GET", link.path + "?" + link.query, status=303)
    ticket = parse_qs(urlsplit(headers["Location"]).fragment)
    expect(
        video,
        cookies,
        "POST",
        "/v1/app/session",
        {"ticket": ticket["code"][0], "state": ticket["state"][0]},
    )


def wait_asset(origin, cookies, project, identity):
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        body, _ = expect(origin, cookies, "GET", f"/v1/video-editor/projects/{project}/assets")
        row = next((item for item in body["items"] if item["id"] == identity), None)
        if row and row["processingStatus"] == "ready":
            return row
        if row and row["processingStatus"] == "failed":
            raise RuntimeError("Native media processing failed")
        time.sleep(0.1)
    raise RuntimeError("Native media result did not become ready")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--report-root", type=Path, default=WORKSPACE / ".local/video-project-assets-native"
    )
    parser.add_argument("--reuse-build", type=Path)
    parser.add_argument("--browser", action="store_true")
    options = parser.parse_args()
    if options.browser and options.report_root == WORKSPACE / ".local/video-project-assets-native":
        options.report_root = WORKSPACE / ".local/video-project-assets-browser"
    runs = options.report_root / "runs"
    runs.mkdir(parents=True, exist_ok=True)
    f = NativeFixture(applications=["video-editor"], runtime_parent=runs)
    f.reuse = options.reuse_build
    f.browser_reuse = options.browser
    web = None
    report = {
        "models_called": 0,
        "identity": "real-production-Core-password-account",
        "checks": [],
        "cleanup": [],
    }

    def check(label):
        report["checks"].append(label)
        print(json.dumps({"checked": label}), flush=True)

    try:
        if options.browser:
            if not options.reuse_build:
                raise RuntimeError("Browser mode requires explicit passing native binary input")
            from build_page_frontends import build_page_frontends

            web_source, web_versions = build_page_frontends(["video-editor"])
            (f.directory / "web-versions.json").write_bytes(web_versions.read_bytes())
            web = web_source / "video-editor/.runtime/web"
            # Shared trace redaction uses a CJS dependency. Supply only this
            # provider's existing checked node_modules, without repairing another repo.
            f.env["NODE_PATH"] = str(REPO / "web/node_modules")
            dependency = REPO / "web/node_modules/fflate/package.json"
            (f.directory / "browser-dependencies.json").write_text(
                json.dumps(
                    {
                        "fflate": {
                            "path": str(dependency.resolve()),
                            "version": json.loads(dependency.read_text())["version"],
                        }
                    }
                )
            )
        f.snapshot_sources()
        report["versions"] = f.versions
        if f.reuse:
            prior_race = (f.reuse / "video-race.txt").read_text()
            assert "FAIL" not in prior_race and "internal/projectassets" in prior_race
            (f.directory / "video-race.txt").write_text(prior_race)
            core_binary, video_binary = f.reuse / "fpl-core", f.reuse / "fpl-video"
            assert core_binary.is_file() and video_binary.is_file()
            report["reused_build"] = str(f.reuse)
            check("reused passing full race and fixed binaries with matching provider SHAs")
        else:
            tests = subprocess.run(
                [
                    str(WORKSPACE / ".runtime/toolchains/go1.27.4/go/bin/go"),
                    "test",
                    "-race",
                    "./...",
                ],
                cwd=f.source / "video-editor",
                env=f.env,
                capture_output=True,
                text=True,
                timeout=240,
            )
            (f.directory / "video-race.txt").write_text(tests.stdout + tests.stderr)
            assert tests.returncode == 0, "Pinned Video race suite failed"
            check("all Video packages and cmd pass race on pinned providers")
            core_binary, video_binary = (
                f.build("fpl-core", "fpl-core"),
                f.build("video-editor", "fpl-video"),
            )
        report["binary_sha256"] = {
            name: hashlib.sha256(path.read_bytes()).hexdigest()
            for name, path in (("core", core_binary), ("video", video_binary))
        }
        core_data, video_data = f.directory / "core", f.directory / "video"
        cli(f, core_binary, "init", core_data)
        f.apps["_core"] = {"control": {"binary": str(core_binary), "dataRoot": str(core_data)}}
        core = f.start(core_binary, core_data, 0)
        admin = {}
        expect(core, admin, "POST", "/v1/session/local", {}, status=403)
        link = cli(f, core_binary, "bootstrap-link", core_data)
        proof = parse_qs(urlsplit(link["url"]).fragment)["bootstrap_token"][0]
        password = "Native-fixture-" + secrets.token_hex(12)
        expect(
            core,
            admin,
            "POST",
            "/v1/auth/bootstrap",
            {
                "token": proof,
                "username": "native-admin",
                "display_name": "Native fixture admin",
                "password": password,
            },
        )
        # Provision the exact ordinary-user profile through the real public path.
        expect(
            core,
            admin,
            "POST",
            "/v1/identity/accounts",
            {
                "username": "native-user",
                "display_name": "Native user",
                "password": password,
                "role": "user",
            },
        )
        user = {}
        expect(
            core,
            user,
            "POST",
            "/v1/identity/login",
            {"username": "native-user", "password": password},
        )
        check("production init/bootstrap and ordinary user profile/password login")
        with socket.socket() as reserved:
            reserved.bind(("127.0.0.1", 0))
            port = reserved.getsockname()[1]
        video = f"http://127.0.0.1:{port}"
        registration, _ = expect(
            core,
            admin,
            "POST",
            "/v1/identity/applications",
            {"id": "dsh-video-editor", "origin": video, "callback": "/apps/auth/callback"},
        )
        identity = f.directory / "private-video-identity.json"
        identity.write_text(
            json.dumps({"origin": core, "id": registration["id"], "token": registration["token"]})
        )
        identity.chmod(0o600)
        cli(f, video_binary, "init", video_data, "--identity-file", identity)
        f.apps["video-editor"] = {
            "control": {"binary": str(video_binary), "dataRoot": str(video_data)}
        }
        f.start(video_binary, video_data, port, web)
        cookies = {}
        sso(core, user, video, cookies)
        me, _ = expect(video, cookies, "GET", "/v1/auth/me")
        assert me["user"]["platform_role"] == "user"
        if options.browser:
            rng = random.Random(362026)
            image = Image.frombytes("RGB", (1024, 512), rng.randbytes(1024 * 512 * 3))
            source_image = f.directory / "原生页面大图.png"
            image.save(source_image, format="PNG")
            assert source_image.stat().st_size > 1 << 20
            manifest = f.directory / "private-browser-manifest.json"
            manifest.write_text(
                json.dumps(
                    {
                        "origin": video,
                        "cookies": cookies,
                        "source": str(source_image),
                        "sha256": hashlib.sha256(source_image.read_bytes()).hexdigest(),
                    }
                )
            )
            manifest.chmod(0o600)
            browser = f.directory / "video-assets-browser"
            result = subprocess.run(
                [
                    "node",
                    str(REPO / "scripts/video-project-assets-browser.mjs"),
                    str(manifest),
                    str(browser),
                    "initial",
                ],
                cwd=WORKSPACE,
                env=f.env,
                capture_output=True,
                text=True,
                timeout=240,
            )
            if not (browser / "browser.json").is_file():
                raise RuntimeError("Browser startup/evidence failed: " + result.stderr[-4000:])
            report["browser"] = json.loads((browser / "browser.json").read_text())
            report["browser"]["returncode"] = result.returncode
            if result.returncode:
                raise RuntimeError(
                    "Actual Chrome asset workflow failed: "
                    + report["browser"].get("failure", "unknown browser error")
                )
            stopped = cli(f, video_binary, "stop", video_data)
            assert not stopped["running"] and stopped["pid"] == 0
            f.start(video_binary, video_data, port, web)
            restarted = f.directory / "video-assets-restart-browser"
            result = subprocess.run(
                [
                    "node",
                    str(REPO / "scripts/video-project-assets-browser.mjs"),
                    str(manifest),
                    str(restarted),
                    "restart",
                    str(browser / "browser.json"),
                ],
                cwd=WORKSPACE,
                env=f.env,
                capture_output=True,
                text=True,
                timeout=120,
            )
            report["restart_browser"] = json.loads((restarted / "browser.json").read_text())
            report["restart_browser"]["returncode"] = result.returncode
            assert result.returncode == 0, "Actual Chrome restart persistence failed"
            check(
                "actual Chrome material lifecycle and same-root restart completed with screenshots pending human review"
            )
            return
        project, _ = expect(
            video,
            cookies,
            "POST",
            "/v1/video-editor/projects",
            {"title": "Native media ownership proof"},
        )
        base = f"/v1/video-editor/projects/{project['id']}/assets"
        rng = random.Random(362026)
        image = Image.frombytes("RGB", (1024, 512), rng.randbytes(1024 * 512 * 3))
        buffer = io.BytesIO()
        image.save(buffer, format="PNG")
        image_data = buffer.getvalue()
        assert len(image_data) > 1 << 20
        sample_sha = hashlib.sha256(image_data).hexdigest()
        body, kind = multipart(image_data, "原生大图.png")
        uploaded, _ = expect(video, cookies, "POST", base, raw=body, kind=kind)
        assert uploaded["displayName"] == "原生大图"
        ready = wait_asset(video, cookies, project["id"], uploaded["id"])
        original, _ = expect(video, cookies, "GET", f"/v1/files/{uploaded['id']}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check("real SSO ordinary user streams >1MiB upload, processes it and retains original SHA")
        operation = "native-library-" + secrets.token_hex(8)
        body, kind = multipart(image_data, "库来源.png")
        library, _ = expect(
            video,
            cookies,
            "POST",
            "/v1/files",
            raw=body,
            kind=kind,
            extra={"X-FPL-Operation-ID": operation},
        )
        replay, _ = expect(
            video,
            cookies,
            "POST",
            "/v1/files",
            raw=body,
            kind=kind,
            extra={"X-FPL-Operation-ID": operation},
        )
        assert library["id"] == replay["id"]
        copied, _ = expect(video, cookies, "POST", base + "/import", {"assetIds": [library["id"]]})
        copy_id = copied["items"][0]["id"]
        assert copy_id not in {uploaded["id"], library["id"]}
        copy_ready = wait_asset(video, cookies, project["id"], copy_id)
        original, _ = expect(video, cookies, "GET", f"/v1/files/{copy_id}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check(
            "public library request id is idempotent; Video copy has distinct identity and exact bytes"
        )
        previous_revision = ready["revision"]
        retried, _ = expect(
            video,
            cookies,
            "POST",
            base + "/" + uploaded["id"] + "/proxy/retry",
        )
        assert retried["id"] == uploaded["id"]
        ready = wait_asset(video, cookies, project["id"], uploaded["id"])
        assert ready["revision"] > previous_revision
        original, _ = expect(video, cookies, "GET", f"/v1/files/{uploaded['id']}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check("explicit media retry processes existing original and preserves its complete SHA")
        variant = ready["thumbnailUrl"]
        thumbnail, headers = expect(video, cookies, "GET", variant)
        thumbnail_sha = hashlib.sha256(thumbnail).hexdigest()
        etag = headers["Etag"] if "Etag" in headers else headers["ETag"]
        ranged, _ = expect(
            video, cookies, "GET", variant, status=206, extra={"Range": "bytes=0-16"}
        )
        assert ranged == thumbnail[:17]
        expect(video, cookies, "GET", variant, status=304, extra={"If-None-Match": etag})
        head, _ = expect(video, cookies, "HEAD", variant)
        assert head == b""
        check("actual derivative complete SHA, Range, conditional ETag and HEAD")
        copy_path = base + "/" + copy_id
        changed, _ = expect(
            video,
            cookies,
            "PATCH",
            copy_path,
            {
                "expectedRevision": copy_ready["revision"],
                "displayName": " 原生改名验收 ",
                "defaultEffects": {
                    "chromaKey": {"enabled": True, "color": "#123456", "similarity": "17"}
                },
            },
        )
        assert changed["displayName"] == "原生改名验收"
        assert changed["revision"] == copy_ready["revision"] + 1
        assert changed["defaultEffects"]["chromaKey"]["similarity"] == 17.0
        conflict, _ = expect(
            video,
            cookies,
            "PATCH",
            copy_path,
            {
                "expectedRevision": copy_ready["revision"],
                "displayName": "must not win",
            },
            status=409,
        )
        assert (
            conflict["code"] == "revision_conflict"
            and conflict["current"]["displayName"] == "原生改名验收"
        )
        original, _ = expect(video, cookies, "GET", f"/v1/files/{copy_id}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check(
            "source metadata CAS rename/effects preserves immutable original bytes and rejects stale revision"
        )
        timeline_path = "/v1/video-editor/projects/" + project["id"] + "/timeline"
        timeline, _ = expect(video, cookies, "GET", timeline_path)
        clip_id = "native-reference-guard"
        timeline, _ = expect(
            video,
            cookies,
            "POST",
            timeline_path + "/operations",
            {
                "expectedRevision": timeline["revision"],
                "requestId": "clip-" + secrets.token_hex(16),
                "operations": [
                    {
                        "type": "addClip",
                        "clip": {
                            "id": clip_id,
                            "kind": "image",
                            "trackId": "visual-1",
                            "assetId": uploaded["id"],
                            "name": "guard",
                            "timelineStartUs": 0,
                            "durationUs": 1000000,
                        },
                    }
                ],
            },
        )
        denied, _ = expect(video, cookies, "DELETE", base + "/" + uploaded["id"], status=422)
        assert denied["code"] == "asset_in_use"
        expect(
            video,
            cookies,
            "POST",
            timeline_path + "/operations",
            {
                "expectedRevision": timeline["revision"],
                "requestId": "remove-clip-" + secrets.token_hex(16),
                "operations": [{"type": "removeClip", "clipId": clip_id}],
            },
        )
        check("actual timeline reference prevents original deletion before any source mutation")
        expect(video, cookies, "POST", "/v1/app/plugin", {"read_only": True})
        readonly = json.loads((video_data / "plugin.json").read_text())["token"]
        expect(
            video,
            {},
            "POST",
            base + "/import",
            {"assetIds": [library["id"]]},
            status=403,
            extra={"Authorization": "Bearer " + readonly},
        )
        expect(
            video,
            {},
            "PATCH",
            copy_path,
            {"expectedRevision": changed["revision"], "displayName": "forbidden"},
            status=403,
            extra={"Authorization": "Bearer " + readonly},
        )
        expect(
            video,
            {},
            "DELETE",
            copy_path,
            status=403,
            extra={"Authorization": "Bearer " + readonly},
        )
        expect(video, cookies, "POST", "/v1/app/plugin", {})
        writable = json.loads((video_data / "plugin.json").read_text())["token"]
        expect(video, {}, "GET", variant, status=401, extra={"Authorization": "Bearer " + readonly})
        expect(video, {}, "GET", variant, extra={"Authorization": "Bearer " + writable})
        expect(video, cookies, "DELETE", "/v1/app/plugin")
        expect(
            video,
            {},
            "GET",
            variant,
            status=401,
            extra={"Authorization": "Bearer " + writable, "If-None-Match": etag},
        )
        check(
            "real delegated read-only denial, token rotation and revocation precede conditional content"
        )
        old_cookies = dict(cookies)
        expect(video, cookies, "POST", "/v1/auth/logout", {})
        expect(video, old_cookies, "GET", variant, status=401)
        sso(core, user, video, cookies)
        stopped = cli(f, video_binary, "stop", video_data)
        assert not stopped["running"] and stopped["pid"] == 0
        f.start(video_binary, video_data, port, web)
        after = wait_asset(video, cookies, project["id"], uploaded["id"])
        assert after["revision"] == ready["revision"]
        content, _ = expect(video, cookies, "GET", variant)
        assert hashlib.sha256(content).hexdigest() == thumbnail_sha
        original, _ = expect(video, cookies, "GET", f"/v1/files/{copy_id}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check(
            "app session revocation and fresh SSO; CLI stop/serve same root retains metadata and all hashes"
        )
        persisted_copy = wait_asset(video, cookies, project["id"], copy_id)
        assert (
            persisted_copy["displayName"] == "原生改名验收"
            and persisted_copy["revision"] == changed["revision"]
        )
        assert persisted_copy["defaultEffects"]["chromaKey"]["color"] == "#123456"
        deleted, _ = expect(video, cookies, "DELETE", copy_path)
        assert deleted == {"deleted": True}
        missing, _ = expect(video, cookies, "GET", f"/v1/files/{copy_id}/content", status=404)
        assert missing["code"] == "not_found"
        expect(video, cookies, "GET", copy_path + "/thumbnail", status=404)
        # Give the provider's regular one-second cleanup worker its normal tick;
        # no fixture reads or deletes original files or business rows directly.
        time.sleep(1.2)
        stopped = cli(f, video_binary, "stop", video_data)
        assert not stopped["running"] and stopped["pid"] == 0
        f.start(video_binary, video_data, port, web)
        assets, _ = expect(video, cookies, "GET", base)
        assert all(item["id"] != copy_id for item in assets["items"])
        expect(video, cookies, "GET", f"/v1/files/{copy_id}/content", status=404)
        original, _ = expect(video, cookies, "GET", f"/v1/files/{uploaded['id']}/content")
        assert hashlib.sha256(original).hexdigest() == sample_sha
        check(
            "unreferenced project asset deletion and original journal survive same-root restart; retained original stays intact"
        )
        report["sample"] = {
            "bytes": len(image_data),
            "sha256": sample_sha,
            "thumbnail_sha256": thumbnail_sha,
        }
    except Exception as error:
        report["error"] = str(error)
        raise
    finally:
        for name in ("video-editor", "_core"):
            control = f.apps.get(name, {}).get("control")
            if not control:
                continue
            try:
                result = cli(f, control["binary"], "stop", control["dataRoot"])
                report["cleanup"].append(
                    {
                        "application": name,
                        **{key: result[key] for key in ("running", "ready", "pid")},
                    }
                )
            except Exception as error:
                report["cleanup"].append({"application": name, "error": str(error)})
        f.close()
        report["directory"] = str(f.directory)
        destination = options.report_root / "report.json"
        encoded = json.dumps(report, ensure_ascii=False, indent=2)
        destination.write_text(encoded)
        (f.directory / "report.json").write_text(encoded)
        print(json.dumps({"report": str(destination), "checks": len(report["checks"])}), flush=True)
    assert len(report["cleanup"]) == 2 and all(
        not row.get("running", True) and row.get("pid") == 0 for row in report["cleanup"]
    ), "Public CLI cleanup was not acknowledged"


if __name__ == "__main__":
    main()
