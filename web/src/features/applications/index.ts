import { Film } from "lucide-react";
import type { components } from "@generated/api";

export const VIDEO_EDITOR_DEFINITION = {
  id: "video-editor",
  serviceId: "video" satisfies components["schemas"]["ServiceId"],
  name: "视频剪辑工坊",
  description: "确定性多轨剪辑、精确停帧与原生 FFmpeg 成片。",
  category: "visual",
  capabilities: ["视频", "多轨剪辑", "字幕", "确定性导出"],
  path: "/apps/video-editor",
  icon: Film,
  brandImage: "/brand/video-editor-mark.png",
} as const;

export type ApplicationDefinition = typeof VIDEO_EDITOR_DEFINITION;

// Conversation groups only display a workshop name and its local mark.
function workshop(id: string, name: string) {
  return { id, name, brandImage: `/brand/${id}-mark.png` };
}

export const APPLICATION_DEFINITIONS = [
  workshop("presentation-workshop", "演示工坊"),
  workshop("thought-workshop", "思绪工坊"),
  workshop("interview-assistant", "面试助手"),
  workshop("visual-workshop", "视觉创作工坊"),
  workshop("galgame-workshop", "Galgame 工坊"),
  VIDEO_EDITOR_DEFINITION,
  workshop("motion-compositor", "特效制作工坊"),
  workshop("audio-annotation", "录音标注工坊"),
  workshop("director-desk", "导演台"),
  workshop("spreadsheet-workshop", "表格工坊"),
] as const;
