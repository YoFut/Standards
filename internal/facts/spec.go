// Package facts 实现受限声明式 facts-v1 规则解释器、严格证据解析与生产证据绑定校验。
//
// 该包只处理布尔、有符号 64 位整数与字符串；不执行规则代码、不访问网络、不读取夹具。
package facts

import (
	"fmt"
	"math"
	"strings"
)

const (
	// EvaluatorName 是本地规则 params.evaluator 的合法值。
	EvaluatorName = "facts-v1"
	// MaxParamsBytes 限制参数解析大小。
	MaxInputBytes = 1 << 20
	MaxDepth      = 16
	MaxRecords    = 10000
	MaxStringLen  = 4096
	MaxCases      = 256
	MaxAssertions = 4096
	MaxValueNodes = 200000
)

// Assertion 表示一条场景断言。
type Assertion struct {
	Case  string
	Field string
	Op    string
	Value any // bool / int64 / string
}

// Spec 表示解析后的 facts-v1 规则契约。
type Spec struct {
	RuleID     string
	Cases      []string
	CaseSet    map[string]bool
	Assertions []Assertion
	ByCase     map[string][]Assertion
}

// EvaluateParams 从规则 [params] 解析并校验 facts-v1 契约。
func EvaluateParams(ruleID string, params map[string]any) (*Spec, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("params 不能为空")
	}
	allowed := map[string]bool{"evaluator": true, "cases": true, "assertions": true, "assertions_json": true}
	for k := range params {
		if !allowed[k] {
			return nil, fmt.Errorf("facts-v1 不接受 params.%s", k)
		}
	}
	ev, ok := params["evaluator"]
	if !ok {
		return nil, fmt.Errorf("缺少 params.evaluator = %q", EvaluatorName)
	}
	evs, ok := ev.(string)
	if !ok || evs != EvaluatorName {
		return nil, fmt.Errorf("params.evaluator 必须为 %q", EvaluatorName)
	}
	rawCases, ok := params["cases"]
	if !ok {
		return nil, fmt.Errorf("缺少 params.cases")
	}
	caseList, err := toStringList(rawCases)
	if err != nil {
		return nil, fmt.Errorf("params.cases: %w", err)
	}
	if len(caseList) == 0 {
		return nil, fmt.Errorf("params.cases 不能为空")
	}
	if len(caseList) > MaxCases {
		return nil, fmt.Errorf("params.cases 超过上限 %d", MaxCases)
	}
	spec := &Spec{RuleID: ruleID, CaseSet: map[string]bool{}, ByCase: map[string][]Assertion{}}
	for _, c := range caseList {
		if strings.TrimSpace(c) == "" {
			return nil, fmt.Errorf("params.cases 含空场景名")
		}
		if len(c) > 128 {
			return nil, fmt.Errorf("params.cases 场景名过长")
		}
		if spec.CaseSet[c] {
			return nil, fmt.Errorf("params.cases 含重复场景名 %q", c)
		}
		spec.CaseSet[c] = true
		spec.Cases = append(spec.Cases, c)
	}
	rawAssertions, hasAssertions := params["assertions"]
	rawAssertionsJSON, hasAssertionsJSON := params["assertions_json"]
	if hasAssertions && hasAssertionsJSON {
		return nil, fmt.Errorf("params.assertions 与 params.assertions_json 不能同时出现")
	}
	var items []map[string]any
	if hasAssertionsJSON {
		jsonText, ok := rawAssertionsJSON.(string)
		if !ok || strings.TrimSpace(jsonText) == "" {
			return nil, fmt.Errorf("params.assertions_json 必须为非空 JSON 字符串")
		}
		tree, issues, perr := parseStrictJSON([]byte(jsonText))
		if perr != nil || len(issues) > 0 {
			if perr != nil {
				return nil, fmt.Errorf("params.assertions_json JSON 无效: %v", perr)
			}
			return nil, fmt.Errorf("params.assertions_json JSON 无效: %s", strings.Join(issues, "；"))
		}
		arr, ok := tree.([]any)
		if !ok {
			return nil, fmt.Errorf("params.assertions_json 顶层必须为数组")
		}
		for i, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("params.assertions_json[%d] 必须为对象", i)
			}
			items = append(items, m)
		}
	} else if hasAssertions {
		var terr error
		items, terr = toTableList(rawAssertions)
		if terr != nil {
			return nil, fmt.Errorf("params.assertions: %w", terr)
		}
	} else {
		return nil, fmt.Errorf("缺少 params.assertions 或 params.assertions_json")
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("params.assertions 不能为空")
	}
	if len(items) > MaxAssertions {
		return nil, fmt.Errorf("params.assertions 超过上限 %d", MaxAssertions)
	}
	allowedKeys := map[string]bool{"case": true, "field": true, "op": true, "value": true}
	for i, item := range items {
		for k := range item {
			if !allowedKeys[k] {
				return nil, fmt.Errorf("params.assertions[%d] 含未知字段 %q", i, k)
			}
		}
		caseName, _ := item["case"].(string)
		if caseName == "" {
			return nil, fmt.Errorf("params.assertions[%d].case 必须为非空字符串", i)
		}
		if !spec.CaseSet[caseName] {
			return nil, fmt.Errorf("params.assertions[%d].case 引用未知场景 %q", i, caseName)
		}
		fieldName, _ := item["field"].(string)
		if strings.TrimSpace(fieldName) == "" || fieldName == "case" {
			return nil, fmt.Errorf("params.assertions[%d].field 必须为非空字符串且不能为 case", i)
		}
		op, _ := item["op"].(string)
		rawVal, hasVal := item["value"]
		if !hasVal {
			return nil, fmt.Errorf("params.assertions[%d].value 缺失", i)
		}
		val, verr := normalizeParamValue(rawVal)
		if verr != nil {
			return nil, fmt.Errorf("params.assertions[%d].value: %w", i, verr)
		}
		switch op {
		case "eq", "ne":
			if val == nil {
				return nil, fmt.Errorf("params.assertions[%d].value 必须为布尔、整数或字符串", i)
			}
		case "le", "ge":
			if _, ok := val.(int64); !ok {
				return nil, fmt.Errorf("params.assertions[%d].op=%s 的 value 必须为有符号 64 位整数", i, op)
			}
		case "same", "different":
			s, ok := val.(string)
			if !ok || strings.TrimSpace(s) == "" || s == "case" {
				return nil, fmt.Errorf("params.assertions[%d].op=%s 的 value 必须为同记录字段名", i, op)
			}
		default:
			return nil, fmt.Errorf("params.assertions[%d].op=%q 不受支持（仅 eq/ne/le/ge/same/different）", i, op)
		}
		a := Assertion{Case: caseName, Field: fieldName, Op: op, Value: val}
		spec.Assertions = append(spec.Assertions, a)
		spec.ByCase[caseName] = append(spec.ByCase[caseName], a)
	}
	for _, c := range spec.Cases {
		if len(spec.ByCase[c]) == 0 {
			return nil, fmt.Errorf("场景 %q 没有任何断言", c)
		}
	}
	return spec, nil
}

