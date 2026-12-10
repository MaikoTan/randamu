// Package manage 只读扫描已下载的图片，按内嵌元信息列出或搜索图片。
package manage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MaikoTan/randamu/internal/metadata"
)

// File 是一张可管理的图片：文件名与内嵌的来源信息。
type File struct {
	Name string        `json:"name"`
	Info metadata.Info `json:"metadata"`
}

// Query 过滤图片。空字段忽略匹配；Tag 与 Keyword 不区分大小写。
type Query struct {
	Source  string
	ID      int64
	Tag     string
	Author  string
	Title   string
	Keyword string
	Limit   int
}

// Scan 平铺扫描 dir，只收录能读出 randamu 元信息的 JPEG/PNG/WebP。
// 子目录、.part 临时文件和无元信息的图片被忽略。结果按下载时间从新到旧排序。
func Scan(dir string, q Query) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []File
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".part") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := metadata.Detect(path)
		if err != nil || info.Source == "" {
			// 无元信息、格式不支持或文件损坏的图片不纳入管理结果。
			continue
		}
		if match(info, q) {
			out = append(out, File{Name: e.Name(), Info: info})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Info.DownloadedAt == out[j].Info.DownloadedAt {
			return out[i].Name < out[j].Name
		}
		return out[i].Info.DownloadedAt > out[j].Info.DownloadedAt
	})
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func match(info metadata.Info, q Query) bool {
	if q.Source != "" && !strings.Contains(strings.ToLower(info.Source), strings.ToLower(q.Source)) {
		return false
	}
	if q.ID != 0 && info.ID != q.ID {
		return false
	}
	if q.Tag != "" && !containsFold(info.Tags, q.Tag) {
		return false
	}
	if q.Author != "" && !strings.Contains(strings.ToLower(info.Author), strings.ToLower(q.Author)) {
		return false
	}
	if q.Title != "" && !strings.Contains(strings.ToLower(info.Title), strings.ToLower(q.Title)) {
		return false
	}
	if q.Keyword != "" && !keywordMatch(info, q.Keyword) {
		return false
	}
	return true
}

func containsFold(tags []string, want string) bool {
	w := strings.ToLower(want)
	for _, t := range tags {
		if strings.ToLower(t) == w {
			return true
		}
	}
	return false
}

// keywordMatch 在来源、标题、作者、标签与原图地址中做子串搜索。
func keywordMatch(info metadata.Info, keyword string) bool {
	k := strings.ToLower(keyword)
	for _, s := range []string{info.Source, info.Title, info.Author, info.URL} {
		if strings.Contains(strings.ToLower(s), k) {
			return true
		}
	}
	return containsFold(info.Tags, k) || strings.Contains(strings.ToLower(strings.Join(info.Tags, " ")), k)
}

// WriteJSONLines 把图片逐行写成 JSON，便于命令行与脚本消费。
func WriteJSONLines(files []File, out *os.File) error {
	enc := json.NewEncoder(out)
	for _, f := range files {
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
	return nil
}

// ErrNoImagesDir 是管理命令未找到图片目录时的错误。
var ErrNoImagesDir = errors.New("manage: images_dir is empty")
