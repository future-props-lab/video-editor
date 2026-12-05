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

## 隔离媒体引擎组件

`NewMediaEngine(MediaConfig)` / `Process(ctx, descriptor, sourceFD, variantFDs)` 只处理一个已经由调用方取得授权的原件 FD。Go 不接收 UI 路径、不写业务表、不标 ready。配置需显式指定 Python、`FPL_VIDEO_MEDIA_ENGINE_SCRIPT` 对应的 media_engine.py、已初始化私有 staging 和本地工具目录；未配置的真实摄取必须在准入前 503。

输入默认 200 MiB，输出默认每项 512 MiB、上限 2 GiB，整体处理默认 5 分钟；原始/派生图片另有 64M 像素容量。Go 记录 inode、size、mode、mtime、ctime，前后流式核对完整 SHA；读取保留 caller FD offset。Header/MIME 验证后再从实际 FD 容器签名得到受限 demuxer，错误名称/容器不能成为任意 `-f`。本机 ffprobe 9.0.2 对标准 1kHz PCM WAV 误判 mpegts 的失败样本与命令保存在工作区忽略验收目录；确认 WAV 头和完整 RIFF 长度后指定 wav，未删减时长或非静音断言。

原 `video_derivatives.py` 的 184 行算法和流式 digest 闭包以来源 SHA 提取，仅替换模块与受控工具适配；继续原代理格式、960×540 视频画幅、480 宽缩略图、48k AAC 和波形语义。Go 的有限 stdout ffprobe 端口负责实际 probe，Python 只调用本地 ffmpeg，stdout/stderr 不进无界捕获，单命令有界并继承 Kit owned 进程组，输出设 RLIMIT_FSIZE。没有加载旧 Python HTTP、数据库或模型凭据。

返回真实 probe、输入 fingerprint 和每个输出的 filename/MIME/完整 SHA/字节；格式、编码和 FD 版本全部核对后才交 caller FD。正常处理删除私有 workspace；普通取消可保已观察 partial。若进程回收不明，不读取会变化的输出；唯一结果保留失败或截断时也保整个 workspace。`MediaUnconfirmed` 优先于 context.Canceled，调用方必须保持未知任务及输入保护，不能把它写成 failed/cancelled/ready。私有 RetainedArtifact 只为相对证据编号，不是 UI 路径或重新执行权。

四类真实 Source 对照均逐字节一致：图片缩略图、音频 AAC/波形、视频代理/缩略图和 OTF 字体。音频保留原 1 秒 probe，48k 解码样本数与 RMS 非静音检查；图片实际解码中心像素核对。另有错 MIME/错容器、恢复 mtime 的 ctime 检测、caller offset、只读目标保唯一文件、晚取消 partial 与不明错误优先级回归。

这仍是独立处理组件；native intake、Assets 批量回执、媒体任务/派生文件持久发布与公开 HTTP 写入尚未接通，不据此宣称完整导入可用。

## 两层摘要的共同规则

`contracts.OriginalDescription` 保留原 ModelOutputDescription 的 filename、mime_type、byte_size、content_sha256 四字段。ContentSHA256 是完整文件字节摘要；Fingerprint 是四字段经原 Python ASCII、排序、紧凑 JSON 后的摘要，两者不能混用。

原上传摄取与成片 Assets 写入的 asset_video_file_write_receipts 使用描述 Fingerprint；copy 使用排序后的 VideoCopyQuery 摘要；媒体处理结果中的 fingerprint 则是内容 SHA。34 组实际 Source dataclass 对照覆盖非 ASCII/emoji/引号、反斜线拒绝、严格整数字节、2^53+1 与更大 int64 文件值、错 SHA/缺字段/多余字段。

## 原件批量发布仓库组件

`ProjectAssetPublication` 只操作显式注入且 assets.Check 通过的本应用 Assets 库。它接服务端绑定的 scope 和 Core 准备租约记录，在同一原表事务写全部新资产及单条原 asset_video_file_write_receipts 数组回执；调用同一个既有 Video 项目删除栅栏，保持先准备/授权、后短 SQL 事务的边界。每条写入必须 RowsAffected=1，任一条忽略/失败不能确认半批。

回执按 owner/request32/project/原 fingerprint 精确读取，保留原数组顺序、严格整数字节及原 naive UTC created_at。计数/唯一身份/字段异常报错保留原记录。明确事务回滚才提供 PublicationRollback，COMMIT 不明仍保全部原件，不以重发补结果。

独立回归使用真实 Core PrepareOriginal：双原件原位发布及 Content 完整 SHA、八并发单一身份且输家仅清自己 lease、第二资产/回执 IGNORE 全事务回滚、项目删除栅栏、deferred FK 导致的真实 COMMIT 不明。此仓库组件不创建 native intake 或媒体任务，也没有开放 HTTP 摄取成功。

