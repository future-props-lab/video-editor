import { expect, it } from "vitest";
import { snapUs } from "@features/video-editor/editorModel";
import { clipTrimPreview } from "@features/video-editor/clipTrim";
import type { VideoEditorClip, VideoEditorTrack } from "@features/video-editor/types";

it.each([30, 60])("%ifps exact seconds and long frame indices do not accumulate error", (fps) => {
  for (const time of [1_000_000, 3_000_000, 5_000_000, 3_600_000_000, 86_400_000_000]) {
    expect(snapUs(time, fps)).toBe(time);
  }
});
it("60fps a one-frame trim at a nonzero start may be 16666us", () => {
  const clip = { id: "a", trackId: "v", kind: "image", name: "a", timelineStartUs: 16_667, durationUs: 1_000_000 } as VideoEditorClip;
  const track = { id: "v", kind: "visual", clips: [clip] } as VideoEditorTrack;
  const result = clipTrimPreview({ clip, edge: "end", candidateUs: 33_333, tracks: [track], assets: [], fps: 60, zoom: 100, seconds: 2, snapEnabled: false });
  expect(result.states?.[0].durationUs).toBe(16_666);
});

import { ceilFrameUs, frameIndex, frameTimeUs, insertionTimeUs, lastFrameUs, stepFrameUs } from "@features/video-editor/frameTime";
import { prepareAssetBatch } from "@features/video-editor/assetBatch";
import { textClipOperations } from "@features/video-editor/textModel";
import { subtitleImportOperations } from "@features/video-editor/subtitleImport";
import { snapClipPosition, canPlaceClip } from "@features/video-editor/timelineSnap";
import { pasteClipsOperations, snapshotClipsForClipboard } from "@features/video-editor/clipClipboard";
import type { VideoEditorAsset, VideoEditorTimelineDocument } from "@features/video-editor/types";

