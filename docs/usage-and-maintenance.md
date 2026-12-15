<!-- Original operational documentation retained during the README showcase refresh. -->

[← 返回项目首页](../README.md)

# 视频剪辑工坊

独立应用服务、迁入的 FPL 界面和 DeepSeek Harness 插件。默认端口 **9361**，交付分支 **main**。多轨时间线、精确编辑、素材处理、FFmpeg 渲染、预览、分段导出和视觉工坊交接。

应用拥有业务、素材与任务；**未来道具研究所（Core 0.5.0+）**统一管理账号和公共模型能力。运行不依赖 FPL 源码或其他应用的私有数据库。

## 独立源码安装与联合开发

只克隆本仓库即可。准备 Git、Python 3.11+、Node.js 22.12+、pnpm、uv 和 FFmpeg/ffprobe 后执行：

```sh
pnpm run setup --desktop
pnpm --dir desktop start
```

安装脚本自动获取 `fpl-core.lock.json` 指定的完整提交（当前为 `63018dae000da4b498fa91998ed4466f0bd14224`），安装 Core Python 包并构建公共 UI，无需手动克隆 Core。省略 `--desktop` 可只准备后端和 Web 构建；下面的旧独立服务入口仍需要连接外部 Core。

联合开发显式使用 `pnpm run setup --desktop --core-source ../fpl-core`；重新执行不带 `--core-source` 的 setup 即切回固定版本。来源选择位于忽略的 `.runtime/`，不会改写仓库依赖锁。更多说明见[桌面开发与构建](desktop.md)。

## 兼容独立服务安装与启动

需要 Node.js 22+、pnpm、uv 和 FFmpeg/ffprobe。

```sh
pnpm run setup
pnpm start
```

首次连接：在 Core 仓库运行 `pnpm dashboard --no-open --output /安全目录/core-login.json` 获取一次性登录文件；在本仓库运行：

```sh
.runtime/venv/bin/python -m fpl_video.cli connect-core --launch-file /安全目录/core-login.json
pnpm open
```

登录文件必须为仅所有者可读的普通文件。每次连接另一个应用前重新生成一次登录文件。应用登录使用 Core 账号，不建立另一套密码。Core 的“账号与授权”可设置初始账号密码、创建账号、重置密码及撤销授权。

