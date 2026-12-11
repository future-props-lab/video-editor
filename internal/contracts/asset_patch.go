package contracts

import (
	"bytes"
	"encoding/json"
	"io"
	"math/big"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type AssetPatch struct {
	Expected    json.Number
	DisplayName *string
	Effects     json.RawMessage
}

func assetPatchInvalid() error {
	return fault.New(422, "validation_error", "素材设置不符合输入约定")
}
func ParseAssetPatch(raw json.RawMessage) (AssetPatch, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil || m == nil {
		return AssetPatch{}, assetPatchInvalid()
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return AssetPatch{}, assetPatchInvalid()
	}
	expected, ok := sourcevalue.Integer(m["expectedRevision"])
	if !ok {
		return AssetPatch{}, assetPatchInvalid()
	}
	n, ok := new(big.Int).SetString(expected.String(), 10)
	if !ok || n.Sign() < 0 {
		return AssetPatch{}, assetPatchInvalid()
	}
	result := AssetPatch{Expected: expected}
	if value, present := m["displayName"]; present {
		name, ok := value.(string)
		if !ok || !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 255 {
			return AssetPatch{}, assetPatchInvalid()
		}
		name = textutil.Trim(name)
		if name == "" {
			return AssetPatch{}, assetPatchInvalid()
		}
		result.DisplayName = &name
	}
	if value, present := m["defaultEffects"]; present {
		effects, ok := value.(map[string]any)
		if !ok {
			return AssetPatch{}, assetPatchInvalid()
		}
		if value, present := effects["chromaKey"]; present && value != nil {
			chroma, ok := value.(map[string]any)
			if !ok {
				return AssetPatch{}, assetPatchInvalid()
			}
			if v, present := chroma["enabled"]; present {
				v, ok := sourcevalue.Bool(v)
				if !ok {
					return AssetPatch{}, assetPatchInvalid()
				}
				chroma["enabled"] = v
			}
			for _, key := range []string{"similarity", "softness", "despill"} {
				if value, present := chroma[key]; present {
					v, ok := sourcevalue.Float(value)
					if !ok {
						return AssetPatch{}, assetPatchInvalid()
					}
					chroma[key] = v
				}
			}
		}
		normalized, err := AssetDefaultEffects(effects)
		if err != nil {
			return AssetPatch{}, err
		}
		result.Effects = normalized
	}
	if result.DisplayName == nil && result.Effects == nil {
		return AssetPatch{}, assetPatchInvalid()
	}
	return result, nil
}
func (p AssetPatch) JSON() (json.RawMessage, error) {
	return json.Marshal(struct {
		Expected json.Number     `json:"expectedRevision"`
		Name     *string         `json:"displayName"`
		Effects  json.RawMessage `json:"defaultEffects"`
	}{p.Expected, p.DisplayName, p.Effects})
}
func (p AssetPatch) HasChroma() bool {
	if p.Effects == nil {
		return false
	}
	var effects map[string]json.RawMessage
	_ = json.Unmarshal(p.Effects, &effects)
	raw := effects["chromaKey"]
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func (p AssetPatch) Validated() (AssetPatch, error) {
	value := map[string]any{"expectedRevision": p.Expected}
	if p.DisplayName != nil {
		value["displayName"] = *p.DisplayName
	}
	if p.Effects != nil {
		value["defaultEffects"] = p.Effects
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return AssetPatch{}, assetPatchInvalid()
	}
	return ParseAssetPatch(raw)
}

// AssetDefaultEffects preserves Source's declared float serialization, including
// nested defaults, for persisted metadata as well as newly supplied effects.
func AssetDefaultEffects(value any) (json.RawMessage, error) {
	if value == nil {
		value = map[string]any{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	bundle, err := reads()
	if err != nil {
		return nil, err
	}
	normalized, err := bundle.NormalizePython("VideoEditorDefaultEffects", raw)
	if err != nil {
		return nil, err
	}
	return bundle.Project("VideoEditorDefaultEffects", normalized)
}
