import { clipSourceTimeUs } from "./editorModel";
import type { VideoEditorClip, VideoEditorTimeline } from "./types";

export type PreviewAudioChain = {
  id: string;
  assetId: string;
  clips: VideoEditorClip[];
};

export function buildPreviewAudioChains(
  timeline: VideoEditorTimeline,
): PreviewAudioChain[] {
  return (timeline.document.tracks ?? [])
    .filter(
      (track) =>
        (track.kind === "audio" || track.kind === "mixed") && !track.muted,
    )
    .flatMap((track) => {
      const chains: PreviewAudioChain[] = [];
      const clips = [...(track.clips ?? [])]
        .filter(
          (clip) =>
            ["video", "audio"].includes(clip.kind) &&
            Boolean(clip.assetId) &&
            !clip.muted,
        )
        .sort((left, right) => left.timelineStartUs - right.timelineStartUs);
      for (const clip of clips) {
        const chain = chains.at(-1);
        const previous = chain?.clips.at(-1);
        const isContinuous =
          previous &&
          previous.assetId === clip.assetId &&
          previous.sourceLoop === clip.sourceLoop &&
          (previous.playbackRate ?? 1) === (clip.playbackRate ?? 1) &&
          previous.timelineStartUs + previous.durationUs ===
            clip.timelineStartUs &&
          clipSourceTimeUs(previous, previous.durationUs) === clip.sourceInUs;
        if (chain && isContinuous) chain.clips.push(clip);
        else
          chains.push({
            id: `${track.id}:${clip.id}`,
            assetId: clip.assetId!,
            clips: [clip],
          });
      }
      return chains;
    });
}