启动后打开 [本机应用](http://127.0.0.1:9361/apps/video-editor)，并会在该账号的 Core 应用目录登记。另一个账号首次使用时，通过 Core 登录本应用，保存与前一个账号隔离的状态。`pnpm status` 查看状态，`pnpm stop` 优雅停止；未启用插件托管时使用 pnpm stop 停止应用。

## DSH 插件与发布包

```sh
pnpm pack:plugin
pnpm release:service
```

产物在 `.runtime/packages/`。在 DSH 中安装插件 tarball，配置 `endpoint` 和初始化生成的 `.runtime/application/plugin.json` **绝对路径**。详见 [插件安装](PLUGIN.zh.md)。插件通过本应用公开启动器管理启停，并登记入口与工具。

`src/icon.svg` 是可分发的通用回退。此机器的应用头像放 `.runtime/assets/brand/video-editor-mark.png`，本地打包器会使用它；头像不提交到 Git。服务页面、Core 卡片和浏览器 favicon 使用同一个应用头像入口。

## 账号、状态与恢复

`.runtime/` 保存正式环境、构建、密钥、配置、素材和数据库；`.local/` 只保存可重建的验收产物。新应用从空状态启动，不自动读取旧 FPL 数据或改写原文档中心。

既有独立应用在显式 connect-core 时把 Core 初始账号投影到原 owner ID，保留原项目、素材、Core 桥及任务回执；其他账号使用自己的 owner ID 和模型执行账本。

长任务保留 CAS、幂等请求和持久回执。Core 提交结果未知时不自动重发付费请求；跨应用交接沿用 prepare/commit/abort 和持久恢复。未安装的目标应用会明确返回暂不可用。跨应用使用同一个 Core 账号，源和目标均需获得该账号授权。

## 片段头尾转场

选择单个音频、视频或图片片段后，在属性面板分别调整片段头和片段尾。音频启用后为音频淡化，使用“关闭”移除；视频和图片默认交叉淡化，使用“取消”移除，也可以从效果库选择或更换效果。

修改持续时间并移开输入焦点后保存，可以撤销、重做；关闭后尚未启用的边只保留时长草稿。锁定轨道的片段不能修改。应用使用现有 `setTransition` 操作保存时长，保留效果的方向、缓动等设置，并记录原效果供撤销；保存完成后重开项目仍保留结果。

## 开发与验证

```sh
pnpm test
pnpm test:go
pnpm --dir web test
pnpm build
```

这些入口分别检查 DSH 插件、Go 业务、前端和通用构建，`pnpm test` 不包含 Go 或前端测试。本机已有品牌资源时，将构建命令换为 `pnpm build:local`。按改动选择相关检查，报告实际运行的命令、结果和未覆盖部分；历史 Python 来源测试数量不作为当前 Go 应用的验收结果。

专用合成与媒体测试还需按[引擎说明](../engines/video/README.md)准备隔离环境，并设置测试要求的 `FPL_VIDEO_ENGINE_PYTHON`、`FPL_VIDEO_ENGINE_TOOL_DIRECTORY`；未配置时这类测试会跳过，不能据此报告引擎验证通过。

源码来源、SHA256 和迁入范围见 [迁移说明](../.agent-workbench/requirements/%E8%BF%9B%E8%A1%8C%E4%B8%AD/migration.md)、[source-extraction.json](../.agent-workbench/maintenance/extraction/source-extraction.json)、[web-extraction.json](../.agent-workbench/maintenance/extraction/web-extraction.json) 和 [test-extraction.json](../.agent-workbench/maintenance/extraction/test-extraction.json)。接口归本仓库所有；通过公开 Core HTTP/WS 使用基础能力，不导入 Core 私有实现。

## 配对恢复

在原 Core 账号下重新生成一次性登录文件，再运行 `connect-core --renew-identity --launch-file ...` 可显式撤销旧应用身份并重新登记。该动作保留业务数据，并将旧身份配置留在状态目录的 `identity-recovery/`。不会自动把私人数据移交给另一个 Core 账号或新的空 Core 配置；这种情况应恢复原配置。普通的“撤销授权”只需再次用该账号登录应用即可重新授权。


## 统一存储与显式旧数据导入

本插件的 DSH 列表标题为 `dsh-fpl-video-editor`。Core 配置统一存储后，服务默认使用根目录下 `workshops/dsh-video-editor/`；显式 `--state-root` 保留隔离用途。代码、环境与构建仍在安装目录 `.runtime/`，未找到已配置磁盘时拒绝创建空库替代。

公开维护命令为 `.runtime/venv/bin/python -m fpl_video.cli storage-location|storage-info|storage-check|storage-export|storage-import`。导出明确提供 `--state-root`、`--storage-output`、`--storage-receipt`，先正常停服务。导入明确提供 `--storage-bundle`、`--storage-owners`、`--transfer-key-file`；通过所属服务锁、字段检查、稳定冲突映射、原件摘要和外键检查合并，保留原有项目。回执绑定不可变快照，支持中断恢复与幂等重复导入。来源账号映射由 Core 的受保护维护步骤提供。

服务切换期间拒绝业务写入。DSH 连接器使用公开路径定位合同解析当前凭据文件，不持有业务库。迁移后继续通过 Core 核验账号与授权；原站不双向同步，旧历史不自动重放付费或外部写入。


## 插件连接、就绪与解绑

`manageService` 默认 `false`，连接已启动的本工坊。启用插件仅登记能力并观察 `/ready`，不启动应用；服务不可用时保留未就绪登记，恢复就绪后更新页面入口。就绪观察核对本应用标识，不替代业务请求的账号与授权检查。

高级启停须显式选择本工坊已安装的 `goExecutable` 与既有 `goDataRoot`，按需提供 `goWebRoot` 和 `goEnvironment`，并设置 `manageService: true`；首次业务请求才按公开入口请求启动。启动不初始化或迁入账号和数据，不重放结果未知的任务。`credentialFile` 指向本工坊初始化生成的私有 `plugin.json`。

关闭、卸载插件仅取消本次就绪观察、解绑能力与服务句柄，不停止工坊进程，不取消已提交任务。应用启停仍通过所属工坊公开入口管理。公共观察机制和重试边界见 [Core 应用就绪观察](https://github.com/future-props-lab/fpl-core/blob/main/packages/js/runtime/dsh/README.md#应用就绪观察)。

## DSH 托管安装与原生工具（候选）

> 以下保留旧 Python 托管候选的历史记录，不适用于当前 Go 工坊，不作为安装、配对或启停步骤；当前流程见本文「独立源码安装与联合开发」及「插件连接、就绪与解绑」。

macOS 用户可在 DSH `0.2.2-rc.1` 或 `0.2.2-rc.5` 中启用 Core 和本插件，进入设置 → **FPL 安装与连接**，依次安装 Core、本工坊并授权当前账号。请使用同一批包含托管安装与原生工具接口的 Core 候选包；旧 Core 0.5 包不包含这些新接口。安装会准备固定 Python 3.13.15 和锁定依赖；媒体操作另需 FFmpeg / ffprobe。

`pnpm pack:plugin` 生成自带服务源码与已编译界面的 `.runtime/packages/*.tgz`，不再写入本机服务路径。代码环境与业务数据分开；原来的独立服务启动、`serviceDirectory`、`manageService=false` 和手动配对继续可用。安装授权通过本工坊公开 `connect-core --authorization-file` CLI 接收私有回执，不迁移旧账号数据。

原生工具由提供方 `native-tools.config.json` 白名单选择，通过 `pnpm tools:generate` 从本工坊公开契约生成；`src/workflow.md` 随插件登记为可选 DSH Skill。通用 request 工具继续保留。先读当前 revision，编辑时传版本与请求 ID，长任务凭回执查询；未知结果不自动重提。文件通过 Core 资源交接，传输有摘要和 256 MiB 上限。

本次为未发布候选，源码暂保留现有版本号；正式发布前须分配新版本、提高最小 Core 依赖并复验包摘要。

## 片段的初始位置与变换

在素材面板双击图片或视频加入时间轴；「添加文字」可选择底部字幕、居中标题或普通文字，也可添加「纯色黑幕」。字幕文件通过「添加文字 → 导入字幕文件」预览条数和时间码后确认导入。各类型保留原有初始位置：底部字幕与导入字幕使用底部锚点，标题、普通文字和素材片段沿用各自默认布局。

加入片段后可在属性中调整位置与缩放，等待自动保存后重新打开工程核对。「全部 1 倍」仅将视频片段缩放恢复为 1，保留已有位移、旋转、透明度等其他变换；不改写图片、文字或字幕。修改支持撤销与重做。

初始变换由本应用的纯数据模块统一维护，不从预览或编辑控制器反向获取。每个创建的片段均复制默认对象；已有或部分变换的编辑与撤销继续保持原操作形状，不在普通编辑时偷偷补齐或迁移旧片段。

## 本机原版加载动画

`pnpm build:local` 使用 `.runtime/assets/brand/loading/` 中完整的 12 个原 FPL 加载素材，显示红莉栖跑步与八件悬浮道具。素材缺失时构建停止；安装原品牌包后再构建。整页连接、打开工坊使用 page 加载状态，页面内部跳转使用 region；延迟显示、后台暂停和减少动态效果沿用原版组件。

素材只用于本机，来源与 SHA256 记录在 `.runtime/assets/brand/loading-source.json`。运行与构建不依赖原 FPL 目录；通用分发继续使用 `pnpm build`，不包含个人角色素材。

浏览器刷新也使用原 FPL 的 HTML 首屏加载动画：在 React 与工坊代码下载前即可展示，加载完成后自然交给应用；快速刷新不人为延长等待。


桌面模式使用同进程公共 Core 库，安装后无需单独启动 Core；开发、打包与旧状态导入见[桌面入口](desktop.md)。

## 时间对齐与末尾接续

使用「跳到结尾」后添加素材、纯色黑幕、文字或粘贴片段，已到达的片段末尾会保留精确接点；素材本身不足整帧的尾部不会被普通编辑偷偷截短。30/60 FPS 的逐帧移动和帧对齐按帧号换算时间，避免将取整后的单帧时长反复累加。批量加入素材仍从末尾之后的首个可用帧边界串接。

可按「加入一张默认 5 秒图片 → 跳到结尾 → 添加纯色黑幕」检查接续；等待自动保存，刷新后核对位置，再执行撤销、重做。拖动开启吸附时可贴合已有精确接点；关闭吸附仍需通过轨道放置检查，已有片段重叠继续拒绝。非整帧的旧工程位置、素材原始长度及导入字幕的原时间码和播放头偏移均保持原值。


## 核对长素材与60 FPS工程

长素材先在「素材监视器」核对源长度、逐帧移动及末尾位置，再切换「节目监视器」检查时间轴上的实际裁切与接续。素材帧率、工程的 30/60 FPS 与导出规格分别设置；导出 60 FPS 不等于修改源素材的帧率或长度。

在工程中加入长素材，切换 60 FPS，跳到结尾后接续片段；等待自动保存，再检查撤销、重做和重新打开工程。多轨工程同时核对叠层、字幕及关联音频，确认片段变速后后续位置符合「后续片段跟随」的选择。导出完整工程或选定的视频片段时，分别核对范围与输出规格；整片导出先运行预检，再凭原任务回执核对进度与成片；结果未确认时先查原任务，不反复创建任务。范围、版本和任务字段由本应用[导出接口](go-video-export.md)和[时间线接口](go-timeline.md)定义。

## 核对短片段与空工程预览

尚未加入片段时，播放头停留在零秒，可检查项目底色。时间尺为方便编辑保留的显示范围不代表工程已有内容。加入不足一秒的片段后，使用「跳到结尾」，核对播放头停在片段的实际末尾，再检查「上一帧」「下一帧」和「精确停帧」。导出当前节目帧时，核对最后可见帧，末尾接点与最后可见画面分别检查。

裁短末尾或删除最后一段后，等待自动保存，重新打开工程检查播放头与精确画面，再执行撤销、重做。预览和帧捕获按当前内容的真实时长处理，不把时间尺留白加入工程。尚无片段时，先加入内容再核对成片导出范围。

预览声音时，分别检查同源连续片段的接点、来源时间跳变和轨道静音，再播放、暂停和拖动播放头核对。画面隐藏与声音静音分开操作；连续性、接缝听感和声画同步仍需直接试听。

## 切换预览音源并重新打开工程

试听时先暂停播放，再检查要试听的片段、来源素材和轨道静音状态。切换素材后，分别核对片段开头、连续接点和来源时间跳变的位置，再播放、暂停和拖动播放头检查声音；画面隐藏与声音静音仍分开操作。

离开编辑器前等待自动保存。返回工程后，重新核对当前片段和播放头位置，再开始试听。已有后台成片任务的结果尚未确认时，先按[导出接口说明](go-video-export.md)核对原任务状态与结果，不因切换页面反复创建任务。接缝听感和声画同步仍需直接试听。
