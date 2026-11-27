import {
  browserFile,
  browserJson,
  createFileBrowserAdapter,
  referencedBrowserFiles,
  type FileBrowserItem,
  type FileBrowserPage,
} from "@fpl/core-ui/files";
import { requestApi } from "@platform/api/client";
type Row = Record<string, unknown>;
const read = <T>(path: string, signal?: AbortSignal) =>
  browserJson<T>(requestApi, path, { signal });
const write = (
  path: string,
  method: string,
  body?: unknown,
  signal?: AbortSignal,
) =>
  browserJson(requestApi, path, {
    method,
    signal,
    ...(body
      ? {
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }
      : {}),
  });
const projects = async (signal?: AbortSignal) =>
  (
    await read<{ items: Array<{ id: string; title?: string; name?: string }> }>(
      "/v1/app/file-projects",
      signal,
    )
  ).items.map((p) => ({ id: p.id, title: p.title || p.name || p.id }));
export const fileBrowser = createFileBrowserAdapter({
  id: "video-editor",
  request: requestApi,
  projects,
  projectFiles: {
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
    async upload(projectId, file, signal) {
      const body = new FormData();
      body.set("upload", file);
      if (!/^(image|video|audio)\//.test(file.type)) {
        const stored = await browserJson<Row>(requestApi, "/v1/files", {
          method: "POST",
          body,
          signal,
        });
        signal.throwIfAborted();
        return write(
          "/v1/app/project-files",
          "POST",
          {
            project_id: projectId,
            source: "application",
            source_id: stored.id,
          },
          signal,
        );
      }
      return browserJson(
        requestApi,
        `/v1/video-editor/projects/${encodeURIComponent(projectId)}/assets`,
        { method: "POST", body, signal },
      );
    },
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
  },
});
