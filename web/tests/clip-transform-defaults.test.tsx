// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  operationsForAsset,
  newTrack,
} from "@features/video-editor/editorModel";
import {
  textClipOperations,
  textPositionOperations,
} from "@features/video-editor/textModel";
import { subtitleImportOperations } from "@features/video-editor/subtitleImport";
import {
  clipTransform,
  buildBatchClipOperations,
} from "@features/video-editor/batchClipPatch";
import { transformAt } from "@features/video-editor/transformModel";
import { VideoEditorFitActions } from "@features/video-editor/VideoEditorFitActions";
import type {
  VideoEditorAsset,
  VideoEditorClip,
  VideoEditorOperation,
} from "@features/video-editor/types";
const centre = {
  x: 960,
  y: 540,
  scaleX: 1,
  scaleY: 1,
  rotation: 0,
  opacity: 1,
  brightness: 1,
  anchor: "center",
};
const tracks = () => [
  { ...newTrack("visual", 0), id: "visual" },
  { ...newTrack("audio", 1), id: "audio" },
];
const clips = (ops: VideoEditorOperation[]) =>
  ops.flatMap((op) => (op.type === "addClip" && op.clip ? [op.clip] : []));
function sample(extra: Partial<VideoEditorClip> = {}) {
  return {
    id: "one",
    kind: "video",
    trackId: "visual",
    name: "sample",
    durationUs: 5_000_000,
    timelineStartUs: 0,
    keyframes: [],
    ...extra,
  } as VideoEditorClip;
}
it.each(["audio", "image", "video"] as const)(
  "%s asset creation uses independent centred transforms",
  (mediaKind) => {
    const asset = {
      id: "asset",
      displayName: "source",
      mediaKind,
      probe: { durationUs: 4_000_000 },
    } as unknown as VideoEditorAsset;
    const a = clips(operationsForAsset(asset, tracks(), 200_000));
    const b = clips(operationsForAsset(asset, tracks(), 200_000));
    expect(a).toHaveLength(mediaKind === "video" ? 2 : 1);
    for (const clip of [...a, ...b]) {
      expect(clip.transform).toEqual(centre);
      expect(clip.timelineStartUs).toBe(200_000);
      expect(clip.assetId).toBe("asset");
    }
    expect(a[0].transform).not.toBe(b[0].transform);
    a[0].transform!.scaleX = 9;
    expect(b[0].transform!.scaleX).toBe(1);
    if (a.length === 2) {
      expect(a[1].transform!.scaleX).toBe(1);
      expect(a[0].linkGroupId).toBe(a[1].linkGroupId);
    }
  },
);
it.each(["subtitle", "title", "plain"] as const)(
  "%s text creation keeps preset position and anchor",
  (preset) => {
    const a = textClipOperations([], 123_456, 30, preset),
      b = textClipOperations([], 123_456, 30, preset);
    expect(a.clip.transform).toEqual({
      ...centre,
      y: preset === "subtitle" ? 1000 : 540,
      anchor: preset === "subtitle" ? "bottomCenter" : "center",
    });
    expect(a.clip.fontSize).toBe(preset === "title" ? 72 : 48);
    expect(a.clip.textStyle?.strokeWidth).toBe(preset === "subtitle" ? 2 : 0);
    expect(a.clip.transform).not.toBe(b.clip.transform);
    a.clip.transform!.opacity = 0;
    expect(b.clip.transform!.opacity).toBe(1);
  },
);
it("imported subtitle transforms retain bottom placement and never share an object", () => {
  const result = subtitleImportOperations(
    [
      { startUs: 1_000_000, endUs: 2_000_000, text: "first", line: 1 },
      { startUs: 3_000_000, endUs: 4_000_000, text: "second", line: 2 },
    ],
    [],
    5_000_000,
    "playhead",
  );
  const [a, b] = result.track.clips!;
  expect(result.offset).toBe(4_000_000);
  expect(a.timelineStartUs).toBe(5_000_000);
  expect(a.transform).toEqual({ ...centre, y: 1000, anchor: "bottomCenter" });
  expect(b.transform).toEqual(a.transform);
  expect(b.transform).not.toBe(a.transform);
  a.transform!.scaleY = 4;
  expect(b.transform!.scaleY).toBe(1);
});
it("preview and batch fallbacks merge missing properties but preserve explicit zero values", () => {
  const clip = sample({
    transform: {
      x: 0,
      opacity: 0,
      anchor: "topLeft",
    } as VideoEditorClip["transform"],
  });
  const expected = { ...centre, x: 0, opacity: 0, anchor: "topLeft" };
  expect(clipTransform(clip)).toEqual(expected);
  expect(transformAt(clip, 0)).toEqual(expected);
  expect(clipTransform(sample())).toEqual(centre);
  expect(transformAt(sample(), 0)).toEqual(centre);
});
it("text positioning keeps the original missing or partial transform undo shape", () => {
  for (const transform of [
    undefined,
    { x: 40 } as VideoEditorClip["transform"],
  ]) {
    const clip = sample({ kind: "text", transform });
    const result = textPositionOperations(clip, 0, 100, 200);
    expect(result.redo).toEqual([
      {
        type: "updateClip",
        clipId: "one",
        patch: { transform: { ...(transform ?? centre), x: 100, y: 200 } },
      },
    ]);
    expect(result.undo).toEqual([
      {
        type: "updateClip",
        clipId: "one",
        patch: { transform: transform ?? centre },
      },
    ]);
    const inverse = (
      result.undo[0] as unknown as { patch: { transform: unknown } }
    ).patch.transform;
    if (transform) expect(inverse).toBe(transform);
  }
});
it("batch positioning keeps missing and partial transform undo behaviour distinct", () => {
  for (const transform of [
    undefined,
    { x: 40 } as VideoEditorClip["transform"],
  ]) {
    const clip = sample({ transform });
    const result = buildBatchClipOperations([clip], {
      visual: { transform: { x: 100 } },
    });
    expect(result.redo).toEqual([
      {
        type: "updateClip",
        clipId: "one",
        patch: { transform: { ...centre, ...transform, x: 100 } },
      },
    ]);
    expect(result.undo).toEqual([
      {
        type: "updateClip",
        clipId: "one",
        patch: { transform: transform ?? centre },
      },
    ]);
    const inverse = (
      result.undo[0] as unknown as { patch: { transform: unknown } }
    ).patch.transform;
    if (transform) expect(inverse).toBe(transform);
  }
});
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});
it("actual fit action resets only scale while preserving overrides and inverse transform", () => {
  const transform = {
    ...centre,
    x: 44,
    anchor: "topLeft" as const,
    scaleX: 2,
    scaleY: 3,
    brightness: 0.5,
  };
  const clip = sample({ transform });
  const commit = vi.fn(async () => {});
  act(() =>
    root.render(
      <VideoEditorFitActions
        tracks={[
          {
            ...tracks()[0],
            clips: [clip, sample({ id: "image", kind: "image", transform })],
          },
        ]}
        saving={false}
        commit={commit}
      />,
    ),
  );
  act(() =>
    Array.from(document.querySelectorAll("button"))
      .find((x) => x.textContent?.includes("全部 1 倍"))!
      .click(),
  );
  expect(commit).toHaveBeenCalledWith(
    [
      {
        type: "updateClip",
        clipId: "one",
        patch: { transform: { ...transform, scaleX: 1, scaleY: 1 } },
      },
    ],
    [{ type: "updateClip", clipId: "one", patch: { transform } }],
  );
});
