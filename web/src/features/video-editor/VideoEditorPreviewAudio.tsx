import { useEffect, useRef } from "react";
import { syncMediaClock } from "./previewClock";
import {
  audioSeamGainAt,
  audioSeamFilterAt,
  clipAudioGainAt,
  clipPropertyAt,
  clipSourceTimeUs,
} from "./editorModel";
import type { VideoEditorClip, VideoEditorTimeline } from "./types";

/**
 * Audio seeks flush the decoder buffer and sound like stutter. Preview playhead
 * is wall-clock rAF while media runs on its own clock, so under decode load they
 * drift; tolerate more before correcting, and never stack seeks.
 */
const PREVIEW_AUDIO_SYNC_TOLERANCE_S = 0.45;

/** The caller's chain key owns the media and graph lifetime across source changes. */
export function ProxyAudioChain({
  source,
  clips,
  transitions,
  clipsById,
  playheadUs,
  playing,
}: {
  source: string;
  clips: VideoEditorClip[];
  transitions: VideoEditorTimeline["document"]["transitions"];
  clipsById: Map<string, VideoEditorClip>;
  playheadUs: number;
  playing: boolean;
}) {
  const audio = useRef<HTMLAudioElement>(null);
  const graph = useRef<
    | {
        context: AudioContext;
        gain: GainNode;
        lowpass: BiquadFilterNode;
        highpass: BiquadFilterNode;
      }
    | undefined
  >(undefined);
  const mounted = useRef(false);
  const wasPlayingRef = useRef(false);
  const hasSweep = (transitions ?? []).some(
    (item) =>
      item.kind === "audio-filter-sweep" &&
      clips.some(
        (clip) => item.fromClipId === clip.id || item.toClipId === clip.id,
      ),
  );
  useEffect(() => {
    if (
      !hasSweep ||
      graph.current ||
      !audio.current ||
      typeof AudioContext === "undefined"
    )
      return;
    const context = new AudioContext();
    const lowpass = context.createBiquadFilter();
    const highpass = context.createBiquadFilter();
    const gain = context.createGain();
    lowpass.type = "lowpass";
    highpass.type = "highpass";
    lowpass.frequency.value = 20_000;
    highpass.frequency.value = 20;
    context
      .createMediaElementSource(audio.current)
      .connect(lowpass)
      .connect(highpass)
      .connect(gain)
      .connect(context.destination);
    graph.current = { context, gain, lowpass, highpass };
  }, [hasSweep]);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const owned = graph.current;
      // StrictMode reacquires this same media element before the microtask.
      // A real unmount releases its graph once, even with queued replay cleanup.
      queueMicrotask(() => {
        if (!mounted.current && owned && graph.current === owned) {
          graph.current = undefined;
          void owned.context.close();
        }
      });
    };
  }, []);
  const clip = clips.find(
    (item) =>
      item.timelineStartUs <= playheadUs &&
      item.timelineStartUs + item.durationUs > playheadUs,
  );
  const active = Boolean(clip);
  useEffect(() => {
    const node = audio.current;
    if (!node || !clip) return;
    const target =
      clipSourceTimeUs(clip, playheadUs - clip.timelineStartUs) / 1_000_000;
    const rate = clip.playbackRate ?? 1;
    if (node.playbackRate !== rate) {
      node.playbackRate = rate;
      node.preservesPitch = true;
    }
    const playStarted = playing && !wasPlayingRef.current;
    wasPlayingRef.current = playing;
    syncMediaClock(node, target, {
      playing,
      playStarted,
      toleranceSeconds: PREVIEW_AUDIO_SYNC_TOLERANCE_S,
    });
    const localUs = playheadUs - clip.timelineStartUs;
    const volume = Math.max(
      0,
      Math.min(1, clipPropertyAt(clip, "volume", localUs, clip.volume)) *
        clipAudioGainAt(clip, localUs) *
        audioSeamGainAt(clip, playheadUs, transitions ?? [], clipsById),
    );
    if (graph.current) {
      const frequencies = audioSeamFilterAt(
        clip,
        playheadUs,
        transitions ?? [],
        clipsById,
      );
      node.volume = 1;
      graph.current.gain.gain.value = volume;
      graph.current.lowpass.frequency.value = frequencies.lowpass;
      graph.current.highpass.frequency.value = frequencies.highpass;
    } else node.volume = volume;
  }, [clip, clipsById, hasSweep, playheadUs, playing, transitions]);
  useEffect(() => {
    const node = audio.current;
    if (!node) return;
    if (playing && active) {
      void graph.current?.context.resume();
      void node.play().catch(() => undefined);
    } else node.pause();
  }, [active, playing]);
  return <audio ref={audio} src={source} preload="auto" />;
}
