import { expect, it } from "vitest";
import { audioSeamOperations } from "@features/video-editor/audioSeamModel";
import { audioTransitionOperations } from "@features/video-editor/audioTransitionOperations";
import { followingClipStates } from "@features/video-editor/followingClipStates";
import type {
  VideoEditorClip,
  VideoEditorTimeline,
  VideoEditorTimelineTransition,
  VideoEditorTrack,
} from "@features/video-editor/types";

function fixture() {
  const clip = (id: string, trackId: string, start: number, linkGroupId?: string) => ({
    id, trackId, kind: "audio", name: id, timelineStartUs: start,
    durationUs: 1_000_000, sourceInUs: 0, linkGroupId,
  } as VideoEditorClip);
  const from = clip("from", "a", 0);
  const to = clip("target", "a", 1_000_000, "target-group");
  const later = clip("later", "a", 2_000_000, "later-group");
  const same = clip("same-start", "a", 1_000_000);
  const linked = clip("later-linked", "v", 200_000, "later-group");
  const targetLinked = clip("target-linked", "v", 1_000_000, "target-group");
  const unrelated = clip("unrelated", "v", 3_000_000);
  const tracks = [
    { id: "v", kind: "mixed", clips: [unrelated, linked, targetLinked] },
    { id: "a", kind: "audio", clips: [later, to, same, from] },
  ] as VideoEditorTrack[];
  const timeline = { revision: 4, document: { tracks, transitions: [] } } as unknown as VideoEditorTimeline;
  return { timeline, tracks, from, to, later, linked, expected: [linked, later, to] };
}

it("restores later linked media across tracks, in original order and by reference", () => {
  const f = fixture();
  const before = structuredClone(f.tracks);
  const states = followingClipStates(f.tracks, f.to);
  expect(states.map((clip) => clip.id)).toEqual(["later-linked", "later", "target"]);
  states.forEach((clip, index) => expect(clip).toBe(f.expected[index]));
  expect(f.tracks).toEqual(before);
});

it("a missing target track still preserves a target found in the original document", () => {
  const f = fixture();
  const target = { ...f.to, trackId: "missing" };
  const states = followingClipStates(f.tracks, target);
  expect(states).toEqual([f.to]);
  expect(states[0]).toBe(f.to);
});

it("align seam undo removes only its new transition then restores original states", () => {
  const f = fixture();
  const operations = audioSeamOperations(f.timeline, f.from, f.to, 400_000, 250_000);
  const action = operations.redo[0];
  if (action.type !== "alignAudioSeam") throw Error("missing seam operation");
  expect(operations.redo).toEqual([{
    type: "alignAudioSeam", fromClipId: "from", toClipId: "target",
    sourceInUs: 400_000, fadeDurationUs: 250_000,
    transitionId: action.transitionId,
  }]);
  expect(operations.undo[0]).toEqual({ type: "removeTransition", transitionId: action.transitionId });
  const restore = operations.undo[1];
  expect(restore.type).toBe("restoreClipStates");
  if (restore.type !== "restoreClipStates") return;
  expect(restore.clips).toHaveLength(3);
  restore.clips.forEach((clip, index) => expect(clip).toBe(f.expected[index]));
});

it("existing seam undo retains transition identity and its duration-only patch", () => {
  const f = fixture();
  f.timeline.document.transitions = [{
    id: "existing", fromClipId: "from", toClipId: "target", kind: "audio-equal-power",
    durationUs: 333_333, easing: "ease-in",
  } as VideoEditorTimelineTransition];
  const operations = audioSeamOperations(f.timeline, f.from, f.to, 12, 50);
  expect(operations.redo[0]).toMatchObject({ transitionId: "existing" });
  expect(operations.undo[0]).toEqual({ type: "updateTransition", transitionId: "existing", patch: { durationUs: 333_333 } });
  expect(operations.undo[1].type).toBe("restoreClipStates");
});

it("a moving audio transition restores its original kind/easing/duration before clip states", () => {
  const f = fixture();
  const existing = { id: "existing", kind: "audio-crossfade", durationUs: 100_000, easing: "ease-in" } as VideoEditorTimelineTransition;
  const operations = audioTransitionOperations(f.timeline, f.from, f.to, existing, "audio-filter-sweep", 250_000, "linear");
  expect(operations.id).toBe("existing");
  expect(operations.undo[0]).toEqual({ type: "updateTransition", transitionId: "existing", patch: { kind: existing.kind, durationUs: 100_000, easing: "ease-in" } });
  const restore = operations.undo[1];
  expect(restore.type).toBe("restoreClipStates");
  if (restore.type !== "restoreClipStates") return;
  expect(restore.clips).toHaveLength(3);
  restore.clips.forEach((clip, index) => expect(clip).toBe(f.expected[index]));
});

it("a transition that does not move clips does not add a restore operation", () => {
  const f = fixture();
  f.from.durationUs = 1_250_000;
  const operations = audioTransitionOperations(f.timeline, f.from, f.to, undefined, "audio-crossfade", 250_000, "linear");
  expect(operations.undo).toEqual([{ type: "removeTransition", transitionId: operations.id }]);
});
