// 本文件实现 facts-v1 场景断言求值：严格类型、不完整证据保留已发现命中。
package facts

import "fmt"

// Hit 表示一条断言不满足形成的命中。
type Hit struct {
	RecordIndex int
	Case        string
	Field       string
	Op          string
	Actual      any
	Expected    any
	Path        string
	Line        int
	Column      int
}

// Result 表示一次 facts 求值结果。
type Result struct {
	Hits     []Hit
	Issues   []string
	Complete bool
}

// Evaluate 逐条记录逐项求值；任一断言不满足即命中，证据问题记录到 Issues。
func Evaluate(spec *Spec, in *Input, inputIssues []string) Result {
	res := Result{Issues: append([]string{}, inputIssues...)}
	if spec == nil {
		res.Issues = append(res.Issues, "规则契约缺失")
		return res
	}
	if in == nil {
		in = &Input{}
	}
	seenCase := map[string]int{}
	for idx, rec := range in.Records {
		if !spec.CaseSet[rec.Case] {
			res.Issues = append(res.Issues, fmt.Sprintf("records[%d].case 为未知场景 %q", idx, rec.Case))
			continue
		}
		seenCase[rec.Case]++
		assertions := spec.ByCase[rec.Case]
		hitAt := func(field, op string, actual, expected any) {
			res.Hits = append(res.Hits, Hit{RecordIndex: idx, Case: rec.Case, Field: field, Op: op, Actual: actual, Expected: expected,
				Path: rec.Path, Line: rec.Line, Column: rec.Column})
		}
		for _, a := range assertions {
			actual, exists := rec.Fields[a.Field]
			if !exists {
				res.Issues = append(res.Issues, fmt.Sprintf("records[%d](%s) 缺字段 %s", idx, rec.Case, a.Field))
				continue
			}
			switch a.Op {
			case "eq", "ne":
				exp, ok := a.Value.(int64)
				_ = exp
				if !sameStrictType(actual, a.Value) {
					res.Issues = append(res.Issues, fmt.Sprintf("records[%d](%s).%s 类型与断言值不一致", idx, rec.Case, a.Field))
					continue
				}
				_ = ok
				equal := valuesEqual(actual, a.Value)
				satisfied := equal
				if a.Op == "ne" {
					satisfied = !equal
				}
				if !satisfied {
					hitAt(a.Field, a.Op, actual, a.Value)
				}
			case "le", "ge":
				exp, ok := a.Value.(int64)
				if !ok {
					res.Issues = append(res.Issues, fmt.Sprintf("断言 %s.%s op=%s 期望值不是 64 位整数", rec.Case, a.Field, a.Op))
					continue
				}
				act, ok := actual.(int64)
				if !ok {
					res.Issues = append(res.Issues, fmt.Sprintf("records[%d](%s).%s 不是有符号 64 位整数，无法执行 %s", idx, rec.Case, a.Field, a.Op))
					continue
				}
				satisfied := act <= exp
				if a.Op == "ge" {
					satisfied = act >= exp
				}
				if !satisfied {
					hitAt(a.Field, a.Op, act, exp)
				}
			case "same", "different":
				otherField, ok := a.Value.(string)
				if !ok {
					res.Issues = append(res.Issues, fmt.Sprintf("断言 %s.%s op=%s 字段名无效", rec.Case, a.Field, a.Op))
					continue
				}
				other, exists := rec.Fields[otherField]
				if !exists {
					res.Issues = append(res.Issues, fmt.Sprintf("records[%d](%s) 缺少对比字段 %s", idx, rec.Case, otherField))
					continue
				}
				if !sameStrictType(actual, other) {
					res.Issues = append(res.Issues, fmt.Sprintf("records[%d](%s) 字段 %s 与 %s 类型不一致", idx, rec.Case, a.Field, otherField))
					continue
				}
				equal := valuesEqual(actual, other)
				satisfied := equal
				if a.Op == "different" {
					satisfied = !equal
				}
				if !satisfied {
					hitAt(a.Field, a.Op, actual, other)
				}
			default:
				res.Issues = append(res.Issues, fmt.Sprintf("未知操作 %q", a.Op))
			}
		}
	}
	for _, c := range spec.Cases {
		if seenCase[c] == 0 {
			res.Issues = append(res.Issues, fmt.Sprintf("缺少必需场景 %q", c))
		}
	}
	res.Complete = len(res.Issues) == 0
	return res
}

func sameStrictType(a, b any) bool {
	switch a.(type) {
	case bool:
		_, ok := b.(bool)
		return ok
	case int64:
		_, ok := b.(int64)
		return ok
	case string:
		_, ok := b.(string)
		return ok
	default:
		return false
	}
}

func valuesEqual(a, b any) bool {
	switch x := a.(type) {
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case int64:
		y, ok := b.(int64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	default:
		return false
	}
}
