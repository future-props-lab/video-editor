# 原生素材处理重试

沿原 `POST /v1/video-editor/projects/{project}/assets/{asset}/proxy/retry`，无新增必填 body/请求 ID/CAS。只有当前账号 `studio:write`、当前项目原件以及元数据可触发重试；来源原件经公共 FD 端口完整摘要和版本核验。

新准入在原 Task/dispatch/metadata 与 Go-owned attempt 同事务：metadata revision 增一、清 error，保留 defaultEffects、probe 与既有派生文件；task `media-retry-UUID`、kind media。`intake_id=NULL` 表明重处理既有原件，不能伪造一次新的上传。只有确认提交返回的私有 opaque handle 能 Issue 一次；nonce 原文仅私有 journal，SQL 仅哈希。准备与 fresh 授权不持 SQL 锁。

已有旧 queued/running 或新 owned unknown 不领取另一份执行；未知绑定保护项目且拒绝新准入。已有私有 observed 结果可在显式新授权下交付，本次 retry 不重新调用 renderer。并发新准入仅一项返回 live handle，其余回读已存在任务。HTTP/窗口/插件断连不取消已准入任务；公开停服 drain 与媒体 manager 复用。

journal 先于 SQL。重启仅核对该次 nonce/原任务/分发/冻结摘要：确知 reserved 未执行可记录取消；issued/unknown/导入任务不恢复执行。没有提交 ack、缺失私有绑定或未知 COMMIT 保留原件/证据，不用 generic failed 释放未知事实。

定向 race 覆盖八并发单领取、不可重复 Issue、旧/unknown blocker、nonce 伪造、SQL IGNORE 整体回滚、晚撤销无任务、reserved 重启取消、issued 不重领，以及真实本地图像引擎重处理后原件全 SHA 保持。真实生产 Core HTTP 验收另由专属脚本固定已提交源快照运行。

公开生产 Core 组合验收：固定 Video `a70863f`、Core `beb4eba`、Kit `5feda96`，运行 `.local/video-project-assets-native/runs/go-pages-0ms9530_/report.json` 的 8 项全部通过；完整 Video 所有包及 cmd 先在精确提交快照 `-race` 通过。真实普通用户 SSO 上传 >1MiB 原件后调用无 body 的旧 retry 路由，等待本地引擎处理，元数据修订增加、完整原件 SHA 不变、派生 Range/ETag/HEAD 正常；注销/凭据轮换/撤销与同根 stop/serve 仍通过。0 模型；最终 Core/Video 公开 CLI 均 stopped、pid=0。真实浏览器与正式安装仍单列。
