package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"net/http"
)

// InstallAssistantOperations publishes declared capabilities implemented by this provider.
// Public IDs preserve the original automation contract; data stays in this app.
func InstallAssistantOperations(mux *http.ServeMux, peers ...*apphost.PeerRoutes) error {
	return apphost.InstallAssistantCapabilities(mux, []apphost.ReadOperation{
		{ID: "video.list_projects", Resource: "video", Path: "/v1/video-editor/projects", Summary: "列出本账号剪辑项目"},
		{ID: "video.get_project", Project: true, Resource: "video", Path: "/v1/video-editor/projects/{project_id}", Summary: "读取本账号剪辑项目"},
		{ID: "video.get_timeline", Resource: "video", Path: "/v1/video-editor/projects/{project_id}/timeline", Summary: "读取本账号时间线"},
		{ID: "video.list_assets", Resource: "video", Path: "/v1/video-editor/projects/{project_id}/assets", Summary: "读取本账号项目素材"},
	}, videoAssistantWrites(), peers...)
}

func videoAssistantWrites() []apphost.WriteOperation {
	return []apphost.WriteOperation{{ID: "video.create_project", Resource: "video", Method: "POST", Path: "/v1/video-editor/projects", Summary: "创建本账号项目（需批准）", BodySchema: map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string", "minLength": 1, "maxLength": 120}}, "required": []string{"title"}, "additionalProperties": false}}}
}
