package projectassets

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

// validatedMediaFormat uses the already checked header/MIME and the actual FD
// container signature. The suffix selects an expected format only; it cannot
// cause arbitrary -f input or relabel AAC as MP3. No client format is accepted.
func validatedMediaFormat(info mediafile.Info, source *os.File) (string, error) {
	var head [16]byte
	n, err := source.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	body := head[:n]
	actual := ""
	switch {
	case bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")):
		actual = "png_pipe"
	case bytes.HasPrefix(body, []byte("\xff\xd8\xff")):
		actual = "jpeg_pipe"
	case n >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WAVE":
		actual = "wav"
	case n >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP":
		actual = "webp_pipe"
	case bytes.HasPrefix(body, []byte("fLaC")):
		actual = "flac"
	case bytes.HasPrefix(body, []byte("OggS")):
		actual = "ogg"
	case bytes.HasPrefix(body, []byte("\x1aE\xdf\xa3")):
		actual = "matroska"
	case n >= 8 && string(body[4:8]) == "ftyp":
		actual = "mov"
	case n >= 16 && binary.BigEndian.Uint32(body[:4]) == 8 && (string(body[4:8]) == "wide" || string(body[4:8]) == "free") && string(body[12:16]) == "ftyp":
		actual = "mov"
	case info.Kind == "font" && (bytes.HasPrefix(body, []byte("OTTO")) || bytes.HasPrefix(body, []byte("\x00\x01\x00\x00")) || bytes.HasPrefix(body, []byte("true")) || bytes.HasPrefix(body, []byte("typ1")) || bytes.HasPrefix(body, []byte("wOFF")) || bytes.HasPrefix(body, []byte("wOF2"))):
		return "", nil // full original validator checked TTF/OTF/WOFF magic
	default:
		offset := int64(0)
		if n >= 10 && string(body[:3]) == "ID3" {
			if body[3] != 3 && body[3] != 4 {
				return "", mediaInvalid("ID3版本不能确认实际容器")
			}
			for _, value := range body[6:10] {
				if value&0x80 != 0 {
					return "", mediaInvalid("ID3长度无效")
				}
				offset = offset<<7 | int64(value)
			}
			offset += 10
			if body[3] == 4 && body[5]&0x10 != 0 {
				offset += 10
			}
			if offset > info.Bytes-4 {
				return "", mediaInvalid("ID3后缺少媒体帧")
			}
			if _, err = source.ReadAt(head[:4], offset); err != nil {
				return "", err
			}
			body = head[:4]
		}
		if len(body) >= 2 && body[0] == 0xff {
			if body[1]&0xf6 == 0xf0 {
				actual = "aac"
			} else if body[1]&0xe0 == 0xe0 && body[1]&0x18 != 0x08 && body[1]&0x06 != 0 {
				actual = "mp3"
			}
		}
	}
	if actual == "" || actual != mediaInputFormat("original"+info.Extension) {
		return "", mediaInvalid("素材实际容器与已校验类型不符")
	}
	return actual, nil
}
