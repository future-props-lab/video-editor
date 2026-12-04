package httpapi

import (
	"github.com/future-props-lab/fpl-core/apphost"
	"net/http"
)

// InstallAssistantOperations publishes only reads implemented by this provider.
// Public IDs preserve the original automation contract; data stays in this app.
func InstallAssistantOperations(mux *http.ServeMux, peers ...*apphost.PeerRoutes) error {
	return apphost.InstallAssistantOperations(mux, []apphost.ReadOperation{
		{ID: "video.list_projects", Resource: "video", Path: "/v1/video-editor/projects", Summary: "列出本账号剪辑项目"},
		{ID: "video.get_project", Project: true, Resource: "video", Path: "/v1/video-editor/projects/{project_id}", Summary: "读取本账号剪辑项目"},
		{ID: "video.get_timeline", Resource: "video", Path: "/v1/video-editor/projects/{project_id}/timeline", Summary: "读取本账号时间线"},
		{ID: "video.list_assets", Resource: "video", Path: "/v1/video-editor/projects/{project_id}/assets", Summary: "读取本账号项目素材"},
	}, peers...)
}
