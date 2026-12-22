// 本文件实现 facts 输入与证据 JSON 的严格解析（重复键、深度、大小、整数范围与类型）。
package facts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Record 表示一条已通过严格类型校验的 facts 记录。
type Record struct {
	Case   string
	Fields map[string]any
	// Path/Line/Column 为计划分析产生的源位置（可选，不参与 JSON 输入契约）。
	Path   string
	Line   int
	Column int
}

// Input 表示 facts 输入。
type Input struct {
	Records []Record
}

// jsonTreeParser 基于 json.Decoder 严格解析 JSON 并收集重复键/类型/上限问题。
type jsonTreeParser struct {
	dec      *json.Decoder
	issues   []string
	nodes    int
	maxDepth int
}

func newJSONTreeParser(data []byte) *jsonTreeParser {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return &jsonTreeParser{dec: dec, maxDepth: MaxDepth}
}

func (p *jsonTreeParser) addIssue(format string, args ...any) {
	if len(p.issues) < 64 {
		p.issues = append(p.issues, fmt.Sprintf(format, args...))
	}
}

func (p *jsonTreeParser) parse(depth int) (any, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON 深度超过上限 %d", p.maxDepth)
	}
	tok, err := p.dec.Token()
	if err != nil {
		return nil, err
	}
	p.nodes++
	if p.nodes > MaxValueNodes {
		return nil, fmt.Errorf("JSON 节点数超过上限 %d", MaxValueNodes)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := map[string]any{}
			seen := map[string]bool{}
			for p.dec.More() {
				kt, kerr := p.dec.Token()
				if kerr != nil {
					return nil, kerr
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("对象键必须为字符串")
				}
				if len(key) > 256 {
					p.addIssue("对象键过长")
				}
				val, verr := p.parse(depth + 1)
				if verr != nil {
					return nil, verr
				}
				if seen[key] {
					p.addIssue("重复键: %s", key)
					continue
				}
				seen[key] = true
				m[key] = val
			}
			if _, err := p.dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		case '[':
			var arr []any
			for p.dec.More() {
				val, verr := p.parse(depth + 1)
				if verr != nil {
					return nil, verr
				}
				arr = append(arr, val)
				if len(arr) > MaxRecords && depth == 0 {
					p.addIssue("数组元素超过上限 %d", MaxRecords)
				}
			}
			if _, err := p.dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("非法 JSON 分隔符 %q", t)
	case string:
		if len(t) > MaxStringLen {
			p.addIssue("字符串超过上限 %d", MaxStringLen)
			return nil, nil
		}
		return t, nil
	case json.Number:
		s := string(t)
		if strings.ContainsAny(s, ".eE") {
			p.addIssue("不允许浮点数: %s", s)
			return nil, nil
		}
		n, nerr := strconv.ParseInt(s, 10, 64)
		if nerr != nil {
			p.addIssue("整数超出有符号 64 位范围: %s", s)
			return nil, nil
		}
		return n, nil
	case bool:
		return t, nil
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("不支持的 JSON 值类型")
	}
}

// parseStrictJSON 解析顶层 JSON 并检查尾随内容与未知键问题（由调用方处理语义）。
func parseStrictJSON(data []byte) (any, []string, error) {
	if len(data) > MaxInputBytes {
		return nil, nil, fmt.Errorf("JSON 大小超过上限 %d 字节", MaxInputBytes)
	}
	p := newJSONTreeParser(data)
	root, err := p.parse(0)
	if err != nil {
		return nil, append(p.issues, "JSON 解析失败: "+truncateErr(err)), err
	}
	if _, terr := p.dec.Token(); terr != io.EOF {
		p.addIssue("JSON 含尾随内容")
	}
	return root, p.issues, nil
}

func truncateErr(err error) string {
	s := err.Error()
	if len(s) > 160 {
		return s[:160]
	}
	return s
}

// ParseStrictTree 以指定大小与深度上限严格解析 JSON 树，拒绝重复键、浮点与尾随内容。
func ParseStrictTree(data []byte, maxBytes, maxDepth int) (any, []string, error) {
	if len(data) > maxBytes {
		return nil, nil, fmt.Errorf("JSON 大小超过上限 %d 字节", maxBytes)
	}
	p := newJSONTreeParser(data)
	p.maxDepth = maxDepth
	root, err := p.parse(0)
	if err != nil {
		return nil, append(p.issues, "JSON 解析失败: "+truncateErr(err)), err
	}
	if _, terr := p.dec.Token(); terr != io.EOF {
		p.addIssue("JSON 含尾随内容")
	}
	return root, p.issues, nil
}

// ParseInput 严格解析 facts 输入 {"records":[{"case":"sample","actual":1}]}。
func ParseInput(data []byte) (*Input, []string) {
	in := &Input{}
	root, issues, err := parseStrictJSON(data)
	if err != nil {
		return in, issues
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return in, append(issues, "facts 输入顶层必须为对象")
	}
	for k := range obj {
		if k != "records" {
			issues = append(issues, "facts 输入含未知字段: "+k)
		}
	}
	rawRecords, ok := obj["records"]
	if !ok {
		return in, append(issues, "facts 输入缺少 records")
	}
	arr, ok := rawRecords.([]any)
	if !ok {
		return in, append(issues, "records 必须为数组")
	}
	if len(arr) > MaxRecords {
		issues = append(issues, fmt.Sprintf("records 超过上限 %d", MaxRecords))
		return in, issues
	}
	for i, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			issues = append(issues, fmt.Sprintf("records[%d] 必须为对象", i))
			continue
		}
		rawCase, hasCase := m["case"]
		caseName, ok := rawCase.(string)
		if !hasCase || !ok || strings.TrimSpace(caseName) == "" {
			issues = append(issues, fmt.Sprintf("records[%d].case 缺失或不是字符串", i))
			continue
		}
		if len(caseName) > 128 {
			issues = append(issues, fmt.Sprintf("records[%d].case 过长", i))
			continue
		}
		fields := map[string]any{}
		bad := false
		for k, v := range m {
			if k == "case" {
				continue
			}
			if len(k) > 128 {
				issues = append(issues, fmt.Sprintf("records[%d] 字段名过长", i))
				bad = true
				continue
			}
			switch v.(type) {
			case bool, int64, string:
				fields[k] = v
			default:
				issues = append(issues, fmt.Sprintf("records[%d].%s 类型无效（仅允许布尔、有符号 64 位整数或字符串）", i, k))
				bad = true
			}
		}
		if bad {
			continue
		}
		in.Records = append(in.Records, Record{Case: caseName, Fields: fields})
	}
	return in, issues
}
