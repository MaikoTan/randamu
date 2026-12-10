// Package manage 只读扫描已下载的图片，按内嵌元信息列出或搜索图片。
package manage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MaikoTan/randamu/internal/metadata"
)

// File 是一张可管理的图片：文件名、路径与内嵌的来源信息。
type File struct {
	Name string        `json:"name"`
	Path string        `json:"-"`
	Info metadata.Info `json:"metadata"`
}

// Sort 字段与输出格式常量。
const (
	SortDownloaded = "downloaded"
	SortID         = "id"
	SortName       = "name"
	SortTitle      = "title"
	FormatJSONL    = "jsonl"
	FormatTable    = "table"
)

// Query 过滤图片。空字段忽略匹配；Tag 与 Keyword 不区分大小写。
type Query struct {
	Source  string
	ID      int64
	Tag     string
	Author  string
	Title   string
	Keyword string
	Sort    string // downloaded（默认）、id、name、title
	Desc    *bool  // 非 nil 时 true 降序、false 升序；nil 用字段默认值
	Limit   int
}

// Normalize 校验并补全排序参数；未知值返回错误。
func (q *Query) Normalize() error {
	if q.Sort == "" {
		q.Sort = SortDownloaded
	}
	switch q.Sort {
	case SortDownloaded, SortID, SortName, SortTitle:
	default:
		return fmt.Errorf("manage: unknown sort field %q", q.Sort)
	}
	return nil
}

// Descending 返回实际使用的降序标志：下载时间默认降序，其余字段默认升序。
func (q Query) Descending() bool {
	if q.Desc != nil {
		return *q.Desc
	}
	return q.Sort == SortDownloaded
}

// Compare 按 sort 字段比较两个结果；desc 只反转主键，文件名始终升序。
func Compare(a, b File, sortField string, desc bool) bool {
	key := func(f File) string {
		switch sortField {
		case SortID:
			// 补零便于按字符串比较数值；id 非负。
			return fmt.Sprintf("%020d", f.Info.ID)
		case SortName:
			return f.Name
		case SortTitle:
			return f.Info.Title
		default:
			return f.Info.DownloadedAt
		}
	}
	ak, bk := key(a), key(b)
	if ak != bk {
		if desc {
			return ak > bk
		}
		return ak < bk
	}
	return a.Name < b.Name
}

// Scan 平铺扫描 dir，只收录能读出 randamu 元信息的 JPEG/PNG/WebP。
// 子目录、.part 临时文件和无元信息的图片被忽略。结果排序后返回。
func Scan(dir string, q Query) ([]File, error) {
	if err := q.Normalize(); err != nil {
		return nil, err
	}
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
			out = append(out, File{Name: e.Name(), Path: path, Info: info})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return Compare(out[i], out[j], q.Sort, q.Descending())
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
func WriteJSONLines(out io.Writer, files []File) error {
	enc := json.NewEncoder(out)
	for _, f := range files {
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
	return nil
}

// DuplicateGroup 是一组内容相同（字节完全一致）的图片。
type DuplicateGroup struct {
	SHA256 string   `json:"sha256"`
	Size   int64    `json:"size"`
	Files  []string `json:"files"`
}

// Stats 是对已扫描图片的汇总统计。
type Stats struct {
	Total      int              `json:"total"`
	BySource   map[string]int   `json:"by_source"`
	ByAuthor   map[string]int   `json:"by_author"`
	TopTags    []TagCount       `json:"top_tags"`
	Oldest     string           `json:"oldest"`
	Newest     string           `json:"newest"`
	Duplicates []DuplicateGroup `json:"duplicates"`
}

// TagCount 是标签及其出现次数。
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// CollectStats 从 files 汇总统计信息；count>0 时只返回出现次数最多的前 count 个标签。
// 查重通过 SHA-256 比较文件字节内容，完全相同的分为一组（按文件名排序）。
func CollectStats(files []File, topTags int) (Stats, error) {
	st := Stats{
		BySource:   make(map[string]int),
		ByAuthor:   make(map[string]int),
		Duplicates: []DuplicateGroup{},
	}
	tags := make(map[string]int)
	byHash := make(map[string][]string)
	sizes := make(map[string]int64)
	for _, f := range files {
		st.Total++
		st.BySource[f.Info.Source]++
		if f.Info.Author != "" {
			st.ByAuthor[f.Info.Author]++
		}
		for _, t := range f.Info.Tags {
			tags[t]++
		}
		if f.Info.DownloadedAt != "" {
			if st.Oldest == "" || f.Info.DownloadedAt < st.Oldest {
				st.Oldest = f.Info.DownloadedAt
			}
			if st.Newest == "" || f.Info.DownloadedAt > st.Newest {
				st.Newest = f.Info.DownloadedAt
			}
		}
		// 查重需要重新读文件：File 只保存元信息，没有内容哈希。
		data, err := os.ReadFile(f.Path)
		if err != nil {
			return Stats{}, err
		}
		h := sha256.Sum256(data)
		key := hex.EncodeToString(h[:])
		byHash[key] = append(byHash[key], f.Path)
		sizes[key] = int64(len(data))
	}
	for tag, n := range tags {
		st.TopTags = append(st.TopTags, TagCount{Tag: tag, Count: n})
	}
	sort.Slice(st.TopTags, func(i, j int) bool {
		if st.TopTags[i].Count != st.TopTags[j].Count {
			return st.TopTags[i].Count > st.TopTags[j].Count
		}
		return st.TopTags[i].Tag < st.TopTags[j].Tag
	})
	if topTags > 0 && len(st.TopTags) > topTags {
		st.TopTags = st.TopTags[:topTags]
	}
	for h, paths := range byHash {
		if len(paths) < 2 {
			continue
		}
		sort.Strings(paths)
		st.Duplicates = append(st.Duplicates, DuplicateGroup{SHA256: h, Size: sizes[h], Files: paths})
	}
	sort.Slice(st.Duplicates, func(i, j int) bool {
		return st.Duplicates[i].SHA256 < st.Duplicates[j].SHA256
	})
	return st, nil
}

// WriteJSON 把任意值编码成单行 JSON 输出。
func WriteJSON(out io.Writer, v any) error {
	return json.NewEncoder(out).Encode(v)
}

// WriteTable 输出适合人看的简明表格：文件名、作品 id、来源、作者、标题。
func WriteTable(out io.Writer, files []File) error {
	if _, err := fmt.Fprintf(out, "%-32s %-12s %-12s %-16s %s\n",
		"FILE", "ID", "SOURCE", "AUTHOR", "TITLE"); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := fmt.Fprintf(out, "%-32s %-12d %-12s %-16s %s\n",
			truncate(f.Name, 32), f.Info.ID, truncate(f.Info.Source, 12),
			truncate(f.Info.Author, 16), truncate(f.Info.Title, 40)); err != nil {
			return err
		}
	}
	return nil
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
