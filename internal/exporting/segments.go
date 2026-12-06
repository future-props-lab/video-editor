package exporting

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"os"
	"strings"
	"unicode/utf8"
)

type Segment struct {
	Label      string          `json:"label,omitempty"`
	Asset      string          `json:"asset_id"`
	Filename   string          `json:"filename"`
	SourceUS   int64           `json:"source_in_us"`
	DurationUS int64           `json:"duration_us"`
	Rate       float64         `json:"playback_rate"`
	Resolution string          `json:"resolution"`
	FPS        json.RawMessage `json:"fps"`
	Quality    string          `json:"quality"`
	Audio      string          `json:"audio_mode"`
}
type SegmentOutput struct {
	Filename string          `json:"filename"`
	SHA      string          `json:"sha256"`
	Bytes    int64           `json:"byte_size"`
	Probe    json.RawMessage `json:"probe"`
}
type PublishedSegment struct {
	Asset   PublishedFile   `json:"asset"`
	SHA     string          `json:"sha256"`
	Library bool            `json:"library"`
	Probe   json.RawMessage `json:"probe,omitempty"`
}

func segmentName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	raw := []byte(name)
	if len(raw) > 200 {
		raw = raw[:200]
		for !utf8.Valid(raw) {
			raw = raw[:len(raw)-1]
		}
	}
	if len(raw) == 0 {
		raw = []byte("片段")
	}
	return string(raw) + ".mp4"
}
func SegmentName(name string) string { return segmentName(name) }
func SegmentReceiptID(task string) string {
	return strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl:video:segment:"+task)).String(), "-", "")
}
func SegmentMember(index int, name string) string { return fmt.Sprintf("%03d_%s", index+1, name) }
func (r Request) validateSegments() error {
	if len(r.Segments) == 0 {
		return nil
	}
	if len(r.Segments) > 100 || r.Transparent || r.VideoBake || r.Preview || len(r.ImageBake) > 0 {
		return invalid("分段导出范围无效")
	}
	needed := map[string]bool{}
	for _, s := range r.Segments {
		if !idPattern.MatchString(s.Asset) || s.SourceUS < 0 || s.DurationUS <= 0 || s.DurationUS > 30*60*1_000_000 || s.Rate < 0.25 || s.Rate > 4 || !strings.HasSuffix(s.Filename, ".mp4") || segmentName(strings.TrimSuffix(s.Filename, ".mp4")) != s.Filename || (s.Resolution != "source" && s.Resolution != "720p" && s.Resolution != "1080p") || (string(s.FPS) != `"source"` && string(s.FPS) != "30" && string(s.FPS) != "60") || (s.Quality != "high" && s.Quality != "balanced" && s.Quality != "small") || (s.Audio != "keep" && s.Audio != "mute") {
			return invalid("分段编码范围无效")
		}
		needed[s.Asset] = true
	}
	if len(needed) != len(r.Files) {
		return invalid("分段原件范围不符")
	}
	for _, f := range r.Files {
		if !needed[f.ID] {
			return invalid("分段原件范围不符")
		}
	}
	return nil
}

type SegmentPublications interface {
	PublishSegments(context.Context, string, string, string, Request, Output, *os.File, func(context.Context) error) ([]PublishedSegment, error)
}
type SegmentPublicationReceipts interface {
	PriorSegments(context.Context, string, string, string, []SegmentOutput) ([]PublishedSegment, error)
}
