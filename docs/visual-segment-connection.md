# 分段导入独立视觉工坊

视觉持有目标账号、画布、复制后的原件和最终回执；剪辑持有源账号、时间线、原始分段和交接决定。两工坊使用各自嵌入 Core，不共享账号凭据、数据库或目录。

## 建立连接

在视觉账号的本机浏览器会话中，通过 `POST /v1/app/connections` 明确批准剪辑账号与 origin。scope 为 `{"purpose":"video.segment-handoff","project_ids":["目标ID"],"allow_new":false}`；允许创建新画布时显式设 `allow_new=true`。接口与回执细节以[视觉提供方合同](../../visual-workshop/docs/video-segment-handoff-go.md)为准。

剪辑分段导出界面选择“导入画布项目 → 连接视觉工坊”，粘贴视觉返回的完整连接凭证并保存。剪辑只在自己的 0600 私有文件保存范围令牌，核验源账号、源 origin、视觉应用、到期时间及 loopback endpoint。只列已批准的远端目标，不向剪辑本机伪装挂载视觉业务接口。目标会话与账号密钥只留在视觉自己的根目录。

连接依赖原目标授权仍有效。视觉用户可以 `DELETE /v1/app/connections/{id}` 撤销；新登录、新连接或更新“当前连接”都不替换旧任务已经冻结的连接。正式账号需实际用户批准；本轮自动验收只给隔离合成账号创建连接。

剪辑公开接口：

- `GET /v1/video-editor/visual-targets`：已授权目标及 connected／allowNew，不返回令牌。
- `POST /v1/video-editor/visual-connection`：当前本机源账号显式保存视觉范围凭证。
- `POST /v1/video-editor/projects/{project}/segment-exports/{task}/reconcile`：只查询已有目标状态，交付已确认的最终回执；不会重新编码、传文件或提交画布。

新增接口 Schema 为 `contracts/video-connections.openapi.json`；重新生成客户端：`node web/node_modules/openapi-typescript/bin/cli.js contracts/video-connections.openapi.json -o web/src/generated/video-connections.ts`。旧公开剪辑 API Schema 保持。

## 交接和结果

新任务冻结既有目标画布精确修订，或显式分配新项目 ID／标题，以及当时的连接 ID。编码结果先保留为剪辑自己的完整原件组，按视觉公开 framing 逐文件传输原字节，prepare 确认后才提交剪辑来源的 commit 决定，再调用目标 commit 一次。整个流程重新核验源授权；目标每次独立核验接收授权。

目标 published 回执必须有相同项目与完整有序的 `asset_ids / node_ids`。任务结果显示视觉复制 ID；`downloadAssetId` 和 `nativeLocalSegments` 保留剪辑自己的 ID，逐段／ZIP 下载仍读源账号的原件。整组内容 SHA 相同，各自原件身份独立。

commit 响应丢失只查询同一 task／scope 的 status。没有 published 回执时保留 running、原件及停止屏障，不虚构成功或失败。界面的“核对交接状态”只查询；启动恢复同样不重发任何写请求。当前 live 操作在 commit 之前被明确取消时先持久记录 abort 决定，只发一次 abort；确认 aborted 后才结算 cancelled。abort 未确认、commit 已决定或授权撤销时继续保留供核对。

## 验收入口

先在联合工作区用明确的 Go toolchain 构建本应用到 `.local/remaining-migration/fpl-video-next`，构建视觉提供方到同目录 `fpl-visual-next`，并运行本应用 `pnpm build:local`。将迁移前已发布二进制保存为 `.local/remaining-migration/fpl-video-before`（或设置 `FPL_VIDEO_BASELINE_BINARY`），用于真实停机升级兼容验收。测试使用已安装的隔离媒体 Python、ffmpeg 和两个全新根，不读取真实账号业务。

`twp --project "$PWD" --json run --criterion native-migration.remaining` 运行完整浏览器链，包含连接粘贴、目标导出、原件字节比对、目标视频解码、受控丢失 commit 响应、只读核对和授权撤销。实际运行与报告链接见[迁移验收](../.agent-workbench/requirements/%E8%BF%9B%E8%A1%8C%E4%B8%AD/go-remaining-migration.md)。
