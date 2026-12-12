// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, it, vi, expect } from "vitest";
import { FrameExportDialog } from "@shared/ui/FrameExportDialog";

vi.mock("@shared/ui/LoadingScene", () => ({ LoadingScene: () => null }));
vi.mock("@shared/ui/ResponsiveImage", () => ({
  ResponsiveImage: ({ src, alt }: { src: string; alt: string }) => (
    <img src={src} alt={alt} />
  ),
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root | undefined;
const onSave = vi.fn(async (_file: File) => {});
const onClose = vi.fn();
const download = vi.fn();
const frame = (capturedAt: number) => ({
  capturedAt,
  width: 80,
  height: 60,
  blob: new Blob(["png"], { type: "image/png" }),
});
const saveButton = () =>
  document.querySelector<HTMLButtonElement>(
    ".frame-export-dialog footer .primary",
  )!;
const slider = () =>
  document.querySelector<HTMLInputElement>(".frame-export-scrubber input")!;
const preview = () =>
  document.querySelector<HTMLImageElement>(".frame-export-preview img");
function unmount() {
  act(() => root?.unmount());
  root = undefined;
}
beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  root = createRoot(document.body.appendChild(document.createElement("div")));
  URL.createObjectURL = vi.fn(
    (blob: Blob | MediaSource) => "blob:" + (blob as Blob).size,
  );
  URL.revokeObjectURL = vi.fn();
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(download);
});
afterEach(() => {
  unmount();
  document.body.replaceChildren();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.clearAllMocks();
});
async function render(
  loadSnapshot: (
    time: number,
    signal: AbortSignal,
  ) => Promise<ReturnType<typeof frame>> = async (time) => frame(time),
) {
  await act(async () =>
    root!.render(
      <FrameExportDialog
        baseName="clip"
        destination="素材"
        initialTime={1}
        maxTime={5}
        step={0.001}
        loadSnapshot={loadSnapshot}
        onSave={onSave}
        onClose={onClose}
      />,
    ),
  );
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
}
it("never downloads or closes a different page after an in-flight save resolves", async () => {
  let release!: () => void;
  onSave.mockImplementationOnce(
    () =>
      new Promise<void>((resolve) => {
        release = resolve;
      }),
  );
  await render();
  await act(async () => saveButton().click());
  expect(onSave).toHaveBeenCalledOnce();
  unmount();
  await act(async () => release());
  expect(download).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(URL.revokeObjectURL).toHaveBeenCalledOnce();
});
it("prevents exporting stale data when refreshing the same frame fails", async () => {
  const loader = vi.fn(async (time: number) => frame(time));
  await render(loader);
  loader.mockRejectedValueOnce(new Error("无读取权限"));
  await act(async () => {
    slider().dispatchEvent(new Event("pointerup", { bubbles: true }));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(document.querySelector('[role="alert"]')?.textContent).toContain(
    "无读取权限",
  );
  expect(saveButton().disabled).toBe(true);
});
it("does not automatically retry uncertain writes or download a failed save", async () => {
  onSave.mockRejectedValueOnce(new Error("请先核对保存结果"));
  await render();
  await act(async () => saveButton().click());
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2000);
  });
  expect(document.querySelector('[role="alert"]')?.textContent).toContain(
    "请先核对",
  );
  expect(onSave).toHaveBeenCalledOnce();
  expect(download).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
});
it("ignores an obsolete response even when the host does not observe cancellation", async () => {
  let late!: (value: ReturnType<typeof frame>) => void;
  const first = new Promise<ReturnType<typeof frame>>((resolve) => {
    late = resolve;
  });
  const load = vi
    .fn(async (time: number, _signal: AbortSignal) => frame(time))
    .mockReturnValueOnce(first);
  await render(load);
  const signal = load.mock.calls[0][1];
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(slider(), "2");
    slider().dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(signal.aborted).toBe(true);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(180);
  });
  expect(load).toHaveBeenCalledTimes(2);
  await act(async () => late(frame(1)));
  expect(preview()).not.toBeNull();
  expect(URL.createObjectURL).toHaveBeenCalledOnce();
  expect(
    document.querySelector(".frame-export-preview-details")?.textContent,
  ).toContain("00:00:02.000");
  await act(async () => {
    saveButton().click();
    saveButton().click();
  });
  expect(onSave).toHaveBeenCalledOnce();
  expect(onSave.mock.calls[0][0].name).toBe("clip_00-00-02-000.png");
  expect(download).toHaveBeenCalledOnce();
});
it("releases the download URL and detached link even if the browser refuses the click", async () => {
  download.mockImplementationOnce(() => {
    throw new Error("无法下载");
  });
  await render();
  await act(async () => saveButton().click());
  expect(onSave).toHaveBeenCalledOnce();
  expect(document.querySelector('[role="alert"]')?.textContent).toContain(
    "无法下载",
  );
  expect(URL.revokeObjectURL).toHaveBeenCalledOnce();
  expect(document.querySelector("a[download]")).toBeNull();
  expect(saveButton().textContent).toContain("重新下载");
  expect(slider().disabled).toBe(true);
  await act(async () => saveButton().click());
  expect(download).toHaveBeenCalledTimes(2);
  expect(onSave).toHaveBeenCalledOnce();
  expect(onClose).toHaveBeenCalledOnce();
  unmount();
  expect(URL.revokeObjectURL).toHaveBeenCalledTimes(3);
});
