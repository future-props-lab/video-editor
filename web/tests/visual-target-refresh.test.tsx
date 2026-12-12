// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { visualTargetQueryKey } from "../src/features/video-editor/visualConnectionApi";
import { useVisualTargetRefresh } from "../src/features/video-editor/useVisualTargetRefresh";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("invalidates the editor target list once per batch of newly published handoffs", () => {
  const client = new QueryClient();
  client.setQueryData(visualTargetQueryKey, []);
  const invalidate = vi.spyOn(client, "invalidateQueries");
  const root = createRoot(document.createElement("div"));
  type Tasks = Parameters<typeof useVisualTargetRefresh>[0];
  function Observer({ tasks }: { tasks: Tasks }) {
    useVisualTargetRefresh(tasks);
    return null;
  }
  const update = (tasks: Tasks) => act(() => {
    root.render(<StrictMode><QueryClientProvider client={client}>
      <Observer tasks={tasks} />
    </QueryClientProvider></StrictMode>);
  });
  const done = {
    id: "a", kind: "segment_export", status: "completed",
    resultDetail: { targetProjectId: "canvas" },
  } as const;
  try {
    update([{ ...done, status: "running" }, { ...done, status: "cancelled" },
      { ...done, status: "failed" }, { ...done, resultDetail: {} }, { ...done, kind: "render" }]);
    expect(invalidate).not.toHaveBeenCalled();
    update([done]);
    expect(client.getQueryState(visualTargetQueryKey)?.isInvalidated).toBe(true);
    update([{ ...done }]);
    expect(invalidate).toHaveBeenCalledTimes(1);
    update([done, { ...done, id: "b" }, { ...done, id: "c" }]);
    expect(invalidate).toHaveBeenCalledTimes(2);
  } finally {
    act(() => root.unmount());
    client.clear();
  }
});
