import type { ProjectCreation } from "@fpl/project-library/management";
import { createVideoEditorProject, getVideoEditorProject } from "./api";
import type { VideoEditorProject } from "./types";

export const videoProjectCreation: ProjectCreation<VideoEditorProject> = {
  prepare: (_, operationId) => () =>
    createVideoEditorProject("未命名剪辑", operationId),
  reload: (id) => getVideoEditorProject(id),
};
