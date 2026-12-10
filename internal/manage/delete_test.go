package manage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeletePlanDuplicates(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.webp")
	b := filepath.Join(dir, "b.webp")
	c := filepath.Join(dir, "c.webp")
	for _, p := range []string{a, b, c} {
		if err := os.WriteFile(p, []byte("same"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 让 b 的 mtime 最早，应作为保留项。
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(b, past, past); err != nil {
		t.Fatal(err)
	}
	plan := PlanDuplicateDeletes([]DuplicateGroup{{Files: []string{a, b, c}}})
	if len(plan.Keep) != 1 || plan.Keep[0] != b {
		t.Fatalf("keep: %+v", plan.Keep)
	}
	if len(plan.Delete) != 2 {
		t.Fatalf("delete: %+v", plan.Delete)
	}
	if err := CheckDeletePlan(plan, dir); err != nil {
		t.Fatalf("check: %v", err)
	}
	// 计划里同时包含 keep 与 delete 同一文件时应拒绝。
	bad := DeletePlan{Delete: []string{b}, Keep: []string{b}}
	if err := CheckDeletePlan(bad, dir); err == nil {
		t.Fatal("deleting a kept file must be refused")
	}
	// 目录外的文件也应拒绝。
	outside := filepath.Join(t.TempDir(), "x.webp")
	os.WriteFile(outside, []byte("x"), 0o644)
	if err := CheckDeletePlan(DeletePlan{Delete: []string{outside}}, dir); err == nil {
		t.Fatal("deleting outside images_dir must be refused")
	}
	deleted, errs := ApplyDeletes(plan)
	if len(errs) != 0 || len(deleted) != 2 {
		t.Fatalf("apply: deleted=%v errs=%v", deleted, errs)
	}
	if _, err := os.Stat(b); err != nil {
		t.Fatalf("kept file removed: %v", err)
	}
	for _, p := range []string{a, c} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", p, err)
		}
	}
}

func TestPlanFilterDeletes(t *testing.T) {
	plan := PlanFilterDeletes([]File{{Path: "/x/a.webp"}, {Path: "/x/b.webp"}})
	if len(plan.Delete) != 2 || len(plan.Keep) != 0 {
		t.Fatalf("plan: %+v", plan)
	}
}
