// 本文件验证 facts-v1 参数契约的 assertions_json 兼容形式与严格拒绝。
package facts

import "testing"

func TestEvaluateParamsAssertionsJSONCompatibility(t *testing.T) {
	params := map[string]any{
		"evaluator":       "facts-v1",
		"cases":           []any{"sample"},
		"assertions_json": `[{"case":"sample","field":"actual","op":"eq","value":0}]`,
	}
	spec, err := EvaluateParams("EX-COMPAT-001", params)
	if err != nil {
		t.Fatalf("assertions_json 兼容形式应被接受: %v", err)
	}
	in, issues := ParseInput([]byte(`{"records":[{"case":"sample","actual":1}]}`))
	if len(issues) > 0 {
		t.Fatalf("输入解析失败: %v", issues)
	}
	res := Evaluate(spec, in, nil)
	if !res.Complete || len(res.Hits) != 1 {
		t.Fatalf("期望完整证据且命中 1 条: %+v", res)
	}
	// 与 assertions 互斥。
	params["assertions"] = []any{map[string]any{"case": "sample", "field": "actual", "op": "eq", "value": 0}}
	if _, err := EvaluateParams("EX-COMPAT-001", params); err == nil {
		t.Fatal("assertions 与 assertions_json 同时出现应拒绝")
	}
	delete(params, "assertions")
	// 浮点/重复键/未知字段拒绝。
	params["assertions_json"] = `[{"case":"sample","field":"actual","op":"eq","value":1.5}]`
	if _, err := EvaluateParams("EX-COMPAT-001", params); err == nil {
		t.Fatal("assertions_json 浮点值应拒绝")
	}
	params["assertions_json"] = `[{"case":"sample","field":"actual","op":"eq","value":1,"value":2}]`
	if _, err := EvaluateParams("EX-COMPAT-001", params); err == nil {
		t.Fatal("assertions_json 重复键应拒绝")
	}
}
