import { useEffect, type MutableRefObject } from "react";

export function usePlaybackClock({ playing, mediaClockActive, durationUs, clock, playheadRef, setPlayheadState, setPlaying }: {
  playing: boolean;
  mediaClockActive: boolean;
  durationUs: number;
  clock: MutableRefObject<{ startedAt: number; startedUs: number }>;
  playheadRef: MutableRefObject<number>;
  setPlayheadState: (value: number) => void;
  setPlaying: (value: boolean) => void;
}) {
  useEffect(() => {
    if (!playing || mediaClockActive) return;
    clock.current = {
      startedAt: performance.now(),
      startedUs: playheadRef.current,
    };
    let frame = 0;
    const tick = () => {
      const next =
        clock.current.startedUs +
        (performance.now() - clock.current.startedAt) * 1000;
      if (next >= durationUs) {
        playheadRef.current = durationUs;
        setPlayheadState(durationUs);
        setPlaying(false);
        return;
      }
      playheadRef.current = next;
      setPlayheadState(next);
      frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, [durationUs, playing, mediaClockActive, clock, playheadRef, setPlayheadState, setPlaying]);
}