## 本次原生摄取领取与观察

`ProjectAssetIntakes.Reserve` 在原 Video 事务内同时写 pending 意图与 Go-owned nonce/binding/frozen 记录；原 target_path 形状与 descriptor/copy fingerprint 保留，native assertion 为空，不能冒充旧 JWT。只有成功准入返回的不可序列化 live handle 能 Issue 一次，准备过程开始前重核账号项目、完整冻结计划与 private nonce；未知 COMMIT 即使底层 cause 是取消，也不得重发。

私有观察回执含 raw nonce，必须保存在私有 journal；SQL 只记回执 SHA 与观察事实。Get/FindReceipt 不返回执行 handle，旧 pending 仅查询原书写回执，缺回执时保留 pending，旧 assertion 与原记录不被修改。未知阶段不能被旧 staging 回调覆盖。

当前这批只有领取/观察和只读核对接口；原件出版后的元数据/媒体任务同事务注册、真实后台 manager/取消/restart 结果交付尚未装配，HTTP 上传/复制成功仍保持未开放。

## 原件登记与本次媒体领取

原件完整回执与公开 Content FD 的实际容量、全 SHA 和版本核对在事务外完成；live Register 在核对前后调用 fresh 授权。随后原 Video 单事务同时写素材 queued 元数据、原 Task、dispatch、Go-owned 媒体 nonce/binding hash，并把摄取意图标 settled。任一条 SQL IGNORE/失败全部回滚，不返回半批执行权；COMMIT 不明保留私有登记证据，不重新领取。

每个本次新增的媒体任务仅返回一个不可序列化 live handle。Issue 再核完整 frozen/nonce/来源 Task/dispatch/project/queued 元数据，原子变 running/processing；八个并发领取只有一个成功。用户已修改的 default_effects 与修订不会被旧快照覆盖。

登记 raw proof 必须先由后续 manager 放到私有 journal，SQL 只保存 SHA。RestoreRegistration 只交付确认出版的原件，不返回执行 handle：明确未发出的保留原件并记已知未开始取消，提示显式重试；issued/unknown 保持原事实，不从磁盘重领或自动跑引擎。伪 nonce、被修改的 proof 和外部 scope 被拒绝，重复恢复幂等。此批仍未接后台 manager、衍生文件持久发布或 HTTP 上传/复制成功。

## 持久派生结果与来源任务结算

`MediaArtifacts` 只打开已显式初始化的相对私有目录，使用 Kit 持有目录 FD 准备文件与独占发布；不会将 engine 临时目录当下载来源。每个文件流式核对实际容量、完整 SHA 与 FD 版本，清单绑定完整 MediaPlan/Result，重开与读取时再核清单和实际字节。未知复制/发布保留准备目录，不按超时清理未知结果。

`OwnedProjectMedia.Receipt` 产生私有 journal 观察；`ObserveMedia` 只记录 SHA 与结果事实，确认结果不能被较晚的旧失败/取消覆盖。`SettleMedia` 在 SQL 外核对完整派生文件，然后在原来源事务更新 metadata、Task、dispatch 和 private phase；default_effects 保留。取消/失败不会写 ready 或发布 partial URL，partial 原件仍由私有 manifest 保留。未知执行不可结算成终态，未知 COMMIT 优先于取消，并保留已观察结果供幂等交付，不重跑引擎。

真实 PNG 经引擎、私有发布、关闭重开、完整下载 SHA 的回归通过；SQL IGNORE 全回滚、真实 deferred COMMIT 不明后的同结果交付、取消 partial 保留、账号/计划/字节篡改拒绝均已验证。四类原引擎对照与本批相关 Go 包完整 race 通过。后台 manager/显式重试、公开上传复制和派生下载装配仍未完成，不据组件测试宣称完整导入上线。

首次把私有完成观察公开为 metadata ready 必须在完整派生文件核对前后复核当前账号授权。会话撤销时保持 private observed，不通过重启自动发布；显式重新授权可交付同一结果而不渲染。若同一来源事务已经确认 completed，后续精确回执只确认原结果，不再需要旧浏览器权限。失败/取消只结算原任务并保留私有 partial。此区别保留旧 MediaDelivery 的已确认事实交付，也防止 private observed 被误当首次公开权限。

私有 ProjectAssetJournal 使用持有目录 FD 和完整文件 SHA 作 CAS；晚到回调不能覆盖较新观察，也不能收养已有未知记录。重复枚举可看到新增记录，未知叶子或软链接失败保留；清理需精确 SHA，不能删新观察。raw nonce 不写公共 Task 或配置，后续 manager 才消费此组件。

