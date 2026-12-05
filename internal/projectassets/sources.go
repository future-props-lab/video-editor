package projectassets

import (
	_ "embed"
	"encoding/json"
	"path"
	"strings"
	"sync"
)

//go:embed rules.json
var sourceRules []byte
var editable = sync.OnceValue(func() map[string]bool {
	var rules struct {
		Extensions []string `json:"extensions"`
	}
	if err := json.Unmarshal(sourceRules, &rules); err != nil {
		panic(err)
	}
	out := map[string]bool{}
	for _, extension := range rules.Extensions {
		out[extension] = true
	}
	return out
})

func EditableFilename(filename string) bool {
	base := path.Base(filename)
	dot := strings.LastIndexByte(base, '.')
	// pathlib.Path('.mp4').suffix is empty; path.Ext alone would accept it.
	if dot <= 0 || dot == len(base)-1 {
		return false
	}
	return editable()[strings.ToLower(base[dot:])]
}

type Source struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Kind        string `json:"mediaKind"`
	MIME        string `json:"mimeType"`
	Application string `json:"sourceApplication"`
}

func SourceApplication(visual, galgame string) string {
	if galgame != "" {
		return "galgame-workshop"
	}
	if visual != "" {
		return "visual-workshop"
	}
	return "file-library"
}
