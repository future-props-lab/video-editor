package exporting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/future-props-lab/video-editor/internal/document"
	"github.com/future-props-lab/video-editor/internal/project"
)

type originalPort struct {
	file    string
	foreign bool
}

func (p originalPort) Content(ctx context.Context, owner, id string) (*os.File, assets.Asset, error) {
	file, err := os.Open(p.file)
	if err != nil {
		return nil, assets.Asset{}, err
	}
	stat, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, assets.Asset{}, err
	}
	scope := "project"
	if p.foreign {
		scope = "foreign"
	}
	return file, assets.Asset{ID: id, OwnerID: owner, ByteSize: stat.Size(), OriginalFilename: filepath.Base(p.file), VideoProjectID: sql.NullString{String: scope, Valid: true}}, nil
}
func colorDocument(t *testing.T, duration int64) json.RawMessage {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(project.DefaultTimeline(), &doc); err != nil {
		t.Fatal(err)
	}
	tracks := doc["tracks"].([]any)
	tracks[0].(map[string]any)["clips"] = []any{map[string]any{"id": "color", "kind": "color", "trackId": "visual-1", "name": "Color", "timelineStartUs": 0, "durationUs": duration, "color": "#123456"}}
	raw, _ := json.Marshal(doc)
	normalized, err := document.Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = normalized.JSON()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func exportFixture(t *testing.T) (*Engine, *os.File) {
	t.Helper()
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("set FPL_VIDEO_ENGINE_PYTHON for the locked isolated renderer")
	}
	tools := os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")
	if tools == "" {
		t.Skip("set FPL_VIDEO_ENGINE_TOOL_DIRECTORY for real ffmpeg")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../engines/video/export_engine.py")
	if err != nil {
		t.Fatal(err)
	}
	destination, err := os.CreateTemp("", "fpl-export-result-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { destination.Close(); os.Remove(destination.Name()) })
	return NewEngine(Config{Python: python, Script: script, Staging: root, ToolDirectory: tools}, originalPort{}), destination
}
func TestLocalExportProducesVerifiedH264AACAndRemovesStaging(t *testing.T) {
	engine, destination := exportFixture(t)
	request := Request{Document: colorDocument(t, 100000), Preset: "720p30", StartUS: 0, EndUS: 100000, Filename: "合成.mp4", Files: []Input{}}
	result, err := engine.Render(context.Background(), "owner", "project", request, destination)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(destination.Name())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if result.SHA256 != hex.EncodeToString(sum[:]) || result.ByteSize != int64(len(body)) {
		t.Fatal("actual movie differs from receipt", result.ByteSize, len(body))
	}
	if err := verifyProbe(result.Probe, Presets["720p30"], 100000); err != nil {
		t.Fatal(err)
	}

	decoded, err := process.Run(context.Background(), process.Options{Executable: filepath.Join(engine.config.ToolDirectory, "ffmpeg"), Args: []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-i", destination.Name(), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgba", "pipe:1"}, MaxStdout: 1280 * 720 * 4, Timeout: 10 * time.Second})
	if err != nil || len(decoded.Output) != 1280*720*4 {
		t.Fatal("actual movie cannot decode", err)
	}
	center := decoded.Output[(360*1280+640)*4:][:4]
	for i, want := range []byte{18, 52, 86, 255} {
		difference := int(center[i]) - int(want)
		if difference < 0 {
			difference = -difference
		}
		if difference > 3 {
			t.Fatal("export picture does not match timeline color", center)
		}
	}
	entries, err := os.ReadDir(engine.config.Staging)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary original/encode files remained", entries, err)
	}
}
func TestExportCancellationReclaimsNativeSessionAndDoesNotPublishPartialMovie(t *testing.T) {
	engine, destination := exportFixture(t)
	request := Request{Document: colorDocument(t, 120000000), Preset: "1080p60", EndUS: 120000000, Filename: "cancel.mp4", Files: []Input{}}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := engine.Render(ctx, "owner", "project", request, destination); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("cancel lost owned attempt cause", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatal("native cancellation was not bounded")
	}
	info, err := destination.Stat()
	if err != nil || info.Size() != 0 {
		t.Fatal("cancel published partial movie", err)
	}
	entries, err := os.ReadDir(engine.config.Staging)
	if err != nil || len(entries) != 0 {
		t.Fatal("canceled staging remained", entries, err)
	}
}
func TestExportRejectsChangedOrForeignOriginalBeforeNativeExecution(t *testing.T) {
	engine, destination := exportFixture(t)
	root := t.TempDir()
	path := filepath.Join(root, "source")
	if err := os.WriteFile(path, []byte("private original"), 0600); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	json.Unmarshal(colorDocument(t, 100000), &doc)
	clip := doc["tracks"].([]any)[0].(map[string]any)["clips"].([]any)[0].(map[string]any)
	clip["kind"] = "image"
	clip["assetId"] = "image"
	raw, _ := json.Marshal(doc)
	request := Request{Document: raw, Preset: "720p30", EndUS: 100000, Filename: "movie.mp4", Files: []Input{{ID: "image", SHA256: string(make([]byte, 64))}}}
	sum := sha256.Sum256([]byte("different"))
	request.Files[0].SHA256 = hex.EncodeToString(sum[:])
	engine.originals = originalPort{file: path}
	if _, err := engine.Render(context.Background(), "owner", "project", request, destination); err == nil {
		t.Fatal("changed original rendered")
	}
	engine.originals = originalPort{file: path, foreign: true}
	if _, err := engine.Render(context.Background(), "owner", "project", request, destination); err == nil {
		t.Fatal("foreign original rendered")
	}
	entries, err := os.ReadDir(engine.config.Staging)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestLocalExportUsesOriginalAudioMixAndPreservesItsSource(t *testing.T) {
	engine, destination := exportFixture(t)
	var wave bytes.Buffer
	samples := 4800
	wave.WriteString("RIFF")
	binary.Write(&wave, binary.LittleEndian, uint32(36+samples*2))
	wave.WriteString("WAVEfmt ")
	binary.Write(&wave, binary.LittleEndian, uint32(16))
	binary.Write(&wave, binary.LittleEndian, uint16(1))
	binary.Write(&wave, binary.LittleEndian, uint16(1))
	binary.Write(&wave, binary.LittleEndian, uint32(48000))
	binary.Write(&wave, binary.LittleEndian, uint32(96000))
	binary.Write(&wave, binary.LittleEndian, uint16(2))
	binary.Write(&wave, binary.LittleEndian, uint16(16))
	wave.WriteString("data")
	binary.Write(&wave, binary.LittleEndian, uint32(samples*2))
	for i := range samples {
		binary.Write(&wave, binary.LittleEndian, int16(math.Sin(2*math.Pi*1000*float64(i)/48000)*10000))
	}
	source := filepath.Join(t.TempDir(), "original.wav")
	if err := os.WriteFile(source, wave.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(wave.Bytes())
	engine.originals = originalPort{file: source}
	var doc map[string]any
	json.Unmarshal(colorDocument(t, 100000), &doc)
	doc["tracks"].([]any)[2].(map[string]any)["clips"] = []any{map[string]any{"id": "sound", "kind": "audio", "trackId": "audio-1", "assetId": "audio", "name": "Sound", "timelineStartUs": 0, "durationUs": 100000, "sourceInUs": 0}}
	raw, _ := json.Marshal(doc)
	request := Request{Document: raw, Preset: "720p30", EndUS: 100000, Filename: "sound.mp4", Files: []Input{{ID: "audio", SHA256: hex.EncodeToString(sum[:])}}}
	if _, err := engine.Render(context.Background(), "owner", "project", request, destination); err != nil {
		t.Fatal(err)
	}
	decoded, err := process.Run(context.Background(), process.Options{Executable: filepath.Join(engine.config.ToolDirectory, "ffmpeg"), Args: []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-i", destination.Name(), "-map", "0:a:0", "-f", "f32le", "-ac", "1", "-ar", "48000", "pipe:1"}, MaxStdout: 1 << 20, Timeout: 10 * time.Second})
	if err != nil || len(decoded.Output) < samples*4 {
		t.Fatal("actual audio cannot decode", len(decoded.Output), err)
	}
	var power float64
	for i := 0; i+4 <= len(decoded.Output); i += 4 {
		sample := float64(math.Float32frombits(binary.LittleEndian.Uint32(decoded.Output[i : i+4])))
		power += sample * sample
	}
	if math.Sqrt(power/float64(len(decoded.Output)/4)) < 0.03 {
		t.Fatal("actual source audio was replaced with silence")
	}
	original, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(original, wave.Bytes()) {
		t.Fatal("source audio changed", err)
	}
}

func TestInterruptedExportRetainsObservedPartialBytesBeforeStagingCleanup(t *testing.T) {
	engine, destination := exportFixture(t)
	script := filepath.Join(t.TempDir(), "partial_engine.py")
	body := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'}
	program := "import sys,time\nfrom pathlib import Path\nsys.stdin.buffer.read()\nPath('output.mp4').write_bytes(bytes.fromhex('" + hex.EncodeToString(body) + "'))\ntime.sleep(30)\n"
	if err := os.WriteFile(script, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	engine.config.Script = script
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	request := Request{Document: colorDocument(t, 100000), Preset: "720p30", EndUS: 100000, Filename: "partial.mp4", Files: []Input{}}
	observed, err := engine.Render(ctx, "owner", "project", request, destination)
	if !errors.Is(err, context.DeadlineExceeded) || !observed.Partial || observed.ByteSize != int64(len(body)) {
		t.Fatal("interrupted observed output was lost", observed, err)
	}
	kept, err := os.ReadFile(destination.Name())
	if err != nil || !bytes.Equal(kept, body) {
		t.Fatal("retained partial bytes changed", err)
	}
	entries, err := os.ReadDir(engine.config.Staging)
	if err != nil || len(entries) != 0 {
		t.Fatal("staging remains after private partial retention", entries, err)
	}
}
