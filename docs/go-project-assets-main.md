# 提供方 main 装配接口

主代理现已将 `cmd/fpl-video/main.go` 独占交本子任务，以下接线已实际合入；本文保留组件/清理合同供复核。业务 SQL/operational ledger 已由现有 schema.Registry 显式初始化；以下仅准备已初始化 rendering 根中的新 Go-owned 运行 namespace，不启动引擎。

在已有 `store`、`files`、`filesDB` 与导出控制器后装配：

```go
mediaRuntime, err := projectassets.PrepareMediaRuntime(ctx, filepath.Join(runtime.Root, "rendering"))
// error: 关闭已打开资源并返回；不收养未知目录或缺失业务库。
assetIntakes := storage.NewProjectAssetIntakes(store)
assetPublication, err := storage.NewProjectAssetPublication(ctx, filesDB)
mediaEngine := projectassets.NewMediaEngine(projectassets.MediaConfig{
    Python: os.Getenv("FPL_VIDEO_ENGINE_PYTHON"),
    Script: os.Getenv("FPL_VIDEO_MEDIA_ENGINE_SCRIPT"),
    ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY"),
    Staging: mediaRuntime.Engine,
})
media, err := projectassets.NewMediaManager(projectassets.MediaManagerConfig{
    Renderer: mediaEngine, Originals: files,
    Delivery: storage.ProjectMediaDelivery{Store: assetIntakes, Files: mediaRuntime.Artifacts},
    Artifacts: mediaRuntime.Artifacts, Journal: mediaRuntime.Journal,
    TemporaryRoot: mediaRuntime.Temporary,
})
assetController := projectassets.NewIntakeController(projectassets.IntakeControllerConfig{
    Repository: storage.ProjectIntakeControllerStore{
        Store: assetIntakes, Publication: assetPublication, Originals: files,
    },
    Publication: assetPublication, Originals: files,
    Stager: projectassets.CoreOriginalPreparer{Store: files},
    Journal: mediaRuntime.Journal, Media: media,
})
if err := assetController.Recover(ctx); err != nil && !projectassets.MediaUnconfirmed(err) {
    // 无当前 executor；关闭本批资源后返回错误，保留未知磁盘证据。
}
(httpapi.ProjectAssets{
    Sources: assetSources,
    Submitter: assetController, Records: store,
    UploadTemporaryRoot: mediaRuntime.Temporary,
    Variants: storage.ProjectAssetVariants{
        Store: assetIntakes, Originals: files,
        Artifacts: mediaRuntime.Artifacts, Journal: mediaRuntime.Journal,
    },
}).Install(mux)
```

代码中的每个 `err` 均由 main 检查，示例省略重复清理样板。添加 `internal/projectassets` import；不重复注册现有 ProjectAssets 来源路由。

- `closeApp` 先 `assetController.PauseAndDrain(drain)`；未知返回 error，保持仍拥有资源的服务。确认停止后 `media.Close()`、`mediaRuntime.Close()`，再原 journal/database cleanup。不要在子 worker 未确认时提前关库。
- 既有 EditorBarrier 保存后检查回调同时 drain 导出与 assetController，再读 StopChecks；对应 defer `assetController.Resume()`，与当前 exports.Resume 一样仅恢复内部接收，公开写入仍由 editor barrier 显式 resume 控制。
- Source StopChecks 已含所有 kind 的原 Task 与 intake 表。`MediaActivity` 是未来项目/素材 DELETE 的原事务守卫事实；当前没有新增 DELETE，不宣称已有删除保护。
- `FPL_VIDEO_MEDIA_ENGINE_SCRIPT` 必须由正式载荷明确声明为同 HEAD 的 `engines/video/media_engine.py`；不得借旧 Python HTTP 或自动 fallback。未配真实引擎时接口在准入前 503，不创建 queued 工作。
- 原上传字段 `upload`、200 MiB、服务端 reserve UUID32；复制 JSON `assetIds`，1–100、按原规则排序。HTTP parser 与 Actor/CSRF 有独立回归；Go 内业务与实际 ffmpeg 链通过，但合入前仍不宣称五服务正式安装/真实 Core HTTP 或浏览器页面通过。

## 已提交原生入口验收

`aafb9e4` 已完成上述入口装配。`scripts/verify-native-project-assets.py` 从已提交提供方快照构建，固定 Core `beb4eba`（生产模式，无 development-local-session）、Kit `5feda96`；生成普通账号经真实密码登录和 SSO，绝不使用测试身份替身。

2026-12-05 隔离运行 `.local/video-project-assets-native/runs/go-pages-vlkwd9sd/report.json` 的 7 项全部通过：1,575,540 字节 PNG 流式上传/原件 SHA；本地引擎派生成品；公共文件库幂等与独立项目复制；Range/HEAD/ETag；插件只读拒绝/轮换/撤销；应用会话注销与重新 SSO；公开 CLI 停止并同根重启后元数据及字节不变。两个服务最终均 `running=false,ready=false,pid=0`。完整 Video race 在相同不可变源快照先前运行通过，重跑复用记录二进制 SHA，0 模型调用。

这是公开 HTTP/CLI 验收；真实浏览器、正式载荷清单与正式安装另行验收。该快照尚不包含后续素材 retry/PATCH/DELETE。
