// @vitest-environment jsdom
import { act, useLayoutEffect, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useVideoEditor } from "@features/video-editor/useVideoEditor";
import { exactFrameUrl } from "@features/video-editor/api";
import { videoEditorQueryKeys } from "@features/video-editor/queryKeys";
import { defaultVideoEditorWorkspacePreferences, loadVideoEditorWorkspacePreferences, storeVideoEditorWorkspacePreferences } from "@features/video-editor/workspacePreferences";
import type { VideoEditorTimeline, VideoEditorOperation } from "@features/video-editor/types";

const server = vi.hoisted(() => ({
  write: vi.fn(),
  pending: () => new Promise<never>(() => {}),
}));
vi.mock("@platform/auth/AccountAccess", () => ({ useAccountPermission: () => false }));
vi.mock("@fpl/core-ui/lifecycle", () => ({ useEditorSave: () => {} }));
vi.mock("@platform/api/client", () => ({
  ApiError: class extends Error {}, api: {}, fetchApiDownload: vi.fn(), fetchApiJson: vi.fn(), unwrap: vi.fn(),
}));
vi.mock("@features/video-editor/api", async (original) => ({
  ...await original<object>(),
  getVideoEditorProject: server.pending,
  getVideoEditorTimeline: server.pending,
  listVideoEditorAssets: server.pending,
  applyVideoEditorOperations: server.write,
  patchVideoEditorProject: server.pending,
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const project = "render-boundary";
let root: Root;
let client: QueryClient;
let latest: ReturnType<typeof useVideoEditor>;
let committed: { revision: number; timeUs: number; durationUs: number; url: string; seekRevision: number }[];
function sampleTimeline(durationUs: number, revision = 1): VideoEditorTimeline {
  return { revision, document: { settings: { fps: 60, videoFitPolicyVersion: 1 }, tracks: [{
    id: "visual", kind: "visual", clips: [{ id: "clip", kind: "image", trackId: "visual", name: "source", timelineStartUs: 0, durationUs, sourceInUs: 0 }],
  }] } } as unknown as VideoEditorTimeline;
}
function Probe() {
  const editor = useVideoEditor(project);
  latest = editor;
  const image = useRef<HTMLImageElement>(null);
  useLayoutEffect(() => {
    if (!editor.timeline.data) return;
    committed.push({ revision: editor.timeline.data.revision, timeUs: editor.playheadUs,
      durationUs: editor.durationUs, url: image.current!.src, seekRevision: editor.seekRevision });
  });
  return editor.timeline.data ? <img ref={image} alt="exact frame probe" src={exactFrameUrl(project, editor.timeline.data.revision, editor.playheadUs)} /> : null;
}
async function mount(timeline?: VideoEditorTimeline) {
  if (timeline) client.setQueryData(videoEditorQueryKeys.timeline(project), timeline);
  await act(async () => root.render(<QueryClientProvider client={client}><Probe /></QueryClientProvider>));
}
async function publish(timeline: VideoEditorTimeline) {
  await act(async () => {
    client.setQueryData(videoEditorQueryKeys.timeline(project), timeline);
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}
function expectBounded() {
  expect(committed.length).toBeGreaterThan(0);
  for (const render of committed) {
    expect(render.timeUs, JSON.stringify(render)).toBeLessThanOrEqual(render.durationUs);
    expect(Number(new URL(render.url).searchParams.get("timeUs"))).toBeLessThanOrEqual(render.durationUs);
    expect(render.seekRevision).toBe(0);
  }
}
beforeEach(() => {
  localStorage.clear();
  storeVideoEditorWorkspacePreferences(project, { ...defaultVideoEditorWorkspacePreferences(), playheadUs: 10_000_000 });
  root = createRoot(document.body.appendChild(document.createElement("div")));
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false, gcTime: Infinity } } });
  client.setQueryData(videoEditorQueryKeys.project(project), { id: project, title: "test", revision: 1 });
  client.setQueryData(videoEditorQueryKeys.assets(project), { items: [] });
  committed = [];
  server.write.mockReset();
});
afterEach(() => {
  act(() => root.unmount());
  client.clear();
  window.document.body.replaceChildren();
});

it("an older persisted playhead is bounded on the first committed loaded render", async () => {
  await mount(sampleTimeline(9_000_000, 2));
  expectBounded();
  expect(committed[0].timeUs).toBe(9_000_000);
  expect(latest.playheadUs).toBe(9_000_000);
});

it("loading does not discard a saved playhead before the real timeline arrives", async () => {
  await mount();
  expect(latest.playheadUs).toBe(10_000_000);
  expect(committed).toEqual([]);
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 175)); });
  expect(loadVideoEditorWorkspacePreferences(project).playheadUs).toBe(10_000_000);
  await publish(sampleTimeline(20_000_000));
  expectBounded();
  expect(committed[0].timeUs).toBe(10_000_000);
});

it("shorten and undo never commit an out-of-range frame or seek revision", async () => {
  let saved = sampleTimeline(10_000_000);
  const original = saved.document.tracks![0].clips![0];
  server.write.mockImplementation(async (_project: string, revision: number, operations: VideoEditorOperation[]) => {
    expect(revision).toBe(saved.revision);
    const next = structuredClone(saved);
    next.revision++;
    for (const op of operations) {
      if (op.type === "trimClip") next.document.tracks![0].clips![0].durationUs = op.durationUs;
      if (op.type === "restoreClipStates") next.document.tracks![0].clips = op.clips;
    }
    saved = next;
    return next;
  });
  await mount(saved);
  await act(async () => latest.commit([
    { type: "trimClip", clipId: "clip", timelineStartUs: 0, durationUs: 9_000_000, sourceInUs: 0 },
  ], [{ type: "restoreClipStates", clips: [original] }]));
  expect(latest.durationUs).toBe(9_000_000);
  expect(latest.playheadUs).toBe(9_000_000);
  await act(async () => latest.undo());
  expect(latest.durationUs).toBe(10_000_000);
  expect(latest.playheadUs).toBe(9_000_000);
  expect(server.write).toHaveBeenCalledTimes(2);
  expectBounded();
});


it.each([0, 1, 500_000, 999_999])("real duration %i has no artificial one-second playback tail", async (durationUs) => {
  const timeline = sampleTimeline(durationUs, 2);
  if (!durationUs) timeline.document.tracks![0].clips = [];
  await mount(timeline);
  expect(latest.durationUs).toBe(durationUs);
  expect(latest.playheadUs).toBe(durationUs);
  for (const render of committed) {
    expect(render.timeUs).toBeLessThanOrEqual(durationUs);
    expect(Number(new URL(render.url).searchParams.get("timeUs"))).toBeLessThanOrEqual(durationUs);
  }
  await act(async () => latest.setPlayheadUs(1_000_000));
  expect(latest.playheadUs).toBe(durationUs);
});
