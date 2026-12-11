package manage

import (
	"bytes"
	"encoding/csv"
	"testing"

	"github.com/MaikoTan/randamu/internal/metadata"
)

func TestWriteCSV(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, dir, "1_p0.png", metadata.Info{
		Source:       "pixiv",
		ID:           1,
		Page:         0,
		Title:        "タイトル, \"quoted\"\nline",
		Author:       "作者",
		Tags:         []string{"tag1", "tag;2"},
		URL:          "https://example.test/1_p0.jpg",
		DownloadedAt: "2026-01-02T03:04:05Z",
	})
	files, err := Scan(dir, Query{})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, files); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	wantHeader := []string{"name", "source", "id", "page", "title", "author", "tags", "url", "downloaded_at"}
	for i, want := range wantHeader {
		if rows[0][i] != want {
			t.Errorf("header[%d] = %q, want %q", i, rows[0][i], want)
		}
	}
	want := []string{
		"1_p0.png", "pixiv", "1", "0", "タイトル, \"quoted\"\nline", "作者",
		"tag1;tag;2", "https://example.test/1_p0.jpg", "2026-01-02T03:04:05Z",
	}
	for i, w := range want {
		if rows[1][i] != w {
			t.Errorf("row[%d] = %q, want %q", i, rows[1][i], w)
		}
	}
}

func TestWriteCSVEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteCSV(&buf, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0][0] != "name" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}
