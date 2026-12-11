package storage

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/video-editor/internal/contracts"
)

// assetOutput is shared by list, CAS conflicts and acknowledged source edits.
// It projects the Source metadata revision separately from immutable Asset.Revision.
func assetOutput(project string, file assets.Asset, row map[string]any) (json.RawMessage, error) {
	base := "/v1/video-editor/projects/" + project + "/assets/" + file.ID
	value := map[string]any{"id": file.ID, "displayName": file.DisplayName, "originalFilename": file.OriginalFilename, "mediaKind": file.Kind, "mimeType": file.MIMEType, "byteSize": file.ByteSize, "processingStatus": row["processing_status"], "probe": row["probe"], "error": row["error"], "defaultEffects": row["default_effects"], "revision": row["revision"], "createdAt": timestamp(file.CreatedAt)}
	if value["probe"] == nil {
		value["probe"] = map[string]any{}
	}
	if value["defaultEffects"] == nil {
		value["defaultEffects"] = map[string]any{}
	}
	for key, source := range map[string]string{"proxyUrl": "proxy_filename", "thumbnailUrl": "thumbnail_filename", "waveformUrl": "waveform_filename"} {
		value[key] = nil
		if stringValue(row[source]) != "" {
			variant := map[string]string{"proxyUrl": "proxy", "thumbnailUrl": "thumbnail", "waveformUrl": "waveform"}[key]
			value[key] = base + "/" + variant
		}
	}
	effects, err := contracts.AssetDefaultEffects(value["defaultEffects"])
	if err != nil {
		return nil, err
	}
	value["defaultEffects"] = effects
	return contracts.Read("VideoEditorAssetOut", value)
}
