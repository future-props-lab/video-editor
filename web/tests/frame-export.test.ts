// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import {
  captureVideoFrame,
  encodeFrameSnapshot,
  buildFrameFileName,
} from "@fpl/frame-export";

function media() {
  const video = document.createElement("video");
  Object.defineProperties(video, {
    pause: { value: vi.fn() },
    readyState: { value: 2 },
    videoWidth: { value: 40 },
    videoHeight: { value: 20 },
  });
  return video;
}
const snapshot = {
  width: 40,
  height: 20,
  capturedAt: 1.2,
  blob: new Blob(["png"], { type: "image/png" }),
};
function canvasMock() {
  const drawImage = vi.fn();
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
    drawImage,
  } as unknown as CanvasRenderingContext2D);
  let canvas: HTMLCanvasElement;
  let complete: BlobCallback;
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(function (
    this: HTMLCanvasElement,
    callback,
  ) {
    canvas = this;
    complete = callback;
  });
  return {
    drawImage,
    finish: (blob: Blob | null) => complete(blob),
    size: () => [canvas.width, canvas.height],
  };
}
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("does not pause the owner's video after the request was cancelled", async () => {
  const video = media();
  await expect(
    captureVideoFrame(video, 0, AbortSignal.abort()),
  ).rejects.toMatchObject({ name: "AbortError" });
  expect(video.pause).not.toHaveBeenCalled();
});
it("drops late canvas output after cancellation and releases the pixel buffer", async () => {
  const controller = new AbortController();
  const canvas = canvasMock();
  const capture = captureVideoFrame(media(), 0, controller.signal);
  controller.abort();
  canvas.finish(snapshot.blob);
  await expect(capture).rejects.toMatchObject({ name: "AbortError" });
  expect(canvas.size()).toEqual([0, 0]);
});
it.each(["timeout", "emptied", "wrong position", "error", "abort"])(
  "does not encode on seek %s and removes listeners",
  async (reason) => {
    vi.useFakeTimers();
    const video = media();
    const controller = new AbortController();
    const remove = vi.spyOn(video, "removeEventListener");
    const canvas = canvasMock();
    const failure = vi.fn();
    const capture = captureVideoFrame(video, 2, controller.signal).catch(
      failure,
    );
    if (reason === "timeout") await vi.advanceTimersByTimeAsync(16000);
    else if (reason === "abort") controller.abort();
    else if (reason === "wrong position") {
      video.currentTime = 3;
      video.dispatchEvent(new Event("seeked"));
    } else video.dispatchEvent(new Event(reason));
    await vi.advanceTimersByTimeAsync(0);
    expect(failure).toHaveBeenCalledOnce();
    await capture;
    for (const event of ["seeked", "error", "emptied"])
      expect(remove).toHaveBeenCalledWith(event, expect.any(Function));
    expect(canvas.drawImage).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  },
);
it("closes a late bitmap without drawing it after cancellation", async () => {
  let ready!: (bitmap: ImageBitmap) => void;
  const close = vi.fn();
  vi.stubGlobal(
    "createImageBitmap",
    () =>
      new Promise<ImageBitmap>((resolve) => {
        ready = resolve;
      }),
  );
  const canvas = canvasMock();
  const controller = new AbortController();
  const failed = vi.fn();
  const encoding = encodeFrameSnapshot(
    snapshot,
    "jpeg",
    90,
    controller.signal,
  ).catch(failed);
  controller.abort();
  ready({ close } as ImageBitmap);
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(close).toHaveBeenCalledOnce();
  expect(canvas.drawImage).not.toHaveBeenCalled();
  expect(failed).toHaveBeenCalledWith(
    expect.objectContaining({ name: "AbortError" }),
  );
  await encoding;
});
it("releases the fallback image URL if image loading is cancelled", async () => {
  vi.stubGlobal("createImageBitmap", undefined);
  URL.createObjectURL = vi.fn(() => "blob:fallback");
  URL.revokeObjectURL = vi.fn();
  const controller = new AbortController();
  const failed = vi.fn();
  const encoding = encodeFrameSnapshot(
    snapshot,
    "jpeg",
    90,
    controller.signal,
  ).catch(failed);
  controller.abort();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:fallback");
  await encoding;
  expect(failed).toHaveBeenCalledWith(
    expect.objectContaining({ name: "AbortError" }),
  );
});
it("preserves millisecond rounding, filename sanitation and PNG passthrough", async () => {
  expect(buildFrameFileName("x:y/z", "jpeg", 59.9996, true)).toBe(
    "x-y-z_00-01-00-000.jpg",
  );
  expect(await encodeFrameSnapshot(snapshot, "png", 92)).toBe(snapshot.blob);
});
it("discards a replaced source during encoding and always clears canvas pixels", async () => {
  const canvas = canvasMock();
  const video = media();
  const capture = captureVideoFrame(video);
  video.src = "blob:replacement";
  canvas.finish(snapshot.blob);
  await expect(capture).rejects.toThrow("变化");
  expect(canvas.size()).toEqual([0, 0]);
});
it.each([null, new Blob(["jpeg"], { type: "image/jpeg" })])(
  "rejects missing or substituted PNG output and clears the canvas",
  async (blob) => {
    const canvas = canvasMock();
    const capture = captureVideoFrame(media());
    canvas.finish(blob);
    await expect(capture).rejects.toThrow("图片格式");
    expect(canvas.size()).toEqual([0, 0]);
  },
);
