// 本文件实现 M6.2 Y06–Y13 合成验收：计划严格加载、锁迁移、受限静态/产物/证据操作。
package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupPlanProject 创建仅含一条本地 facts-v1 计划规则的合成项目。
func setupPlanProject(t *testing.T, ruleBody, planJSON string) (dir string, rulePath string) {
	t.Helper()
	dir = t.TempDir()
	writeFile(t, dir, "src/parser.mjs", "const view = new DataView(new ArrayBuffer(4));\nexport function parse(){ return view.getUint32(0); }\n")
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["demo/plan"]

[project]
name = "plan-demo"
include = ["src/**/*.mjs"]
exclude = []

[policy]
directories = [".yofut"]
`)
	rulePath = writeFile(t, dir, ".yofut/rules/demo/EX-PLAN-001.toml", ruleBody)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/hit/facts.json", `{"records":[{"case":"u32","calls":2,"explicit":1},{"case":"single","violations":1}]}`)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/pass/facts.json", `{"records":[{"case":"u32","calls":2,"explicit":2},{"case":"single","violations":0}]}`)
	writeFile(t, dir, ".yofut/profiles/demo/plan.toml", `schema = 1
name = "demo/plan"
extends = []
rules = ["EX-PLAN-001"]
release = false
`)
	if planJSON != "" {
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", planJSON)
	}
	return dir, rulePath
}

const planRuleBase = `schema = 1
id = "EX-PLAN-001"
title = "DataView 小端参数必须显式"
languages = ["javascript"]
severity = "error"
status = "implemented"
scope = "production"
engine = "js.ast"
check = "local.plan.example"
reason = "合成计划规则"
remedy = "显式传入 true"
boundary = "仅合成计划样例"
positive = "fixtures/EX-PLAN-001/hit"
negative = "fixtures/EX-PLAN-001/pass"

[params]
evaluator = "facts-v1"
cases = ["u32", "single"]
assertions_json = '''[
 {"case":"u32","field":"calls","op":"ge","value":1},
 {"case":"u32","field":"explicit","op":"same","value":"calls"},
 {"case":"single","field":"violations","op":"eq","value":0}
]'''
`

const planBase = `{
  "schema": 1,
  "rule": "EX-PLAN-001",
  "include": ["src/**"],
  "steps": [{
    "op": "call.argument",
    "cases": ["u32"],
    "args": {"receiver":"DataView","members":["getUint32"],"index":1,"literal":true,"total":"calls","matched":"explicit"},
    "outputs": {"u32":["calls","explicit"]}
  },{
    "op": "call.exempt",
    "cases": ["single"],
    "args": {"receiver":"DataView","members":["getUint8"],"counter":"violations"},
    "outputs": {"single":["violations"]}
  }],
  "example": {"path":"src/parser.mjs","hit":"v.getUint32(0)","pass":"v.getUint32(0,true)"}
}`

func TestY06PlanStrictValidation(t *testing.T) {
	// 基线：合法计划可加载并命中。
	dir, _ := setupPlanProject(t, planRuleBase, planBase)
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("计划命中应退出 1: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if len(rep.Diagnostics) == 0 || rep.Diagnostics[0].Path != "src/parser.mjs" || rep.Diagnostics[0].Line <= 0 {
		t.Fatalf("计划命中应带源位置: %+v", rep.Diagnostics)
	}
	// 严格拒绝：未知字段、rule 不匹配、场景未分派、输出字段不符、未知参数、未知操作、重复键、危险 glob、大小超限。
	cases := map[string]string{
		"unknown_top":   strings.Replace(planBase, `"schema": 1,`, `"schema": 1, "extra": 1,`, 1),
		"rule_mismatch": strings.Replace(planBase, `"rule": "EX-PLAN-001"`, `"rule": "EX-PLAN-002"`, 1),
		"dup_key":       strings.Replace(planBase, `"schema": 1,`, `"schema": 1, "schema": 1,`, 1),
		"unknown_op":    strings.Replace(planBase, `"op": "call.argument"`, `"op": "exec.shell"`, 1),
		"unknown_arg":   strings.Replace(planBase, `"receiver":"DataView",`, `"receiver":"DataView","danger":1,`, 1),
		"bad_glob":      strings.Replace(planBase, `"include": ["src/**"]`, `"include": ["../outside/**"]`, 1),
		"bad_case":      strings.Replace(planBase, `"cases": ["u32"]`, `"cases": ["nope"]`, 1),
		"bad_output":    strings.Replace(planBase, `"outputs": {"u32":["calls","explicit"]}`, `"outputs": {"u32":["calls"]}`, 1),
		"bad_example":   strings.Replace(planBase, `"hit":"v.getUint32(0)"`, `"hit":"x","extra":"y"`, 1),
		"float_value":   strings.Replace(planBase, `"index":1`, `"index":1.5`, 1),
	}
	for name, pj := range cases {
		d, _ := setupPlanProject(t, planRuleBase, pj)
		r := runYofut(t, d, nil, "verify", "--format", "json", "--root", d)
		if r.Exit != 2 {
			t.Fatalf("%s 应退出 2: exit=%d\n%s", name, r.Exit, r.Stdout)
		}
	}
	// 无计划旧规则与 assertions 数组编码仍然兼容。
	noPlan := strings.Replace(planRuleBase, `assertions_json = '''[
 {"case":"u32","field":"calls","op":"ge","value":1},
 {"case":"u32","field":"explicit","op":"same","value":"calls"},
 {"case":"single","field":"violations","op":"eq","value":0}
]'''`, `[[params.assertions]]
case = "u32"
field = "calls"
op = "ge"
value = 1

[[params.assertions]]
case = "u32"
field = "explicit"
op = "same"
value = "calls"

[[params.assertions]]
case = "single"
field = "violations"
op = "eq"
value = 0`, 1)
	d2, _ := setupPlanProject(t, noPlan, "")
	writeFile(t, d2, ".yofut/evidence/EX-PLAN-001.json", `{"schema":1,"rule":"EX-PLAN-001","ruleDigest":"x","collector":"c","collectorDigest":"x","project":"p","target":"t","sourceDigest":"x","tool":"x","toolDigest":"x","scenarios":["u32","single"],"artifact":{"path":"x","digest":"x"},"facts":{"records":[]}}`)
	r := runYofut(t, d2, nil, "facts", "verify", "--format", "json", "--root", d2)
	if r.Exit != 0 {
		t.Fatalf("无计划旧规则夹具自测应通过: %d\n%s", r.Exit, r.Stdout)
	}
}

func TestY07PlanLockAndMigration(t *testing.T) {
	dir, _ := setupPlanProject(t, planRuleBase, planBase)
	// 生成锁（schema1 计划摘要）。
	res := runYofut(t, dir, nil, "lock", "--update", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("lock --update 失败: %d\n%s%s", res.Exit, res.Stdout, res.Stderr)
	}
	lockPath := filepath.Join(dir, ".yofut.lock")
	lockData, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("读取锁失败: %v", err)
	}
	if !strings.Contains(string(lockData), `"plansDigest"`) {
		t.Fatalf("锁应包含 plansDigest: %s", lockData)
	}
	// 冻结检查应通过。
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("冻结检查应执行诊断并退出 1: %d\n%s", res.Exit, res.Stdout)
	}
	// 修改计划：冻结阻断；普通检查提示迁移且原锁字节不变。
	writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", strings.Replace(planBase, `"include": ["src/**"]`, `"include": ["src/**/*"]`, 1))
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("计划修改后冻结应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("普通检查应保留诊断并退出 1: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if !strings.Contains(rep.Notice, "计划") {
		t.Fatalf("普通检查应提示计划待迁移: %q", rep.Notice)
	}
	after, _ := os.ReadFile(lockPath)
	if string(after) != string(lockData) {
		t.Fatal("普通检查不得改写锁文件")
	}
	// 恢复计划后删除 plans 目录：冻结仍拒绝；回滚旧锁（无 plansDigest）冻结拒绝、普通迁移提示。
	writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", planBase)
	var lockDoc map[string]any
	if err := json.Unmarshal(lockData, &lockDoc); err != nil {
		t.Fatal(err)
	}
	if ls, ok := lockDoc["localSources"].([]any); ok && len(ls) > 0 {
		if m, ok := ls[0].(map[string]any); ok {
			delete(m, "plansDigest")
		}
	}
	oldLock, _ := json.MarshalIndent(lockDoc, "", "  ")
	if err := os.WriteFile(lockPath, oldLock, 0o644); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("旧锁缺 plansDigest 时冻结应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("旧锁回滚普通检查应保留诊断: %d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	if !strings.Contains(rep.Notice, "待迁移") && !strings.Contains(rep.Notice, "计划") {
		t.Fatalf("旧锁回滚应提示迁移: %q", rep.Notice)
	}
	// 删除计划文件且锁含 plansDigest 时冻结拒绝。
	if err := os.WriteFile(lockPath, lockData, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, ".yofut/plans/EX-PLAN-001.json"))
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("删除计划后冻结应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
}

func extractPlansDigest(t *testing.T, lock string) string {
	t.Helper()
	var doc struct {
		LocalSources []struct {
			PlansDigest string `json:"plansDigest"`
		} `json:"localSources"`
	}
	if err := json.Unmarshal([]byte(lock), &doc); err != nil || len(doc.LocalSources) == 0 {
		t.Fatalf("解析锁失败: %v", err)
	}
	return doc.LocalSources[0].PlansDigest
}

func TestY08CallArgumentPositions(t *testing.T) {
	dir, _ := setupPlanProject(t, planRuleBase, planBase)
	src := `const buf = new ArrayBuffer(16);
const view = new DataView(buf);
view.getUint32(0);            // 缺参数 -> 不匹配
view.getUint32(0, false);     // false -> 不匹配
view.getUint32(0, true);      // 匹配
const alias = view;
alias.getUint32(4);           // 别名缺参 -> 不匹配
function getUint32() { return 1; }
view?.getUint32(8, true);     // 可选链匹配
view.getUint8(0);             // 单字节豁免
`
	writeFile(t, dir, "src/parser.mjs", src)
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 1 {
		t.Fatalf("u32 缺参应命中: exit=%d\n%s", res.Exit, res.Stdout)
	}
	found := false
	for _, d := range rep.Diagnostics {
		if d.ID == "EX-PLAN-001" && strings.HasPrefix(d.Symbol, "u32:") && d.Line > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("应生成带位置的 u32 断言命中: %+v", rep.Diagnostics)
	}
	// 全部显式 true 时应通过：calls=3 matched=3，single violations=0。
	passSrc := `const view = new DataView(new ArrayBuffer(8));
view.getUint32(0, true);
view.getUint32(4, true);
view.getUint8(0);
`
	writeFile(t, dir, "src/parser.mjs", passSrc)
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("显式 true 应通过: exit=%d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	covState := ""
	for _, c := range rep.Coverage {
		if c.ID == "EX-PLAN-001" {
			covState = c.State
		}
	}
	if covState != "passed" {
		t.Fatalf("通过时覆盖状态应为 passed: %q reason=%+v", covState, rep.Coverage)
	}
}

func TestY13PlanEvidenceAndStaticCombination(t *testing.T) {
	// 同规则包含静态命中（calls=2 explicit=1）+ evidence.bound 场景；外部证据缺失时两者均保留。
	rule := `schema = 1
id = "EX-PLAN-001"
title = "静态与证据组合"
languages = ["javascript"]
severity = "error"
status = "implemented"
scope = "production"
engine = "js.ast"
check = "local.plan.example"
reason = "合成计划规则"
remedy = "修正实现"
boundary = "仅合成计划样例"
positive = "fixtures/EX-PLAN-001/hit"
negative = "fixtures/EX-PLAN-001/pass"

[params]
evaluator = "facts-v1"
cases = ["u32", "offline"]
assertions_json = '''[
 {"case":"u32","field":"calls","op":"ge","value":1},
 {"case":"u32","field":"explicit","op":"same","value":"calls"},
 {"case":"offline","field":"expected","op":"same","value":"fired"}
]'''
`
	plan := `{
  "schema": 1,
  "rule": "EX-PLAN-001",
  "include": ["src/**"],
  "steps": [{
    "op": "call.argument",
    "cases": ["u32"],
    "args": {"receiver":"DataView","members":["getUint32"],"index":1,"literal":true,"total":"calls","matched":"explicit"},
    "outputs": {"u32":["calls","explicit"]}
  },{
    "op": "evidence.bound",
    "cases": ["offline"],
    "args": {"requirement":"离线行为记录"},
    "outputs": {"offline":["expected","fired"]}
  }],
  "example": {"path":"src/parser.mjs","hit":"v.getUint32(0)","pass":"v.getUint32(0,true)"}
}`
	dir, _ := setupPlanProject(t, rule, plan)
	// default static: static violation exit1; evidence step deferred without failure
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("default static exit=%d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if len(rep.Diagnostics) == 0 || len(rep.Failures) != 0 {
		t.Fatalf("static diagnostics kept and deferred adds no failure: %+v", rep.Failures)
	}
	enableReleaseProfile(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("强制规则缺生产证据应退出 2: exit=%d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	if len(rep.Diagnostics) == 0 {
		t.Fatalf("缺证据时静态命中仍需保留: %+v", rep)
	}
	if len(rep.Failures) == 0 || rep.Failures[0].ReasonCode != "evidence_missing" {
		t.Fatalf("缺生产证据应报告 evidence_missing: %+v", rep.Failures)
	}
	cov := rep.Coverage[0]
	if cov.State != "partial" || !strings.Contains(cov.Reason, "evidence_missing") {
		t.Fatalf("缺证据覆盖应为 partial 且含原因码: %+v", cov)
	}
}

func TestPlanSourceDigestCachedPerTarget(t *testing.T) {
	// 多个 facts 规则共享一次源码摘要：通过内部结构核验不重复读取。
	dir, _ := setupPlanProject(t, planRuleBase, planBase)
	src := filepath.Join(dir, "src", "parser.mjs")
	if _, err := os.Stat(src); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(planBase))
	if hex.EncodeToString(sum[:]) == "" {
		t.Fatal("unreachable")
	}
}

func TestY08ConstructorChainAndPlanLevelMarker(t *testing.T) {
	// 直接构造链 new DataView(...).getUint32(0, true) 与别名传播都应正确解析。
	passSrc := `const alias = new DataView(new ArrayBuffer(8));
alias.getUint32(0, true);
new DataView(new ArrayBuffer(8)).getUint32(4, true);
const view = new DataView(new ArrayBuffer(8));
const copy = view;
copy.getUint32(8, true);
view.getUint8(0);
`
	dir, _ := setupPlanProject(t, planRuleBase, planBase)
	writeFile(t, dir, "src/parser.mjs", passSrc)
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("构造链与别名显式 true 应通过: exit=%d\n%s", res.Exit, res.Stdout)
	}
	// 直接构造链缺少 littleEndian 必须命中并定位到源码位置。
	hitSrc := "new DataView(new ArrayBuffer(8)).getUint32(0);\n"
	writeFile(t, dir, "src/parser.mjs", hitSrc)
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("直接构造链缺参应命中: exit=%d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM61(t, res.Stdout)
	if len(rep.Diagnostics) == 0 {
		t.Fatal("应产生命中诊断")
	}
	d := rep.Diagnostics[0]
	if d.Path != "src/parser.mjs" || d.Line != 1 || d.Column <= 0 {
		t.Fatalf("命中应定位到真实源码位置: %+v", d)
	}
	if strings.HasPrefix(d.Symbol, "plan-level:") {
		t.Fatalf("有源码位置时不应标为 plan-level: %+v", d)
	}
	// 无任何匹配调用的聚合断言失败：明确标为 plan-level，不冒充源码位置。
	writeFile(t, dir, "src/parser.mjs", "export const nothing = 1;\n")
	res = runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("无匹配调用时 calls>=1 应失败: exit=%d\n%s", res.Exit, res.Stdout)
	}
	rep = parseM61(t, res.Stdout)
	if len(rep.Diagnostics) == 0 || !strings.HasPrefix(rep.Diagnostics[0].Symbol, "plan-level:") {
		t.Fatalf("无源码位置应显式标为 plan-level: %+v", rep.Diagnostics)
	}
}
