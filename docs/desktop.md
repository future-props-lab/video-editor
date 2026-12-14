# 桌面与本地运行

本工坊运行一个 Go 业务进程，进程内装配自己的 Core。默认端口 9362；账号、密钥、模型、任务和文件属于本工坊的数据根。公共桌面壳来自 Core 的 `packages/js/runtime/desktop`。

在 `web/` 下单独运行 `pnpm exec vite --host 127.0.0.1` 时，`/v1` 默认代理到本工坊的 `http://127.0.0.1:9362`。显式指定的开发代理目标仍优先。单独运行 Vite 不会启动 Go 服务，也不会代办登录。验证账号和写入时，请从本工坊 Go 服务提供的同源页面进入，使用实际配置的端口。

```sh
pnpm run setup --desktop --core-source ../fpl-core
pnpm build:web
go build -o .runtime/bin/fpl-video ./cmd/fpl-video
.runtime/bin/fpl-video init --data-root /absolute/new-workspace --port 9362
.runtime/bin/fpl-video start --data-root /absolute/new-workspace --port 9362 --web-root /absolute/web
.runtime/bin/fpl-video status --data-root /absolute/new-workspace
.runtime/bin/fpl-video stop --data-root /absolute/new-workspace
```

`init` 只面向明确的新目录。普通启动只打开已有库，不升级、不接管来源、不重提未知远端任务。媒体与 Agent 执行需要明确声明的引擎环境；正式程序安装会准备私有引擎与媒体工具。源码入口读取本仓库 `.runtime/local-source.json` 的私有 version 2 配置。

`pnpm start`、`pnpm open`、`pnpm status`、`pnpm stop` 使用当前 Go 源码启动器。桌面保存、窗口与后端所有权、未知任务恢复遵循 [Core 桌面生命周期说明](https://github.com/future-props-lab/fpl-core/blob/main/docs/desktop-lifecycle.md)。插件启用只注册，业务请求可按明确配置启动；停用插件只解绑。

既有外部 Core 根应通过提供方显式停止、保全和 `migrate-embedded` 迁入，不可用新 `init` 覆盖。停止状态下的业务与 Agent 配置转换使用 `upgrade`。具体数据边界见 Core 的 `docs/embedded-go.md`。


## 保存失败时关闭窗口

关闭前先等待编辑器保存完成。若保存失败，关闭确认默认返回编辑；选择「返回编辑」保留窗口，先核对服务器快照和未保存操作。结果不明的编辑不会因返回窗口自动重放。

只有明确选择「仍然关闭」才放弃当前窗口未确认保存的操作。再次打开工程时以服务器已保存版本为准；需要保留的修改请重新核对后编辑并等待保存。开发控制器管理服务时，关闭窗口不代表关闭其管理的后端；正式后端启停仍遵循应用的停止与任务屏障。


## 多窗口与异常退出后的核对

当前窗口保存成功不代表服务可以停止；其他窗口仍在输入、存在未保存操作时，后端退出可能被阻止。若看到「当前窗口已保存，服务退出尚未完成」，先选「返回应用」检查其他窗口和任务，再决定是否「重试停止」。这不是放弃另一个窗口编辑的授权。

意外退出后重新进入原工作区，先核对服务器已保存的工程版本，再继续编辑。已确认保存的内容与尚未确认写入的输入分开核对；未保存内容不保证能从崩溃中恢复。托管开发窗口关闭与应用自己拥有后端时的退出方式不同，以当前启动方式和状态为准，不停止来源不明的进程。
