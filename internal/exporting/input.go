package exporting

import (
	"bytes"
	"encoding/json"
)

func requestFields(raw json.RawMessage, required []string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, invalid("导出输入必须为对象")
	}
	for _, key := range required {
		if value, exists := fields[key]; !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, invalid("导出输入缺少必要字段")
		}
	}
	for _, key := range []string{"preset", "startUs"} {
		if value, exists := fields[key]; exists && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, invalid("导出选项不能为null")
		}
	}
	return fields, nil
}
func ParsePreview(raw json.RawMessage) (PreviewInput, error) {
	result := PreviewInput{Preset: "1080p30"}
	if _, err := requestFields(raw, []string{"expectedRevision"}); err != nil {
		return result, err
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, invalid("导出预检输入无效")
	}
	return result, result.Validate()
}
func ParseCreate(raw json.RawMessage) (CreateInput, error) {
	result := CreateInput{PreviewInput: PreviewInput{Preset: "1080p30"}}
	if _, err := requestFields(raw, []string{"expectedRevision", "requestId", "previewFingerprint"}); err != nil {
		return result, err
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, invalid("成片请求输入无效")
	}
	return result, result.Validate()
}
