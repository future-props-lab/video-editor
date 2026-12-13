// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProxyAudioChain } from "@features/video-editor/VideoEditorPreviewAudio";
import type { VideoEditorClip, VideoEditorTimelineTransition } from "@features/video-editor/types";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
type Props = Parameters<typeof ProxyAudioChain>[0];
let roots: Root[];
let contexts: TestContext[];
let trace: string[];
let playing: WeakSet<HTMLMediaElement>;
class TestNode {
  type = "";
  frequency = { value: 0 };
  gain = { value: 1 };
  constructor(readonly name: string) {}
  connect(next: TestNode) { trace.push(`${this.name}->${next.name}`); return next; }
}
class TestContext {
  destination = new TestNode("destination");
  state = "suspended";
  filters: TestNode[] = [];
  gain!: TestNode;
  source!: HTMLMediaElement;
  constructor() { contexts.push(this); trace.push("create"); }
  createBiquadFilter() { const node = new TestNode(`filter${this.filters.length}`); this.filters.push(node); return node; }
  createGain() { return this.gain = new TestNode("gain"); }
  createMediaElementSource(node: HTMLMediaElement) { this.source = node; return new TestNode("source"); }
  resume() { this.state = "running"; trace.push("resume"); return Promise.resolve(); }
  close() { this.state = "closed"; trace.push("close"); return Promise.resolve(); }
}
function fixture(): Props {
  const clip = { id: "a", trackId: "audio", kind: "audio", timelineStartUs: 0, durationUs: 3_000_000,
    sourceInUs: 0, playbackRate: 1, volume: .6, keyframes: [] } as unknown as VideoEditorClip;
  const other = { ...clip, id: "b", timelineStartUs: 2_000_000 };
  return { source: "/tone-a.wav", clips: [clip], transitions: [], clipsById: new Map([[clip.id, clip], [other.id, other]]), playheadUs: 0, playing: false };
}
function sweep(): VideoEditorTimelineTransition {
  return { id: "sweep", kind: "audio-filter-sweep", fromClipId: "a", toClipId: "b", durationUs: 1_000_000,
    easing: "linear", direction: "left", placement: "between" } as VideoEditorTimelineTransition;
}
function mount(props: Props, key = "chain") {
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container); roots.push(root);
  const render = (next: Props, nextKey = key) => act(() => root.render(<ProxyAudioChain key={nextKey} {...next} />));
  render(props);
  return { root, render, node: () => container.querySelector("audio")! };
}
beforeEach(() => {
  roots = []; contexts = []; trace = []; playing = new WeakSet();
  vi.stubGlobal("AudioContext", TestContext);
  vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(function (this: HTMLMediaElement) { playing.add(this); trace.push("play"); return Promise.resolve(); });
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(function (this: HTMLMediaElement) { playing.delete(this); trace.push("pause"); });
});
afterEach(async () => {
  for (const root of roots) act(() => root.unmount());
  await act(async () => { await Promise.resolve(); });
  vi.restoreAllMocks(); vi.unstubAllGlobals(); document.body.replaceChildren();
});
it("ordinary audio uses its original volume/rate and paused seek without a graph", () => {
  const p = fixture(); p.clips = [{ ...p.clips[0], sourceInUs: 1_000_000, playbackRate: 2 }];
  const view = mount(p); const node = view.node();
  expect(contexts).toHaveLength(0); expect(node.currentTime).toBe(1); expect(node.volume).toBe(.6);
  expect(node.playbackRate).toBe(2); expect(node.preservesPitch).toBe(true);
  view.render({ ...p, playheadUs: 500_000 });
  expect(node.currentTime).toBe(2); expect(playing.has(node)).toBe(false);
});
it("the running clock retains its 450ms tolerance but pause seeks precisely", () => {
  const p = fixture(); const view = mount({ ...p, playing: true }); const node = view.node();
  expect(playing.has(node)).toBe(true);
  node.currentTime = .1;
  view.render({ ...p, playing: true, playheadUs: 300_000 }); expect(node.currentTime).toBe(.1);
  view.render({ ...p, playing: true, playheadUs: 700_000 }); expect(node.currentTime).toBe(.7);
  view.render({ ...p, playing: false, playheadUs: 750_000 }); expect(node.currentTime).toBe(.75);
  expect(playing.has(node)).toBe(false);
});
it("seeking does not stack a second native seek", () => {
  const p = fixture(); const view = mount(p); const node = view.node();
  Object.defineProperty(node, "seeking", { configurable: true, value: true });
  view.render({ ...p, playheadUs: 500_000 }); expect(node.currentTime).toBe(0);
});
it("sweep creates one connected graph and applies its gain and filters", () => {
  const p = { ...fixture(), transitions: [sweep()], playheadUs: 2_500_000 };
  const view = mount(p); const node = view.node(); const context = contexts[0];
  expect(contexts).toHaveLength(1); expect(context.source).toBe(node);
  expect(trace.slice(0, 5)).toEqual(["create", "source->filter0", "filter0->filter1", "filter1->gain", "gain->destination"]);
  expect(context.filters.map(n => n.type)).toEqual(["lowpass", "highpass"]);
  expect(node.volume).toBe(1); expect(context.gain.gain.value).toBeCloseTo(.3);
  expect(context.filters[0].frequency.value).toBeCloseTo(Math.sqrt(18_000 * 300));
  expect(context.filters[1].frequency.value).toBe(20);
  view.render({ ...p }); expect(contexts).toHaveLength(1);
  view.render({ ...p, transitions: [] }); expect(contexts).toHaveLength(1);
  expect(context.gain.gain.value).toBe(.6); expect(context.filters[0].frequency.value).toBe(20_000);
});
it("active sweep resumes and plays; leaving a clip pauses the same node", () => {
  const p = { ...fixture(), transitions: [sweep()], playing: true };
  const view = mount(p); const context = contexts[0]; const node = view.node();
  expect(context.state).toBe("running"); expect(playing.has(node)).toBe(true);
  view.render({ ...p, playheadUs: 4_000_000 }); expect(playing.has(node)).toBe(false);
  view.render({ ...p, playheadUs: 1_000_000 }); expect(playing.has(node)).toBe(true);
});
it("same chain source change keeps its media node and graph; new key releases it", async () => {
  const p = { ...fixture(), transitions: [sweep()] }; const view = mount(p);
  const originalNode = view.node(); const originalContext = contexts[0];
  view.render({ ...p, source: "/tone-b.wav" });
  expect(view.node()).toBe(originalNode); expect(view.node().getAttribute("src")).toBe("/tone-b.wav");
  expect(contexts).toHaveLength(1); expect(originalContext.state).not.toBe("closed");
  view.render({ ...p, source: "/tone-b.wav" }, "new-chain");
  expect(view.node()).not.toBe(originalNode); expect(contexts).toHaveLength(2);
  expect(originalContext.state).not.toBe("closed");
  await act(async () => { await Promise.resolve(); });
  expect(originalContext.state).toBe("closed");
  act(() => view.root.unmount()); roots = roots.filter(root => root !== view.root);
  await act(async () => { await Promise.resolve(); });
  expect(contexts[1].state).toBe("closed"); expect(trace.filter(value => value === "close")).toHaveLength(2);
});
it("without AudioContext, sweep retains media volume and playback fallback", () => {
  vi.stubGlobal("AudioContext", undefined);
  const p = { ...fixture(), transitions: [sweep()], playheadUs: 2_500_000, playing: true };
  const view = mount(p); expect(contexts).toHaveLength(0); expect(view.node().volume).toBeCloseTo(.3);
  expect(playing.has(view.node())).toBe(true);
});
