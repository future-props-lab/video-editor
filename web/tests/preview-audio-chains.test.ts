import { expect, it } from "vitest";
import { buildPreviewAudioChains } from "@features/video-editor/previewAudioChains";
import type { VideoEditorClip, VideoEditorTimeline, VideoEditorTrack } from "@features/video-editor/types";

const clip = (id: string, patch: Partial<VideoEditorClip> = {}) => ({
  id, trackId: "audio", kind: "audio", name: id, assetId: "source",
  timelineStartUs: 0, durationUs: 1_000_000, sourceInUs: 0, ...patch,
} as VideoEditorClip);
const track = (id: string, clips: VideoEditorClip[], patch: Partial<VideoEditorTrack> = {}) => ({
  id, name: id, kind: "audio", clips, muted: false, hidden: false, locked: false,
  order: 0, ...patch,
} as VideoEditorTrack);
const timeline = (tracks: VideoEditorTrack[]) => ({ document: { tracks } } as VideoEditorTimeline);
const ids = (value: VideoEditorTimeline) => buildPreviewAudioChains(value).map((chain) => ({
  id: chain.id, assetId: chain.assetId, clips: chain.clips.map((item) => item.id),
}));

it("joins contiguous media on one track with stable first-clip identity and original references", () => {
  const first = clip("first");
  const second = clip("second", { timelineStartUs: 1_000_000, sourceInUs: 1_000_000, playbackRate: 1 });
  const source = timeline([track("audio", [second, first])]);
  const before = structuredClone(source);
  const result = buildPreviewAudioChains(source);
  expect(ids(source)).toEqual([{ id: "audio:first", assetId: "source", clips: ["first", "second"] }]);
  expect(result[0].clips[0]).toBe(first);
  expect(result[0].clips[1]).toBe(second);
  expect(source).toEqual(before);
  expect(buildPreviewAudioChains(source)[0].clips).not.toBe(result[0].clips);
});

it("keeps audio and mixed tracks independent, preserves document order, and excludes visual-only tracks", () => {
  const source = timeline([
    track("mixed", [clip("video", { kind: "video" })], { kind: "mixed", order: 2 }),
    track("audio", [clip("sound")], { order: 0 }),
    track("visual", [clip("silent-video", { kind: "video" })], { kind: "visual" }),
  ]);
  expect(ids(source)).toEqual([
    { id: "mixed:video", assetId: "source", clips: ["video"] },
    { id: "audio:sound", assetId: "source", clips: ["sound"] },
  ]);
});

it("hidden and locked tracks retain sound while muted tracks and clips are omitted", () => {
  const source = timeline([
    track("hidden", [clip("hidden-sound")], { hidden: true, locked: true }),
    track("muted", [clip("muted-track-sound")], { muted: true }),
    track("audio", [clip("muted-clip", { muted: true }), clip("audible")]),
  ]);
  expect(ids(source).map((item) => item.clips)).toEqual([["hidden-sound"], ["audible"]]);
});

it("ignores missing assets, images, colors and text even on mixed tracks", () => {
  const source = timeline([track("mixed", [
    clip("missing", { assetId: null }), clip("empty", { assetId: "" }),
    clip("image", { kind: "image" }), clip("color", { kind: "color" }),
    clip("text", { kind: "text" }), clip("video", { kind: "video" }),
  ], { kind: "mixed" })]);
  expect(ids(source).map((item) => item.clips)).toEqual([["video"]]);
});

it.each([
  ["different source", { assetId: "other" }],
  ["source discontinuity", { sourceInUs: 1_000_001 }],
  ["timeline gap", { timelineStartUs: 1_000_001 }],
  ["timeline overlap", { timelineStartUs: 999_999 }],
  ["different speed", { playbackRate: 2 }],
  ["different loop flag", { sourceLoop: true }],
  ["explicit false versus absent loop flag", { sourceLoop: false }],
] satisfies [string, Partial<VideoEditorClip>][])("splits chains at %s", (_, patch) => {
  const source = timeline([track("audio", [clip("first"), clip("next", {
    timelineStartUs: 1_000_000, sourceInUs: 1_000_000, ...patch,
  })])]);
  expect(ids(source).map((item) => item.clips)).toEqual([["first"], ["next"]]);
});

it("keeps floor-based source continuity for fractional speed and matching loop flags", () => {
  const first = clip("first", { durationUs: 3, sourceInUs: 7, playbackRate: 0.5, sourceLoop: true });
  const next = clip("next", { timelineStartUs: 3, sourceInUs: 8, playbackRate: 0.5, sourceLoop: true });
  expect(ids(timeline([track("audio", [first, next])])).map((item) => item.clips)).toEqual([["first", "next"]]);
});

it("retains stable input ordering at equal starts rather than introducing ID sorting", () => {
  const source = timeline([track("audio", [clip("z"), clip("a")])]);
  expect(ids(source).map((item) => item.id)).toEqual(["audio:z", "audio:a"]);
});

it("does not merge crossfade overlaps just because they have an audio transition", () => {
  const source = timeline([track("audio", [clip("from"), clip("to", {
    timelineStartUs: 500_000, sourceInUs: 1_000_000,
  })])]);
  source.document.transitions = [{ id: "crossfade", fromClipId: "from", toClipId: "to", kind: "audio-equal-power", durationUs: 500_000, easing: "linear", direction: "left", placement: "between" }];
  expect(ids(source).map((item) => item.clips)).toEqual([["from"], ["to"]]);
});

it("accepts missing or empty track lists without mutating frozen inputs", () => {
  expect(buildPreviewAudioChains({ document: {} } as VideoEditorTimeline)).toEqual([]);
  const first = clip("first");
  const t = track("audio", [first]);
  const source = timeline([t]);
  Object.freeze(first); Object.freeze(t.clips); Object.freeze(t);
  Object.freeze(source.document.tracks); Object.freeze(source.document); Object.freeze(source);
  expect(buildPreviewAudioChains(source)[0].clips[0]).toBe(first);
});
