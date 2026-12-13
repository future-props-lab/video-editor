# 预览音频资源与开发重放

节目预览由三层组成：`previewAudioChains.ts` 按时间线与源位置分组；`VideoEditorPreviewAudio.tsx` 持有每条链的媒体节点与可选滤波图；`VideoEditorPreview.tsx` 装配当前画面、播放头和这些组件。资源属于组件实例及调用方的 chain key，不属于共享服务或全局缓存。

## 重放与最终释放

滤波转场第一次需要图时才创建 AudioContext；普通音频不创建图。同 key 的来源变化继续使用同一媒体元素和图，key 改变或真正卸载时释放旧图。移除滤波转场不立即销毁图，原默认滤波和增益策略保持。

React StrictMode 在开发阶段会重放 effect。不能立即关闭 Context，再给同一个媒体元素创建新的 MediaElementSource：原生绑定具有唯一性。组件在 cleanup 时捕获自己持有的图，排队到一个 microtask 后核对挂载状态与图身份；同步重放重新取得所有权时取消最终关闭。真正卸载且身份仍相同才先清引用、再关闭一次，避免多个排队 cleanup 重复释放。

| 已有图的变化 | 结果 |
| --- | --- |
| 同步 effect cleanup / setup 重放 | 保留同一图与同一媒体绑定 |
| 同 key 更换来源 | 使用原图，更新媒体来源 |
| key 改变或真正卸载 | 一个 microtask 后最终关闭原图一次 |

这只声明该组件的重放与释放边界，不代表整个编辑器已启用或全面通过 StrictMode。生产入口不因该修复启用 StrictMode；450ms 同步容差、播放、暂停、源时间、增益与滤波计算保持既有策略。

## 复验依据

[StrictMode 回归](../web/tests/preview-audio-strict-mode.test.tsx)使用真实 React 重放、禁止同 media 重复绑定的边界替身；[原媒体生命周期回归](../web/tests/preview-audio-lifecycle.test.tsx)继续核对播放、暂停、source/key、时钟与关闭。原生浏览器另检查旧失败、新重放、立即卸载、延迟启用滤波、同源切换及最终 native closed。effect 单元测试不能代替原生绑定约束、实际 Electron 或听感验收。

正常操作仍按[音源切换与重开说明](usage-and-maintenance.md#切换预览音源并重新打开工程)检查；结果未确认的后台任务查询原任务，不通过刷新反复创建。
