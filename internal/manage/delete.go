package manage

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// DeletePlan 描述一次删除计划：要删除的照片，以及保留下来的重复组主文件。
type DeletePlan struct {
	Delete []string `json:"delete"`
	Keep   []string `json:"keep,omitempty"`
}

// PlanDuplicateDeletes 为每组字节相同的图片选出应删除的文件：
// 每组保留修改时间最早的一个（并列时按文件名排序），其余列入删除计划。
func PlanDuplicateDeletes(groups []DuplicateGroup) DeletePlan {
	var plan DeletePlan
	for _, g := range groups {
		paths := append([]string(nil), g.Files...)
		// 按修改时间、文件名排序，确保选择稳定；stat 失败时按时间零值处理。
		type entry struct {
			path string
			mod  time.Time
		}
		entries := make([]entry, len(paths))
		for i, p := range paths {
			entries[i] = entry{path: p}
			if st, err := os.Stat(p); err == nil {
				entries[i].mod = st.ModTime()
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if !entries[i].mod.Equal(entries[j].mod) {
				return entries[i].mod.Before(entries[j].mod)
			}
			return entries[i].path < entries[j].path
		})
		plan.Keep = append(plan.Keep, entries[0].path)
		for _, e := range entries[1:] {
			plan.Delete = append(plan.Delete, e.path)
		}
	}
	return plan
}

// PlanFilterDeletes 为给定文件生成删除计划（不做任何修改）。
func PlanFilterDeletes(files []File) DeletePlan {
	plan := DeletePlan{Delete: make([]string, 0, len(files))}
	for _, f := range files {
		plan.Delete = append(plan.Delete, f.Path)
	}
	return plan
}

// CheckDeletePlan 在执行前校验所有待删除文件仍在 images_dir 内、是普通文件，
// 且不属于 keep 集合。防止路径注入、误删目录或删掉刚选中的重复组主文件。
func CheckDeletePlan(plan DeletePlan, imagesDir string) error {
	dir, err := filepath.Abs(imagesDir)
	if err != nil {
		return err
	}
	keep := make(map[string]struct{}, len(plan.Keep))
	for _, p := range plan.Keep {
		keep[p] = struct{}{}
	}
	for _, p := range plan.Delete {
		if _, ok := keep[p]; ok {
			return fmt.Errorf("refusing to delete a kept file: %s", p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if filepath.Dir(abs) != dir {
			return fmt.Errorf("refusing to delete file outside images_dir: %s", p)
		}
		st, err := os.Lstat(abs)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to delete non-regular file: %s", p)
		}
	}
	return nil
}

// ApplyDeletes 按计划物理删除文件，返回实际删除的路径与遇到的错误。
// 单个文件失败不中断其余删除；错误与路径一一对应。
func ApplyDeletes(plan DeletePlan) (deleted []string, errs []error) {
	for _, p := range plan.Delete {
		if err := os.Remove(p); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", p, err))
			continue
		}
		deleted = append(deleted, p)
	}
	return deleted, errs
}
