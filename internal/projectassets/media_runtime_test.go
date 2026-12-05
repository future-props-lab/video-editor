package projectassets

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMediaRuntimePreparationDoesNotAdoptUnknownOrRepairMissingOwnedLeaves(t *testing.T) {
	for _, mode := range []string{"new", "unknown", "partial"} {
		t.Run(mode, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			os.Chmod(root, 0700)
			rendering := filepath.Join(root, "rendering")
			os.Mkdir(rendering, 0700)
			if mode == "unknown" {
				os.Mkdir(filepath.Join(rendering, mediaRuntimeNamespace), 0700)
				os.WriteFile(filepath.Join(rendering, mediaRuntimeNamespace, "user-owned"), []byte("preserve"), 0600)
			}
			runtime, err := PrepareMediaRuntime(context.Background(), rendering)
			if mode == "unknown" {
				if err == nil {
					runtime.Close()
					t.Fatal("unknown namespace adopted")
				}
				body, err := os.ReadFile(filepath.Join(rendering, mediaRuntimeNamespace, "user-owned"))
				if err != nil || string(body) != "preserve" {
					t.Fatal(string(body), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			runtime.Close()
			if mode == "partial" {
				if err = os.Remove(filepath.Join(rendering, mediaRuntimeNamespace, "engine")); err != nil {
					t.Fatal(err)
				}
				if runtime, err = PrepareMediaRuntime(context.Background(), rendering); err == nil {
					runtime.Close()
					t.Fatal("missing operational leaf silently recreated")
				}
				return
			}
			runtime, err = PrepareMediaRuntime(context.Background(), rendering)
			if err != nil {
				t.Fatal(err)
			}
			defer runtime.Close()
			if _, err = runtime.Journal.Put(context.Background(), "intake-new", []byte(`{"synthetic":"known"}`), ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}
