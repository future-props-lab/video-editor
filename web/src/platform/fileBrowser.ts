import {
  browserFile,
  createFileBrowserAdapter,
  type FileBrowserPage,
  type FileBrowserItem,
} from "@fpl/core-ui/files";
import { requestApi } from "@platform/api/client";

type Row = Record<string, unknown>;
export const fileBrowser = createFileBrowserAdapter({
  id: "video-editor",
  request: requestApi,
  projectFiles: ({ read, write, upload }) => ({
    async browse(projectId, signal): Promise<FileBrowserPage> {
      const path = `/v1/video-editor/projects/${encodeURIComponent(projectId)}`;
      const [result, timeline] = await Promise.all([
        read<{ items: Row[] }>(path + "/assets", signal),
        read<{
          document: {
            assetOrganization?: {
              folders: Array<{ id: string; name: string; assetIds: string[] }>;
            };
          };
        }>(path + "/timeline", signal),
      ]);
      const folders = timeline.document.assetOrganization?.folders || [];
      const items: FileBrowserItem[] = folders.map((folder) => ({
        key: `project:${projectId}:folder:${folder.id}`,
        id: folder.id,
        name: folder.name,
        type: "folder",
        source: "project",
        projectId,
        mimeType: "",
        kind: "file",
        size: 0,
      }));
      items.push(
        ...result.items.map((row) => ({
          ...browserFile(row, "project", projectId),
          parentId:
            folders.find((folder) => folder.assetIds.includes(String(row.id)))
              ?.id || null,
          canMove: false,
        })),
      );
      return { items, breadcrumbs: [] };
    },
    upload: (projectId, file, signal) =>
      upload(
        `/v1/video-editor/projects/${encodeURIComponent(projectId)}/assets`,
        file,
        signal,
      ),
    rename: (item, name) =>
      write(
        `/v1/video-editor/projects/${encodeURIComponent(item.projectId!)}/assets/${encodeURIComponent(item.id)}`,
        "PATCH",
        { displayName: name, expectedRevision: item.revision },
      ),
    remove: (item) =>
      write(
        `/v1/video-editor/projects/${encodeURIComponent(item.projectId!)}/assets/${encodeURIComponent(item.id)}`,
        "DELETE",
      ),
  }),
});
