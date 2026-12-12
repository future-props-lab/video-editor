// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, it, expect, vi } from "vitest";
import { VideoEditorPreview } from "@features/video-editor/VideoEditorPreview";
import type { VideoEditorTimeline } from "@features/video-editor/types";

const host = vi.hoisted(() => ({
  writable: true,
  fetch: vi.fn(
    (_url: string, _options: { signal: AbortSignal }) =>
      new Promise<Blob>(() => {}),
  ),
}));
vi.mock("@platform/auth/AccountAccess", () => ({
  useAccountPermission: () => host.writable,
}));
vi.mock("@platform/api/client", () => ({ fetchApiBlob: host.fetch }));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
afterEach(() => {
  host.writable = true;
  vi.clearAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

it.each(["project", "revision", "access"])(
  "releases the exact-frame request on a %s change but not a progress re-render",
  async (change) => {
    vi.useFakeTimers();
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    const root = createRoot(
      document.body.appendChild(document.createElement("div")),
    );
    const render = async (projectId: string, revision: number) => {
      const timeline = {
        revision,
        document: {
          tracks: [],
          settings: { fps: 25, width: 640, height: 480 },
        },
      } as unknown as VideoEditorTimeline;
      await act(async () =>
        root.render(
          <VideoEditorPreview
            projectId={projectId}
            timeline={timeline}
            assets={[]}
            playheadUs={0}
            playing={false}
            preciseFrame={false}
            setPlayheadUs={vi.fn()}
            setPlaying={vi.fn()}
            onPreciseFrameChange={vi.fn()}
          />,
        ),
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
    };
    try {
      await render("a", 7);
      act(() =>
        document
          .querySelector<HTMLButtonElement>('[aria-label="导出当前节目帧"]')!
          .click(),
      );
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(host.fetch).toHaveBeenCalledWith(
        expect.stringContaining(
          "/projects/a/preview/frame?revision=7&timeUs=0&width=640",
        ),
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      );
      const signal = host.fetch.mock.calls[0][1].signal;
      await render("a", 7);
      expect(host.fetch).toHaveBeenCalledOnce();
      expect(signal.aborted).toBe(false);
      host.writable = change !== "access";
      await render(
        change === "project" ? "b" : "a",
        change === "revision" ? 8 : 7,
      );
      expect(signal.aborted).toBe(true);
      expect(document.querySelector(".frame-export-dialog")).toBeNull();
      expect(host.fetch).toHaveBeenCalledOnce();
    } finally {
      act(() => root.unmount());
    }
  },
);
