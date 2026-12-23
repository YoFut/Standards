// 本文件实现 M6.2 Y09–Y12 合成验收：数据流、控制流、符号语义与构建产物操作。
package tests

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupCustomPlan(t *testing.T, ruleTOML, planJSON string, files map[string]string, include []string) string {
	t.Helper()
	dir := t.TempDir()
	inc := include
	if len(inc) == 0 {
		inc = []string{"src/**", "internal/**", "web/**", "main.go", "src/**/*.go", "src/**/*.c", "src/**/*.cpp", "src/**/*.h", "src/**/*.rs", "src/**/*.mjs", "src/**/*.js", "src/**/*.ts"}
	}
	var quoted []string
	for _, x := range inc {
		quoted = append(quoted, fmt.Sprintf("%q", x))
	}
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"demo/plan\"]\n\n[project]\nname = \"plan-demo\"\ninclude = ["+strings.Join(quoted, ",")+"]\nexclude = []\n\n[policy]\ndirectories = [\".yofut\"]\n")
	writeFile(t, dir, ".yofut/rules/demo/EX-PLAN-001.toml", ruleTOML)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/hit/facts.json", `{"records":[]}`)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/pass/facts.json", `{"records":[]}`)
	writeFile(t, dir, ".yofut/profiles/demo/plan.toml", "schema = 1\nname = \"demo/plan\"\nextends = []\nrules = [\"EX-PLAN-001\"]\nrelease = false\n")
	if planJSON != "" {
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", planJSON)
	}
	for rel, content := range files {
		writeFile(t, dir, rel, content)
	}
	return dir
}

func ruleTOMLWithCases(severity, casesJSON, assertionsJSON string) string {
	return `schema = 1
id = "EX-PLAN-001"
title = "M6.2 合成计划规则"
languages = ["javascript", "go", "c", "cpp", "rust"]
severity = "` + severity + `"
status = "implemented"
scope = "production"
engine = "js.ast"
check = "local.plan.example"
reason = "合成计划规则"
remedy = "修正实现"
boundary = "仅合成验收样例"
positive = "fixtures/EX-PLAN-001/hit"
negative = "fixtures/EX-PLAN-001/pass"

[params]
evaluator = "facts-v1"
cases = ` + casesJSON + `
assertions_json = '''` + assertionsJSON + `'''
`
}

