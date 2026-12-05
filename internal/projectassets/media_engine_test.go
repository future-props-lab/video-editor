package projectassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mediaEngineFixture(t *testing.T) (*MediaEngine, string, string) {
	t.Helper()
	python := os.Getenv("FPL_VIDEO_ENGINE_PYTHON")
	if python == "" {
		t.Skip("set isolated Python and ffmpeg directory for actual media processing")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(root, "staging")
	if err = os.Mkdir(staging, 0700); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../engines/video/media_engine.py")
	if err != nil {
		t.Fatal(err)
	}
	engine := NewMediaEngine(MediaConfig{Python: python, Script: script, Staging: staging, ToolDirectory: os.Getenv("FPL_VIDEO_ENGINE_TOOL_DIRECTORY")})
	return engine, root, staging
}
func mediaOriginal(t *testing.T, path, kind, mime string) *os.File {
	t.Helper()
	var body []byte
	switch kind {
	case "image":
		canvas := image.NewNRGBA(image.Rect(0, 0, 32, 18))
		for y := range 18 {
			for x := range 32 {
				canvas.SetNRGBA(x, y, color.NRGBA{R: 18, G: 52, B: 86, A: 255})
			}
		}
		var buffer bytes.Buffer
		if err := png.Encode(&buffer, canvas); err != nil {
			t.Fatal(err)
		}
		body = buffer.Bytes()
	case "audio":
		samples := 48000
		body = make([]byte, 44+samples*2)
		copy(body, "RIFF")
		binary.LittleEndian.PutUint32(body[4:], uint32(len(body)-8))
		copy(body[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(body[16:], 16)
		binary.LittleEndian.PutUint16(body[20:], 1)
		binary.LittleEndian.PutUint16(body[22:], 1)
		binary.LittleEndian.PutUint32(body[24:], 48000)
		binary.LittleEndian.PutUint32(body[28:], 96000)
		binary.LittleEndian.PutUint16(body[32:], 2)
		binary.LittleEndian.PutUint16(body[34:], 16)
		copy(body[36:], "data")
		binary.LittleEndian.PutUint32(body[40:], uint32(samples*2))
		for i := range samples {
			binary.LittleEndian.PutUint16(body[44+i*2:], uint16(int16(math.Sin(2*math.Pi*1000*float64(i)/48000)*12000)))
		}
	}
	if body != nil {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}
func mediaDescriptor(t *testing.T, file *os.File, kind, mime string) MediaDescriptor {
	t.Helper()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, io.NewSectionReader(file, 0, info.Size())); err != nil {
		t.Fatal(err)
	}
	return MediaDescriptor{AssetID: "owned-media", Filename: filepath.Base(file.Name()), MIME: mime, Kind: kind, SHA256: hex.EncodeToString(hash.Sum(nil)), ByteSize: info.Size()}
}
func mediaDestinations(t *testing.T, root string) map[string]*os.File {
	t.Helper()
	result := map[string]*os.File{}
	for _, variant := range []string{"proxy", "thumbnail", "waveform"} {
		file, err := os.OpenFile(filepath.Join(root, "kept-"+variant), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		result[variant] = file
	}
	return result
}
func TestActualMediaEngineMatchesOriginalDerivativesForAllKinds(t *testing.T) {
	for _, kind := range []string{"image", "audio", "video", "font"} {
		t.Run(kind, func(t *testing.T) {
			engine, root, staging := mediaEngineFixture(t)
			filename, mime := "source.png", "image/png"
			switch kind {
			case "audio":
				filename, mime = "source.wav", "audio/wav"
			case "video":
				filename, mime = "source.mp4", "video/mp4"
				_, err := engine.localOutput(context.Background(), root, filepath.Join(engine.config.ToolDirectory, "ffmpeg"), []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=#123456:s=128x72:r=30", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", filename}, nil, 1024)
				if err != nil {
					t.Fatal(err)
				}
			case "font":
				filename, mime = "font.otf", "font/otf"
				source, err := os.Open("../../engines/video/fpl_video_compositor/rendering/local/assets/NotoSansSC-Regular.ttf")
				if err != nil {
					t.Fatal(err)
				}
				target, err := os.OpenFile(filepath.Join(root, filename), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, copyErr := io.Copy(target, source)
				source.Close()
				target.Close()
				if copyErr != nil {
					t.Fatal(copyErr)
				}
			}
			input := mediaOriginal(t, filepath.Join(root, filename), kind, mime)
			descriptor := mediaDescriptor(t, input, kind, mime)
			if _, err := input.Seek(7, 0); err != nil {
				t.Fatal(err)
			}
			destinations := mediaDestinations(t, root)
			result, err := engine.Process(context.Background(), descriptor, input, destinations)
			if err != nil || result.ExecutionUnconfirmed || result.Fingerprint != descriptor.SHA256 {
				t.Fatal(result, err)
			}
			if offset, err := input.Seek(0, io.SeekCurrent); err != nil || offset != 7 {
				t.Fatal("source caller offset changed", offset, err)
			}
			for variant, record := range result.Variants {
				if record.Partial || record.Truncated {
					t.Fatal("partial marked complete", record)
				}
				hash := sha256.New()
				count, err := io.Copy(hash, io.NewSectionReader(destinations[variant], 0, record.ByteSize))
				if err != nil || count != record.ByteSize || hex.EncodeToString(hash.Sum(nil)) != record.SHA256 {
					t.Fatal("caller FD bytes differ", variant, err)
				}
			}

			if kind == "audio" {
				var inputProbe struct {
					Duration int64 `json:"durationUs"`
				}
				if err = json.Unmarshal(result.Probe, &inputProbe); err != nil || inputProbe.Duration != 1000000 {
					t.Fatal("original audio duration changed", inputProbe, err)
				}
				decoded, err := engine.localOutput(context.Background(), root, filepath.Join(engine.config.ToolDirectory, "ffmpeg"), []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-f", "mov", "-i", destinations["proxy"].Name(), "-f", "f32le", "-ac", "1", "-ar", "48000", "pipe:1"}, nil, 512<<10)
				if err != nil {
					t.Fatal(err)
				}
				samples := len(decoded) / 4
				energy := float64(0)
				for index := range samples {
					value := float64(math.Float32frombits(binary.LittleEndian.Uint32(decoded[index*4:])))
					energy += value * value
				}
				rms := math.Sqrt(energy / float64(max(1, samples)))
				if samples < 48000 || samples > 50000 || rms < 0.15 || rms > 0.4 {
					t.Fatal("AAC duration/RMS changed", samples, rms)
				}
			}
			if kind == "image" {
				decoded, err := png.Decode(io.NewSectionReader(destinations["thumbnail"], 0, result.Variants["thumbnail"].ByteSize))
				if err != nil {
					t.Fatal(err)
				}
				pixel := color.NRGBAModel.Convert(decoded.At(100, 100)).(color.NRGBA)
				if pixel != (color.NRGBA{18, 52, 86, 255}) {
					t.Fatal(pixel)
				}
			}
			sourceRoot, err := filepath.Abs("../..")
			if err != nil {
				t.Fatal(err)
			}
			probePath := filepath.Join(root, "probe.json")
			if err = os.WriteFile(probePath, result.Probe, 0600); err != nil {
				t.Fatal(err)
			}
			oracleScript := filepath.Join(sourceRoot, "scripts", "project-media-source-oracle.py")
			raw, err := engine.localOutput(context.Background(), root, engine.config.Python, []string{"-I", "-B", oracleScript, sourceRoot, input.Name(), descriptor.AssetID, kind, filepath.Join(root, "source-outputs"), probePath, mediaInputFormat(descriptor.Filename)}, nil, 2<<20)
			if err != nil {
				t.Fatal("actual source oracle failed", err)
			}
			var expected MediaResult
			if err = json.Unmarshal(raw, &expected); err != nil {
				t.Fatal(string(raw), err)
			}
			if expected.Fingerprint != result.Fingerprint || len(expected.Variants) != len(result.Variants) {
				t.Fatal(expected, result)
			}
			for variant, actual := range result.Variants {
				prior, exists := expected.Variants[variant]
				if !exists || prior.SHA256 != actual.SHA256 || prior.ByteSize != actual.ByteSize || prior.Filename != actual.Filename {
					t.Fatal("derivatives differ from original source", variant, prior, actual)
				}
			}
			entries, err := os.ReadDir(staging)
			if err != nil || len(entries) != 0 {
				t.Fatal("confirmed staging retained", len(entries), err)
			}
		})
	}
}
func TestMediaFDVersionDetectsRestoredMtimeWithoutReadingAtime(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "input")
	if err = os.WriteFile(path, []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	version, err := mediaVersion(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadAll(file); err != nil {
		t.Fatal(err)
	}
	if err = version.matches(file); err != nil {
		t.Fatal("own read changed file version", err)
	}
	time.Sleep(time.Millisecond)
	if err = os.Chtimes(path, version.info.ModTime(), version.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err = version.matches(file); err == nil {
		t.Fatal("restored mtime hid change-time change")
	}
}
func TestMediaEngineRejectsWrongMIMEBeforeNativeExecution(t *testing.T) {
	engine, root, staging := mediaEngineFixture(t)
	input := mediaOriginal(t, filepath.Join(root, "source.png"), "image", "image/png")
	descriptor := mediaDescriptor(t, input, "image", "audio/wav")
	if _, err := engine.Process(context.Background(), descriptor, input, mediaDestinations(t, root)); err == nil {
		t.Fatal("wrong MIME accepted")
	}
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
func TestMediaEngineRetainsActualOutputWhenCallerPreservationFails(t *testing.T) {
	engine, root, staging := mediaEngineFixture(t)
	input := mediaOriginal(t, filepath.Join(root, "source.png"), "image", "image/png")
	descriptor := mediaDescriptor(t, input, "image", "image/png")
	path := filepath.Join(root, "readonly")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	destination, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()
	result, err := engine.Process(context.Background(), descriptor, input, map[string]*os.File{"thumbnail": destination})
	if err == nil || result.RetainedArtifact == "" || !result.ExecutionUnconfirmed || !MediaUnconfirmed(err) {
		t.Fatal("unique observed output deleted after failed preservation", result, err)
	}
	if _, err = os.Stat(filepath.Join(staging, result.RetainedArtifact, "outputs", descriptor.AssetID+"-thumbnail.png")); err != nil {
		t.Fatal(err)
	}
}
func TestMediaEngineCancelledBridgePreservesObservedPartial(t *testing.T) {
	engine, root, staging := mediaEngineFixture(t)
	input := mediaOriginal(t, filepath.Join(root, "source.png"), "image", "image/png")
	descriptor := mediaDescriptor(t, input, "image", "image/png")
	script := filepath.Join(root, "late-media.py")
	body := `import json, pathlib, sys, time
q=json.load(sys.stdin)
p=pathlib.Path('outputs');p.mkdir(mode=0o700)
(p/(q['asset_id']+'-thumbnail.png')).write_bytes(b'observed-partial')
time.sleep(30)
`
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	engine.config.Script = script
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	destinations := mediaDestinations(t, root)
	result, err := engine.Process(ctx, descriptor, input, destinations)
	if !errors.Is(err, context.DeadlineExceeded) || result.ExecutionUnconfirmed || !result.Variants["thumbnail"].Partial || result.Variants["thumbnail"].ByteSize != 16 {
		t.Fatal(result, err)
	}
	entries, readErr := os.ReadDir(staging)
	if readErr != nil || len(entries) != 0 {
		t.Fatal(entries, readErr)
	}
}
