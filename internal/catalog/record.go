// Package catalog manages the reference library independently of the desktop UI.
package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Record is shared with the portable library JSON. Cover and Images are local.
type Record struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	Tags        []string `json:"tags"`
	URL         string   `json:"url"`
	Status      string   `json:"status"`
	Date        string   `json:"date"`
	Note        string   `json:"note"`
	Practice    string   `json:"practice"`
	Why         string   `json:"why"`
	Related     []string `json:"related"`
	Checked     string   `json:"checked"`
	EvidenceURL string   `json:"evidenceUrl,omitempty"`
	Favorite    string   `json:"favorite,omitempty"`
	License     string   `json:"license,omitempty"`
	Platforms   string   `json:"platforms,omitempty"`
	Cover       string   `json:"cover,omitempty"`
	Images      []string `json:"images,omitempty"`
}

type ImportReport struct {
	Added     int      `json:"added"`
	Updated   int      `json:"updated"`
	Skipped   int      `json:"skipped"`
	Conflicts []string `json:"conflicts"`
}

var (
	validID  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	coverKey = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*(/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*$`)
)

func validURL(s string) bool {
	if s == "" {
		return true
	}
	if strings.Contains(s, `\`) || strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	return true
}

// Validate checks one record, without following references or reading files.
func Validate(r Record) error {
	if !validID.MatchString(r.ID) {
		return fmt.Errorf("资料编号只能使用英文字母、数字、连字符和下划线")
	}
	switch r.Type {
	case "作者", "作品", "文献", "开源工具":
	default:
		return fmt.Errorf("%s 的资料类型无效", r.ID)
	}
	if strings.TrimSpace(r.Title) == "" || strings.TrimSpace(r.Author) == "" {
		return fmt.Errorf("%s 的题名和作者均不能为空", r.ID)
	}
	if r.Tags == nil || r.Related == nil {
		return fmt.Errorf("%s 的 tags 和 related 必须是字符串数组", r.ID)
	}
	for _, id := range r.Related {
		if !validID.MatchString(id) || id == r.ID {
			return fmt.Errorf("%s 的关联编号 %q 无效", r.ID, id)
		}
	}
	if !validURL(r.URL) || !validURL(r.EvidenceURL) {
		return fmt.Errorf("%s 的链接必须是带主机名的 HTTP 或 HTTPS 网址", r.ID)
	}
	if r.Favorite != "" && r.Favorite != "1" && r.Favorite != "0" {
		return fmt.Errorf("%s 的收藏标记必须为字符串 1 或 0", r.ID)
	}
	if r.Cover != "" && (!coverKey.MatchString(r.Cover) || !filepath.IsLocal(r.Cover)) {
		return fmt.Errorf("%s 的本地封面键无效", r.ID)
	}
	if len(r.Images) != 0 && r.Images[0] != r.Cover {
		return fmt.Errorf("%s 的封面必须与首张图片一致", r.ID)
	}
	for _, key := range r.Images {
		if !coverKey.MatchString(key) || !filepath.IsLocal(key) {
			return fmt.Errorf("%s 的本地图片键无效", r.ID)
		}
	}
	return nil
}

func decode(data []byte) ([]Record, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	// encoding/json accepts null as the zero value of a Go string. Reject it
	// explicitly so malformed exports cannot silently erase a field.
	var fields []map[string]any
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil, fmt.Errorf("请选择 UTF-8 编码的资料库 JSON 数组")
	}
	for i, row := range fields {
		for key, v := range row {
			if strings.EqualFold(key, "cover") || strings.EqualFold(key, "images") {
				delete(row, key)
				continue
			}
			if key == "tags" || key == "related" {
				values, _ := v.([]any)
				for _, item := range values {
					if _, ok := item.(string); !ok {
						return nil, fmt.Errorf("第 %d 条的 %s 必须是字符串数组", i+1, key)
					}
				}
			} else if _, ok := v.(string); !ok {
				return nil, fmt.Errorf("第 %d 条的 %s 必须是字符串", i+1, key)
			}
		}
	}
	normalized, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var records []Record
	reader := json.NewDecoder(bytes.NewReader(normalized))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&records); err != nil {
		return nil, fmt.Errorf("资料字段有误，未导入任何记录。%w", err)
	}
	seen := make(map[string]bool, len(records))
	for i := range records {
		r := &records[i]
		r.Cover = ""
		r.Images = nil
		if err := Validate(*r); err != nil {
			return nil, fmt.Errorf("第 %d 条资料有误。%w", i+1, err)
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("重复的资料编号 %s", r.ID)
		}
		seen[r.ID] = true
	}
	return records, nil
}