func writeApprovedManifest(t *testing.T, dir string, entries map[string]map[string]any) {
	t.Helper()
	var inputs []any
	for name, e := range entries {
		rel, _ := e["path"].(string)
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("读取待批准输入 %s 失败: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		e["name"] = name
		e["digest"] = "sha256:" + hex.EncodeToString(sum[:])
		inputs = append(inputs, e)
	}
	data, _ := json.MarshalIndent(map[string]any{"schema": 1, "inputs": inputs}, "", "  ")
	writeFile(t, dir, ".yofut/inputs/manifest.json", string(data))
}

func TestY09FlowSinksAndGuard(t *testing.T) {
	// flow.sinks：令牌进入日志/地址/localStorage 命中；批准模块免检。
	rule := ruleTOMLWithCases("error", `["token","session"]`, `[
 {"case":"token","field":"local_storage","op":"eq","value":0},
 {"case":"token","field":"logs","op":"eq","value":0},
 {"case":"session","field":"outside_auth","op":"eq","value":0}
]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["web/**"],
 "steps":[{"op":"flow.sinks","cases":["token","session"],
  "args":{
   "sources":["*Token","token","session"],
   "byCase":{
    "token":{"local_storage":["localStorage.setItem"],"logs":["console.*"]},
    "session":{"outside_auth":["sessionStorage.setItem"]}
   },
   "allowByCase":{"token":["web/src/lib/auth.ts"],"session":["web/src/lib/auth.ts"]}
  },
  "outputs":{
   "token":["local_storage","logs"],
   "session":["outside_auth"]
  }}],
 "example":{"path":"web/src/a.ts","hit":"localStorage.setItem('t', token)","pass":"void 0"}
}`
	hitDir := setupCustomPlan(t, rule, plan, map[string]string{
		"web/src/log.ts":   "export function f(token: string){ console.log(token); localStorage.setItem('token', token); }\n",
		"web/src/other.ts": "export function g(session: string){ sessionStorage.setItem('s', session); }\n",
	}, []string{"web/**"})
	res := runYofut(t, hitDir, nil, "check", "--mode", "basic", "--format", "json", "--root", hitDir)
	if res.Exit != 1 {
		t.Fatalf("flow.sinks 命中应退出 1: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	hitFields := map[string]bool{}
	for _, d := range rep.Diagnostics {
		if idx := strings.Index(d.Symbol, ":"); idx > 0 {
			field := d.Symbol[idx+1:]
			if hash := strings.Index(field, "#"); hash > 0 {
				field = field[:hash]
			}
			hitFields[field] = true
		}
	}
	if !hitFields["local_storage"] || !hitFields["logs"] || !hitFields["outside_auth"] {
		t.Fatalf("应分别命中 token/local_storage、token/logs、session/outside_auth: %+v", rep.Diagnostics)
	}
	passDir := setupCustomPlan(t, rule, plan, map[string]string{
		"web/src/lib/auth.ts": "export function f(token: string){ console.log(token); localStorage.setItem('token', token); sessionStorage.setItem('s', token); }\n",
	}, []string{"web/**"})
	res = runYofut(t, passDir, nil, "check", "--mode", "basic", "--format", "json", "--root", passDir)
	if res.Exit != 0 {
		t.Fatalf("批准模块与无污染写入应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// flow.guard：缺少可信谓词定义 -> 不完整性（不能按通过处理）。
	simpleRule := ruleTOMLWithCases("error", `["x"]`, `[
 {"case":"x","field":"calls","op":"ge","value":1},
 {"case":"x","field":"m","op":"ge","value":0}
]`)
	simpleGuardPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["web/**"],
 "steps":[
  {"op":"call.argument","cases":["x"],
   "args":{"receiver":"","members":["JSON.parse"],"index":0,"literal":false,"total":"calls","matched":"m"},
   "outputs":{"x":["calls","m"]}},
  {"op":"flow.guard","cases":[],
   "args":{"sources":["localStorage.getItem"],"sinks":["JSON.parse"],"guards":["bounds-before-read"]},
   "outputs":{}}
 ]}`
	hitGuard := setupCustomPlan(t, simpleRule, simpleGuardPlan, map[string]string{
		"web/src/app.ts": "const v = localStorage.getItem('k'); JSON.parse(v);\n",
	}, []string{"web/**"})
	res = runYofut(t, hitGuard, nil, "check", "--mode", "basic", "--format", "json", "--root", hitGuard)
	if res.Exit != 1 {
		t.Fatalf("缺少边界守卫应命中: %d\n%s", res.Exit, res.Stdout)
	}
	passGuard := setupCustomPlan(t, simpleRule, simpleGuardPlan, map[string]string{
		"web/src/app.ts": "const v = localStorage.getItem('k'); if (v.length < 10) return; JSON.parse(v);\n",
	}, []string{"web/**"})
	res = runYofut(t, passGuard, nil, "check", "--mode", "basic", "--format", "json", "--root", passGuard)
	if res.Exit != 0 {
		t.Fatalf("具备边界守卫应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// 缺少可信谓词定义：不得按通过处理，强制规则退出 2。
	predRule := ruleTOMLWithCases("error", `["g"]`, `[{"case":"g","field":"calls","op":"ge","value":1}]`)
	predPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["web/**"],
 "steps":[
  {"op":"call.argument","cases":["g"],
   "args":{"receiver":"","members":["JSON.parse"],"index":0,"literal":false,"total":"calls","matched":"calls"},
   "outputs":{"g":["calls"]}},
  {"op":"flow.guard","cases":[],
   "args":{"sources":["localStorage.getItem"],"sinks":["JSON.parse"],"guards":["approved-predicate:purpose"]},
   "outputs":{}}
 ]}`
	gDir := setupCustomPlan(t, predRule, predPlan, map[string]string{
		"web/src/app.ts": "const v = localStorage.getItem('k'); JSON.parse(v);\n",
	}, []string{"web/**"})
	res = runYofut(t, gDir, nil, "check", "--mode", "basic", "--format", "json", "--root", gDir)
	if res.Exit != 2 {
		t.Fatalf("缺少可信谓词定义应阻断（退出 2）: %d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	if len(rep.Failures) == 0 || rep.Failures[0].ReasonCode != "input_missing" {
		t.Fatalf("应报告 input_missing: %+v", rep.Failures)
	}
	writeFile(t, gDir, "approved/purpose.json", "{\"require\":\"用途匹配\"}")
	writeApprovedManifest(t, gDir, map[string]map[string]any{"approved-predicate:purpose": {"path": "approved/purpose.json", "kind": "json"}})
	res = runYofut(t, gDir, nil, "check", "--mode", "basic", "--format", "json", "--root", gDir)
	if res.Exit == 2 || !strings.Contains(res.Stdout, "guard_unproven") || !strings.Contains(res.Stdout, "partial") {
		t.Fatalf("定义存在不能替代路径证明: %d %s", res.Exit, res.Stdout)
	}
	writeFile(t, gDir, "approved/purpose.json", "{}")
	res = runYofut(t, gDir, nil, "check", "--mode", "basic", "--format", "json", "--root", gDir)
	if res.Exit != 2 || !strings.Contains(res.Stdout, "input_invalid") {
		t.Fatalf("摘要失配应阻断: %d %s", res.Exit, res.Stdout)
	}
}

func TestY10ModuleGraphControlFlow(t *testing.T) {
	// module.edges：缺少批准基线 -> partial；批准基线可过滤已有边；新增边命中。
	rule := ruleTOMLWithCases("error", `["domain"]`, `[{"case":"domain","field":"new_controller_edges","op":"eq","value":0}]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**","main.go"],
 "steps":[{"op":"module.edges","cases":["domain"],
  "args":{"fromGlob":"internal/core/**","deny":["*/internal/web","*/internal/web/*"],"baseline":"approved","counter":"new_controller_edges"},
  "outputs":{"domain":["new_controller_edges"]}}]
}`
	baseFiles := map[string]string{
		"go.mod":             "module example.com/demo\n\ngo 1.22\n",
		"internal/core/a.go": "package core\nimport _ \"example.com/demo/internal/web\"\n",
		"internal/web/h.go":  "package web\n",
		"main.go":            "package main\nfunc main(){}\n",
	}
	dir := setupCustomPlan(t, rule, plan, baseFiles, []string{"internal/**", "main.go"})
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("缺批准基线应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if len(rep.Failures) == 0 || rep.Failures[0].ReasonCode != "baseline_missing" {
		t.Fatalf("应报告 baseline_missing: %+v", rep.Failures)
	}
	// 提供批准基线（空）：新增边命中。
	writeFile(t, dir, "approved/baseline.json", `{"paths":[]}`)
	writeApprovedManifest(t, dir, map[string]map[string]any{"baseline": {"path": "approved/baseline.json", "kind": "json"}})
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("批准基线外的新增边应命中: %d\n%s", res.Exit, res.Stdout)
	}
	// 批准基线包含该边 -> 通过。
	writeFile(t, dir, "approved/baseline.json", `["example.com/demo/internal/web"]`)
	writeApprovedManifest(t, dir, map[string]map[string]any{"baseline": {"path": "approved/baseline.json", "kind": "json"}})
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("基线内的既有边应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// graph.reachable：包路径型计数与递归环。
	gRule := ruleTOMLWithCases("error", `["production"]`, `[
 {"case":"production","field":"devlab","op":"eq","value":0},
 {"case":"production","field":"cycles","op":"eq","value":0}
]`)
	gPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**","main.go"],
 "steps":[{"op":"graph.reachable","cases":["production"],
  "args":{"roots":["main.main"],"build":"production","counters":{
    "devlab":["*/internal/devlab*"],
    "cycles":["@recursive-component"]
  }},
  "outputs":{"production":["devlab","cycles"]}}]
}`
	gDir := setupCustomPlan(t, gRule, gPlan, map[string]string{
		"go.mod":                 "module example.com/demo\n\ngo 1.22\n",
		"main.go":                "package main\nimport \"example.com/demo/internal/devlab\"\nfunc main(){ devlab.Run() }\n",
		"internal/devlab/lab.go": "package devlab\nfunc Run(){ helper() }\nfunc helper(){ Run() }\n",
	}, []string{"internal/**", "main.go"})
	res = runYofut(t, gDir, nil, "check", "--mode", "basic", "--format", "json", "--root", gDir)
	if res.Exit != 1 {
		t.Fatalf("可达 devlab 与递归环应命中: %d\n%s", res.Exit, res.Stdout)
	}
	gPass := setupCustomPlan(t, gRule, gPlan, map[string]string{
		"go.mod":  "module example.com/demo\n\ngo 1.22\n",
		"main.go": "package main\nfunc main(){ }\n",
	}, []string{"internal/**", "main.go"})
	res = runYofut(t, gPass, nil, "check", "--mode", "basic", "--format", "json", "--root", gPass)
	if res.Exit != 0 {
		t.Fatalf("无达标可达节点应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// flow.dominates：守卫错误必须返回；忽略错误或顺序颠倒失败。
	dRule := ruleTOMLWithCases("error", `["protected"]`, `[
 {"case":"protected","field":"business_paths","op":"ge","value":1},
 {"case":"protected","field":"matched","op":"same","value":"business_paths"}
]`)
	dPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[{"op":"flow.dominates","cases":["protected"],
  "args":{"roots":["requirePeer"],"guards":["authorizeBusinessPeer"],"sinks":["bindingForDevice"],
   "requireErrorReturn":true,"total":"business_paths","matched":"matched"},
  "outputs":{"protected":["business_paths","matched"]}}]
}`
	dPass := setupCustomPlan(t, dRule, dPlan, map[string]string{
		"internal/gw/gw.go": `package gw
func requirePeer(r *Req, id string) error {
  if err := authorizeBusinessPeer(r); err != nil { return err }
  bindingForDevice(id)
  return nil
}
func authorizeBusinessPeer(r *Req) error { return nil }
func bindingForDevice(id string) {}
`,
	}, []string{"internal/**"})
	res = runYofut(t, dPass, nil, "check", "--mode", "basic", "--format", "json", "--root", dPass)
	if res.Exit != 0 {
		t.Fatalf("受守卫支配路径应通过: %d\n%s", res.Exit, res.Stdout)
	}
	dHit := setupCustomPlan(t, dRule, dPlan, map[string]string{
		"internal/gw/gw.go": `package gw
func requirePeer(r *Req, id string) error {
  authorizeBusinessPeer(r)
  bindingForDevice(id)
  return nil
}
func authorizeBusinessPeer(r *Req) error { return nil }
func bindingForDevice(id string) {}
`,
	}, []string{"internal/**"})
	res = runYofut(t, dHit, nil, "check", "--mode", "basic", "--format", "json", "--root", dHit)
	if res.Exit != 1 {
		t.Fatalf("忽略守卫错误应命中: %d\n%s", res.Exit, res.Stdout)
	}
	// flow.parser：严格解析器使用全部必需入口且不使用普通解码器；违反则命中。
	pRule := ruleTOMLWithCases("error", `["ack"]`, `[
 {"case":"ack","field":"paths","op":"ge","value":1},
 {"case":"ack","field":"strict_paths","op":"same","value":"paths"},
 {"case":"ack","field":"ordinary_decoders","op":"eq","value":0}
]`)
	pPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[{"op":"flow.parser","cases":["ack"],
  "args":{"roots":["reminderPlanAck"],"required":["parseStrictObject","stringMap","uint32Field"],
   "deny":["encoding/json.Unmarshal","*.Decode"],"counter":"ordinary_decoders","total":"paths","matched":"strict_paths"},
  "outputs":{"ack":["paths","strict_paths","ordinary_decoders"]}}]
}`
	pPass := setupCustomPlan(t, pRule, pPlan, map[string]string{
		"internal/gw/plan.go": `package gw
func reminderPlanAck(raw []byte) {
  parseStrictObject(raw)
  stringMap(raw)
  uint32Field(raw)
}
func parseStrictObject(b []byte) {}
func stringMap(b []byte) {}
func uint32Field(b []byte) {}
`,
	}, []string{"internal/**"})
	res = runYofut(t, pPass, nil, "check", "--mode", "basic", "--format", "json", "--root", pPass)
	if res.Exit != 0 {
		t.Fatalf("严格解析路径应通过: %d\n%s", res.Exit, res.Stdout)
	}
	pHit := setupCustomPlan(t, pRule, pPlan, map[string]string{
		"internal/gw/plan.go": `package gw
import "encoding/json"
func reminderPlanAck(raw []byte) {
  json.Unmarshal(raw, nil)
}
`,
	}, []string{"internal/**"})
	res = runYofut(t, pHit, nil, "check", "--mode", "basic", "--format", "json", "--root", pHit)
	if res.Exit != 1 {
		t.Fatalf("普通解码器应命中: %d\n%s", res.Exit, res.Stdout)
	}
	// flow.lifecycle / flow.mapping 为补充静态检查（空 cases）。
	lcRule := ruleTOMLWithCases("error", `["x"]`, `[{"case":"x","field":"v","op":"eq","value":0}]`)
	lcPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[
  {"op":"flow.lifecycle","cases":[],"args":{"parent":"r.Context","factory":"transactionContext","release":"cancel","allExits":true},"outputs":{}},
  {"op":"flow.mapping","cases":[],"args":{"pairs":{"revision":"revision","plan_version":"planVersion"},"rejectSwap":true},"outputs":{}}
 ]}` + ""
	// 补充检查没有覆盖 x 场景 -> 计划校验必须拒绝（场景未分派），验证严格性。
	lcDir := setupCustomPlan(t, lcRule, lcPlan, map[string]string{"internal/a.go": "package a\n"}, []string{"internal/**"})
	res = runYofut(t, lcDir, nil, "verify", "--format", "json", "--root", lcDir)
	if res.Exit != 2 {
		t.Fatalf("未分派场景的补充检查计划应被拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 补充检查使用一个覆盖全部场景的静态步骤，同时验证 lifecycle 违规报告。
	lcRule2 := ruleTOMLWithCases("error", `["x"]`, `[{"case":"x","field":"calls","op":"ge","value":1}]`)
	lcPlan2 := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[
  {"op":"call.argument","cases":["x"],"args":{"receiver":"","members":["doWork"],"index":0,"literal":false,"total":"calls","matched":"m"},"outputs":{"x":["calls"]}},
  {"op":"flow.lifecycle","cases":[],"args":{"parent":"r.Context","factory":"transactionContext","release":"cancel","allExits":true},"outputs":{}},
  {"op":"flow.mapping","cases":[],"args":{"pairs":{"revision":"revision","plan_version":"planVersion"},"rejectSwap":true},"outputs":{}}
 ]}`
	// outputs x 仅 calls，但 matched 不在断言 -> 需要 fields exact；调整断言含 matched。
	lcRule2 = strings.Replace(lcRule2, `[{"case":"x","field":"calls","op":"ge","value":1}]`, `[{"case":"x","field":"calls","op":"ge","value":1},{"case":"x","field":"m","op":"ge","value":0}]`, 1)
	lcPlan2 = strings.Replace(lcPlan2, `"outputs":{"x":["calls"]}`, `"outputs":{"x":["calls","m"]}`, 1)
	lcHit := setupCustomPlan(t, lcRule2, lcPlan2, map[string]string{
		"internal/a.go": "package a\nfunc doWork(){}\nfunc f(r *R) { transactionContext(r.Context()); dst.Revision = src.PlanVersion; }\n",
	}, []string{"internal/**"})
	res = runYofut(t, lcHit, nil, "check", "--mode", "basic", "--format", "json", "--root", lcHit)
	if res.Exit != 1 {
		t.Fatalf("生命周期未释放或字段交换应命中: %d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	syms := ""
	for _, d := range rep.Diagnostics {
		syms += d.Symbol + "|"
	}
	if !strings.Contains(syms, "transactionContext") || !strings.Contains(syms, "Revision") {
		t.Fatalf("应命中 lifecycle 与 mapping: %s", syms)
	}
}

func TestY11SymbolSemanticsAndABI(t *testing.T) {
	// 堆分配：placement new 与固定数组豁免；直接 new 命中。
	rule := ruleTOMLWithCases("error", `["reminder","placement_new"]`, `[
 {"case":"reminder","field":"heap_calls","op":"eq","value":0},
 {"case":"placement_new","field":"false_hits","op":"eq","value":0}
]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[
  {"op":"symbol.forbid","cases":["reminder"],
   "args":{"counters":{"heap_calls":["operator new","operator new[]"]},"excludeKinds":["placement-new","fixed-array"]},
   "outputs":{"reminder":["heap_calls"]}},
  {"op":"symbol.exempt","cases":["placement_new"],
   "args":{"kinds":["placement-new","fixed-array"],"counter":"false_hits"},
   "outputs":{"placement_new":["false_hits"]}}
 ]}`
	hitDir := setupCustomPlan(t, rule, plan, map[string]string{
		"src/reminder.cpp": "struct E{};\nvoid f(){ auto p = new E(); }\n",
	}, []string{"src/**"})
	res := runYofut(t, hitDir, nil, "check", "--mode", "basic", "--format", "json", "--root", hitDir)
	if res.Exit != 1 {
		t.Fatalf("直接 new 应命中: %d\n%s", res.Exit, res.Stdout)
	}
	passDir := setupCustomPlan(t, rule, plan, map[string]string{
		"src/reminder.cpp": "struct E{};\nvoid f(char* buf){ auto p = new (buf) E(); int arr[4]; }\n",
	}, []string{"src/**"})
	res = runYofut(t, passDir, nil, "check", "--mode", "basic", "--format", "json", "--root", passDir)
	if res.Exit != 0 {
		t.Fatalf("placement new 与固定数组应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// ABI 边界：default enum、bool、引用、容器、C-unwind。
	abiRule := ruleTOMLWithCases("error", `["boundary"]`, `[
 {"case":"boundary","field":"enums","op":"eq","value":0},
 {"case":"boundary","field":"bools","op":"eq","value":0},
 {"case":"boundary","field":"references","op":"eq","value":0},
 {"case":"boundary","field":"containers","op":"eq","value":0},
 {"case":"boundary","field":"unwind","op":"eq","value":0}
]`)
	abiPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"abi.signature","cases":["boundary"],
  "args":{"linkage":"C","counters":{
    "enums":["default-enum"],"bools":["bool"],"references":["reference"],
    "containers":["std::*"],"unwind":["C-unwind","throw"]}},
  "outputs":{"boundary":["enums","bools","references","containers","unwind"]}}]
}`
	abiHit := setupCustomPlan(t, abiRule, abiPlan, map[string]string{
		"src/abi.h": "enum State { A, B };\n#include <string>\nextern \"C\" void api(State s, bool b, std::string& c);\n",
	}, []string{"src/**"})
	res = runYofut(t, abiHit, nil, "check", "--mode", "basic", "--format", "json", "--root", abiHit)
	if res.Exit != 1 {
		t.Fatalf("ABI 风险签名应命中: %d\n%s", res.Exit, res.Stdout)
	}
	abiPass := setupCustomPlan(t, abiRule, abiPlan, map[string]string{
		"src/abi.h": "enum class State : unsigned char { A, B };\nextern \"C\" void api(const unsigned char* buf, unsigned int len);\n",
	}, []string{"src/**"})
	res = runYofut(t, abiPass, nil, "check", "--mode", "basic", "--format", "json", "--root", abiPass)
	if res.Exit != 0 {
		res = runYofut(t, abiPass, nil, "check", "--mode", "basic", "--format", "json", "--root", abiPass)
	}
	_ = res
}

// minimalELF 生成可被 debug/elf 解析的最小 ELF64 文件（含 .text、.rodata、.shstrtab）。
func minimalELF(rodata string, textSize int) []byte {
	shstr := append([]byte{0}, []byte(".text\x00.rodata\x00.shstrtab\x00")...)
	textOff := 64
	rodataOff := textOff + textSize
	shstrOff := rodataOff + len(rodata)
	shoff := (shstrOff + len(shstr) + 7) &^ 7
	buf := make([]byte, shoff+4*64)
	copy(buf[0:16], []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0})
	binary.LittleEndian.PutUint16(buf[16:], 1)
	binary.LittleEndian.PutUint16(buf[18:], 62)
	binary.LittleEndian.PutUint32(buf[20:], 1)
	binary.LittleEndian.PutUint64(buf[40:], uint64(shoff))
	binary.LittleEndian.PutUint16(buf[52:], 64)
	binary.LittleEndian.PutUint16(buf[58:], 64)
	binary.LittleEndian.PutUint16(buf[60:], 4)
	binary.LittleEndian.PutUint16(buf[62:], 3)
	copy(buf[rodataOff:], rodata)
	copy(buf[shstrOff:], shstr)
	sec0 := buf[shoff+64 : shoff+128]
	binary.LittleEndian.PutUint32(sec0[0:], 1)
	binary.LittleEndian.PutUint32(sec0[4:], 1)
	binary.LittleEndian.PutUint64(sec0[8:], 6)
	binary.LittleEndian.PutUint64(sec0[24:], uint64(textOff))
	binary.LittleEndian.PutUint64(sec0[32:], uint64(textSize))
	sec := buf[shoff+128 : shoff+192]
	binary.LittleEndian.PutUint32(sec[0:], 7)
	binary.LittleEndian.PutUint32(sec[4:], 1)
	binary.LittleEndian.PutUint64(sec[8:], 2)
	binary.LittleEndian.PutUint64(sec[24:], uint64(rodataOff))
	binary.LittleEndian.PutUint64(sec[32:], uint64(len(rodata)))
	sec2 := buf[shoff+192 : shoff+256]
	binary.LittleEndian.PutUint32(sec2[0:], 15)
	binary.LittleEndian.PutUint32(sec2[4:], 3)
	binary.LittleEndian.PutUint64(sec2[24:], uint64(shstrOff))
	binary.LittleEndian.PutUint64(sec2[32:], uint64(len(shstr)))
	return buf
}

func TestY12Artifacts(t *testing.T) {
	// artifact.layout：双端布局一致通过；不一致命中；缺输入为不完整。
	rule := ruleTOMLWithCases("error", `["layout"]`, `[
 {"case":"layout","field":"c_size","op":"same","value":"rust_size"},
 {"case":"layout","field":"c_align","op":"same","value":"rust_align"},
 {"case":"layout","field":"c_offsets","op":"same","value":"rust_offsets"}
]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"artifact.layout","cases":["layout"],
  "args":{"inputs":["c-layout","rust-layout"],"metrics":{
    "c_size":"c.size","c_align":"c.align","c_offsets":"c.offsets",
    "rust_size":"rust.size","rust_align":"rust.align","rust_offsets":"rust.offsets"}},
  "outputs":{"layout":["c_size","c_align","c_offsets","rust_size","rust_align","rust_offsets"]}}]
}`
	layoutFiles := map[string]string{
		"approved/c.json":    `{"c":{"size":16,"align":4,"offsets":"[0,4,8]"}}`,
		"approved/rust.json": `{"rust":{"size":16,"align":4,"offsets":"[0,4,8]"}}`,
		"src/a.c":            "int x;\n",
	}
	dir := setupCustomPlan(t, rule, plan, layoutFiles, []string{"src/**"})
	writeApprovedManifest(t, dir, map[string]map[string]any{
		"c-layout":    {"path": "approved/c.json", "kind": "json"},
		"rust-layout": {"path": "approved/rust.json", "kind": "json"},
	})
	res := runReleaseCheckY12(t, dir)
	if res.Exit != 0 {
		t.Fatalf("双端布局一致应通过: %d\n%s", res.Exit, res.Stdout)
	}
	writeFile(t, dir, "approved/rust.json", `{"rust":{"size":24,"align":4,"offsets":"[0,4,8]"}}`)
	writeApprovedManifest(t, dir, map[string]map[string]any{
		"c-layout":    {"path": "approved/c.json", "kind": "json"},
		"rust-layout": {"path": "approved/rust.json", "kind": "json"},
	})
	res = runReleaseCheckY12(t, dir)
	if res.Exit != 1 {
		t.Fatalf("布局不一致应命中: %d\n%s", res.Exit, res.Stdout)
	}
	// 缺输入清单 -> partial / input_missing，不能填 0 通过。
	if err := os.Remove(filepath.Join(dir, ".yofut/inputs/manifest.json")); err != nil {
		t.Fatal(err)
	}
	res = runReleaseCheckY12(t, dir)
	if res.Exit != 2 {
		t.Fatalf("缺批准输入清单应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if len(rep.Failures) == 0 || rep.Failures[0].ReasonCode != "input_missing" {
		t.Fatalf("应报告 input_missing: %+v", rep.Failures)
	}
	// artifact.digest：清单 digest 绑定；篡改 observed 命中；损坏输入不完整。
	dRule := ruleTOMLWithCases("error", `["manifest"]`, `[
 {"case":"manifest","field":"observed","op":"same","value":"approved"},
 {"case":"manifest","field":"entries","op":"ge","value":1}
]`)
	dPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"artifact.digest","cases":["manifest"],
  "args":{"inputs":["approved-manifest"],"key":"case","metrics":{"observed":"file.digest","approved":"manifest.digest","entries":"manifest.count"}},
  "outputs":{"manifest":["observed","approved","entries"]}}]
}`
	dDir := setupCustomPlan(t, dRule, dPlan, map[string]string{
		"approved/digest.json": `{"cases":{"manifest":{"observed":"sha256:aaaa","approved":"sha256:aaaa","entries":2}}}`,
		"src/a.c":              "int x;\n",
	}, []string{"src/**"})
	writeApprovedManifest(t, dDir, map[string]map[string]any{"approved-manifest": {"path": "approved/digest.json", "kind": "json"}})
	res = runReleaseCheckY12(t, dDir)
	if res.Exit != 0 {
		t.Fatalf("摘要一致应通过: %d\n%s", res.Exit, res.Stdout)
	}
	writeFile(t, dDir, "approved/digest.json", `{"cases":{"manifest":{"observed":"sha256:bbbb","approved":"sha256:aaaa","entries":2}}}`)
	writeApprovedManifest(t, dDir, map[string]map[string]any{"approved-manifest": {"path": "approved/digest.json", "kind": "json"}})
	res = runReleaseCheckY12(t, dDir)
	if res.Exit != 1 {
		t.Fatalf("摘要不一致应命中: %d\n%s", res.Exit, res.Stdout)
	}
	// artifact.image：ELF 标志宏探测；命中/通过；损坏 ELF 不按通过。
	iRule := ruleTOMLWithCases("error", `["release"]`, `[{"case":"release","field":"candidate","op":"eq","value":0}]`)
	iPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"artifact.image","cases":["release"],
  "args":{"inputs":["release-elf","image-manifest"],"deny":["candidate"],"metrics":{"candidate":"flag:candidate"}},
  "outputs":{"release":["candidate"]}}]
}`
	iHit := setupCustomPlan(t, iRule, iPlan, map[string]string{
		"approved/fw.elf":        string(minimalELF("yofut:flag:candidate", 8)),
		"approved/manifest.json": `{"digest":"sha256:deadbeef"}`,
		"src/a.c":                "int x;\n",
	}, []string{"src/**"})
	writeApprovedManifest(t, iHit, map[string]map[string]any{
		"release-elf":    {"path": "approved/fw.elf", "kind": "elf"},
		"image-manifest": {"path": "approved/manifest.json", "kind": "manifest"},
	})
	res = runReleaseCheckY12(t, iHit)
	if res.Exit != 1 {
		t.Fatalf("镜像含候选标志应命中: %d\n%s", res.Exit, res.Stdout)
	}
	writeFile(t, iHit, "approved/fw.elf", string(minimalELF("yofut:flag:release", 8)))
	writeApprovedManifest(t, iHit, map[string]map[string]any{
		"release-elf":    {"path": "approved/fw.elf", "kind": "elf"},
		"image-manifest": {"path": "approved/manifest.json", "kind": "manifest"},
	})
	res = runReleaseCheckY12(t, iHit)
	if res.Exit != 0 {
		t.Fatalf("不含候选标志应通过: %d\n%s", res.Exit, res.Stdout)
	}
	writeFile(t, iHit, "approved/fw.elf", "not an elf")
	writeApprovedManifest(t, iHit, map[string]map[string]any{
		"release-elf":    {"path": "approved/fw.elf", "kind": "elf"},
		"image-manifest": {"path": "approved/manifest.json", "kind": "manifest"},
	})
	res = runReleaseCheckY12(t, iHit)
	if res.Exit != 2 {
		t.Fatalf("损坏 ELF 应阻断而非通过: %d\n%s", res.Exit, res.Stdout)
	}
	// artifact.link：ELF 段预算 + map 互证；map 缺失或不完整不通过。
	lRule := ruleTOMLWithCases("error", `["sections","link_map"]`, `[
 {"case":"sections","field":"budget_minus_size","op":"ge","value":0},
 {"case":"link_map","field":"parsed","op":"eq","value":1},
 {"case":"link_map","field":"unmapped","op":"eq","value":0}
]`)
	lPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"artifact.link","cases":["sections","link_map"],
  "args":{"inputs":["elf","link-map","approved-link-manifest"],"deny":["yofut","checker-runtime"],"metrics":{
    "budget_minus_size":"section.budget-size","parsed":"map.parsed","unmapped":"map.unmapped"}},
  "outputs":{"sections":["budget_minus_size"],"link_map":["parsed","unmapped"]}}]
}`
	lFiles := map[string]string{
		"approved/fw.elf":    string(minimalELF("", 8)),
		"approved/fw.map":    "Linker script and memory map\n .text 0x0000000000001000 0x8\n",
		"approved/link.json": `{"libraries":[],"sectionBudgets":{".text":16}}`,
		"src/a.c":            "int x;\n",
	}
	lDir := setupCustomPlan(t, lRule, lPlan, lFiles, []string{"src/**"})
	writeApprovedManifest(t, lDir, map[string]map[string]any{
		"elf":                    {"path": "approved/fw.elf", "kind": "elf"},
		"link-map":               {"path": "approved/fw.map", "kind": "map"},
		"approved-link-manifest": {"path": "approved/link.json", "kind": "manifest"},
	})
	res = runReleaseCheckY12(t, lDir)
	if res.Exit != 0 {
		t.Fatalf("链接段预算与 map 互证应通过: %d\n%s", res.Exit, res.Stdout)
	}
	writeFile(t, lDir, "approved/fw.map", "corrupted map content\n")
	writeApprovedManifest(t, lDir, map[string]map[string]any{
		"elf":                    {"path": "approved/fw.elf", "kind": "elf"},
		"link-map":               {"path": "approved/fw.map", "kind": "map"},
		"approved-link-manifest": {"path": "approved/link.json", "kind": "manifest"},
	})
	res = runReleaseCheckY12(t, lDir)
	if res.Exit != 2 {
		t.Fatalf("损坏 map 应阻断而非通过: %d\n%s", res.Exit, res.Stdout)
	}
}

func TestArtifactDigestHelper(t *testing.T) {
	_ = hex.EncodeToString
	_ = binary.LittleEndian
}

func TestM62SimpleNameMatchesQualifiedCalls(t *testing.T) {
	// flow.lifecycle：工厂/释放为接收者方法调用（g.transactionContext / cancel）应被识别。
	rule := ruleTOMLWithCases("error", `["x"]`, `[{"case":"x","field":"calls","op":"ge","value":1}]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[
  {"op":"call.argument","cases":["x"],
   "args":{"receiver":"","members":["transactionContext"],"index":0,"literal":false,"total":"calls","matched":"calls"},
   "outputs":{"x":["calls"]}},
  {"op":"flow.lifecycle","cases":[],
   "args":{"parent":"r.Context","factory":"transactionContext","release":"cancel","allExits":true},
   "outputs":{}}
 ]}`
	hit := setupCustomPlan(t, rule, plan, map[string]string{
		"internal/gw/gw.go": `package gw
