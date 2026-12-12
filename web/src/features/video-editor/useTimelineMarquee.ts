import {
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from "react";

type Point = { clientX: number; clientY: number };
function bounds(start: Point, end: Point) {
  return {
    left: Math.min(start.clientX, end.clientX),
    top: Math.min(start.clientY, end.clientY),
    width: Math.abs(end.clientX - start.clientX),
    height: Math.abs(end.clientY - start.clientY),
  };
}

/** The empty canvas owns a single pointer until the box is committed or cancelled. */
export function useTimelineMarquee(
  projectId: string,
  selectClip: (id?: string, additive?: boolean) => void,
) {
  const active = useRef<AbortController | null>(null);
  const [selectionBox, setSelectionBox] = useState<ReturnType<typeof bounds>>();
  useLayoutEffect(() => {
    setSelectionBox(undefined);
    return () => {
      active.current?.abort();
      active.current = null;
    };
  }, [projectId]);

  const startMarquee = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (
      active.current ||
      event.button !== 0 ||
      (event.target as Element).closest(".ve-clip")
    )
      return;
    const { currentTarget: canvas, pointerId, clientX, clientY } = event;
    const start = { clientX, clientY };
    const controller = new AbortController();
    active.current = controller;
    const { signal } = controller;
    const cancel = () => {
      controller.abort();
      active.current = null;
      setSelectionBox(undefined);
    };
    window.addEventListener(
      "pointermove",
      (move) => {
        if (move.pointerId === pointerId) setSelectionBox(bounds(start, move));
      },
      { signal },
    );
    window.addEventListener(
      "pointercancel",
      (pointer) => {
        if (pointer.pointerId === pointerId) cancel();
      },
      { signal },
    );
    window.addEventListener("blur", cancel, { signal });
    window.addEventListener(
      "keydown",
      (key) => {
        if (key.key === "Escape") cancel();
      },
      { signal },
    );
    window.addEventListener(
      "pointerup",
      (up) => {
        if (up.pointerId !== pointerId) return;
        cancel();
        const { left, top, width, height } = bounds(start, up);
        if (width <= 4 && height <= 4) return;
        const ids = [
          ...canvas.querySelectorAll<HTMLElement>(".ve-clip[data-clip-id]"),
        ]
          .filter((node) => {
            const rect = node.getBoundingClientRect();
            return (
              rect.right > left &&
              rect.left < left + width &&
              rect.bottom > top &&
              rect.top < top + height
            );
          })
          .map((node) => node.dataset.clipId!)
          .filter(Boolean);
        selectClip(ids[0], false);
        for (const id of ids.slice(1)) selectClip(id, true);
      },
      { signal },
    );
  };
  return { startMarquee, selectionBox };
}
