"""TWP owns assertions and evidence; screenshots remain pending human review."""

import json
import os
import subprocess
from pathlib import Path

import pytest

REPO = Path(__file__).resolve().parents[1]
WORKSPACE = REPO.parents[1]


@pytest.mark.twp("native-assets-page.roundtrip")
def test_native_project_asset_page(twp_evidence):
    twp_evidence.step(
        "Build exact committed Video/CoreUI pages and open production Core ordinary-user SSO",
        "Pinned passing native Go binaries, independent temporary roots; no mock API or route interception.",
    )
    reuse = os.environ.get("FPL_VIDEO_NATIVE_BROWSER_BUILD")
    assert reuse, "Set explicit passing native Go run directory as FPL_VIDEO_NATIVE_BROWSER_BUILD"
    assert os.environ.get("FPL_CORE_WEB_DEPENDENCIES"), (
        "Set the existing offline Core dependency namespace explicitly"
    )
    result = subprocess.run(
        [
            str(REPO / ".runtime/engines/video/.venv/bin/python"),
            str(REPO / "scripts/verify-native-project-assets.py"),
            "--browser",
            "--reuse-build",
            reuse,
        ],
        cwd=REPO,
        env=os.environ.copy(),
        capture_output=True,
        text=True,
        timeout=850,
    )
    records = []
    for line in result.stdout.splitlines():
        try:
            record = json.loads(line)
        except ValueError:
            continue
        if "report" in record:
            records.append(record)
    assert records, result.stderr[-6000:]
    report_path = Path(records[-1]["report"])
    report = json.loads(report_path.read_text())
    directory = Path(report["directory"])
    twp_evidence.attach(report_path, mime="application/json")
    for name in ["go-versions.json", "web-versions.json", "browser-dependencies.json"]:
        path = directory / name
        if path.is_file():
            twp_evidence.attach(path, mime="application/json")
    for output in directory.glob("*-browser"):
        for path in sorted(output.iterdir()):
            if path.suffix in {".png", ".json", ".zip"}:
                twp_evidence.attach(
                    path,
                    mime={
                        ".png": "image/png",
                        ".json": "application/json",
                        ".zip": "application/zip",
                    }[path.suffix],
                )
    twp_evidence.step(
        "Use UI upload/download/edit/clip/delete and restart retained state; capture wide/narrow dark/light",
        json.dumps(
            {
                "browser": report.get("browser", {}).get("checks", []),
                "restart": report.get("restart_browser", {}).get("checks", []),
            },
            ensure_ascii=False,
        ),
    )
    assert result.returncode == 0, report.get("error", result.stderr[-6000:])
    assert {check["kind"] for check in report["browser"]["checks"]} == {
        "ui-upload-preview-download",
        "ui-name-effects-save-reload",
        "ui-clip-reference-guard",
        "ui-delete-independent-uploaded-copy",
        "viewport-theme-evidence",
    }
    assert {entry["label"] for entry in report["browser"]["branding"]} == {
        "projects-wide-light",
        "projects-wide-dark",
        "narrow-projects-light",
        "narrow-projects-dark",
    }
    assert all(
        entry["applicationFallbackSVG"] and entry["visibleBrokenImages"] == []
        for entry in report["browser"]["branding"]
    )
    assert len(report["restart_browser"]["checks"]) == 1
    assert report["browser"]["humanReview"] == "pending"
    assert len(report["cleanup"]) == 2 and all(
        row.get("running") is False and row.get("ready") is False and row.get("pid") == 0
        for row in report["cleanup"]
    )
