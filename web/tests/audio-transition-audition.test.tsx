// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { useAudioTransitionAudition } from "../src/features/video-editor/useAudioTransitionAudition";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
function deferred() {
  let resolve!: () => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<void>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
type Gate = ReturnType<typeof deferred>;
let audios: AudioMock[], contexts: ContextMock[], root: Root;
let audition: ReturnType<typeof useAudioTransitionAudition>;
class AudioMock extends EventTarget {
  readyState = 0;
  playbackRate = 1;
  paused = true;
  time = 0;
  autoSeek = true;
  plays = 0;
  gate?: Gate;
  listeners = new Set<EventListenerOrEventListenerObject>();
  constructor(public src: string) { super(); audios.push(this); }
  override addEventListener(type: string, callback: EventListenerOrEventListenerObject | null, options?: AddEventListenerOptions | boolean) {
    if (callback) this.listeners.add(callback);
    super.addEventListener(type, callback, options);
  }
  override removeEventListener(type: string, callback: EventListenerOrEventListenerObject | null, options?: EventListenerOptions | boolean) {
    if (callback) this.listeners.delete(callback);
    super.removeEventListener(type, callback, options);
  }
  load() {}
  pause() { this.paused = true; }
  removeAttribute() { this.src = ""; }
  get currentTime() { return this.time; }
  set currentTime(value: number) {
    this.time = value;
    if (this.autoSeek) this.dispatchEvent(new Event("seeked"));
  }
  async play() { this.plays++; await this.gate?.promise; this.paused = false; }
  loaded() { this.readyState = 1; this.dispatchEvent(new Event("loadedmetadata")); }
}
function node() {
  return { type: "", frequency: { value: 0 }, gain: { value: 0 }, connect(next: unknown) { return next; } };
}
class ContextMock {
  destination = {};
  currentTime = 0;
  closed = false;
  gate?: Gate;
  constructor() { contexts.push(this); }
  createBiquadFilter() { return node(); }
  createGain() { return node(); }
  createMediaElementSource() { return node(); }
  async resume() { await this.gate?.promise; }
  async close() { this.closed = true; }
}
const clip = { sourceInUs: 0, durationUs: 4_000_000, playbackRate: 1 } as Parameters<typeof audition.play>[2];
async function flush() { await act(async () => { for (let n = 0; n < 8; n++) await Promise.resolve(); }); }
function start(label: string) { return audition.play(label + "-left", label + "-right", clip, clip, "audio-crossfade", 500_000, "linear"); }
async function ready(index: number) { await act(async () => { audios[index].loaded(); audios[index + 1].loaded(); }); await flush(); }
async function newer() {
  let operation!: Promise<void>;
  await act(async () => { operation = start("B"); });
  await ready(2); await operation;
  expect(audios[2].paused).toBe(false);
  expect(audition.playing).toBe(true);
  return operation;
}
function expectNewerPlaying() {
  expect(contexts[1].closed).toBe(false);
  expect(audios[2].paused).toBe(false);
  expect(audition.playing).toBe(true);
}
beforeEach(async () => {
  vi.useFakeTimers(); audios = []; contexts = [];
  vi.stubGlobal("Audio", AudioMock); vi.stubGlobal("AudioContext", ContextMock);
  root = createRoot(document.createElement("div"));
  function Observer() { audition = useAudioTransitionAudition(); return null; }
  await act(async () => root.render(<Observer />));
});
afterEach(async () => { await act(async () => root.unmount()); vi.unstubAllGlobals(); vi.useRealTimers(); });

it("an old metadata failure cannot stop newer playback or reject the cancelled request", async () => {
  const old = start("A"); await newer();
  audios[0].dispatchEvent(new Event("error")); await old; await flush();
  expectNewerPlaying(); expect(audios[0].listeners.size).toBe(0); expect(audios[1].listeners.size).toBe(0);
});
it("replacing a pending seek removes its wait and timeout", async () => {
  const old = start("A"); audios[0].autoSeek = false; await ready(0);
  await newer(); audios[0].dispatchEvent(new Event("error")); await old; await flush();
  expectNewerPlaying(); expect(audios[0].listeners.size).toBe(0);
  // Only B's right-start and normal completion timers remain.
  expect(vi.getTimerCount()).toBe(2);
});
it("a stopped resume cannot issue a late play", async () => {
  const old = start("A"), gate = deferred(); contexts[0].gate = gate; await ready(0);
  await newer(); gate.resolve(); await old; await flush();
  expect(audios[0].plays).toBe(0); expectNewerPlaying();
});
it("a late left play completion is silenced without touching newer playback", async () => {
  const old = start("A"), gate = deferred(); audios[0].gate = gate; await ready(0);
  expect(audios[0].plays).toBe(1); await newer(); gate.resolve(); await old; await flush();
  expect(audios[0].paused).toBe(true); expectNewerPlaying();
});
it("a late right play failure only retires its own pair", async () => {
  const first = start("A"); await ready(0); await first;
  const gate = deferred(); audios[1].gate = gate;
  await act(async () => { vi.advanceTimersByTime(1500); }); await flush();
  expect(audios[1].plays).toBe(1); await newer(); gate.reject(new Error("old right failed")); await flush();
  expectNewerPlaying();
});
it("a late right play success is silenced", async () => {
  const first = start("A"); await ready(0); await first;
  const gate = deferred(); audios[1].gate = gate;
  await act(async () => { vi.advanceTimersByTime(1500); }); await flush();
  await newer(); gate.resolve(); await flush();
  expect(audios[1].paused).toBe(true); expectNewerPlaying();
});
it("explicit stop settles pending loading and removes listeners", async () => {
  const pending = start("A"); await act(async () => audition.stop()); await pending;
  expect(contexts[0].closed).toBe(true); expect(audios.every(a => a.listeners.size === 0)).toBe(true); expect(audition.playing).toBe(false);
});
it("current load failure is reported and releases both waits", async () => {
  const pending = start("A").catch(error => error);
  audios[0].dispatchEvent(new Event("error")); const error = await pending; await flush();
  expect(error.message).toBe("音频预听加载失败"); expect(contexts[0].closed).toBe(true); expect(audios.every(a => a.listeners.size === 0)).toBe(true);
});
it("current seek timeout is still reported", async () => {
  const pending = start("A").catch(error => error); audios[0].autoSeek = false; await ready(0);
  await act(async () => { vi.advanceTimersByTime(5000); }); const error = await pending;
  expect(error.message).toBe("音频定位超时"); expect(contexts[0].closed).toBe(true);
});
it("normal audition completes and releases its pair", async () => {
  const pending = start("A"); await ready(0); await pending;
  expect(audition.playing).toBe(true);
  await act(async () => { vi.advanceTimersByTime(3000); });
  expect(audition.playing).toBe(false); expect(contexts[0].closed).toBe(true); expect(audios.every(a => a.paused)).toBe(true);
});
