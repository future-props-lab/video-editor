import type { VideoEditorClip, VideoEditorTrack } from "./types";

/** Original states moved by an audio seam: target, later clips and their links. */
export function followingClipStates(
  tracks: VideoEditorTrack[],
  target: VideoEditorClip,
): VideoEditorClip[] {
  const track = tracks.find((item) => item.id === target.trackId);
  const following = (track?.clips ?? []).filter(
    (clip) => clip.id !== target.id && clip.timelineStartUs > target.timelineStartUs,
  );
  const followingIds = new Set(following.map((clip) => clip.id));
  const linkedGroups = new Set(
    following.map((clip) => clip.linkGroupId).filter(Boolean),
  );
  return tracks
    .flatMap((item) => item.clips ?? [])
    .filter(
      (clip) =>
        clip.id === target.id ||
        followingIds.has(clip.id) ||
        (clip.linkGroupId && linkedGroups.has(clip.linkGroupId)),
    );
}
