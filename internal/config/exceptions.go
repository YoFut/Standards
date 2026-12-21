// 本文件校验 .yofut.exceptions.toml 与 .yofut.baseline.json 的结构与安全约束。
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
)

// ExceptionEntry 表示一条精确例外审批记录。
type ExceptionEntry struct {
	Rule        string `toml:"rule"`
	File        string `toml:"file"`
	Symbol      string `toml:"symbol"`
	Fingerprint string `toml:"fingerprint"`
	Owner       string `toml:"owner"`
	Reason      string `toml:"reason"`
	Approval    string `toml:"approval"`
	Expires     string `toml:"expires"`
}

// ExceptionsFile 表示 .yofut.exceptions.toml 的完整结构。
type ExceptionsFile struct {
	Schema     int              `toml:"schema"`
	Exceptions []ExceptionEntry `toml:"exceptions"`
}

// BaselineEntry 表示一条迁移期基线指纹记录。
type BaselineEntry struct {
	Rule        string `json:"rule"`
	File        string `json:"file"`
	Symbol      string `json:"symbol"`
	Fingerprint string `json:"fingerprint"`
	Count       int    `json:"count"`
}

// BaselineFile 表示 .yofut.baseline.json 的完整结构。
type BaselineFile struct {
	Schema  int             `json:"schema"`
	Entries []BaselineEntry `json:"entries"`
}

// LoadExceptions 读取并校验例外文件；文件不存在时返回 nil。
//
// 参数：
//   - root：项目根目录
//
// 返回：解析后的例外文件；语法、字段或过期校验失败时返回错误。
func LoadExceptions(root string) (*ExceptionsFile, error) {
	p := filepath.Join(root, ExceptionsFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取 %s 失败: %w", ExceptionsFileName, err)
	}
	var ef ExceptionsFile
	if err := catalog.DecodeTOMLStrict(data, ExceptionsFileName, &ef); err != nil {
		return nil, err
	}
	if ef.Schema != SchemaVersion {
		return nil, fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 %d", ExceptionsFileName, ef.Schema, SchemaVersion)
	}
	now := time.Now().UTC()
	for i, e := range ef.Exceptions {
		if strings.TrimSpace(e.Rule) == "" {
			return nil, fmt.Errorf("%s: exceptions[%d].rule 不能为空", ExceptionsFileName, i)
		}
		if strings.TrimSpace(e.File) == "" {
			return nil, fmt.Errorf("%s: exceptions[%d].file 不能为空", ExceptionsFileName, i)
		}
		if strings.ContainsAny(e.File, "*?[") || strings.Contains(e.File, "..") || strings.HasPrefix(e.File, "/") {
			return nil, fmt.Errorf("%s: exceptions[%d].file 禁止通配或越界路径", ExceptionsFileName, i)
		}
		for field, val := range map[string]string{
			"symbol": e.Symbol, "fingerprint": e.Fingerprint, "owner": e.Owner,
			"reason": e.Reason, "approval": e.Approval, "expires": e.Expires,
		} {
			if strings.TrimSpace(val) == "" {
				return nil, fmt.Errorf("%s: exceptions[%d].%s 不能为空", ExceptionsFileName, i, field)
			}
		}
		expires, err := parseExpiryUTC(e.Expires)
		if err != nil {
			return nil, fmt.Errorf("%s: exceptions[%d].expires 无效: %v", ExceptionsFileName, i, err)
		}
		if !expires.After(now) {
			return nil, fmt.Errorf("%s: exceptions[%d].expires 已过期（%s）", ExceptionsFileName, i, e.Expires)
		}
	}
	return &ef, nil
}

// parseExpiryUTC 解析 UTC 到期日；仅日期按当日 00:00 UTC 处理。
func parseExpiryUTC(s string) (time.Time, error) {
	layouts := []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02"}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("应为 RFC3339 或 YYYY-MM-DD 的 UTC 时间")
}

// LoadBaseline 读取并严格校验基线文件；文件不存在时返回 nil。
//
// 参数：
//   - root：项目根目录
//
// 返回：解析后的基线文件；字段缺失或未知字段时返回错误。
func LoadBaseline(root string) (*BaselineFile, error) {
	p := filepath.Join(root, BaselineFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取 %s 失败: %w", BaselineFileName, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var bf BaselineFile
	if err := dec.Decode(&bf); err != nil {
		return nil, fmt.Errorf("%s: JSON 解析失败: %v", BaselineFileName, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("%s: 存在多余 JSON 内容", BaselineFileName)
	}
	if bf.Schema != SchemaVersion {
		return nil, fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 %d", BaselineFileName, bf.Schema, SchemaVersion)
	}
	for i, e := range bf.Entries {
		if strings.TrimSpace(e.Rule) == "" || strings.TrimSpace(e.File) == "" ||
			strings.TrimSpace(e.Symbol) == "" || strings.TrimSpace(e.Fingerprint) == "" {
			return nil, fmt.Errorf("%s: entries[%d] 的 rule、file、symbol、fingerprint 不能为空", BaselineFileName, i)
		}
		if e.Count < 1 {
			return nil, fmt.Errorf("%s: entries[%d].count 必须大于 0", BaselineFileName, i)
		}
	}
	return &bf, nil
}
