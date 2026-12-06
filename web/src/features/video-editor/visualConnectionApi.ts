import {fetchApiJson} from "@platform/api/client";
import type {components} from "@generated/video-connections";

export const visualTargetQueryKey = ["video-editor", "visual-targets"] as const;
export const getVisualTargets = () => fetchApiJson<components["schemas"]["VisualTargets"]>("/v1/video-editor/visual-targets");
export async function connectVisual(raw: string) {
  const receipt: components["schemas"]["VisualConnectionReceipt"] = JSON.parse(raw);
  return fetchApiJson<components["schemas"]["Connected"]>("/v1/video-editor/visual-connection", {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(receipt)});
}

export const reconcileSegmentTask=(project: string,task:string)=>fetchApiJson<import("./types").VideoEditorTask>(`/v1/video-editor/projects/${encodeURIComponent(project)}/segment-exports/${encodeURIComponent(task)}/reconcile`,{method:"POST"});
