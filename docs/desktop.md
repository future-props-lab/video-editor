# 视频剪辑工坊桌面入口

Core 通过公共 Python 包 `fpl-core` 装配在本产品后端进程中；账号、模型、集成与公共 UI 的实现统一维护在公共仓库。用户无需安装或另行启动 Core。

Dock 与窗口使用本应用 Logo；本机有品牌头像时优先使用，否则使用仓库自带的通用图标。

桌面启动后先打开本产品的 Core 首页（`/core/`），点击项目入口进入对应工坊。工坊的“返回首页”回到同一产品的 Core 首页；编辑器的“返回项目列表”仍保留原有含义。

## 开发

独立克隆本仓库后即可安装。需要 Git、Python 3.11+（安装脚本）、Node.js 22.12+、pnpm、uv；后端 Python 由 uv 按项目要求准备。

```sh
pnpm run setup --desktop
pnpm --dir desktop start
```

`setup` 按 `fpl-core.lock.json` 下载固定提交到 `.runtime/core-sources/`，通过 `.runtime/core-source` 选择依赖；自动安装 Python 包、构建公共 UI 和产品界面。无需手动克隆或启动 Core。再次运行默认 setup 会回到固定版本，不会自动跟随 Core 的 main。

联合开发时显式选择本地 Core（保留 editable Python 引用）：

```sh
pnpm run setup --desktop --core-source ../fpl-core
```

本地 Core 的 Python 实现修改后重启产品；公共 UI 修改后重新运行此命令来构建并刷新产品依赖。选择只保存在忽略的 `.runtime` 中，不改提交内的依赖锁。切回固定版本使用 `pnpm run setup --desktop`。更换来源前先退出产品。

升级公共依赖时更新 `fpl-core.lock.json` 的完整提交 SHA；若包版本或依赖变化，同时更新 Python/npm 清单与锁文件，再重新运行 setup 和验收。

默认用户数据目录是 `~/Library/Application Support/FPL/dsh-video-editor`，可用 `FPL_DESKTOP_STATE_ROOT` 指定已有迁移副本。优先使用端口 9361，被占用时自动选择空闲端口。现有配对凭据用于更新回调端口，账号和授权保持稳定。

导航显示完整产品名称；公共页面中的“项目”直接进入本产品项目列表，工坊侧栏返回本产品首页。

## 离线旧数据迁移

先正常停止来源工坊与 Core，再显式导入全新目标；不修改来源或覆盖已发布目标：

```sh
.runtime/venv/bin/python -m fpl_video.desktop_migration \
  --source-state /absolute/old-product \
  --source-core /absolute/old-core \
  --target /absolute/new-desktop-state
```

迁移保存成对快照，清除旧浏览器会话，重新加密 Core 凭据，保留账号、项目、任务和资源标识。未确认的外部任务不自动重提。重复执行保留目标的新写入；转换或发布后中断可以重试恢复。

## 自包含桌面构建

```sh
python3 .runtime/core-source/scripts/package-desktop.py \
  --product . --module fpl_video --application-id dsh-video-editor \
  --title '视频剪辑工坊' --path /core/ --port 9361 --dmg
```

先完成 `pnpm build`。候选放在 `.runtime/desktop/<desktop版本>/`；包括 Python、生产依赖、Core wheel、Electron、媒体工具及界面，不依赖开发源码。已有候选不可覆盖。当前支持 macOS Apple Silicon，本地 ad-hoc 签名不代表公证或公开发布；第三方许可材料与正式签名须在公开分发前完成。验收结果见联合工作区的 TestWithProof 报告，人工审阅由用户完成。

独立 `serve` 与现有 DSH 兼容入口继续保留；新桌面的跨工坊授权和 DSH 直接连接仍待组合验收。
