import { transitionDefaultDuration } from "./transitionCatalog";
import type {
  VideoEditorClip,
  VideoEditorOperation,
  VideoEditorTimelineTransition,
  VideoEditorTransition,
} from "./types";

type Edge = "in" | "out";
export type VisualTransitionCommand = {
  redo: VideoEditorOperation[];
  undo: VideoEditorOperation[];
};

/** Visual command pairs; the panel owns permissions, selection and submission. */
export function updateVisualSeam(
  current: VideoEditorTimelineTransition,
  patch: Partial<VideoEditorTimelineTransition>,
): VisualTransitionCommand {
  const previous = Object.fromEntries(
    Object.keys(patch).map((key) => [key, current[key as keyof VideoEditorTimelineTransition]]),
  );
  return {
    redo: [{ type: "updateTransition", transitionId: current.id, patch }],
    undo: [{ type: "updateTransition", transitionId: current.id, patch: previous }],
  };
}

export function addVisualSeam(transition: VideoEditorTimelineTransition): VisualTransitionCommand {
  return {
    redo: [{ type: "addTransition", transition }],
    undo: [{ type: "removeTransition", transitionId: transition.id }],
  };
}

export function removeVisualSeam(transition: VideoEditorTimelineTransition): VisualTransitionCommand {
  const command = addVisualSeam(transition);
  return { redo: command.undo, undo: command.redo };
}

export function changeVisualClipEdge(
  clipId: string,
  edge: Edge,
  next: VideoEditorTransition | undefined,
  previous: VideoEditorTransition | null | undefined,
): VisualTransitionCommand {
  return {
    redo: [{ type: "setTransition", clipId, edge, ...(next === undefined ? {} : { transition: next }) }],
    undo: [{ type: "setTransition", clipId, edge, ...(previous == null ? {} : { transition: previous }) }],
  };
}

export function visualClipEdgeTransition(
  clip: VideoEditorClip,
  edge: Edge,
  kind: VideoEditorTimelineTransition["kind"],
  direction: VideoEditorTimelineTransition["direction"],
  maximumDurationUs: number,
): VideoEditorTransition {
  const previous = edge === "in" ? clip.transitionIn : clip.transitionOut;
  return {
    kind: clip.kind === "audio" ? "audio-crossfade" : kind as VideoEditorTransition["kind"],
    durationUs: Math.min(previous?.durationUs ?? transitionDefaultDuration(kind), maximumDurationUs),
    direction,
    easing: previous?.easing ?? "ease-in-out",
  };
}
