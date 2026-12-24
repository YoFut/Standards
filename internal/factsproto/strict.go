// 本文件实现事实协议 JSON 的严格解析：大小/深度/节点上限、重复键拒绝与未知字段拒绝。
package factsproto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Limits 表示严格解析资源上限；零值表示使用默认值。
type Limits struct {
	MaxBytes int
	MaxDepth int
	MaxNodes int
}

// DefaultLimits 返回协议默认解析上限。
func DefaultLimits() Limits {
	return Limits{MaxBytes: 64 << 20, MaxDepth: 64, MaxNodes: 2000000}
}

func (l Limits) normalized() Limits {
	d := DefaultLimits()
	if l.MaxBytes <= 0 {
		l.MaxBytes = d.MaxBytes
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = d.MaxDepth
	}
	if l.MaxNodes <= 0 {
		l.MaxNodes = d.MaxNodes
	}
	return l
}

// Parse 严格解析并校验事实协议 JSON。
//
// 返回：解析成功时为 Facts；解析或校验失败时 Facts 可能为 nil 且 issues 非空。
// 未知字段、重复键、尾随内容、浮点数、超限与非法枚举均记为问题，绝不降级猜测。
func Parse(data []byte, lim Limits) (*Facts, []string) {
	lim = lim.normalized()
	var issues []string
	if len(data) > lim.MaxBytes {
		return nil, []string{fmt.Sprintf("事实 JSON 大小超过上限 %d 字节", lim.MaxBytes)}
	}
	if err := checkStrictJSON(data, lim); err != nil {
		return nil, []string{err.Error()}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var f Facts
	if err := dec.Decode(&f); err != nil {
		return nil, []string{"事实 JSON 解析失败: " + truncate(err.Error(), 200)}
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, []string{"事实 JSON 含尾随内容"}
	}
	if issues = f.Validate(); len(issues) > 0 {
		return &f, issues
	}
	f.Normalize()
	return &f, nil
}

// ParseFactsStrict 是 Parse 的便捷别名，使用默认上限。
func ParseFactsStrict(data []byte) (*Facts, []string) {
	return Parse(data, DefaultLimits())
}

// checkStrictJSON 扫描 token 流，拒绝重复键、超深/超节点、浮点数与尾随内容。
func checkStrictJSON(data []byte, lim Limits) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	stack := []*frame{}
	nodes := 0
	depth := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("事实 JSON 语法错误: %s", truncate(err.Error(), 160))
		}
		nodes++
		if nodes > lim.MaxNodes {
			return fmt.Errorf("事实 JSON 节点数超过上限 %d", lim.MaxNodes)
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				if len(stack) > 0 && stack[len(stack)-1].object {
					if stack[len(stack)-1].expectKey {
						return fmt.Errorf("事实 JSON 对象缺少键")
					}
					stack[len(stack)-1].expectKey = true
				}
				depth++
				if depth > lim.MaxDepth {
					return fmt.Errorf("事实 JSON 深度超过上限 %d", lim.MaxDepth)
				}
				if d == '{' {
					stack = append(stack, &frame{object: true, keys: map[string]bool{}, expectKey: true})
				} else {
					stack = append(stack, &frame{object: false})
				}
			case '}', ']':
				if len(stack) == 0 {
					return fmt.Errorf("事实 JSON 括号不平衡")
				}
				top := stack[len(stack)-1]
				if d == '}' && !top.object || d == ']' && top.object {
					return fmt.Errorf("事实 JSON 括号类型不匹配")
				}
				stack = stack[:len(stack)-1]
				depth--
			}
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].object {
			top := stack[len(stack)-1]
			if top.expectKey {
				key, ok := tok.(string)
				if !ok {
					return fmt.Errorf("事实 JSON 对象键必须为字符串")
				}
				if top.keys[key] {
					return fmt.Errorf("事实 JSON 含重复键 %q", key)
				}
				top.keys[key] = true
				top.expectKey = false
				continue
			}
			top.expectKey = true
		}
		if n, ok := tok.(json.Number); ok {
			if bytes.ContainsAny([]byte(n), ".eE") {
				return fmt.Errorf("事实 JSON 不允许浮点数: %s", n)
			}
		}
	}
	if len(stack) != 0 {
		return fmt.Errorf("事实 JSON 未闭合")
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("事实 JSON 含尾随内容")
		}
		return fmt.Errorf("事实 JSON 含尾随内容")
	}
	return nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// MarshalDeterministic 返回规范化后的确定性 JSON（不转义 HTML）。
func (f *Facts) MarshalDeterministic() ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("事实对象为空")
	}
	if issues := f.Validate(); len(issues) > 0 {
		return nil, fmt.Errorf("事实协议无效: %v", issues)
	}
	clone := *f
	clone.Normalize()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&clone); err != nil {
		return nil, err
	}
	out := bytes.TrimRight(buf.Bytes(), "\n")
	return out, nil
}

// ParseExecutionPolicy 严格解析执行策略 JSON（用于适配器请求）。
func decodeStrict(data []byte, out any) []string {
	lim := DefaultLimits()
	if len(data) > lim.MaxBytes {
		return []string{fmt.Sprintf("JSON 大小超过上限 %d 字节", lim.MaxBytes)}
	}
	if err := checkStrictJSON(data, lim); err != nil {
		return []string{err.Error()}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return []string{"JSON 解析失败: " + truncate(err.Error(), 200)}
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return []string{"JSON 含尾随内容"}
	}
	return nil
}
