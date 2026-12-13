// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { VideoEditorInspector } from "@features/video-editor/VideoEditorInspector";
import { transitionLabel } from "@features/video-editor/transitionCatalog";
import type { VideoEditorClip } from "@features/video-editor/types";
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root;
const commit = vi.fn(async (..._args: unknown[]) => {});
const openLibrary = vi.fn();
const clip = (
  kind: VideoEditorClip["kind"],
  extra: Partial<VideoEditorClip> = {},
) =>
  ({
    id: "one",
    trackId: "track",
    name: "sample",
    kind,
    timelineStartUs: 0,
    durationUs: 20_000_000,
    ...extra,
  }) as VideoEditorClip;
function render(
  value?: VideoEditorClip,
  extra: Partial<ComponentProps<typeof VideoEditorInspector>> = {},
) {
  act(() =>
    root.render(
      <VideoEditorInspector
        clip={value}
        playheadUs={0}
        commit={commit}
        onOpenClipEdgeTransition={openLibrary}
        {...extra}
      />,
    ),
  );
}
const cards = () =>
  Array.from(document.querySelectorAll<HTMLElement>(".ve-transition-card"));
const toggle = (edge = 0) =>
  cards()[edge].querySelector<HTMLButtonElement>(
    ".ve-transition-card-header button",
  )!;
const input = (edge = 0) =>
  cards()[edge].querySelector<HTMLInputElement>("input")!;
function change(value: string, edge = 0) {
  const element = input(edge);
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(element, value);
    element.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
const blur = (edge = 0) =>
  act(() =>
    input(edge).dispatchEvent(new FocusEvent("focusout", { bubbles: true })),
  );
const set = (
  edge: "in" | "out",
  transition?: VideoEditorClip["transitionIn"],
) => ({
  type: "setTransition",
  clipId: "one",
  edge,
  ...(transition ? { transition } : {}),
});
beforeEach(() => {
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  document.body.replaceChildren();
  vi.clearAllMocks();
});
it.each(["audio", "video", "image"] as const)(
  "preserves %s edge defaults and exact redo/undo removal shape",
  (kind) => {
    render(clip(kind));
    expect(cards()).toHaveLength(2);
    expect(
      document.querySelector(".ve-transition-grid")!.previousElementSibling!
        .textContent,
    ).toContain(kind === "audio" ? "音频转场" : "转场");
    expect(input().value).toBe("0.500");
    change("12");
    expect(input().value).toBe("10.000");
    blur();
    expect(commit).not.toHaveBeenCalled();
    act(() => toggle().click());
    const transition = {
      kind: kind === "audio" ? "audio-crossfade" : "crossfade",
      durationUs: 10_000_000,
      direction: "left",
      easing: "linear",
    } as NonNullable<VideoEditorClip["transitionIn"]>;
    expect(commit).toHaveBeenLastCalledWith(
      [set("in", transition)],
      [set("in")],
    );
    render(clip(kind, { transitionOut: transition }));
    expect(toggle(1).textContent).toBe(kind === "audio" ? "关闭" : "取消");
    expect(cards()[1].querySelector("small")!.textContent).toBe(
      kind === "audio" ? "音频淡化" : transitionLabel("crossfade"),
    );
    act(() => toggle(1).click());
    expect(commit).toHaveBeenLastCalledWith(
      [set("out")],
      [set("out", transition)],
    );
    expect((commit.mock.calls.at(-1)![0] as object[])[0]).not.toHaveProperty(
      "transition",
    );
  },
);
it.each(["audio", "video", "image"] as const)(
  "preserves %s active duration fields and inverse updates",
  (kind) => {
    const transition = {
      kind: "slide",
      durationUs: 300_000,
      direction: "right",
      easing: "ease-in",
      customStrength: 0.7,
    } as unknown as NonNullable<VideoEditorClip["transitionIn"]>;
    render(clip(kind, { transitionOut: transition, durationUs: 800_000 }));
    change("2", 1);
    expect(input(1).value).toBe("0.800");
    blur(1);
    expect(commit).toHaveBeenLastCalledWith(
      [set("out", { ...transition, durationUs: 800_000 })],
      [set("out", transition)],
    );
    expect(input().value).toBe("0.500");
  },
);
it("keeps visual effect library separate from audio and passes selected edge", () => {
  render(clip("audio"));
  expect(document.querySelectorAll(".ve-transition-card-link")).toHaveLength(0);
  for (const kind of ["video", "image"] as const) {
    render(clip(kind));
    const links = document.querySelectorAll<HTMLButtonElement>(
      ".ve-transition-card-link",
    );
    expect(links).toHaveLength(2);
    act(() => links[1].click());
    expect(openLibrary).toHaveBeenLastCalledWith("one", "out");
  }
  render(clip("image"), { onOpenClipEdgeTransition: undefined });
  expect(document.querySelectorAll(".ve-transition-card-link")).toHaveLength(0);
});
it.each(["audio", "video", "image"] as const)(
  "locks %s controls through original fieldset and explicit attributes",
  (kind) => {
    render(clip(kind), { disabled: true });
    expect(toggle().matches(":disabled")).toBe(true);
    expect(input().matches(":disabled")).toBe(true);
    expect(toggle().hasAttribute("disabled")).toBe(kind !== "audio");
    expect(input().hasAttribute("disabled")).toBe(kind !== "audio");
    act(() => toggle().click());
    expect(commit).not.toHaveBeenCalled();
  },
);
it("resets drafts on selection or duration changes and hides unsupported kinds", () => {
  render(clip("audio"));
  change("0.8");
  render(clip("image", { id: "two", durationUs: 200_000 }));
  expect(input().value).toBe("0.200");
  render(clip("image", { id: "two", durationUs: 100_000 }));
  expect(input().value).toBe("0.100");
  render(clip("color"));
  expect(cards()).toHaveLength(0);
  render();
  expect(cards()).toHaveLength(0);
});
it("keeps the existing display/enable cap separate from blur's clip-length clamp", () => {
  const transition = {
    kind: "crossfade",
    durationUs: 12_000_000,
    direction: "left",
    easing: "linear",
  } as NonNullable<VideoEditorClip["transitionIn"]>;
  render(clip("video", { transitionIn: transition }));
  expect(input().value).toBe("10.000");
  // Blur validates the submitted field against clip length; it does not apply
  // the separate ten-second display/enable cap or discard transition settings.
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!.call(input(), "15");
    input().dispatchEvent(new FocusEvent("focusout", { bubbles: true }));
  });
  expect(commit).toHaveBeenLastCalledWith(
    [set("in", { ...transition, durationUs: 15_000_000 })],
    [set("in", transition)],
  );
  expect(input().value).toBe("10.000");
});
