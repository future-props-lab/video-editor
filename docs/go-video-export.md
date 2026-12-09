# Go 本地剪辑导出迁移

> 2026-12-06 当前状态见[剩余迁移与验收](../.agent-workbench/requirements/%E8%BF%9B%E8%A1%8C%E4%B8%AD/go-remaining-migration.md)。本文保留早期普通导出组件与阶段性装配记录。

本应用新增 `internal/exporting`：导出预检、不可变请求合同和独立本地执行端口。它复用同一份已迁移的 timeline DTO、画面 evaluator、音频接缝/速度规则与字体，不导入旧 HTTP 服务、身份或 SQL，也不调用模型。

## 已实现的执行组件

预检按当前时间线修订、原文档、素材处理状态及修订摘要计算旧合同指纹，保留黑场区间警告、范围阻断与 Python 帧数舍入规则。24 组源预检结果和 10 组冻结请求校验已通过，维护脚本只执行明确选取的 AST；来源及 SHA 固定于测试数据。

`Engine.Render` 只接受调用者冻结的请求、本账号/本项目原件端口和调用者拥有的私有空文件。Go 核对完整素材闭包、长度与冻结 SHA，暂存到私有目录；独立 `engines/video/export_engine.py` 按原画面编码及音频混音算法生成 MP4。Go 重新核对实际文件 SHA、字节数、H.264/yuv420p 画面、尺寸/帧数/帧率、48 kHz AAC 音轨与时长容差，再复制完整字节至该私有文件。复制后的 SHA 再核对一次。

Go 不把临时目录或这个私有文件当成项目发布事实。项目素材发布、任务完成与未知发布回执仍需要提供方独立的 Publisher/Repository 装配；当前没有据此宣告公开导出任务已完成。

## 执行与清理边界

当前支持普通不透明 MP4 导出。透明合并、烘焙、预览缓存及跨工坊分段使用独立合同，尚未接通时明确返回 unavailable，不降级为普通导出。默认单实例一个导出槽、30 分钟时间范围、8 GiB 原件、2 GiB 完成文件上限；时长/结果容量可由提供方配置。

Python 入口只接暂存目录中的普通文件名，所有 FFmpeg/FFprobe 输入限定 `file,pipe`，不接受账号、令牌或任意文件路径。原渲染算法的临时子进程保持在本次 Kit 私有进程组中；提前释放解码器只操作其直接 Popen 句柄，最终取消/自然退出和后代回收由 `process.StartDuplex` 负责。标准错误丢弃，协议输出有上限。取消不能发布私有半成品为完成结果；清理后才删除暂存原件。

提取脚本为 `scripts/export-go-video-export-engine.py --source <原源码根>`，仅复制三个确定性编码/预设/错误模块，替换命名空间、本机协议限制与进程监督边界。`engines/video/export-source-manifest.json` 保留源/目标 SHA，不复制第二份 frame renderer。

## 已运行验证

- 实际 FFmpeg 导出 720p30 H.264/AAC MP4，完整 SHA 一致；解码中心像素与时间线纯色相符（按有损编码允许小容差）。
- 实际 1 kHz 原始 WAV 经原音频混音导出，解码 RMS 证明音轨非静音，源 WAV 原字节保持一致。
- 实际长任务取消在有界时间内回收，输出目标为空，暂存目录清空。
- 冻结摘要变化和外项目原件在启动引擎前拒绝，暂存清理。
- `exporting`、现有 `compositor` 和 `storage` 的 race 回归；无付费模型。

测试需显式 `FPL_VIDEO_ENGINE_PYTHON` 指向本应用锁定的专用环境，`FPL_VIDEO_ENGINE_TOOL_DIRECTORY` 指向可信 FFmpeg/FFprobe 目录。未声明正式载荷、真实业务迁入、浏览器导出全链路或跨应用交接验收完成。

## 原任务与分发准入

`Projects.ExportPreview` 从本账号项目、原时间线和当前素材元数据取得同一 SQLite 读快照。缺失 fingerprint 在旧预检摘要中仍按 Python `None` 处理；不把它改为空字符串，也不允许缺摘要素材进入新冻结导出。

`AdmitExport` 在原 `video_editor_tasks` 与 `video_render_dispatches` 同事务保存原请求、不可变时间线和冻结文件摘要。沿用旧请求 ID 重提先返回原任务的语义；即使重提携带较新的时间线参数，也不会重新执行或改写原请求。新请求必须重新通过修订、预检指纹和素材就绪核验。数据库触发器静默忽略任一写入时整笔回滚。

仅本次新准入成功后返回不可序列化 `OwnedVideoExport`。它在 SQL 事务之外重新核验授权，随后在同一领取事务内核对任务/分发/原快照/请求完整绑定，至多推进一次 queued→running。未知领取结果会消耗句柄，不自动再次发送。旧记录、导入记录、重启后的排队记录和重提请求只能读取事实，不能重新构造执行权。

