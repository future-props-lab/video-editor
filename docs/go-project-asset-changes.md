# Video 项目素材设置与删除

本批迁移 Source `PATCH /projects/{project}/assets/{asset}` 与 `DELETE`，默认原路径前缀 `/v1/video-editor`。PATCH 保留 expectedRevision、可选 displayName/defaultEffects；省略与显式 null 区分、类型转换、默认值与抠像种类限制按原 Pydantic 模型。DELETE 服务器读取 metadata revision，无新增必填 body 或请求 ID，成功返回 `{deleted:true}`。

业务 metadata 的 revision 与不可变原件 Asset.Revision 分开。改名不更新原始文件名、物理 key、字节、storage version 或原件 revision。标签与设置共用一个 metadata CAS；纯 defaultEffects 更新无需原件变更协议。

改名/删除沿 Source 两阶段：提供方声明 `file-name`/`file-removal` 与原 `video_file_rename`/`video_file_removal` wire 字段，经公共 Assets 准备；业务 metadata/时间轴组织修改与 `video_reference_mutations` 原 marker 同事务；确认提交后通过原 marker 结算。准备阶段本次尚未进入业务 SQL 的失败可中止；业务 COMMIT 未知不 abort，不再写一遍。重启只交付原 marker，原件删除始终由 Assets 的原 deletion journal 完成。没有 os.Remove/force cleanup，也不会删除未知 engine 私有证据。

本应用 policy 持有项目归属、project projection 的 writable/deleted/pending 栅栏及 render_id 对应原成片回执规则；Core 只提供同事务只读 facts 和原件事务。Source 旧 nullable visual 字段仅按明确白名单允许 null；未知 null、非空外业务命令和不完整嵌套字段拒绝。准备回执保留 render_id:null，原 digest 按 Source exclude_none 排除，不能新套 envelope。

删除预查后在原业务事务再次核验：时间轴 clip/font 引用、media/native unknown/旧未完成 Task、孤立活动 dispatch、未 settled export、未确认摄取及交付。未确认阶段不改成 failed 来放行。原 Task/dispatch、原上传/输出回执与私有观察均保留，已确认的 output_asset_id 依 Source 清空；metadata 移除与 deleted marker 原子提交。所有应改变一行的写入及 bulk 输出引用数量均核 RowsAffected，SQL IGNORE 不当成功。

公共原件层仍保护跨应用/当前/历史/恢复及 prepared pins。不为 DELETE 私自解除自身 timeline 的组织引用 pin：Source timeline_asset_ids 已包含 assetOrganization，已组织素材可能须先在时间轴移除组织引用；原 without_file 仅在通过所有 pin 守卫后清理残留组织。这里没有虚构此前已有 Go DELETE 守卫，也没有添加项目 DELETE。

正式 Source 向量：81 组变更 DTO/原摘要、109 组 PATCH typed/absent-null/默认值、9 组时间轴纯移除规则，使用锁定 Python 3.13.15/Pydantic 2.14.4/core2.50.5。生成器 `scripts/export-go-video-file-mutations.py --check` 核原文 SHA。SQLite 回归覆盖八并发 CAS、晚撤销/迟到任务、SQL IGNORE 回滚、跨应用/历史 pin、孤立/未知任务，以及真实 COMMIT ack 丢失后仅 marker 恢复。真实 Core HTTP 证据将在固定提交快照验收后补齐；不得据纯规则或存储测试宣告正式安装完成。

## 真实生产 Core HTTP/CLI 复测

固定 Video `9dcdff1`、Core `a097727`、Kit `3dd9fcb` 的隔离提交快照，运行 `.local/video-project-assets-native/runs/go-pages-uadl0vj4/report.json` 全 11 项通过；同一精确快照先跑完整 Video 所有包及 cmd `-race`。真实普通账号密码/SSO 后处理 >1MiB 原件、复制/重试、Range/ETag；PATCH 名称+效果后原件完整 SHA 不变、旧 revision409 含当前值；真实 addClip 后 DELETE422/asset_in_use；只读插件 PATCH/DELETE403，轮换/撤销仍401；同根重启后标签/效果/metadata 修订保持；DELETE 未引用的复制素材200，内容及派生404，再次同根重启列表仍无该素材，另一个原件 SHA 保持。

0 模型调用，没有 HTTP mock、fakeAuthority、原库或正式安装。两个服务最终都经公开 CLI 返回 `running=false,ready=false,pid=0`。unknown/迟到活动和 COMMIT ack 丢失覆盖属于真实 SQLite 定向回归，不冒充通过 HTTP 产生了未知外部任务；原件物理清理由提供方正常日志 worker 承担，脚本不直接删除原件/改写业务行。浏览器截图与正式载荷仍单列。
