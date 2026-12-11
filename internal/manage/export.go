package manage

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// csvHeader 是清单的列顺序，与 metadata.Info 的字段保持一致。
var csvHeader = []string{
	"name", "source", "id", "page", "title", "author", "tags", "url", "downloaded_at",
}

// WriteCSV 把图片清单写成 CSV（UTF-8，无 BOM）。
// 标签用分号连接，避免与 CSV 的逗号分隔冲突；encoding/csv 负责处理引号与换行。
func WriteCSV(out io.Writer, files []File) error {
	w := csv.NewWriter(out)
	if err := w.Write(csvHeader); err != nil {
		return err
	}
	for _, f := range files {
		row := []string{
			f.Name,
			f.Info.Source,
			strconv.FormatInt(f.Info.ID, 10),
			strconv.Itoa(f.Info.Page),
			f.Info.Title,
			f.Info.Author,
			strings.Join(f.Info.Tags, ";"),
			f.Info.URL,
			f.Info.DownloadedAt,
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
