package manage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaikoTan/randamu/internal/metadata"
)

// validPNG 写入一个不含元信息的合法 PNG。
func validPNG(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 3, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVerify(t *testing.T) {
	dir := t.TempDir()
	// 正常图（有元信息，可解码）——夹具内容是 PNG，用 .png 扩展名。
	writeImage(t, dir, "a.png", metadata.Info{Source: "pixiv", ID: 1, DownloadedAt: "2025-01-01T00:00:00Z"})
	// 内容相同的重复：拷贝 a。
	a, err := os.ReadFile(filepath.Join(dir, "a.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dup.png"), a, 0o644); err != nil {
		t.Fatal(err)
	}
	// 缺少元信息但可解码的 PNG。
	validPNG(t, filepath.Join(dir, "bare.png"))
	// 损坏的 WebP（元信息读到但内容坏）。
	if err := os.WriteFile(filepath.Join(dir, "broken.webp"), []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), 0o644); err != nil {
		t.Fatal(err)
	}
	// 老孤儿 .part。
	part := filepath.Join(dir, "old.part")
	if err := os.WriteFile(part, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(part, old, old); err != nil {
		t.Fatal(err)
	}
	// 非图片扩展名应忽略。
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := Verify(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Total != 4 {
		t.Fatalf("total=%d, want 4", rep.Total)
	}
	// a.webp + dup.webp 可解码且有元信息；bare.png 无元信息；broken.webp 无法解码。
	if rep.OK != 2 {
		t.Fatalf("ok=%d, want 2", rep.OK)
	}
	if len(rep.NoMetadata) != 1 || rep.NoMetadata[0] != "bare.png" {
		t.Fatalf("no metadata: %+v", rep.NoMetadata)
	}
	if len(rep.Undecodable) != 1 || rep.Undecodable[0] != "broken.webp" {
		t.Fatalf("undecodable: %+v", rep.Undecodable)
	}
	if len(rep.OrphanParts) != 1 || rep.OrphanParts[0] != "old.part" {
		t.Fatalf("orphan parts: %+v", rep.OrphanParts)
	}
	if len(rep.Duplicates) != 1 || len(rep.Duplicates[0].Files) != 2 {
		t.Fatalf("duplicates: %+v", rep.Duplicates)
	}
	if !strings.Contains(rep.Format(), "duplicates:") {
		t.Fatalf("format missing duplicates section:\n%s", rep.Format())
	}
}
