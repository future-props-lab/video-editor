# 独立画面合成引擎

这里只保留 Pillow/NumPy 的确定性画面合成与本机 FFmpeg 帧采样。维护脚本显式提取 14 个纯模块，来源和输出 SHA-256 记录在 `source-manifest.json`。除独立命名空间及 FFmpeg 本地协议限制外保留原算法；不加载旧 HTTP 后端、SQL、身份、任务调度或远程模型。

Python 依赖由 `pyproject.toml`、`uv.lock` 固定。示例环境位于本仓库 `.runtime/engines/video/.venv`，应使用 `uv sync --locked --no-dev --project engines/video` 和明确的 `UV_PROJECT_ENVIRONMENT` 创建；不能把旧后端环境作为正式引擎依赖。

Go 服务显式读取以下配置：

- `FPL_VIDEO_ENGINE_PYTHON`：专用环境 Python 的绝对路径。
- `FPL_VIDEO_ENGINE_SCRIPT`：本目录 `engine.py` 的绝对路径。
- `FPL_VIDEO_ENGINE_TOOL_DIRECTORY`：可信本机 FFmpeg/FFprobe 所在目录，例如 Apple Silicon Homebrew 的 `/opt/homebrew/bin`。

输入/输出为单次 schema 1 JSON。Go 先检查账号、项目和时间线版本，只复制当前帧所需原件到私有临时目录。引擎只接受该目录的普通文件名，并核对素材闭包，不接收业务库路径或账号令牌。输出 PNG 经 Go 验证尺寸和大小后返回。并发最多两帧，单次 45 秒；取消终止整个进程组，清理临时原件，不重试或改写业务状态。

字体 `NotoSansSC-Regular.ttf` 保留原项目固定版本，遵循随附 `OFL.txt`。当前检查包括纯色、透明度、中文文字、图片、抠像对比和视频实际 PTS，共 8 项逐像素源结果对照；另有跨项目素材拒绝。正式服务安装与视频导出任务仍须单独验收。
