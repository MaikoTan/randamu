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
	var buf bytes.Buffer
	if err := WriteJSONLines(&buf, files); err != nil {
		t.Fatal(err)
	}
	var got File
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "a.webp" || got.Info.ID != 7 {
		t.Fatalf("bad jsonl: %+v", got)
	}
}

func TestStatsAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, dir, "a.webp", metadata.Info{Source: "pixiv", Author: "A", Tags: []string{"x", "y"}, DownloadedAt: "2025-01-01T00:00:00Z"})
	writeImage(t, dir, "b.webp", metadata.Info{Source: "pixiv", Author: "B", Tags: []string{"x"}, DownloadedAt: "2025-03-01T00:00:00Z"})
	// 内容完全相同的副本：元信息由 writeImage 写入，需直接复制文件字节。
	data, err := os.ReadFile(filepath.Join(dir, "a.webp"))
	if err != nil {
		t.Fatal(err)
	}
	writeImage(t, dir, "c.webp", metadata.Info{Source: "pixiv", Author: "A", Tags: []string{"x"}, DownloadedAt: "2025-02-01T00:00:00Z"})
	if err := os.WriteFile(filepath.Join(dir, "c.webp"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := Scan(dir, Query{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := CollectStats(files, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 3 || st.BySource["pixiv"] != 3 || st.ByAuthor["A"] != 2 {
		t.Fatalf("stats: %+v", st)
	}
	if st.Oldest != "2025-01-01T00:00:00Z" || st.Newest != "2025-03-01T00:00:00Z" {
		t.Fatalf("time range: %+v", st)
	}
	if len(st.TopTags) < 2 || st.TopTags[0].Tag != "x" || st.TopTags[0].Count != 3 {
		t.Fatalf("top tags: %+v", st.TopTags)
	}
	if len(st.Duplicates) != 1 || len(st.Duplicates[0].Files) != 2 ||
		st.Duplicates[0].Files[0] != filepath.Join(dir, "a.webp") {
		t.Fatalf("duplicates: %+v", st.Duplicates)
	}
	limited, err := CollectStats(files, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.TopTags) != 1 {
		t.Fatalf("top-tags limit: %+v", limited.TopTags)
	}
}

func TestSortAndTable(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, dir, "b.webp", metadata.Info{Source: "pixiv", ID: 2, Title: "zeta", DownloadedAt: "2025-01-01T00:00:00Z"})
	writeImage(t, dir, "a.webp", metadata.Info{Source: "pixiv", ID: 9, Title: "alpha", DownloadedAt: "2025-03-01T00:00:00Z"})
	byID, err := Scan(dir, Query{Sort: SortID})
	if err != nil {
		t.Fatal(err)
	}
	if len(byID) != 2 || byID[0].Info.ID != 2 || byID[1].Info.ID != 9 {
		t.Fatalf("sort by id: %+v", byID)
	}
	desc := true
	byTitle, err := Scan(dir, Query{Sort: SortTitle, Desc: &desc})
	if err != nil {
		t.Fatal(err)
	}
	if byTitle[0].Info.Title != "zeta" {
		t.Fatalf("sort by title desc: %+v", byTitle)
	}
	byDownloaded, err := Scan(dir, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if byDownloaded[0].Info.ID != 9 {
		t.Fatalf("default sort: %+v", byDownloaded)
	}
	var buf bytes.Buffer
	if err := WriteTable(&buf, byDownloaded); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "FILE") || !strings.Contains(out, "a.webp") || !strings.Contains(out, "alpha") {
		t.Fatalf("table output: %s", out)
	}
	if _, err := Scan(dir, Query{Sort: "nope"}); err == nil {
		t.Fatal("unknown sort field must fail")
	}
}