公开适配器 `httpapi.VideoExports` 提供原 `/projects/{id}/renders/preflight` 与账号任务 GET。主入口通过该适配器显式装配。提交与取消由独立 Submitter/Canceller 小接口提供；没有连接拥有执行和发布事实的控制器时明确返回 503，不接受后留一个永不执行的假任务。原 schema/迁移账本均未改变。

回归覆盖并发准入只一任务/句柄、并发领取只一次、同请求/新存储适配器不重获执行、跨账号拒绝、过期预检/CAS、原快照或分发被修改、准备后撤销、SQL IGNORE 回滚和未登录 HTTP 入口。这里尚未实现正式 Publisher、最终任务交付/取消恢复、未知旧任务对账或浏览器导出闭环。

## 导出独立原件保留

`VideoExportStore` 显式绑定 Projects、同一个 `ExportReferenceScopes` 和本应用 Originals 端口。创建阶段先完整流式核对冻结原件的格式、长度与 SHA，再准备独立 export 引用集；新任务、分发与 Source.Record 同事务。来源回执交付确认后才返回 live handle，Issue 再核对这份已交付 pin 事实。准备后的撤销或已知 SQL 回滚会对账并撤销本次准备；未知提交/交付失败保留原件保护，不授予新的执行句柄。

引用仍为原 base envelope：`resource_kind=export`、`resource_id=task_id`、`expected_resource_revision=-1` 与完整 `asset_ids`，没有新增 `project_id`、metadata 或 carried 字段。Video-owned 准备上下文把 owner/task/project/完整变更摘要与冻结 ID→SHA 绑定，仅在准备窗口内有效；Core 公共层不读取 Video 任务库或猜测项目归属。上下文关闭不释放物理 pin；已接受回执的恢复仍可规范化并提交。原 base 摘要有固定 Python 对照。

真实原表与原件测试已验证：独立物理 pin 在后续时间线改动后仍存在，外键阻止原件删除；丢失来源交付确认时任务/原 pin 已持久保存但无执行权，对账后同请求仍不会重放。已确认完成/取消/失败后的 pin 释放由结果控制器事务标记并交付；未知结果不按超时或重启释放。

## 应用自有输出发布

Video Publisher 以完整原件 FD、固定输出描述和 fresh 授权驱动 `OriginalStager` 小端口；原件准备租约默认保留，只有明确无提交或并发另一回执胜出才 discard 自己的独占准备，未知 COMMIT 不删除。`Close` 只关 FD；确认 SQL 后 `Committed` 仅收口私有准备证据。

`VideoPublicationRepository` 在构造时检查显式注入的本应用 Assets 原账本；按原 `asset_video_file_write_receipts` 保存 owner/request32hex/project/SHA 和单个 VideoAsset 描述，资产行与回执同事务。发布时核对 Video 项目未删除/未在删除栅栏；描述严格属于本 owner 和唯一 VideoProject，其他项目字段为空。不写 Core 或其他应用库，不改 SQL/迁移账本。并发只一个发布身份；原件后来删除仍保留历史回执，重试不重建原件。

Publisher 独立测试使用合成 Stager，覆盖已知回滚可清理、未知结果默认保留、晚撤销、坏描述、重试完整 SHA；仓库实际 SQLite 覆盖八并发、资产/回执双表原子提交、SQL IGNORE、真实延迟约束 COMMIT 失败保留 unknown，以及项目删除栅栏。实际 Controller 另使用 Core 通用 Stager 与真实 ffmpeg 进行完整 MP4 发布和 Content 完整 SHA 验证。

组件已完成真实 MP4 发布、最终结果/取消/恢复和终结 pin 释放验证。仍待提供方 main 装配、正式停止屏障与浏览器导出联调；未装配时公开 Submitter/Canceller 继续不可用。旧 rendering 服务的任务/dispatch 保持只读核对；不把它们领取为新 Go 工作。透明、烘焙、分段、预览变体和旧未知任务的远端对账仍未迁移，本组件不冒充这些能力。

### 私有领取与已观察结果结算

原任务与 dispatch 不变。`go-video-export-attempts-v1` 只保存 Go 控制器的 nonce 摘要、完整绑定摘要、阶段及私有观察证据；原始 nonce 不进入公开任务结果。本次新准入与私有领取同事务，Issue 与原任务 running 同事务。任务 JSON、旧 queued 行或重启均不能重获执行 handle。

私有观察回执可跨重启交付已经观察的完成、失败或取消结果，不能重新调用引擎。完成必须先通过本应用 `asset_video_file_write_receipts` 核对项目、完整 SHA 与不可变发布记录。任务终态、dispatch settled、私有 settled 和原件引用释放的 Source 标记在原 Video 库同事务；随后交付物理引用回执。SQL IGNORE/失败不确认半个结果，观察证据保留，明确回滚后新的引用准备编号可重试结算。未知结果保持原公开状态，不能冒充 failed/completed。