// Subset 返回仅包含指定活动场景的契约子集；保持期望字段与断言原顺序。
func (s *Spec) Subset(cases map[string]bool) *Spec {
	if s == nil {
		return nil
	}
	out := &Spec{RuleID: s.RuleID, CaseSet: map[string]bool{}, ByCase: map[string][]Assertion{}}
	for _, c := range s.Cases {
		if cases[c] {
			out.Cases = append(out.Cases, c)
			out.CaseSet[c] = true
		}
	}
	for _, a := range s.Assertions {
		if cases[a.Case] {
			out.Assertions = append(out.Assertions, a)
			out.ByCase[a.Case] = append(out.ByCase[a.Case], a)
		}
	}
	return out
}

// RequiredFields 返回每个场景断言引用的字段集合（含 same/different 右字段）。
func (s *Spec) RequiredFields() map[string][]string {
	out := map[string][]string{}
	for _, c := range s.Cases {
		seen := map[string]bool{}
		var fields []string
		for _, a := range s.ByCase[c] {
			if !seen[a.Field] {
				seen[a.Field] = true
				fields = append(fields, a.Field)
			}
			if a.Op == "same" || a.Op == "different" {
				if other, ok := a.Value.(string); ok && !seen[other] {
					seen[other] = true
					fields = append(fields, other)
				}
			}
		}
		out[c] = fields
	}
	return out
}

// toStringList 将 TOML/JSON 解码出的列表规范化为字符串数组。
func toStringList(raw any) ([]string, error) {
	switch v := raw.(type) {
	case []string:
		return append([]string{}, v...), nil
	case []any:
		out := make([]string, 0, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("第 %d 项必须为字符串", i)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("应为字符串数组")
	}
}

// toTableList 将 TOML/JSON 解码出的表数组规范化为 map 列表。
func toTableList(raw any) ([]map[string]any, error) {
	switch v := raw.(type) {
	case []map[string]any:
		return v, nil
	case []any:
		out := make([]map[string]any, 0, len(v))
		for i, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("第 %d 项必须为表", i)
			}
			out = append(out, m)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("应为表数组")
	}
}

// normalizeParamValue 将 TOML 解码值严格规范为 bool/int64/string，拒绝浮点与隐式转换。
func normalizeParamValue(raw any) (any, error) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		if len(v) > MaxStringLen {
			return nil, fmt.Errorf("字符串超过上限 %d", MaxStringLen)
		}
		return v, nil
	case int:
		return int64(v), nil
	case int64:
		return v, nil
	case int32:
		return int64(v), nil
	case uint64:
		if v > math.MaxInt64 {
			return nil, fmt.Errorf("整数超出有符号 64 位范围")
		}
		return int64(v), nil
	case float64:
		return nil, fmt.Errorf("不允许浮点值")
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("仅允许布尔、整数和字符串")
	}
}
