import { useEffect, useRef, useState } from "react";
import {
  audioSweepFrequency,
  audioTransitionGain,
  audioTransitionProgress,
  type AudioTransitionKind,
} from "./audioTransitionCurves";
import type { VideoEditorClip } from "./types";
import { loadAuditionAudio, seekAuditionAudio } from "./audioTransitionMedia";

type Session = { stop: () => void };

export function useAudioTransitionAudition() {
  const session = useRef<Session | undefined>(undefined);
  const [playing, setPlaying] = useState(false);
  const stop = () => {
    session.current?.stop();
    session.current = undefined;
    setPlaying(false);
  };
  useEffect(() => () => session.current?.stop(), []);
  const play = async (
    fromUrl: string,
    toUrl: string,
    from: VideoEditorClip,
    to: VideoEditorClip,
    kind: AudioTransitionKind,
    durationUs: number,
    easing: string,
  ) => {
    stop();
    const context = new AudioContext();
    const left = new Audio(fromUrl);
    const right = new Audio(toUrl);
    const leftFilter = context.createBiquadFilter();
    const rightFilter = context.createBiquadFilter();
    const leftGain = context.createGain();
    const rightGain = context.createGain();
    leftFilter.type = "lowpass";
    rightFilter.type = "highpass";
    leftFilter.frequency.value = 20_000;
    rightFilter.frequency.value = 20;
    leftGain.gain.value = 1;
    rightGain.gain.value = 0;
    context
      .createMediaElementSource(left)
      .connect(leftFilter)
      .connect(leftGain)
      .connect(context.destination);
    context
      .createMediaElementSource(right)
      .connect(rightFilter)
      .connect(rightGain)
      .connect(context.destination);
    left.playbackRate = from.playbackRate ?? 1;
    right.playbackRate = to.playbackRate ?? 1;
    const timers: number[] = [];
    let interval: number | undefined;
    let stopped = false;
    const controller = new AbortController();
    const current: Session = {
      stop: () => {
        // A pending play() can settle after stop; always silence this pair.
        left.pause();
        right.pause();
        if (stopped) return;
        stopped = true;
        controller.abort();
        timers.forEach(window.clearTimeout);
        if (interval !== undefined) window.clearInterval(interval);
        left.removeAttribute("src");
        right.removeAttribute("src");
        void context.close().catch(() => {});
      },
    };
    const isCurrent = () => !stopped && session.current === current;
    const retire = () => {
      current.stop();
      if (session.current === current) {
        session.current = undefined;
        setPlaying(false);
      }
    };
    session.current = current;
    try {
      await Promise.all([
        loadAuditionAudio(left, controller.signal),
        loadAuditionAudio(right, controller.signal),
      ]);
      if (!isCurrent()) return;
      const seamSeconds = durationUs / 1_000_000;
      const beforeSeconds = Math.min(
        from.durationUs / 1_000_000,
        Math.max(2, seamSeconds + 0.5),
      );
      const sourceEndUs = from.sourceInUs + from.durationUs * left.playbackRate;
      await Promise.all([
        seekAuditionAudio(
          left,
          (sourceEndUs - beforeSeconds * 1_000_000 * left.playbackRate) /
            1_000_000,
          controller.signal,
        ),
        seekAuditionAudio(right, to.sourceInUs / 1_000_000, controller.signal),
      ]);
      if (!isCurrent()) return;
      await context.resume();
      if (!isCurrent()) return;
      await left.play();
      if (!isCurrent()) { current.stop(); return; }
      setPlaying(true);
      const delayMs = Math.max(0, (beforeSeconds - seamSeconds) * 1000);
      timers.push(
        window.setTimeout(() => {
          if (!isCurrent()) return;
          void right
            .play()
            .then(() => {
              if (!isCurrent()) { current.stop(); return; }
              const started = context.currentTime;
              const update = () => {
                const progress = audioTransitionProgress(
                  (context.currentTime - started) / (durationUs / 1_000_000),
                  easing,
                );
                leftGain.gain.value = audioTransitionGain(
                  kind,
                  progress,
                  false,
                );
                rightGain.gain.value = audioTransitionGain(
                  kind,
                  progress,
                  true,
                );
                leftFilter.frequency.value =
                  kind === "audio-filter-sweep"
                    ? audioSweepFrequency(progress, false)
                    : 20_000;
                rightFilter.frequency.value =
                  kind === "audio-filter-sweep"
                    ? audioSweepFrequency(progress, true)
                    : 20;
              };
              update();
              interval = window.setInterval(update, 20);
            })
            .catch(retire);
        }, delayMs),
      );
      timers.push(window.setTimeout(retire, beforeSeconds * 1000 + 1000));
    } catch (error) {
      if (!isCurrent()) { current.stop(); return; }
      retire();
      throw error;
    }
  };
  return { play, stop, playing };
}