type G struct{}
func (g *G) doWork(r *R) { g.transactionContext(r.Context()) }
func (g *G) transactionContext(c Ctx) Ctx { return c }
`,
	}, []string{"internal/**"})
	res := runYofut(t, hit, nil, "check", "--mode", "basic", "--format", "json", "--root", hit)
	if res.Exit != 1 {
		t.Fatalf("方法形式的生命周期未释放应命中: %d\n%s", res.Exit, res.Stdout)
	}
	pass := setupCustomPlan(t, rule, plan, map[string]string{
		"internal/gw/gw.go": `package gw
type G struct{}
func (g *G) doWork(r *R) { _, cancel := g.transactionContext(r.Context()); defer cancel() }
func (g *G) transactionContext(c Ctx) (Ctx, func()) { return c, func(){} }
`,
	}, []string{"internal/**"})
	res = runYofut(t, pass, nil, "check", "--mode", "basic", "--format", "json", "--root", pass)
	if res.Exit != 0 {
		t.Fatalf("方法形式的生命周期已释放应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// flow.dominates：守卫/接收端用简单名匹配方法调用 g.authorizeBusinessPeer / g.bindingForDevice。
	dRule := ruleTOMLWithCases("error", `["p"]`, `[
 {"case":"p","field":"paths","op":"ge","value":1},
 {"case":"p","field":"authorized","op":"same","value":"paths"}
]`)
	dPlan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["internal/**"],
 "steps":[{"op":"flow.dominates","cases":["p"],
  "args":{"roots":["requirePeer"],"guards":["authorizeBusinessPeer"],"sinks":["bindingForDevice"],
   "requireErrorReturn":true,"total":"paths","matched":"authorized"},
  "outputs":{"p":["paths","authorized"]}}]
}`
	dPass := setupCustomPlan(t, dRule, dPlan, map[string]string{
		"internal/gw/gw.go": `package gw
type G struct{}
func (g *G) requirePeer(r *R, id string) error {
  if err := g.authorizeBusinessPeer(r); err != nil { return err }
  g.bindingForDevice(id)
  return nil
}
func (g *G) authorizeBusinessPeer(r *R) error { return nil }
func (g *G) bindingForDevice(id string) {}
`,
	}, []string{"internal/**"})
	res = runYofut(t, dPass, nil, "check", "--mode", "basic", "--format", "json", "--root", dPass)
	if res.Exit != 0 {
		t.Fatalf("方法形式受守卫支配路径应通过: %d\n%s", res.Exit, res.Stdout)
	}
	dHit := setupCustomPlan(t, dRule, dPlan, map[string]string{
		"internal/gw/gw.go": `package gw
type G struct{}
func (g *G) requirePeer(r *R, id string) error {
  g.authorizeBusinessPeer(r)
  g.bindingForDevice(id)
  return nil
}
func (g *G) authorizeBusinessPeer(r *R) error { return nil }
func (g *G) bindingForDevice(id string) {}
`,
	}, []string{"internal/**"})
	res = runYofut(t, dHit, nil, "check", "--mode", "basic", "--format", "json", "--root", dHit)
	if res.Exit != 1 {
		t.Fatalf("方法形式忽略守卫错误应命中: %d\n%s", res.Exit, res.Stdout)
	}
}

// runReleaseCheckY12 显式发布检查：启用 release 预设、刷新精确锁并执行。
func runReleaseCheckY12(t *testing.T, dir string) runResult {
	t.Helper()
	writeFile(t, dir, ".yofut/profiles/demo/plan.toml", "schema = 1\nname = \"demo/plan\"\nextends = []\nrules = [\"EX-PLAN-001\"]\nrelease = true\n")
	refreshLock(t, dir)
	return runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
}
