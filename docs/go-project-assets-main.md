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
