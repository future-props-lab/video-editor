// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProxyAudioChain } from "@features/video-editor/VideoEditorPreviewAudio";
import type { VideoEditorClip, VideoEditorTimelineTransition } from "@features/video-editor/types";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
type Props = Parameters<typeof ProxyAudioChain>[0];
let roots: Root[];
let contexts: TestContext[];
let boundMedia: WeakSet<HTMLMediaElement>;
let playingMedia: WeakSet<HTMLMediaElement>;
class TestNode {
  type = "";
  frequency = { value: 0 };
  gain = { value: 1 };
  connect(next: TestNode) { return next; }
}
class TestContext {
  destination = new TestNode();
  state = "suspended";
  closeCalls = 0;
  closedResumes = 0;
  source!: HTMLMediaElement;
  constructor() { contexts.push(this); }
  createBiquadFilter() { return new TestNode(); }
  createGain() { return new TestNode(); }
  createMediaElementSource(node: HTMLMediaElement) {
    if (boundMedia.has(node)) throw new Error("media element already bound, including closed contexts");
    boundMedia.add(node); this.source = node; return new TestNode();
  }
  resume() {
    if (this.state === "closed") this.closedResumes++;
    else this.state = "running";
    return Promise.resolve();
  }
  close() { this.closeCalls++; this.state = "closed"; return Promise.resolve(); }
}
function fixture(hasSweep = true): Props {
  const clip = { id: "a", trackId: "audio", kind: "audio", timelineStartUs: 0, durationUs: 3_000_000,
    sourceInUs: 0, playbackRate: 1, volume: .6, keyframes: [] } as unknown as VideoEditorClip;
  const other = { ...clip, id: "b", timelineStartUs: 2_000_000 };
  const sweep = { id: "sweep", kind: "audio-filter-sweep", fromClipId: "a", toClipId: "b", durationUs: 1_000_000,
    easing: "linear", direction: "left", placement: "between" } as VideoEditorTimelineTransition;
  return { source: "/tone-a.wav", clips: [clip], transitions: hasSweep ? [sweep] : [],
    clipsById: new Map([[clip.id, clip], [other.id, other]]), playheadUs: 0, playing: false };
}
function mount(props: Props, strict = true) {
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container); roots.push(root);
  const render = (next: Props, key = "chain") => act(() => root.render(strict
    ? <StrictMode><ProxyAudioChain key={key} {...next} /></StrictMode>
    : <ProxyAudioChain key={key} {...next} />));
  render(props);
  return { root, render, node: () => container.querySelector("audio")! };
}
function unmount(root: Root) { act(() => root.unmount()); roots = roots.filter(item => item !== root); }
async function flushClose() { await act(async () => { await Promise.resolve(); }); }
beforeEach(() => {
  roots = []; contexts = []; boundMedia = new WeakSet(); playingMedia = new WeakSet();
  vi.stubGlobal("AudioContext", TestContext);
  vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(function (this: HTMLMediaElement) { playingMedia.add(this); return Promise.resolve(); });
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(function (this: HTMLMediaElement) { playingMedia.delete(this); });
});
afterEach(async () => {
  for (const root of [...roots]) unmount(root);
  await flushClose();
  vi.restoreAllMocks(); vi.unstubAllGlobals(); document.body.replaceChildren();
});

it("StrictMode replay retains one live graph without rebinding or resuming a closed context", async () => {
  const p = { ...fixture(), playing: true };
  const view = mount(p);
  await flushClose();
  expect(contexts).toHaveLength(1);
  expect(contexts[0].source).toBe(view.node());
  expect(contexts[0].state).toBe("running");
  expect(contexts[0].closeCalls).toBe(0);
  expect(contexts[0].closedResumes).toBe(0);
  expect(playingMedia.has(view.node())).toBe(true);
});

it.each([false, true])("same-tick real unmount closes exactly once after the cleanup microtask (StrictMode=%s)", async (strict) => {
  const view = mount(fixture(), strict);
  expect(contexts).toHaveLength(1);
  unmount(view.root);
  expect(contexts[0].closeCalls).toBe(0);
  await flushClose();
  expect(contexts[0].state).toBe("closed");
  expect(contexts[0].closeCalls).toBe(1);
  await flushClose();
  expect(contexts[0].closeCalls).toBe(1);
});

it("same-key source changes reuse the graph while key replacement releases only the old owner", async () => {
  const p = fixture(); const view = mount(p);
  await flushClose();
  const firstNode = view.node(); const first = contexts[0];
  view.render({ ...p, source: "/tone-b.wav" }); await flushClose();
  expect(view.node()).toBe(firstNode);
  expect(view.node().getAttribute("src")).toBe("/tone-b.wav");
  expect(contexts).toHaveLength(1); expect(first.closeCalls).toBe(0);
  view.render({ ...p, source: "/tone-b.wav" }, "new-chain");
  const replacement = contexts[1];
  expect(view.node()).not.toBe(firstNode);
  await flushClose();
  expect(first.closeCalls).toBe(1); expect(first.state).toBe("closed");
  expect(replacement.source).toBe(view.node()); expect(replacement.closeCalls).toBe(0);
  unmount(view.root); await flushClose();
  expect(replacement.closeCalls).toBe(1);
});

it("a sweep added after initial replay is lazy and retains its graph when the sweep is removed", async () => {
  const p = fixture(false); const view = mount(p); await flushClose();
  expect(contexts).toHaveLength(0);
  view.render(fixture()); await flushClose();
  expect(contexts).toHaveLength(1); expect(contexts[0].state).not.toBe("closed");
  view.render(p); await flushClose();
  expect(contexts).toHaveLength(1); expect(contexts[0].closeCalls).toBe(0);
  unmount(view.root); await flushClose();
  expect(contexts[0].closeCalls).toBe(1);
});

it("ordinary StrictMode audio keeps the original graph-free media fallback", async () => {
  const p = { ...fixture(false), playing: true };
  const view = mount(p); await flushClose();
  expect(contexts).toHaveLength(0); expect(view.node().volume).toBe(.6);
  expect(playingMedia.has(view.node())).toBe(true);
  view.render({ ...p, playing: false, playheadUs: 500_000 }); await flushClose();
  expect(view.node().currentTime).toBe(.5); expect(playingMedia.has(view.node())).toBe(false);
});

it("independent mounted owners cannot close each other's graph", async () => {
  const first = mount(fixture()); const second = mount(fixture()); await flushClose();
  expect(contexts).toHaveLength(2);
  unmount(first.root); await flushClose();
  expect(contexts[0].closeCalls).toBe(1); expect(contexts[1].closeCalls).toBe(0);
  expect(contexts[1].source).toBe(second.node());
  unmount(second.root); await flushClose();
  expect(contexts.map(context => context.closeCalls)).toEqual([1, 1]);
});
