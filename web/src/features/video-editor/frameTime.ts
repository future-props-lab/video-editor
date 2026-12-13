/** Frame indices are the clock; rounded single-frame durations must not accumulate. */
export const frameIndex = (valueUs: number, fps: number) =>
  Math.round((valueUs * fps) / 1_000_000);
export const frameTimeUs = (index: number, fps: number) =>
  Math.max(0, Math.round((index * 1_000_000) / fps));
export const frameUs = (fps: number) => frameTimeUs(1, fps);
export const snapUs = (valueUs: number, fps: number) =>
  frameTimeUs(frameIndex(valueUs, fps), fps);
export const stepFrameUs = (valueUs: number, fps: number, count: number) =>
  frameTimeUs(frameIndex(valueUs, fps) + count, fps);

/** The first representable frame boundary at or after an integer microsecond. */
export function ceilFrameUs(valueUs: number, fps: number) {
  const nearest = snapUs(valueUs, fps);
  return nearest >= valueUs
    ? nearest
    : frameTimeUs(frameIndex(valueUs, fps) + 1, fps);
}

/**
 * Existing media endpoints need not be on the frame grid. An insertion must
 * not round back across an endpoint that the playhead has already reached.
 * This does not move insertions out of occupied regions or bypass placement.
 */
export function insertionTimeUs(
  valueUs: number,
  fps: number,
  tracks: readonly { clips?: readonly { timelineStartUs: number; durationUs: number }[] }[],
) {
  let start = snapUs(valueUs, fps);
  for (const track of tracks) {
    for (const clip of track.clips ?? []) {
      const end = clip.timelineStartUs + clip.durationUs;
      if (end === valueUs) return valueUs;
      if (end <= valueUs && end > start) start = end;
      if (clip.timelineStartUs === valueUs) return valueUs;
    }
  }
  return start;
}

/** Last output frame strictly before an exclusive media/timeline end. */
export function lastFrameUs(endUs: number, fps: number) {
  const nearest = snapUs(endUs, fps);
  return nearest < endUs ? nearest : stepFrameUs(endUs, fps, -1);
}
