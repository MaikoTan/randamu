package manage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MaikoTan/randamu/internal/metadata"
)

// legacyName 匹配历史下载的文件名：{id}[-{hash}]_{p|v}{n}.{ext} 或 {id}.{ext}。
// 只能可靠推出来源（pixiv）、作品 ID 与页序号；标题等字段没有本地数据源。
var legacyName = regexp.MustCompile(`^([0-9]+)(?:-[0-9a-fA-F]+)?(?:_([pv])([0-9]+))?\.(jpg|jpeg|png|webp)$`)

// parseLegacyName 从历史文件名恢复 pixiv 来源、作品 ID 与页序号。
func parseLegacyName(name string) (id int64, page int, ok bool) {
	m := legacyName.FindStringSubmatch(name)
	if m == nil {
		return 0, 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if m[3] == "" {
		return id, 0, true
	}
	page, err = strconv.Atoi(m[3])
	if err != nil {
		return 0, 0, false
	}
	return id, page, true
}

// RepairFile 是单个待回填文件的计划或执行结果。
type RepairFile struct {
	Name   string        `json:"name"`
	Info   metadata.Info `json:"metadata"`
	Error  string        `json:"error,omitempty"`
	Status string        `json:"status,omitempty"`
}

// RepairReport 是一次元信息回填的结果。所有列表按文件名排序。
type RepairReport struct {
	Dir          string       `json:"dir"`
	Scanned      int          `json:"scanned"`
	Planned      int          `json:"planned"`
	Written      int          `json:"written"`
	Skipped      int          `json:"skipped"`
	Errors       int          `json:"errors"`
	Plan         []RepairFile `json:"plan,omitempty"`
	Results      []RepairFile `json:"results,omitempty"`
	Unrecognized []string     `json:"unrecognized"`
}

// PlanRepair 扫描 dir，为没有 randamu 元信息的图片生成回填计划。
// 已有有效元信息的文件跳过；元信息损坏的文件只报告、不覆盖。
// 文件名解析失败的 JPEG/PNG/WebP 列入 Unrecognized，不改动。
func PlanRepair(dir string) (RepairReport, error) {
	rep := RepairReport{Dir: dir, Plan: []RepairFile{}, Results: []RepairFile{}, Unrecognized: []string{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return rep, err
	}
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || strings.HasSuffix(strings.ToLower(e.Name()), ".part") {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp":
		default:
			continue
		}
		rep.Scanned++
		path := filepath.Join(dir, name)
		_, detectErr := metadata.Detect(path)
		if detectErr == nil {
			rep.Skipped++
			continue
		}
		if !errors.Is(detectErr, metadata.ErrNotFound) {
			// 文件里有 Marker 但 JSON 损坏：不覆盖未知内容。
			rep.Unrecognized = append(rep.Unrecognized, name)
			rep.Errors++
			continue
		}
		id, page, ok := parseLegacyName(name)
		if !ok {
			rep.Unrecognized = append(rep.Unrecognized, name)
			rep.Errors++
			continue
		}
		// mtime 作为下载时间的近似值（元数据上线前没有记录）。
		downloadedAt := ""
		if fi, err := e.Info(); err == nil {
			downloadedAt = fi.ModTime().UTC().Format(time.RFC3339)
		}
		rep.Plan = append(rep.Plan, RepairFile{Name: name, Info: metadata.Info{
			Source:       "pixiv",
			ID:           id,
			Page:         page,
			DownloadedAt: downloadedAt,
		}})
	}
	rep.Planned = len(rep.Plan)
	sort.Slice(rep.Plan, func(i, j int) bool { return rep.Plan[i].Name < rep.Plan[j].Name })
	sort.Strings(rep.Unrecognized)
	return rep, nil
}

// ApplyRepair 执行计划：逐文件写入元信息，并恢复原修改时间。
// 单文件失败不中断，结果写入 rep.Results；重复调用是幂等的。
func ApplyRepair(rep *RepairReport) {
	for _, item := range rep.Plan {
		path := filepath.Join(rep.Dir, item.Name)
		fi, statErr := os.Stat(path)
		result := RepairFile{Name: item.Name, Info: item.Info, Status: "ok"}
		switch {
		case statErr != nil:
			result.Status, result.Error = "error", statErr.Error()
		default:
			if err := metadata.Write(path, item.Info); err != nil {
				result.Status, result.Error = "error", err.Error()
			} else if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
				// 元信息已写好，但 mtime 被原子写重置为今天。
				result.Status, result.Error = "error", err.Error()
			}
		}
		if result.Status == "error" {
			rep.Errors++
		} else {
			rep.Written++
		}
		rep.Results = append(rep.Results, result)
	}
	sort.Slice(rep.Results, func(i, j int) bool { return rep.Results[i].Name < rep.Results[j].Name })
}

// Format 返回便于控制台阅读的多行摘要；plan 模式下显示前若干条计划。
func (r RepairReport) Format(showPlan int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "scanned: %d, planned: %d, skipped: %d, unrecognized: %d, errors: %d\n",
		r.Scanned, r.Planned, r.Skipped, len(r.Unrecognized), r.Errors)
	if r.Written > 0 {
		fmt.Fprintf(&b, "written: %d\n", r.Written)
	}
	show := func(title string, items []RepairFile, limit int) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "%s:\n", title)
		n := len(items)
		if limit > 0 && n > limit {
			n = limit
		}
		for _, item := range items[:n] {
			fmt.Fprintf(&b, "  %s  id=%d page=%d source=%s\n",
				item.Name, item.Info.ID, item.Info.Page, item.Info.Source)
			if item.Error != "" {
				fmt.Fprintf(&b, "    error: %s\n", item.Error)
			}
		}
		if n < len(items) {
			fmt.Fprintf(&b, "  ... %d more (use --json for all)\n", len(items)-n)
		}
	}
	show("plan", r.Plan, showPlan)
	if len(r.Results) > 0 {
		failed := make([]RepairFile, 0)
		for _, item := range r.Results {
			if item.Status == "error" {
				failed = append(failed, item)
			}
		}
		show("failed", failed, showPlan)
	}
	if len(r.Unrecognized) > 0 {
		fmt.Fprintf(&b, "unrecognized:\n")
		for _, name := range r.Unrecognized {
			fmt.Fprintf(&b, "  %s\n", name)
		}
	}
	return b.String()
}
