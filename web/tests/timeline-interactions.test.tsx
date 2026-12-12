// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { VideoEditorTimeline } from "@features/video-editor/VideoEditorTimeline";
import type {
  VideoEditorClip,
  VideoEditorTimeline as Timeline,
  VideoEditorTimelineTransition,
} from "@features/video-editor/types";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root;
const selectClip = vi.fn();
const selectTransition = vi.fn();
const commit = vi.fn(async () => {});
const clip = (id: string, start = 0) =>
  ({
    id,
    trackId: "track",
    name: id,
    kind: "video",
    timelineStartUs: start,
    durationUs: 1_000_000,
  }) as VideoEditorClip;
const a = clip("a");
const b = clip("b", 1_000_000);
const seam = {
  id: "ab",
  placement: "between",
  fromClipId: "a",
  toClipId: "b",
  durationUs: 200_000,
  kind: "crossfade",
} as VideoEditorTimelineTransition;

function render(
  clips = [a, b],
  transitions: VideoEditorTimelineTransition[] = [],
  projectId = "one",
) {
  const timeline = {
    projectId,
    document: { tracks: [{ id: "track", kind: "visual", clips }], transitions },
  } as Timeline;
  act(() => {
    root.render(
      <StrictMode>
        <VideoEditorTimeline
          timeline={timeline}
          assets={[]}
          playheadUs={0}
          setPlayheadUs={vi.fn()}
          zoom={100}
          scrollLeft={0}
          onScrollLeftChange={vi.fn()}
          selectedClipIds={["a", "b"]}
          selectClip={selectClip}
          selectTransition={selectTransition}
          commit={commit}
          onDropAsset={vi.fn()}
        />
      </StrictMode>,
    );
  });
}

const get = (selector: string) =>
  document.querySelector<HTMLElement>(selector)!;
const menu = () => document.querySelector('[role="menu"]');
const first = () => get(".ve-clip-body");
function pointer(target: EventTarget, type: string, x = 0, id = 1) {
  const event = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX: x,
    clientY: x,
    button: type === "contextmenu" ? 2 : 0,
  });
  Object.defineProperty(event, "pointerId", { value: id });
  act(() => {
    target.dispatchEvent(event);
  });
}
function key(target: EventTarget, key: string) {
  act(() => {
    target.dispatchEvent(
      new KeyboardEvent("keydown", {
        bubbles: true,
        cancelable: true,
        key,
        shiftKey: key === "F10",
      }),
    );
  });
}
beforeEach(() => {
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.clearAllMocks();
});

it("keeps the selected group and passes its full mute and undo operations to the queue", () => {
  render();
  pointer(first(), "contextmenu");
  expect(selectClip).not.toHaveBeenCalled();
  act(() => get('[role="menuitem"]').click());
  const changes = (muted: boolean) =>
    ["a", "b"].map((clipId) => ({
      type: "updateClip",
      clipId,
      patch: { muted },
    }));
  expect(commit).toHaveBeenCalledWith(changes(true), changes(false));
  expect(menu()).toBeNull();
});

it("resolves the current clip and drops the menu when the clip disappears", () => {
  render();
  pointer(first(), "contextmenu");
  render([{ ...a, muted: true }, b]);
  expect(get('[role="menuitem"]').textContent).toBe("取消静音");
  render([b]);
  expect(menu()).toBeNull();
  expect(commit).not.toHaveBeenCalled();
});

it.each(["delete", "switch"])(
  "prevents stale actions after a clip %s",
  (reason) => {
    render();
    pointer(first(), "contextmenu");
    if (reason === "delete") render([b]);
    else render([a, b], [], "two");
    act(() => get('[role="menuitem"]')?.click());
    expect(commit).not.toHaveBeenCalled();
    expect(menu()).toBeNull();
  },
);

it("rejects a transition id reused for a different pair", () => {
  const c = clip("c", 2_000_000);
  render([a, b, c], [seam]);
  pointer(get(".ve-timeline-transition"), "contextmenu");
  render([a, b, c], [{ ...seam, fromClipId: "b", toClipId: "c" }]);
  expect(menu()).toBeNull();
});

it("discards obsolete seam targets and uses the current transition for undo", () => {
  render();
  pointer(get(".ve-timeline-seam-hit"), "contextmenu");
  expect(selectTransition).toHaveBeenCalledWith(undefined, {
    fromClipId: "a",
    toClipId: "b",
  });
  render([a, b], [seam]);
  expect(menu()).toBeNull();
  pointer(get(".ve-timeline-transition"), "contextmenu");
  const latest = { ...seam, durationUs: 300_000 };
  render([a, b], [latest]);
  act(() => get('[role="menuitem"]:last-child').click());
  expect(commit).toHaveBeenCalledWith(
    [{ type: "removeTransition", transitionId: "ab" }],
    [{ type: "addTransition", transition: latest }],
  );
});

it("opens from the keyboard, skips disabled actions and restores focus on Escape", () => {
  render();
  const trigger = first();
  trigger.focus();
  key(trigger, "F10");
  const actions = () =>
    Array.from(
      document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:enabled'),
    );
  expect(actions().length).toBeGreaterThan(1);
  expect(document.activeElement).toBe(actions()[0]);
  key(document.activeElement!, "ArrowDown");
  expect(document.activeElement).toBe(actions()[1]);
  key(document.activeElement!, "End");
  expect(document.activeElement).toBe(actions().at(-1));
  key(document.activeElement!, "ArrowDown");
  expect(document.activeElement).toBe(actions()[0]);
  key(document.activeElement!, "Escape");
  expect(menu()).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

it("dismisses even when a pointerdown outside stops bubbling", () => {
  render();
  pointer(first(), "contextmenu");
  pointer(get(".ve-timeline-seam-hit"), "pointerdown");
  expect(menu()).toBeNull();
});

function startMarquee() {
  render();
  for (const item of document.querySelectorAll<HTMLElement>(".ve-clip")) {
    vi.spyOn(item, "getBoundingClientRect").mockReturnValue(
      new DOMRect(10, 10, 20, 20),
    );
  }
  pointer(get(".ve-track-canvas"), "pointerdown");
  pointer(window, "pointermove", 40);
  expect(get(".ve-selection-box")).toBeTruthy();
}
it("only completes the initiating pointer's marquee inside this timeline", () => {
  startMarquee();
  const foreign = document.body.appendChild(document.createElement("div"));
  foreign.className = "ve-clip";
  foreign.dataset.clipId = "elsewhere";
  vi.spyOn(foreign, "getBoundingClientRect").mockReturnValue(
    new DOMRect(10, 10, 20, 20),
  );
  pointer(window, "pointerup", 40, 2);
  expect(selectClip).not.toHaveBeenCalled();
  pointer(window, "pointerup", 40);
  expect(selectClip.mock.calls).toEqual([
    ["a", false],
    ["b", true],
  ]);
  expect(get(".ve-selection-box")).toBeNull();
});

it.each(["pointercancel", "blur", "Escape", "project", "unmount"])(
  "abandons a marquee on %s",
  (reason) => {
    startMarquee();
    if (reason === "project") render([a, b], [], "two");
    else if (reason === "unmount") act(() => root.render(null));
    else if (reason === "Escape") key(window, "Escape");
    else pointer(window, reason);
    pointer(window, "pointerup", 40);
    expect(selectClip).not.toHaveBeenCalled();
    expect(get(".ve-selection-box")).toBeNull();
  },
);
