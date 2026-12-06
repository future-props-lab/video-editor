<div align="center">

# 视频剪辑工坊

**把散落的镜头，剪成一段完整的故事。**

<sub>Video Editor · Future Props Lab</sub>

<p>
  <a href="#quick-start">快速开始</a> ·
  <a href="#showcase">功能展示</a> ·
  <a href="#documentation">使用文档</a> ·
  <a href="#ecosystem">更多工坊</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/cover-dark.webp" />
  <img src="docs/images/readme/cover.webp" alt="视频剪辑工坊首页：标题、操作入口与演示项目（已脱敏）" width="100%" />
</picture>

</div>

在多轨时间线上编排画面、声音与字幕，精确调整片段、查看预览，再通过 FFmpeg 导出视频。视觉创作与剧情演出的素材，也能继续进入剪辑。

## 创作亮点

| 能力 | 你可以做什么 |
| --- | --- |
| **多轨剪辑** | 画面、字幕与声音分轨编排。 |
| **精确编辑** | 分割、修剪、复制、吸附与波纹删除。 |
| **画面与声音** | 位置、缩放、透明度、音量和关键帧。 |
| **预览与交付** | FFmpeg 预览、视频导出和分段导出。 |

**使用流程**：导入素材 → 编排多轨时间线 → 调整画面、字幕与声音 → 预览 → 导出视频或片段。

<a id="showcase"></a>

## 看看实际工作界面

### 故事的节奏，在时间线上看得见

把画面、对白与字幕放到各自的轨道上，查看片段的前后关系，逐帧推进、分割、移动与修剪。

<a href="docs/images/readme/timeline.webp"><img src="docs/images/readme/timeline.webp" alt="视频剪辑工坊：故事的节奏，在时间线上看得见" width="100%" /></a>

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>让字幕与画面各就其位</strong><br /><br />
      <a href="docs/images/readme/text.webp"><img src="docs/images/readme/text.webp" alt="让字幕与画面各就其位" width="100%" /></a>
      <p>编辑文字、字号、颜色和位置，让标题、对白与画面共同完成表达。</p>
    </td>
    <td width="50%" valign="top">
      <strong>声音也有自己的节奏</strong><br /><br />
      <a href="docs/images/readme/audio.webp"><img src="docs/images/readme/audio.webp" alt="声音也有自己的节奏" width="100%" /></a>
      <p>查看音轨与波形，调整片段音量和时间位置，把声音和画面一起组织起来。</p>
    </td>
  </tr>
</table>

### 从时间线，走到可交付的视频

在编辑器里设置并提交导出，也能选择片段导出，把阶段成果交给下一步创作。

<a href="docs/images/readme/export.webp"><img src="docs/images/readme/export.webp" alt="视频剪辑工坊：从时间线，走到可交付的视频" width="100%" /></a>

配图来自公开演示项目「海风书屋」。封面为已脱敏的实际首页，功能图为实际界面；模型能力需配置对应服务。

<a id="quick-start"></a>

## 开始你的第一次创作

准备 Git、Python 3.11+、Node.js 22.12+、pnpm、uv 和 FFmpeg/ffprobe，然后执行：

```sh
git clone https://github.com/future-props-lab/video-editor.git
cd video-editor
pnpm run setup --desktop
pnpm --dir desktop start
```

安装脚本会按 `fpl-core.lock.json` 获取固定版本的公共 Core，并准备依赖和界面，无需手动克隆 Core。桌面入口将公共能力内嵌运行。当前桌面支持范围、构建说明与验收状态见[桌面文档](docs/desktop.md)。

<a id="documentation"></a>

## 使用与开发文档

| 入口 | 内容 |
| --- | --- |
| [使用、运行与维护](docs/usage-and-maintenance.md) | 源码安装、兼容服务、账号、存储、迁移与恢复 |
| [桌面开发与构建](docs/desktop.md) | 桌面运行、支持范围与当前交付状态 |
| [DSH 插件接入](docs/PLUGIN.zh.md) | 通过 DeepSeek Harness 连接与使用 |
| [验证记录](.agent-workbench/verification/README.md) | 已验证能力与实际验收边界 |
| [展示素材说明](docs/readme-media.md) | 封面来源、示例内容和功能图对应关系 |


<a id="ecosystem"></a>

## 让创作继续

[视觉创作工坊](https://github.com/future-props-lab/visual-workshop) · [演示工坊](https://github.com/future-props-lab/presentation-workshop) · [思绪工坊](https://github.com/future-props-lab/thought-workshop) · [Galgame 工坊](https://github.com/future-props-lab/galgame-workshop) · [录音标注工坊](https://github.com/future-props-lab/audio-annotation)

公共能力：[FPL Core](https://github.com/future-props-lab/fpl-core) · 整套项目：[未来道具研究所](https://github.com/future-props-lab/fpl-workspace)


目录与文件归档说明见[目录导航](.agent-workbench/structure.md)。
