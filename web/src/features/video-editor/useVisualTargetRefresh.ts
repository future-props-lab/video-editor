import { useEffect, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { VideoEditorTask } from "./types";
import { visualTargetQueryKey } from "./visualConnectionApi";

type Handoff = Pick<VideoEditorTask, "id" | "kind" | "status" | "resultDetail">;

/** A published handoff changes the editor's target list, including newly created canvases. */
export function useVisualTargetRefresh(tasks: readonly Handoff[] | undefined) {
  const client = useQueryClient();
  const seen = useRef(new Set<string>());
  useEffect(() => {
    if (!tasks) return;
    const completed = new Set<string>();
    for (const task of tasks) {
      const target = task.resultDetail?.targetProjectId;
      if (task.kind === "segment_export" && task.status === "completed" &&
          typeof target === "string" && target.length > 0) {
        completed.add(task.id);
      }
    }
    const changed = [...completed].some(id => !seen.current.has(id));
    seen.current = completed;
    if (changed) void client.invalidateQueries({ queryKey: visualTargetQueryKey });
  }, [client, tasks]);
}
