# Go 项目素材导入与摄取

本应用继续拥有项目、素材设置与处理任务。公共 Assets 组件仅持有显式注入的本应用原件库和安全文件机制，不发现 Core 或其他应用的数据库。

## 原公开接口

- `GET /v1/video-editor/import-sources` 返回 `{items}`，每项为 id、displayName、mediaKind、mimeType、sourceApplication。本账号且没有 VideoProject 的原件按 updated_at 倒序先取 500，再按原 VIDEO_EDITABLE_EXTENSIONS 过滤；Galgame 项目优先标 galgame-workshop，其次 Visual 项目标 visual-workshop，其余仍为 file-library。
- `POST /v1/video-editor/projects/{project}/assets` 使用原 multipart 字段 `upload`，单项 VideoEditorAssetOut。原默认单件上限 200 MiB。公开请求没有必填 requestId/expectedRevision，由提供方 reserve 生成 UUID32 摄取编号。
- `POST .../assets/import` 使用 `{assetIds}`，1–100 个无重复原件 ID；内部 VideoCopyQuery 排序并以原 JSON 规则生成 SHA。只接受同账号且 VideoProjectID 为空的原件，实际复制独立新原件，返回 `{items}`。
- `PATCH .../assets/{asset}` 沿用 expectedRevision 与非 null displayName/defaultEffects；改名走 Source 引用事务。删除需核对时间轴与活动引用，再走 file-removal Source 事务。proxy/retry 和 variant 依赖真实 MediaDelivery，不能用空响应或伪 ready 代替。

## 事务与恢复

旧资产写入先在事务外准备所有原件，前后核对授权；同一个 Assets 事务写资产行和 asset_video_file_write_receipts(owner/request32/project/fingerprint/result[])。已知回滚只清本次准备，COMMIT 未知保留原件与证据。

旧 Video 摄取事务把 intake pending→settled、每项 queued 素材元数据、kind=media 的 task 和 video_media_dispatches 一起提交。中断恢复只查询同一个原件写入回执，404 时保留 pending，不能重新 upload/copy。完成媒体处理后，真实 probe/SHA/派生文件与任务状态再按原元数据事务结算。

Go 新领取需用显式 operational migration 区分本次原生意图与旧 assertion；不伪造旧 JWT，也不把旧 pending 当新执行权。原 SQL 与历史 prefix 保持。公共写入必须等真实 native 媒体处理、回执、取消与恢复闭环完成后才装配；当前本批没有开放上传或复制成功入口。

## 本批已实现

`internal/projectassets` 保存纯 ID/排序/摘要与静态扩展名规则；`scripts/export-go-project-assets-oracles.py` 仅选择执行实际 Python Pydantic 类和静态声明，不导入服务或打开数据库。22 组输入、13 组文件名与 18 个原扩展名有固定来源 SHA 对照。

`storage.NewProjectAssetSources(ctx, filesDB)` 先 assets.Check，再只读本应用显式注入的账本；`httpapi.ProjectAssets{Sources: sources}.Install(mux)` 安装原 import-sources GET。当前账号、读取范围和 late actor.Refresh 均保留。非空目录、账号隔离、已有/空字符串 Video 归属排除、先 LIMIT 后过滤，以及查询不造 intake/task 的实际 SQLite 回归已通过。

上传/复制发布、原素材处理/派生读取、PATCH/DELETE 和重试尚未由本批迁移，不宣称完整摄取已交付。