## 本次媒体后台管理器

`MediaManager` 只接本次 Register 返回的 live handle，显式本地引擎与持久文件端口 Ready 后才接受；初始化、读取配置不会启动引擎。任务使用服务端 owned context，页面请求或插件断开不传递取消；只有显式 Cancel/PauseAndDrain 回收本次任务。并发上限 1–4、排队上限 128，完整 nonce/Task/dispatch 绑定由 Issue/Check 再核对。

每次真实结果先保管完整文件并写 private CAS journal，再观察及结算。首次公开结果仍须当前授权；会话撤销后 private observed 保留，显式 ResumeDelivery 只发布同一结果，不重新渲染。已确认结果、取消 partial、Source 事务不明与进程回收不明分别处理；未知任务保持原 Task running/private unknown，并阻止正常停服，不能按取消底层 cause 猜成 cancelled。

Recover 仅读 journal 并交付确认事实，从不重建 Issue 或调用 renderer；明确未发出的本次失败/取消有单独短事务，先核完整 Task/dispatch/nonce 绑定，避免 queued cancel 与 Issue 之间的窗口被误记 unknown。恢复期间拒绝新开始，旧/导入任务没有 handle。真实 PNG 管理器处理与重启计数仍为一次；实际处理后撤销→重启 hold→显式重新授权无重渲染、早撤销零引擎、受控 cancel、未知取消原因优先、停服阻断和绑定变更负例均有回归。受控取消门控是管理器层测试，不冒充真实 ffmpeg 中途取消；实际进程组/partial 由媒体引擎组件原有回归覆盖。

目前尚无公开上传/复制 controller 或 main 装配；已完成的只是可组合、真实执行过的后台组件。未知或被撤销的过程可能留下私有临时副本，未按年龄自动清理；已确认文件依然有独立完整 manifest，不依赖这些临时副本。

## 原件摄取组合用例

`IntakeController` 复用 CoreOriginalPreparer 薄适配，不复制 Core 的 FD/摘要/未知清理机制。上传仍是描述指纹，copy 仍是排序查询指纹；请求没有新增必填 id/CAS。先持久私有意图，再本次 Issue、准备随机独立原件、授权复核、原 Assets 同事务出版回执、登记 proof、原来源同事务登记，最后只把 live handles 交给已配置的媒体 manager。

已准入操作使用服务 owned timeout，页面断开不取消；显式停服才取消准备。明确无出版且原回执查询成功为空时，Source pending→rejected 与 private receipt 同事务写入；generic Observe 无权单独宣布 rejected。既有回执、查询失败或未知阶段不能被猜成拒绝，也不重发。所有租约仅在明确本次未提交时 DiscardKnownRollback，未知保持，Close 不删除。

实际组件链已验证：中文图片上传、文件库两份来源复制、三个独立新原件的完整字节与身份、实际媒体处理三次；已挂 Video 项目来源拒绝，已知拒绝不留 pending；浏览器断开后继续完成，显式停服取消并正常收口。Source assertions/原 SQL 不改，旧 pending 不收养、不执行。当前组合用例仍未接公开 HTTP，后续需要完整中断恢复、派生下载与提供方 main/生命周期装配后才宣称摄取交付。

## 活动事实与派生读取

目前 Go 尚无项目/素材业务 DELETE，因此不存在可宣称的既有删除保护。新增 MediaActivity 只读事实可在未来原 Source 删除事务内直接复用：旧 kind=media 非终态、Go-owned reserved/issued/observed/unknown 和未知 phase 都阻断；nonce/binding/dispatch 异常时不能确定 asset，保守保护全项目，不输出私有 proof。HTTP 新批次没有添加 DELETE，也不移除旧 project/reference-set 引用。

派生读取只接受本账号/项目下已确认的 Source metadata、Task、dispatch、private nonce/frozen 和 journal SHA，随后通过独立 artifact manifest 核完整字节。发送前保留账号 Refresh 和 Source 当前绑定再核；Range/HEAD/ETag 由 ServeContent 处理，no-store/nosniff，不暴露真实路径。旧派生来源尚未迁入时明确 503，不返回伪空文件。实际 PNG 原件→管理器→Source 完成→派生读取的完整 SHA、跨账号/路径/晚 metadata 变化/损坏 private nonce 负例已验证；公开路由在 main 未接 Variants 端口时保持不可用。

## 摄取中断恢复