### 后台控制器与公开装配

`exporting.NewController(repository, renderer, publisher, journal)` 只管理当前进程新准入的 live handle。`CreateExport` / `CancelExport` 实现现有 HTTP 小端口；背景 context 不来自 HTTP 请求，页面/插件断开不会取消。默认最多 32 个在途准入/任务；引擎自身单槽。`PauseAndDrain(ctx)` 暂停准入并取消本进程 owned jobs；`Resume()` 只由明确恢复或现有 HTTP 保存屏障的协调回调使用。已有公开状态继续为 queued/running/completed/failed/cancelled。

`FileJournal` 仅在明确初始化的 rendering 私有目录下保存 `.go-video-export-v1`，实际输出为 caller-owned FD，原始 nonce 只在这份私有观察回执中。每个结果先 fsync 私有证据，再确认 SQLite。已确认 publication 与原件元数据、原任务/dispatch/终态引用标记结算后，完整 SHA 复核才删除自己的私有重复 MP4；失败/partial/unknown 原件保留。不会自动扫描删除未知文件或把临时路径交 UI。

`RecoverObserved(ctx)` 只交付已观察事实。publishing 回执只能查询本应用原 publication Prior；存在准确回执才能转 completed。没有确认结果时返回明确未确认错误，保留原公开任务供读取及停止屏障检查；不再次 Issue、Render、Publish。启动应在独占进程根下调用恢复，不能把未确认错误伪装成失败或重放工作。

提供方 main 装配由协调主代理完成：同一个 `ExportReferenceScopes` 必须注入 Assets policy 与 `NewVideoExportStore`；本应用 filesDB 构造 `NewVideoPublicationRepository`，`CoreOriginalStager{Store: files}` 复用通用原件机制。导出引擎使用独立 `Config.Script`（建议 `FPL_VIDEO_EXPORT_ENGINE_SCRIPT` 指向 `engines/video/export_engine.py`），不复用精确停帧入口。rendering DB 的旧队列停止检查保持。

停止协调顺序为现有页面保存屏障完成 → Controller `PauseAndDrain` → 原 `StopChecks.Blockers`。公共 HTTP 屏障本身阻止 blocked/stopping 阶段的写入；若协调回调需保留显式 resume 的现有合同，可在回调返回时恢复本地 admission gate，而不能解除 HTTP 屏障。应用关闭先有界 drain owned jobs，再关闭 journal、引用后台 worker 与各数据库；插件卸载不调用这条应用关闭路径。

真实回归包括：请求断连仍完成；实际 MP4/48k AAC 与完整原件 SHA；本应用 ready 元数据及旧 outputFilename/probe 字段；真实发布后回执丢失只查询恢复；已发布后 SQLite 关闭，重开只交付完成；晚授权撤销保私有成片而不发布；明确取消/停服保 partial；未知领取和旧 queued 行不恢复执行。0 模型，全部使用临时合成根。

发布拒绝分类：`PublicationNotSubmitted` 只证明本次调用尚未进入本应用发布 SQL；验证/暂存/第二次授权拒绝因此可以结束当前任务。它不声明历史上没有出版回执，`Prior` 查询失败仍保留 unknown。已知拒绝的清理若失败，原件及错误继续保留，不把清理未知误写成业务提交未知。真实 SQL/COMMIT 未确认不重发。

排队取消：先校验 nonce、冻结 dispatch、原任务内容和 pin，再识别 `queued + cancel_requested` 的已知未执行取消。取消 SQL 提交到内存 context 取消之间的窗口不再误记 unknown；冻结绑定不符仍拒绝。`IssueOutcomeUnknown` 保留真实 COMMIT 不明，即便底层原因是 `context.Canceled`，也不能当作取消回执。

私有部分原件的保留另有保护：如果调用方目标 FD 写入失败、仅能接收截断预览，或 owned 进程组回收仍未确认，执行器保留整个本次私有 workspace 及输入范围摘要。`PreserveEngineUncertainty` 明确覆盖错误链中的取消语义；控制器只保存 unknown 观察，保持原任务和素材保护，不把它变成已知 cancelled/failed，不在重启时重渲染。正常已确认回收且完整部分字节已持久化的取消仍可正常结算。保留 workspace 尚不表示有自动清理或自动修复能力。

发布回执的 `fingerprint` 沿用来源 `ModelOutputDescription`：它是 `{filename,mime_type,byte_size,content_sha256}` 四字段的 Python ASCII sorted compact JSON 摘要，与裸内容 SHA 分开。新发布写描述摘要；原 Python 回执直接兼容。较早 Go 候选曾写裸 SHA，普通查找不会自动采纳：只有已核对的私有 nonce/冻结请求、原任务范围及实际原件完整摘要同时匹配时，恢复只读接受原结果。旧回执原样保留，不重写、不再发布或渲染；缺证明继续保留核对状态。
