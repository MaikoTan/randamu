package manage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MaikoTan/randamu/internal/metadata"
)

func TestPlanAndApplyRepair(t *testing.T) {
	dir := t.TempDir()
	validPNG(t, filepath.Join(dir, "12345_p2.png"))
	validPNG(t, filepath.Join(dir, "67890-deadbeef_p0.png"))
	validPNG(t, filepath.Join(dir, "42.png"))
	// 已有元信息的文件不应被改。
	existing := filepath.Join(dir, "99_p1.png")
	writeImage(t, dir, "99_p1.png", metadata.Info{Source: "pixiv", ID: 99, DownloadedAt: "2020-01-01T00:00:00Z"})
	if err := metadata.Write(existing, metadata.Info{Source: "pixiv", ID: 99, Page: 1, DownloadedAt: "2020-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(existing)
	// .part 与非图片文件被忽略。
	if err := os.WriteFile(filepath.Join(dir, "11111_p0.png.part"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 先规划再设置固定 mtime（计划的 DownloadedAt 取自规划时的 mtime）。
	rep, err := PlanRepair(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Scanned != 4 || rep.Planned != 3 || rep.Skipped != 1 || rep.Errors != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	want := map[string]struct {
		id   int64
		page int
	}{"12345_p2.png": {12345, 2}, "67890-deadbeef_p0.png": {67890, 0}, "42.png": {42, 0}}
	for _, item := range rep.Plan {
		w := want[item.Name]
		if item.Info.ID != w.id || item.Info.Page != w.page || item.Info.Source != "pixiv" || item.Info.DownloadedAt == "" {
			t.Errorf("unexpected plan item: %+v", item)
		}
	}

	// 设置固定 mtime 并重新规划，回填后 mtime 应保持不变。
	stamp := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	target := filepath.Join(dir, "12345_p2.png")
	if err := os.Chtimes(target, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	rep, err = PlanRepair(dir)
	if err != nil {
		t.Fatal(err)
	}
	ApplyRepair(&rep)
	if rep.Written != 3 || rep.Errors != 0 {
		t.Fatalf("unexpected apply report: %+v", rep)
	}
	info, err := metadata.Detect(target)
	if err != nil || info.ID != 12345 || info.Page != 2 || info.DownloadedAt != "2020-05-06T07:08:09Z" {
		t.Fatalf("bad embedded info: %+v %v", info, err)
	}
	fi, _ := os.Stat(target)
	if !fi.ModTime().UTC().Equal(stamp) {
		t.Errorf("mtime changed: %s", fi.ModTime())
	}
	after, _ := os.ReadFile(existing)
	if string(after) != string(before) {
		t.Error("existing metadata file was modified")
	}

	// 重复运行应为纯跳过。
	rep2, err := PlanRepair(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Planned != 0 || rep2.Skipped != 4 {
		t.Fatalf("second plan not idempotent: %+v", rep2)
	}
}

func TestPlanRepairUnrecognized(t *testing.T) {
	dir := t.TempDir()
	// 无 Marker 的合法图片，文件名不符合 pixiv 命名规则。
	validPNG(t, filepath.Join(dir, "not-a-pixiv-file.jpg"))
	if err := os.WriteFile(filepath.Join(dir, "random.gif"), []byte("GIF89a"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := PlanRepair(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Scanned != 1 || rep.Planned != 0 || len(rep.Unrecognized) != 1 || rep.Unrecognized[0] != "not-a-pixiv-file.jpg" {
		t.Fatalf("unexpected report: %+v", rep)
	}
}
