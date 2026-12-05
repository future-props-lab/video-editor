# 原生素材页面验收

使用本仓 TestWithProof `native-assets-page.roundtrip`，生产 Core 普通用户密码登录与 SSO、实际 Chrome（headless/channel chrome），无 route mock、fakeAuthority 或模型调用。脚本只在界面执行业务写入；Playwright request context 只 GET 核原件 SHA/已删内容。

- `scripts/verify-native-project-assets.py --browser` 使用独立 `.local/video-project-assets-browser`，绝不覆盖既有 `.local/video-project-assets-native/report.json` 的 HTTP11。
- 显式 `FPL_VIDEO_NATIVE_BROWSER_BUILD` 指向通过全 Video race 与 HTTP11 的不可变输入（当前例：总工作区 `.local/video-project-assets-native/runs/go-pages-uadl0vj4`）。复用前核其报告无 error、Core 固定 `a097727`、二进制完整 SHA；比较 Video 当前已提交 cmd/internal/engines/python/contracts/go.mod/sum 与输入提交 `9dcdff1` 无差异。只因验收脚本/文档提交改变 HEAD，不另编同一业务二进制；Go/Web 来源分开记录。
- 页面按 Video 已提交 HEAD 与 `fpl-core.lock.json` 的精确 CoreUI pin 独立归档、tsc/Vite 构建；不跟随 UI WIP。设置 `FPL_CORE_WEB_DEPENDENCIES` 为已存在且被 builder 校验的离线 namespace；不安装、不修他仓 node_modules。共享 trace 脱敏器仅通过浏览器子进程显式 NODE_PATH 读取本 Video 已有 fflate0.8.3，实际包路径/版本随报告保存。
- Core/Video 全部使用新临时根，公开 CLI init/serve/stop；页面关闭后公开停止，再同根 serve 后复测，finally 两个服务须 stopped/ready=false/pid0。后台渲染、素材字节与回执全是真实本地提供方。

页面断言：项目页 UI 新建剪辑；UI 上传 1,575,540B PNG、真实 thumbnail 解码与素材监视器、UI 下载全 SHA；UI 改名与批量默认抠像蓝色/17保存，刷新后上 clip 并在实际属性面板核继承值；UI 删除仍被 clip 引用的原件返回422/asset_in_use且内容仍在；UI 删除 clip；第二次 UI 上传同字节独立 UUID 副本，未组织到 timeline、不带引用，UI DELETE200且刷新缺失；1440px/390px及明暗截图；公开 stop/serve后列表、原件 SHA、已删副本404保持，并再次从原件上 clip 确认持久的默认效果，再通过 UI 删除该 clip。没有解组织 pin 或绕过原删除规则。这里的独立副本是第二次界面上传，未冒充 Library import/copy UI 已测（后者独立 API 合同在 HTTP11）。

默认抠像对话框是批量“套用”而非现值编辑器，每次打开重置预设；它没有 initial prop，不能拿它读持久值。因此持久化的 UI 证据使用刷新/重启后的实际上轨继承与属性面板。历史失败中保留了这个最初定位假设，不改产品代码以使断言变绿。

使用 `twp --project <本仓绝对路径> --json doctor` 后，设置上述两个输入环境变量运行 `run --criterion native-assets-page.roundtrip`。重跑用 `--parent-run-id` 保留原始失败。执行报告、截图和脱敏 trace 由 pytest evidence 自动附到本仓 `.testwithproof/runs`；exports/runs、临时 profiles 和 manifests 均忽略，不提交凭据。`verify` 的截图人审要求保留 pending；可 `observe` 记录 Agent 发现，绝不调用审批代替实际审阅者。

## 已发现的视觉问题

实际截图与 DOM 解码观察：项目页左上 logo `/brand/video-editor-mark.png` 返回 `200 text/html` 的 SPA 回退，`img.complete=true/naturalWidth=0`。来源 `web/src/features/applications/definitions.ts` 的品牌图路径，通用隔离构建实际包含 `/app-icon.svg`，不含个人品牌目录。宽窄/明暗均可见，虽未产生 API 失败也不能称视觉全好。已报告主任务/UI 负责人；本任务未改共享 UI，完整截图等待人工审阅。

原始 lineage：`22b266ea`/`9f306506` 为共享脱敏器缺 fflate 的执行器载入失败；`705334ee` 页面已完成但 wrapper 错计六项而实际五个语义类别；`a1f51672` 为错误把批量预设面板当现值读取；修正后 `2026-12-05T10-38-43-412Z-c5711c39` 执行通过、5类操作+重启检查通过，图/trace与人审未自动认可。后续以 current/integrity verify 和导出报告为准。

音频/视频/字体页面、Library import UI、正式 payload/setup/安装均未据 PNG 流程宣告完成；目录保留未测条目。

## 公共图标降级修复的复验规则

保留上述旧 `b3e3e11e`/旧截图观察，不用新的运行覆盖历史。公共 UI `81e9425` 改为可选品牌图解码失败时显示当前应用的 inline BrandIcon SVG；Video `26ae900` 将精确 UI pin 更新为该提交。本仓仅加强验收，不修改 Core/UI/pin：四种项目页组合（1440/390px × 浅色/深色）等待无可见 `complete && naturalWidth==0` 图片，明确检查 `.workshop-brand > span > svg.lucide-film` 可见且原破图 img 已被替换，随截图记录 `branding` 四项事实。

原素材闭环、普通账号 SSO、完整 SHA、刷新/重启后的抠像继承与删除守卫全部保留；Go 二进制仍复用通过 HTTP11 的固定版本且核业务源码相同，页面从新的已提交 Video HEAD 与 `81e9425` pin 隔离构建。TWP 最终执行/当前版本/完整性与人工待审状态以新导出报告为准，不提前审批截图。
