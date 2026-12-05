package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"testing"
)

func uploadSpoolRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}
func multipartUpload(t *testing.T, data []byte, name, kind string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "upload", "filename": name}))
	header.Set("Content-Type", kind)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}
func TestProjectUploadSpoolsExactLargeBytesAndOriginalDescriptionWithoutBodyBuffering(t *testing.T) {
	root := uploadSpoolRoot(t)
	data := bytes.Repeat([]byte{0, 1, 2, 255, 17}, (1<<20)/5+17)
	body, contentType := multipartUpload(t, data, "../中文新图.PNG", " Image/PNG ; charset=utf-8")
	request := httptest.NewRequest("POST", "http://127.0.0.1/v1/video-editor/projects/project/assets", body)
	request.Header.Set("Content-Type", contentType)
	file, description, cleanup, err := spoolProjectUpload(httptest.NewRecorder(), request, root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	sum := sha256.Sum256(data)
	if description.Filename != "中文新图.PNG" || description.MIMEType != "image/png" || description.ByteSize != int64(len(data)) || description.ContentSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal(description)
	}
	actual, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal(len(actual), err)
	}
	cleanup()
	cleanup()
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}
func TestProjectUploadRejectsMissingEmptyAndOversizedRequestBeforeAnyAdmission(t *testing.T) {
	for _, mode := range []string{"missing", "empty", "oversized", "encoded"} {
		t.Run(mode, func(t *testing.T) {
			root := uploadSpoolRoot(t)
			data := []byte("content")
			if mode == "empty" {
				data = nil
			}
			body, contentType := multipartUpload(t, data, "image.png", "bad declared mime")
			if mode == "missing" {
				body.Reset()
				writer := multipart.NewWriter(body)
				writer.WriteField("other", "value")
				writer.Close()
				contentType = writer.FormDataContentType()
			}
			request := httptest.NewRequest("POST", "http://127.0.0.1/upload", body)
			request.Header.Set("Content-Type", contentType)
			if mode == "oversized" {
				request.ContentLength = maximumProjectUpload + (256 << 10) + 1
			}
			if mode == "encoded" {
				request.Header.Set("Content-Encoding", "gzip")
			}
			file, _, cleanup, err := spoolProjectUpload(httptest.NewRecorder(), request, root)
			defer cleanup()
			if err == nil || file != nil {
				t.Fatal(file, err)
			}
			if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
				t.Fatal("failed spool leaked files", files, err)
			}
		})
	}
}
func TestProjectUploadLastDuplicateFieldPreservesFormContractAndCleansEarlierSpool(t *testing.T) {
	root := uploadSpoolRoot(t)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for _, name := range []string{"first.png", "last.png"} {
		part, err := writer.CreateFormFile("upload", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	request := httptest.NewRequest("POST", "http://127.0.0.1/upload", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	file, d, cleanup, err := spoolProjectUpload(httptest.NewRecorder(), request, root)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	actual, err := io.ReadAll(file)
	if err != nil || string(actual) != "last.png" || d.Filename != "last.png" {
		t.Fatal(d, string(actual), err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatal("duplicate field descriptors retained", files, err)
	}
}
