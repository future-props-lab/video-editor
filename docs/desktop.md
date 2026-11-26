# 视频剪辑工坊桌面入口

Core 通过公共 Python 包 `fpl-core` 装配在本产品后端进程中；账号、模型、集成与公共 UI 的实现统一维护在公共仓库。用户无需安装或另行启动 Core。

## 开发

先在联合工作区构建公共 UI，再准备本产品依赖：

```sh
pnpm --dir ../fpl-core/web exec vite build --config vite.library.config.ts
pnpm setup
pnpm --dir web install --frozen-lockfile
pnpm --dir desktop install --frozen-lockfile
pnpm --dir desktop start
```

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
python3 ../fpl-core/scripts/package-desktop.py \
  --product . --module fpl_video --application-id dsh-video-editor \
  --title '视频剪辑工坊' --path /apps/video-editor --port 9361 --dmg
```

先完成 `pnpm build`。候选放在 `.runtime/desktop/<desktop版本>/`；包括 Python、生产依赖、Core wheel、Electron、媒体工具及界面，不依赖开发源码。已有候选不可覆盖。当前支持 macOS Apple Silicon，本地 ad-hoc 签名不代表公证或公开发布；第三方许可材料与正式签名须在公开分发前完成。验收结果见联合工作区的 TestWithProof 报告，人工审阅由用户完成。

独立 `serve` 与现有 DSH 兼容入口继续保留；新桌面的跨工坊授权和 DSH 直接连接仍待组合验收。
