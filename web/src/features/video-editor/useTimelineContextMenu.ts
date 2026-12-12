import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
} from "react";
import type { VideoEditorClip, VideoEditorTimelineTransition } from "./types";

type Seam = {
  kind: "seam";
  fromClipId: string;
  toClipId: string;
  transitionId?: string;
};
type Target = { kind: "clip"; clipId: string } | Seam;
type Session = {
  projectId: string;
  target: Target;
  opener: HTMLElement;
  left: number;
  top: number;
};
export type TimelineContextMenuState =
  { kind: "clip"; clip: VideoEditorClip } | Seam;

function resolveTarget(
  target: Target,
  clips: ReadonlyMap<string, VideoEditorClip>,
  transitions: VideoEditorTimelineTransition[],
): TimelineContextMenuState | undefined {
  if (target.kind === "clip") {
    const clip = clips.get(target.clipId);
    return clip && { kind: "clip", clip };
  }
  if (
    !target.transitionId ||
    transitions.some(
      (t) =>
        t.id === target.transitionId &&
        t.fromClipId === target.fromClipId &&
        t.toClipId === target.toClipId,
    )
  )
    return target;
}

function navigate(event: KeyboardEvent, menu: HTMLElement, close: () => void) {
  // The editor uses Space, Home, End and arrows to drive playback.
  event.stopPropagation();
  if (event.defaultPrevented || event.isComposing) return;
  if (event.key === "Escape" || event.key === "Tab") {
    if (event.key === "Escape") event.preventDefault();
    close();
    return;
  }
  const items = [...menu.querySelectorAll<HTMLButtonElement>("button:enabled")];
  const index = items.findIndex((item) => item === document.activeElement);
  const last = items.length - 1;
  const next = {
    ArrowDown: index < last ? index + 1 : 0,
    ArrowUp: index > 0 ? index - 1 : last,
    Home: 0,
    End: last,
  }[event.key];
  if (next === undefined) return;
  event.preventDefault();
  items[next]?.focus();
}

export function useTimelineContextMenu(
  projectId: string,
  clips: ReadonlyMap<string, VideoEditorClip>,
  transitions: VideoEditorTimelineTransition[],
  onOpen: (target: Target) => void,
) {
  const [session, setSession] = useState<Session>();
  const contextMenuRef = useRef<HTMLDivElement>(null);
  const contextMenu =
    session?.projectId === projectId
      ? resolveTarget(session.target, clips, transitions)
      : undefined;
  const closeMenu = useCallback(() => setSession(undefined), []);

  // The timeline already decides which seam buttons exist. A cut can vanish
  // even while both neighboring clips still exist.
  useLayoutEffect(() => {
    if (session && (!contextMenu || !session.opener.isConnected)) closeMenu();
  });

  useLayoutEffect(() => {
    const menu = contextMenuRef.current;
    if (!session || !menu || !session.opener.isConnected) return;
    const place = () => {
      const { width, height } = menu.getBoundingClientRect();
      menu.style.left =
        Math.max(8, Math.min(session.left, window.innerWidth - width - 8)) +
        "px";
      menu.style.top =
        Math.max(8, Math.min(session.top, window.innerHeight - height - 8)) +
        "px";
    };
    place();
    const resize =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(place);
    resize?.observe(menu);
    menu
      .querySelector<HTMLButtonElement>("button:enabled")
      ?.focus({ preventScroll: true });
    const outside = (event: Event) => {
      if (!event.composedPath().includes(menu)) closeMenu();
    };
    const controller = new AbortController();
    const { signal } = controller;
    window.addEventListener("pointerdown", outside, { capture: true, signal });
    document.addEventListener("focusin", outside, { signal });
    window.addEventListener("blur", closeMenu, { signal });
    window.addEventListener("resize", place, { signal });
    menu.addEventListener(
      "keydown",
      (event) =>
        navigate(event, menu, () => {
          closeMenu();
          session.opener.focus({ preventScroll: true });
        }),
      { signal },
    );
    return () => {
      controller.abort();
      resize?.disconnect();
    };
  }, [session, closeMenu]);

  const menuTrigger = (target: Target) => {
    const open = (
      event: ReactMouseEvent<HTMLElement> | ReactKeyboardEvent<HTMLElement>,
    ) => {
      event.preventDefault();
      event.stopPropagation();
      const opener =
        (event.target as Element).closest("button") ??
        event.currentTarget.querySelector<HTMLElement>(".ve-clip-body") ??
        event.currentTarget;
      const point =
        "clientX" in event
          ? { left: event.clientX, bottom: event.clientY }
          : opener.getBoundingClientRect();
      onOpen(target);
      setSession({
        projectId,
        target,
        opener,
        left: point.left,
        top: point.bottom,
      });
    };
    return {
      onContextMenu: open,
      onKeyDown: (event: ReactKeyboardEvent<HTMLElement>) => {
        if (
          event.key === "ContextMenu" ||
          (event.shiftKey && event.key === "F10")
        )
          open(event);
      },
    };
  };
  return { contextMenu, contextMenuRef, closeMenu, menuTrigger };
}
