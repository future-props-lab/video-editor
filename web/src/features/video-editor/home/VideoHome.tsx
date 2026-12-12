import { useState } from "react";
import {
  ProjectCreateRecovery,
  useProjectHome,
} from "@fpl/project-library/management";
import { videoProjectCreation } from "../projectCreation";
import { WorkshopHomeFrame, type CoreHomeProps } from "@fpl/core-ui";
import { AccountAccessProvider } from "@platform/auth/AccountAccess";
import {
  ArrowRight,
  FolderOpen,
  Layers,
  Plus,
  Clapperboard,
} from "lucide-react";
import { listVideoEditorProjects } from "../api";
import { videoEditorQueryKeys } from "../queryKeys";
import { relativeTime } from "@shared/lib/date";
import { ProjectCoverPreview } from "@shared/ui/project-library/cards";
import hero from "./assets/hero.png";

function HomeContent({
  mascot,
  account,
  writable,
}: CoreHomeProps & { writable: boolean }) {
  const [error, setError] = useState("");
  const { projects, create } = useProjectHome({
    owner: account.id,
    enabled: writable,
    queryKey: videoEditorQueryKeys.projects,
    listProjects: (signal) => listVideoEditorProjects({ signal }),
    ...videoProjectCreation,
    onOpen: (id) =>
      window.location.assign(
        `/apps/video-editor/projects/${encodeURIComponent(id)}/editor`,
      ),
    onError: (error) =>
      setError(error instanceof Error ? error.message : "创建失败，请重试。"),
    onUnconfirmed: () => setError(""),
  });
  const recent = [...(projects.data?.items ?? [])]
    .sort(
      (a, b) =>
        b.updatedAt.localeCompare(a.updatedAt) || a.id.localeCompare(b.id),
    )
    .slice(0, 3);
  return (
    <>
      <WorkshopHomeFrame
        title="视频剪辑工坊"
        icon={<Clapperboard aria-hidden />}
        className="workshop-home-frame--video"
        links={
          <a href="/apps/video-editor/tasks">
            <Layers aria-hidden />
            渲染任务
          </a>
        }
        headline={
          <>
            把片刻，
            <br />
            剪成故事。
          </>
        }
        description="从第一段素材，到最后一帧光。"
        primaryAction={
          writable ? (
            <button
              className="workshop-home-frame__primary"
              onClick={() => {
                setError("");
                create.mutate();
              }}
              disabled={create.isPending || create.needsReview}
            >
              <Plus aria-hidden />
              {create.isPending ? "正在创建…" : "新建项目"}
            </button>
          ) : (
            <a
              className="workshop-home-frame__primary"
              href="/apps/video-editor"
            >
              <FolderOpen aria-hidden />
              浏览项目
            </a>
          )
        }
        secondaryAction={null}
        illustration={{ src: hero, alt: "视频剪辑工坊的创作场景插画" }}
        mascot={mascot}
      >
        <ProjectCreateRecovery create={create} />
        {error && (
          <p className="workshop-home-frame__notice" role="alert">
            {error}
          </p>
        )}
        <section
          className="workshop-home-frame__recent"
          aria-labelledby="home-recent-heading"
        >
          <div className="workshop-home-frame__section-heading">
            <h2 id="home-recent-heading">最近项目</h2>
            <a href="/apps/video-editor">
              全部项目
              <ArrowRight aria-hidden />
            </a>
          </div>
          {projects.isError && (
            <div className="workshop-home-frame__notice" role="alert">
              <span>暂时无法读取最近项目</span>
              <button onClick={() => void projects.refetch()}>重新加载</button>
            </div>
          )}
          {projects.isPending ? (
            <div
              className="workshop-home-frame__grid"
              aria-label="正在读取项目"
              aria-busy="true"
            >
              {[0, 1, 2].map((i) => (
                <div className="workshop-home-frame__skeleton" key={i} />
              ))}
            </div>
          ) : recent.length ? (
            <div className="workshop-home-frame__grid">
              {recent.map((project) => (
                <article
                  className="workshop-home-frame__project"
                  key={project.id}
                >
                  <button
                    className="workshop-home-frame__cover"
                    aria-label={`打开 ${project.title}`}
                    onClick={() =>
                      window.location.assign(
                        `/apps/video-editor/projects/${encodeURIComponent(project.id)}/editor`,
                      )
                    }
                  >
                    <ProjectCoverPreview
                      namespace="video"
                      projectId={project.id}
                      title={project.title}
                      preview={project.preview}
                    />
                  </button>
                  <div className="workshop-home-frame__project-copy">
                    <div>
                      <h3>
                        <a
                          href={`/apps/video-editor/projects/${encodeURIComponent(project.id)}/editor`}
                        >
                          {project.title}
                        </a>
                      </h3>
                      <time dateTime={project.updatedAt}>
                        {relativeTime(project.updatedAt)}
                      </time>
                    </div>
                    <a
                      className="workshop-home-frame__continue"
                      href={`/apps/video-editor/projects/${encodeURIComponent(project.id)}/editor`}
                    >
                      继续剪辑
                      <ArrowRight aria-hidden />
                    </a>
                  </div>
                </article>
              ))}
            </div>
          ) : (
            !projects.isError && (
              <div className="workshop-home-frame__empty">
                <FolderOpen aria-hidden />
                <h3>这里将展示你的创作项目</h3>
                <p>
                  {writable
                    ? "从上方开始，留下你的第一份创作。"
                    : "可以访问的内容会显示在这里。"}
                </p>
              </div>
            )
          )}
        </section>
      </WorkshopHomeFrame>
    </>
  );
}
export default function VideoHome(props: CoreHomeProps) {
  const writable = props.account.permissions.includes("content.write");
  return (
    <AccountAccessProvider
      userId={props.account.id}
      permissions={props.account.permissions}
    >
      <HomeContent
        key={JSON.stringify([props.account.id, writable])}
        {...props}
        writable={writable}
      />
    </AccountAccessProvider>
  );
}
