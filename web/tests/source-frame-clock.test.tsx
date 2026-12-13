// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { VideoEditorSourceMonitor } from "@features/video-editor/VideoEditorSourceMonitor";
import type { VideoEditorAsset } from "@features/video-editor/types";
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
it.each([5_012_345, 5_020_000, 1000])("source range reaches exact %ius end and retains its right endpoint", (durationUs) => {
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container);
  const pause = vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  try {
    act(() => root.render(<VideoEditorSourceMonitor asset={{ id: "source", mediaKind: "audio", displayName: "source", probe: { durationUs } } as unknown as VideoEditorAsset} fps={30} canvasWidth={640} canvasHeight={480} showCanvasGuides={false} onToggleCanvasGuides={() => {}} onExitSource={() => {}} />));
    const range = container.querySelector<HTMLInputElement>('[aria-label="素材播放位置"]')!;
    act(() => {
      range.value = range.max;
      range.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(range.value).toBe(range.max);
    expect(container.textContent).toContain(`00:${(durationUs / 1_000_000).toFixed(3).padStart(6, "0")}`);
    // Existing media seek tolerance is 10ms; a 1ms source still updates the UI clock.
    if (durationUs > 10_000) expect(container.querySelector("audio")!.currentTime).toBe(durationUs / 1_000_000);
  } finally {
    act(() => root.unmount());
    pause.mockRestore();
    container.remove();
  }
});
it("source next-frame buttons use the alternating 60fps boundaries", () => {
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container);
  const pause = vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  try {
    act(() => root.render(<VideoEditorSourceMonitor asset={{ id: "source", mediaKind: "audio", displayName: "source", probe: { durationUs: 5_000_000 } } as unknown as VideoEditorAsset} fps={60} canvasWidth={640} canvasHeight={480} showCanvasGuides={false} onToggleCanvasGuides={() => {}} onExitSource={() => {}} />));
    const next = container.querySelector<HTMLButtonElement>('[aria-label="下一帧"]')!;
    act(() => next.click());
    expect(container.querySelector("audio")!.currentTime).toBe(0.016667);
    act(() => next.click());
    expect(container.querySelector("audio")!.currentTime).toBe(0.033333);
  } finally {
    act(() => root.unmount());
    pause.mockRestore();
    container.remove();
  }
});
