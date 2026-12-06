# 剪辑工坊的单进程源码入口

业务入口在公开 `apphost.Definition` 中装配 `embedded.Provider{}`。账号、模型配置与公共任务保存在本应用数据根的 `core/` 内；业务、文件和媒体任务仍由本提供方自己的存储与退出协议管理。公共实现及模型交换格式见 [Core 提供方说明](../../fpl-core/docs/embedded-go.md)。

本机已有品牌资源时，先构建 Go 入口与本地前端，再运行：

```sh
npm start
npm run open
npm run status
npm stop
```

原有 npm 生命周期入口现调用同一 Go 源码启动器；不再自动选择 Python。旧 Python 实现完整保留在 `scripts/application-legacy.mjs`，仅 `node scripts/application.mjs <操作> --legacy-python` 显式兼容，不会替 Go 迁入建立空目录。

默认读取仅本人可访问的 `.runtime/local-source.json`；也可显式传入 `--runtime /absolute/private/runtime.json`。单进程配置使用 `version: 2`、`mode: "embedded"`、`application: "dsh-video-editor"`，以及 `application_binary`、`application_root`、`application_port`、`web_root`、`environment`。路径必须明确且绝对。配置不接受 `core_binary`、`core_root`、`core_port`；启动器只调用本应用公开 CLI，窗口关闭先完成保存协议，再正常停止本应用，不控制别的工坊。

新工作空间可通过 `fpl-video init --data-root <明确的新目录> --port <本应用端口>` 显式初始化。已有工作空间不能用 init 覆盖；缺失库、原身份或历史回执不可用时拒绝，不创建空白替代。旧 `version: 1` 配置仅作为已迁入来源根的外部 Core 兼容入口保留，启动器也不会替它拉起共享 Core。原账号范围向嵌入模式的交接必须使用公共迁入契约。

2026-12-06 的三工坊隔离验收采用真实 Go 二进制、Chrome 和现有 Electron 外壳，运行 `2026-12-06T05-52-25-547Z-33439743` 已通过：三个工坊并行、本地进入、各进程仅一个应用监听端口、模型配置独立和显式互导、普通导出无明文 Key、一个退出/重启不改变其他进程与会话、原生窗口保存后只停止自己的后端，零供应商调用。[只读报告](../../../.testwithproof/exports/2026-12-06T05-52-25-547Z-33439743/index.html) 的截图仍待实际审阅者确认。该运行使用独立的新测试根，不代表原账号数据已完成单进程交接，也不代表正式桌面安装包已验收。

正常 npm 生命周期底层入口的独立回归 `2026-12-06T06-39-01-328Z-fc0646c7` 已通过：三个真实 Go 实例、模型配置页面文件互导、三个 Electron 窗口并行及各自关闭。显式旧 Python 延迟停止／立即重启回归仍通过。原账号切换验收单独记录，不与新根测试混淆。

原账号单进程交接现已在原应用目录完成：先正常 stop，通过公共 `migrate-embedded --data-root <原应用目录> --source-core-root <已发布来源Core目录> --port <本应用端口>` 迁入，再把私有启动配置改为上述 version 2。迁入前后的现有业务库和应用会话密钥文件逐字节一致；原身份、本地进入、原项目、原件与新验收内容保留。每应用独立保留8项配置（含设置与退役模型档案）、43个Skills及1018个文件，以新密钥域保存凭据；历史任务按 observation-only 导入，不自动恢复外部调用。公共助手与代码代理历史仍明确返回 `source_scope_pending`，原始资料保留，未伪造为空历史。

真实原账号浏览器验收 `2026-12-06T08-02-50-307Z-b573784c` 与原生桌面保存退出验收 `2026-12-06T08-04-11-355Z-7d205d5a` 均通过；正常入口使用完整媒体环境，不依赖独立 Core 端口。浏览器运行覆盖历史原件摘要、原内容读取、新建内容保存和导出、明暗主题与宽窄屏、重载及正常 stop/start。剪辑还核对历史代理播放与实际本地MP4导出。零模型调用。只读报告位于本应用 `.testwithproof/exports/`，截图保留待实际用户审阅；这项记录不宣称正式安装包验收通过。