const sampleClip = (start: number, duration: number): VideoEditorClip => ({
  id: "old", trackId: "v", kind: "image", name: "existing", timelineStartUs: start, durationUs: duration,
} as VideoEditorClip);
const sampleTrack = (clips: VideoEditorClip[]): VideoEditorTrack => ({ id: "v", name: "画面", kind: "visual", order: 0, clips } as VideoEditorTrack);
it.each([30, 60])("%ifps frame indices remain stable over a day and nearest ties stay upward", (fps) => {
  for (const index of [0, 1, 2, 3, 149, 150, 151, 108_001, fps * 86_400]) {
    const value = frameTimeUs(index, fps);
    expect(frameIndex(value, fps)).toBe(index);
    expect(snapUs(value, fps)).toBe(value);
    expect(stepFrameUs(value, fps, 1)).toBe(frameTimeUs(index + 1, fps));
    if (index) expect(stepFrameUs(value, fps, -1)).toBe(frameTimeUs(index - 1, fps));
    expect(ceilFrameUs(value, fps)).toBe(value);
    expect(ceilFrameUs(value + 1, fps)).toBe(frameTimeUs(index + 1, fps));
  }
  expect(snapUs(500_000 / fps, fps)).toBe(frameTimeUs(1, fps));
  expect(snapUs(-10_000, fps)).toBe(0);
});
it.each([5_000_000, 5_012_345, 5_020_000])("insertion preserves exact reached endpoint %i without rewriting existing data", (end) => {
  const tracks = [sampleTrack([sampleClip(0, end)])];
  const before = structuredClone(tracks);
  expect(insertionTimeUs(end, 30, tracks)).toBe(end);
  expect(insertionTimeUs(end + 1, 30, tracks)).toBeGreaterThanOrEqual(end);
  expect(tracks).toEqual(before);
  const next = sampleClip(insertionTimeUs(end, 30, tracks), 3_000_000);
  expect(canPlaceClip(next, next.timelineStartUs, "v", tracks, new Set())).toBe(true);
  expect(canPlaceClip(next, end - 1, "v", tracks, new Set())).toBe(false);
});
it("an insertion inside an occupied clip remains a placement error", () => {
  const tracks = [sampleTrack([sampleClip(0, 5_000_000)])];
  const start = insertionTimeUs(1_000_000, 30, tracks);
  expect(canPlaceClip(sampleClip(start, 3_000_000), start, "v", tracks, new Set())).toBe(false);
});
it.each([30, 60])("%ifps batch advances without overlap for nonaligned media lengths; undo keeps old data", (fps) => {
  const tracks = [sampleTrack([sampleClip(0, 5_012_345)])];
  const document = { tracks, settings: { fps } } as VideoEditorTimelineDocument;
  const asset = { id: "asset", mediaKind: "image", displayName: "image", probe: { durationUs: 1_012_345 } } as unknown as VideoEditorAsset;
  let id = 0;
  const edit = prepareAssetBatch([asset, asset], 5_012_345, () => `new-${++id}`)({ document } as never)!;
  const clips = edit.redo.flatMap((op) => op.type === "addClip" ? [op.clip] : []);
  expect(clips).toHaveLength(2);
  expect(clips[0].timelineStartUs).toBeGreaterThanOrEqual(5_012_345);
  expect(clips[1].timelineStartUs).toBeGreaterThanOrEqual(clips[0].timelineStartUs + clips[0].durationUs);
  expect(clips.every((clip) => snapUs(clip.timelineStartUs, fps) === clip.timelineStartUs)).toBe(true);
  expect(edit.undo).toEqual(clips.map((clip) => ({ type: "removeClip", clipId: clip.id })));
  expect(document.tracks![0].clips![0].durationUs).toBe(5_012_345);
});
it("text reuses its own layer at a nonaligned endpoint without inventing an overlap", () => {
  const track = { ...sampleTrack([sampleClip(0, 5_012_345)]), name: "文字" };
  const edit = textClipOperations([track], 5_012_345, 30, "plain");
  expect(edit.clip.timelineStartUs).toBe(5_012_345);
  expect(edit.clip.durationUs).toBe(3_000_000);
  expect(edit.clip.trackId).toBe("v");
  expect(edit.undo).toEqual([{ type: "removeClip", clipId: edit.clip.id }]);
});
it("drag snapping retains exact media seam; disabling guides retains rational grid and placement checks", () => {
  const end = 5_012_345;
  const options = { candidateUs: end + 20, durationUs: 3_000_000, targetTrackId: "v", tracks: [sampleTrack([sampleClip(0, end)])], movingClipIds: new Set<string>(), fps: 30, zoom: 100, timelineEndUs: end, enabled: true };
  expect(snapClipPosition(options)).toEqual({ startUs: end, guideUs: end });
  const off = snapClipPosition({ ...options, enabled: false });
  expect(off.startUs).toBe(5_000_000);
  expect(canPlaceClip(sampleClip(0, 3_000_000), off.startUs, "v", options.tracks, new Set())).toBe(false);
});
it("trim clamps to a nonaligned source end and preserves original restore state", () => {
  const clip = { ...sampleClip(0, 1_000_000), kind: "video", sourceInUs: 0, assetId: "a" } as VideoEditorClip;
  const result = clipTrimPreview({ clip, edge: "end", candidateUs: 2_000_000, tracks: [sampleTrack([clip])], assets: [{ id: "a", probe: { durationUs: 1_012_345 } } as unknown as VideoEditorAsset], fps: 30, zoom: 100, seconds: 3, snapEnabled: false });
  expect(result.states![0].durationUs).toBe(1_012_345);
  expect(result.originals[0]).toBe(clip);
  expect(clip.durationUs).toBe(1_000_000);
});
it("subtitle import keeps source cue times and exact playhead offset", () => {
  const cues = [{ startUs: 123_000, endUs: 712_000, text: "one", line: 1 }, { startUs: 713_000, endUs: 913_000, text: "two", line: 2 }];
  expect(subtitleImportOperations(cues, [], 0, "original").track.clips!.map((clip) => clip.timelineStartUs)).toEqual([123_000, 713_000]);
  const moved = subtitleImportOperations(cues, [], 5_012_345, "playhead");
  expect(moved.track.clips!.map((clip) => [clip.timelineStartUs, clip.durationUs])).toEqual([[5_012_345, 589_000], [5_602_345, 200_000]]);
});
it("paste keeps nonaligned group seams, original snapshot and reversible remove operations", () => {
  const source = [sampleClip(123, 1_012_345), { ...sampleClip(1_012_468, 20_001), id: "second" }];
  const snapshot = snapshotClipsForClipboard(source);
  const tracks = [sampleTrack([sampleClip(0, 5_012_345)])];
  const result = pasteClipsOperations({ snapshot, tracks, playheadUs: 5_012_345, fps: 30, newClipIds: ["p1", "p2"] });
  expect("error" in result).toBe(false);
  if ("error" in result) return;
  const clips = result.redo.flatMap((op) => op.type === "addClip" ? [op.clip] : []);
  expect(clips.map((clip) => clip.timelineStartUs)).toEqual([5_012_345, 6_024_690]);
  expect(clips[0].timelineStartUs + clips[0].durationUs).toBe(clips[1].timelineStartUs);
  expect(result.undo).toEqual([{ type: "removeClip", clipId: "p2" }, { type: "removeClip", clipId: "p1" }]);
  expect(snapshot).toEqual(source);
  expect(clips[0]).not.toBe(snapshot[0]);
});
it("60fps start trim retains the shorter adjacent frame", () => {
  const clip = sampleClip(0, 33_333);
  const result = clipTrimPreview({ clip, edge: "start", candidateUs: 16_667, tracks: [sampleTrack([clip])], assets: [], fps: 60, zoom: 100, seconds: 2, snapEnabled: false });
  expect(result.states![0].timelineStartUs).toBe(16_667);
  expect(result.states![0].durationUs).toBe(16_666);
});

it.each([30, 60])("%ifps frame export upper bound is the last visible frame, including fractional ends", (fps) => {
  expect(lastFrameUs(5_000_000, fps)).toBe(frameTimeUs(5 * fps - 1, fps));
  expect(lastFrameUs(5_012_345, fps)).toBe(5_000_000);
  expect(lastFrameUs(1, fps)).toBe(0);
  expect(lastFrameUs(0, fps)).toBe(0);
});

it("existing clips shorter than a frame cannot shrink to one microsecond", () => {
  const clip = sampleClip(0, 1000);
  const result = clipTrimPreview({ clip, edge: "start", candidateUs: 17_000, tracks: [sampleTrack([clip])], assets: [], fps: 30, zoom: 100, seconds: 2, snapEnabled: false });
  expect(result.states![0].timelineStartUs).toBe(0);
  expect(result.states![0].durationUs).toBe(1000);
});
