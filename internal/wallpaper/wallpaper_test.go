package wallpaper

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/MaikoTan/randamu/internal/metadata"
)

// writeTestPNG 生成 w×h 的纯色 PNG。
func writeTestPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		switch i % 4 {
		case 0:
			img.Pix[i] = c.R
		case 1:
			img.Pix[i] = c.G
		case 2:
			img.Pix[i] = c.B
		case 3:
			img.Pix[i] = c.A
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func readTestPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestLandscapeUnchanged(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "wide.png")
	writeTestPNG(t, p, 400, 200, color.NRGBA{10, 200, 30, 255}) // 2:1，横向

	changed, err := Transform(p, Options{Width: 320, Height: 180})
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("landscape image reported as changed")
	}
	if img := readTestPNG(t, p); img.Bounds().Dx() != 400 || img.Bounds().Dy() != 200 {
		t.Errorf("landscape image was modified: %v", img.Bounds())
	}
}

func TestPortraitTransformed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tall.png")
	writeTestPNG(t, p, 200, 300, color.NRGBA{200, 20, 20, 255}) // 0.67，竖图

	changed, err := Transform(p, Options{Width: 320, Height: 180, PortraitAspect: 0.8})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("portrait image not transformed")
	}
	img := readTestPNG(t, p)
	if img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Errorf("output = %v, want 320x180", img.Bounds())
	}
	// 主体中心应与画面中心一致，且不透明。
	if nr, ok := img.At(160, 90).(color.NRGBA); !ok || nr.A == 0 {
		t.Error("output empty at center")
	}
}

func TestPortraitNoFaceFallback(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tall.png")
	writeTestPNG(t, p, 200, 300, color.NRGBA{20, 20, 200, 255})

	if _, err := Transform(p, Options{Width: 320, Height: 180, PortraitAspect: 0.8}); err != nil {
		t.Fatalf("Transform without face detector: %v", err)
	}
	if img := readTestPNG(t, p); img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Errorf("output = %v, want 320x180", img.Bounds())
	}
}

func TestMetadataPreserved(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tall.png")
	writeTestPNG(t, p, 200, 300, color.NRGBA{90, 90, 90, 255})
	info := metadata.Info{Source: "pixiv:bookmarks", ID: 123, Page: 1, Title: "t", Author: "a"}
	if err := metadata.Write(p, info); err != nil {
		t.Fatal(err)
	}

	if _, err := Transform(p, Options{Width: 320, Height: 180}); err != nil {
		t.Fatal(err)
	}
	got, err := metadata.Detect(p)
	if err != nil {
		t.Fatalf("metadata lost after transform: %v", err)
	}
	if got.Source != info.Source || got.ID != info.ID || got.Page != info.Page {
		t.Errorf("metadata = %+v, want %+v", got, info)
	}
}

func TestGIFSkipped(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "anim.gif")
	// 不是合法 GIF 也无所谓：扩展名检查应先行跳过。
	if err := os.WriteFile(p, []byte("not a gif"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := Transform(p, Options{Width: 320, Height: 180})
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("gif reported as changed")
	}
}
