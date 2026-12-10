package manage

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaikoTan/randamu/internal/metadata"
)

func writeImage(t *testing.T, dir, name string, info metadata.Info) {
	t.Helper()
	p := filepath.Join(dir, name)
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 1, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := metadata.Write(p, info); err != nil {
		t.Fatal(err)
	}
}

func TestScanSortAndFilter(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, dir, "1_p0.webp", metadata.Info{Source: "pixiv", ID: 1, Title: "abc", Tags: []string{"girl"}, DownloadedAt: "2025-01-01T00:00:00Z"})
	writeImage(t, dir, "2_p0.webp", metadata.Info{Source: "lolicon", ID: 2, Author: "Alice", Tags: []string{"landscape"}, DownloadedAt: "2025-02-01T00:00:00Z"})
	// 无元信息的图片与 .part 文件忽略。
	if err := os.WriteFile(filepath.Join(dir, "3_p0.webp"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeImage(t, dir, "4_p0.webp.part", metadata.Info{Source: "pixiv", ID: 4, DownloadedAt: "2025-03-01T00:00:00Z"})

	all, err := Scan(dir, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Info.ID != 2 || all[1].Info.ID != 1 {
		t.Fatalf("unexpected scan result: %+v", all)
	}
	cases := []struct {
		q    Query
		want int64
	}{
		{Query{Source: "loli"}, 2},
		{Query{ID: 1}, 1},
		{Query{Tag: "girl"}, 1},
		{Query{Author: "alice"}, 2},
		{Query{Title: "ABC"}, 1},
		{Query{Keyword: "landscape"}, 2},
		{Query{Keyword: "bob"}, 0},
	}
	for _, tc := range cases {
		got, err := Scan(dir, tc.q)
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == 0 {
			if len(got) != 0 {
				t.Fatalf("query %+v: got %d files, want 0", tc.q, len(got))
			}
			continue
		}
		if len(got) != 1 || got[0].Info.ID != tc.want {
			t.Fatalf("query %+v: got %+v, want id %d", tc.q, got, tc.want)
		}
	}
	limited, err := Scan(dir, Query{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 || limited[0].Info.ID != 2 {
		t.Fatalf("limit not applied: %+v", limited)
	}
}

func TestWriteJSONLines(t *testing.T) {
	files := []File{{Name: "a.webp", Info: metadata.Info{Source: "pixiv", ID: 7, Title: "t"}}}
	// 用临时文件验证编码内容。
	p := filepath.Join(t.TempDir(), "out.jsonl")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteJSONLines(files, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var got File
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "a.webp" || got.Info.ID != 7 {
		t.Fatalf("bad jsonl: %+v", got)
	}
}