恢复先交付精确媒体 proof，再恢复登记，避免把有明确未发出失败/取消回执的任务改成另一种终态。原件已有真实完整出版回执时，Publishing/Published 的 native 意图按原件全 SHA、实际数量/身份和原 nonce/Source binding 核对，只补登记并把未领取媒体任务标明确未开始取消；不会再次 Stage/Publish 或执行引擎。文件 journal 先 CAS 写回，再短 Source 事务交付。已完成的来源事务重复恢复幂等。

Reserved journal 与来源 reserved/staging 可证明未进入出版时，仅在真实原件回执查询成功且为空后拒绝；旧/导入 pending 没有私有 nonce 不收养。Publishing 尚无回执保持 pending/未知并阻止停服，不自动拒绝或重新上传。原件已出版但 Register 前会话撤销，可按已确认出版事实补本地登记，媒体仍取消等待显式重试；不会通过恢复生成新权限。

实际 Assets SQL 出版后模拟丢确认、出版后撤销、无确认回执和 reserved→staging 崩溃窗口回归通过；两轮恢复均没有调用 Stage/Publish/renderer，完整原件保留。无 proof、丢失或未知私有目录依旧需要人工核对，不按时间删除或重演。公开 HTTP 成功仍待最后装配及真实页面验收。

默认业务显示名按原 uploads/local-copy 的 display_name_without_original_extension 去最后扩展名，OriginalFilename/原件摘要不变；Core 通用 stager 默认名字由 Video 的 lease.Record 薄适配投影，未改变 Core custody。30 组纯 Source 对照包括中文、空白、Unicode、leading-dot 与扩展大小写，使用已审计的隔离 Python 3.13.15 生成（`.runtime/engines/video/.venv/bin/python scripts/export-go-project-asset-names.py`）。本机系统 python3 为 3.15，Path.suffix 在多 leading-dot/尾点上有标准库语义变化，不能用它静默重写旧业务基线。实际中文上传显示“中文新图”，原 filename 仍“中文新图.png”，Core Committed 与媒体处理继续通过。

## 唯一输出 custody 与运行命名空间

媒体执行前，private custody journal 持久绑定计划、nonce proof、输出相对叶子与账号/项目；结果观察后再记实际 Result 和保留的 engine token。若真实引擎完成后 artifact 发布失败，唯一 caller 输出仍能跨重启定位，不再依赖随机文件名猜归属。重启只观察 unknown，不执行；显式新授权可验证同一输出的完整 SHA 后发布并交付，不重新渲染。回收不明、输出描述缺失/字节数不符不能作为已知取消。结果交付单任务串行，停服等待在途交付，未知证据保留。

`PrepareMediaRuntime(ctx, renderingRoot)` 仅在已初始化 rendering 根下准备新的 `go-project-assets-v1` 私有运行 namespace，完整 marker/四个必需子目录后独占原子发布；不建业务库，不收养未知标记或补造残缺目录。原件/媒体 operational SQL 仍由显式 schema init/upgrade 负责。引擎 staging、artifact、journal、temporary 各自独立，配置不启动处理。真实完成后故意关闭 artifact 端口的回归保留了任务/owner/project/缩略图全 SHA；重启 hold、显式授权交付后 renderer 仍一次。未报告的唯一输出同样保留并阻断终态。

## 原公开 HTTP 接口接线

ProjectAssets 的 Submitter/Records/UploadTemporaryRoot/Variants 显式装配后，原 `POST .../assets` multipart upload 和 `POST .../assets/import` JSON assetIds 接入同一原生组合用例；main 目前仍由主代理接线。身份/CSRF 在读 body 前，写入使用既有 studio:write，普通 user 可以管理本账号素材；缺实际引擎/端口在准入前 503。上传逐段落私有 FD/流式全 SHA，保留原 MIME 归一化、Path basename、最后重复 upload 字段语义；默认 200 MiB，空文件/缺字段/超限失败均清自己的未提交 spool，不用大数组存正文。复制来源不属本账号或不存在统一 422，超限 413。

测试将两个边界分开：HTTP 传输测试用 synthetic provider/authority 检查 CSRF、scope、迟撤销不返回新 ID 与 >1MiB spool 完整 SHA；实际业务 HTTP 用 synthetic Core authority，但路由→真实 SQLite/Assets→真实 ffmpeg→metadata/下载完整字节都是原生。中文图片上传、真实文件库复制、缺来源拒绝、缩略图全 SHA/Range 206/条件 304/HEAD 和撤销后的条件请求 401 已通过；读取不增加 renderer 次数。没有声称真实 Core HTTP/五服务安装或浏览器页面验收，这些待 main 合入后单列。

装配接口与清理/保存屏障合同见 [main 装配记录](go-project-assets-main.md)。PATCH/DELETE、一般素材 retry、历史 rendering 派生迁入和无 proof 人工修复仍不据此声明完成。
