package face

import (
	"image"
	"image/color"
	"testing"
)

func TestNew(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if d.winW != 24 || d.winH != 24 {
		t.Errorf("window = %dx%d, want 24x24", d.winW, d.winH)
	}
	if len(d.stages) == 0 {
		t.Error("no stages parsed")
	}
	if len(d.features) == 0 {
		t.Error("no features parsed")
	}
	for i, sg := range d.stages {
		if len(sg.stumps) == 0 {
			t.Errorf("stage %d has no stumps", i)
		}
		for j, sp := range sg.stumps {
			if sp.feature < 0 || sp.feature >= len(d.features) {
				t.Errorf("stage %d stump %d feature %d out of range", i, j, sp.feature)
			}
		}
	}
}

func TestDetectBlank(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"white", "black", "noise"} {
		img := image.NewNRGBA(image.Rect(0, 0, 320, 240))
		switch name {
		case "white":
			fill(img, color.NRGBA{255, 255, 255, 255})
		case "black":
			fill(img, color.NRGBA{0, 0, 0, 255})
		case "noise":
			// 伪随机，但不构成人脸。
			for i := 0; i < 4*320*240; i += 4 {
				img.Pix[i] = byte(i * 7 % 256)
				img.Pix[i+1] = byte(i * 13 % 256)
				img.Pix[i+2] = byte(i * 31 % 256)
			}
		}
		if faces := d.Detect(img, Options{MaxFaces: 3}); len(faces) != 0 {
			t.Errorf("%s: got %v, want none", name, faces)
		}
	}
}

func TestDetectTinyImage(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if faces := d.Detect(img, Options{}); len(faces) != 0 {
		t.Errorf("tiny image: got %v, want none", faces)
	}
}

func TestIou(t *testing.T) {
	cases := []struct {
		name string
		a, b Rect
		want float64
	}{
		{"identical", Rect{0, 0, 10, 10}, Rect{0, 0, 10, 10}, 1},
		{"disjoint", Rect{0, 0, 10, 10}, Rect{20, 20, 10, 10}, 0},
		{"half-overlap", Rect{0, 0, 10, 10}, Rect{5, 0, 10, 10}, 1.0 / 3.0},
		{"contained", Rect{0, 0, 20, 20}, Rect{5, 5, 10, 10}, 0.25},
	}
	for _, c := range cases {
		got := iou(c.a.X, c.a.Y, c.a.W, c.a.H, c.b.X, c.b.Y, c.b.W, c.b.H)
		if got != c.want {
			t.Errorf("%s: iou = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGroupHits(t *testing.T) {
	// 三个接近重叠的窗口 + 一个远离的孤立窗口。
	hits := []hit{
		{x: 100, y: 100, w: 24, h: 24, score: 1},
		{x: 105, y: 102, w: 25, h: 24, score: 0.9},
		{x: 108, y: 104, w: 23, h: 25, score: 0.8},
		{x: 400, y: 400, w: 24, h: 24, score: 1.2},
	}
	got := groupHits(hits, 2)
	if len(got) != 1 {
		t.Fatalf("groupHits returned %d clusters, want 1: %+v", len(got), got)
	}
	if got[0].x < 95 || got[0].x > 115 || got[0].y < 95 || got[0].y > 115 {
		t.Errorf("cluster center off: %+v", got[0])
	}
}

func fill(img *image.NRGBA, c color.NRGBA) {
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = c.R
		img.Pix[i+1] = c.G
		img.Pix[i+2] = c.B
		img.Pix[i+3] = c.A
	}
}
