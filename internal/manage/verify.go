package manage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"  // 注册 GIF 解码器
	_ "image/jpeg" // 注册 JPEG 解码器
	_ "image/png"  // 注册 PNG 解码器
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MaikoTan/randamu/internal/metadata"
	"github.com/MaikoTan/randamu/internal/webp"
)

// orphanPartMaxAge 与 retention 包的孤儿 .part 判定阈值保持一致。
const orphanPartMaxAge = 24 * time.Hour

// VerifyReport 是一次完整性检查的结果。所有列表都按文件名排序。
type VerifyReport struct {
	Dir         string           `json:"dir"`
	Total       int              `json:"total"`
	OK          int              `json:"ok"`
	NoMetadata  []string         `json:"no_metadata"`
	Undecodable []string         `json:"undecodable"`
	OrphanParts []string         `json:"orphan_parts"`
	Duplicates  []DuplicateGroup `json:"duplicates"`
}

// Verify 只读检查 dir 中的图片：无法解码的文件、缺少 randamu 元信息的图片、
// 超过 24 小时的孤儿 .part 文件，以及字节完全相同的重复组。
// 非图片扩展名的文件被忽略。
func Verify(dir string, now time.Time) (VerifyReport, error) {
	rep := VerifyReport{
		Dir:         dir,
		NoMetadata:  []string{},
		Undecodable: []string{},
		OrphanParts: []string{},
		Duplicates:  []DuplicateGroup{},
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return rep, err
	}
	byHash := make(map[string][]string)
	sizes := make(map[string]int64)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		path := filepath.Join(dir, name)
		if strings.HasSuffix(strings.ToLower(name), ".part") {
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > orphanPartMaxAge {
				rep.OrphanParts = append(rep.OrphanParts, name)
			}
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		default:
			continue
		}
		rep.Total++
		data, err := os.ReadFile(path)
		if err != nil || !decodable(path, ext) {
			rep.Undecodable = append(rep.Undecodable, name)
			continue
		}
		// GIF 是动图，按设计不写元信息，不算缺失。
		if ext != ".gif" {
			if _, err := metadata.Detect(path); err != nil {
				rep.NoMetadata = append(rep.NoMetadata, name)
				continue
			}
		}
		rep.OK++
		if len(data) > 0 {
			h := sha256Hex(data)
			byHash[h] = append(byHash[h], path)
			sizes[h] = int64(len(data))
		}
	}
	for h, paths := range byHash {
		if len(paths) < 2 {
			continue
		}
		sort.Strings(paths)
		rep.Duplicates = append(rep.Duplicates, DuplicateGroup{SHA256: h, Size: sizes[h], Files: paths})
	}
	sort.Strings(rep.NoMetadata)
	sort.Strings(rep.Undecodable)
	sort.Strings(rep.OrphanParts)
	sort.Slice(rep.Duplicates, func(i, j int) bool {
		return rep.Duplicates[i].SHA256 < rep.Duplicates[j].SHA256
	})
	return rep, nil
}

// sha256Hex 返回数据的小写十六进制 SHA-256。
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// decodable 按扩展名尝试完整解码图片，验证文件没有损坏。
func decodable(path, ext string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if ext == ".webp" {
		_, err = webp.Decode(f)
	} else {
		_, _, err = image.Decode(f)
	}
	return err == nil
}

// Format 返回便于控制台阅读的多行摘要。
func (r VerifyReport) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "images: %d, ok: %d, no metadata: %d, undecodable: %d, orphan .part: %d, duplicate groups: %d\n",
		r.Total, r.OK, len(r.NoMetadata), len(r.Undecodable), len(r.OrphanParts), len(r.Duplicates))
	section := func(title string, names []string) {
		if len(names) == 0 {
			return
		}
		fmt.Fprintf(&b, "%s:\n", title)
		for _, n := range names {
			fmt.Fprintf(&b, "  %s\n", n)
		}
	}
	section("no metadata", r.NoMetadata)
	section("undecodable", r.Undecodable)
	section("orphan .part", r.OrphanParts)
	if len(r.Duplicates) > 0 {
		b.WriteString("duplicates:\n")
		for _, g := range r.Duplicates {
			fmt.Fprintf(&b, "  %s (%d bytes)\n", g.SHA256[:12], g.Size)
			for _, p := range g.Files {
				fmt.Fprintf(&b, "    %s\n", p)
			}
		}
	}
	return b.String()
}
