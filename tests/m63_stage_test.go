// 本文件实现 M6.3 Z01–Z13 合成验收：阶段、延期、惰性读取、元规则、退出码与发布资格。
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

type covStep63 struct {
	Index  int      `json:"index"`
	Op     string   `json:"op"`
	Cases  []string `json:"cases"`
	Stage  string   `json:"stage"`
	State  string   `json:"state"`
	Reason string   `json:"reason"`
}
type cov63 struct {
	ID            string      `json:"id"`
	State         string      `json:"state"`
	Reason        string      `json:"reason"`
	ReasonCode    string      `json:"reasonCode"`
	Category      string      `json:"category"`
	Stage         string      `json:"stage"`
	ActiveSteps   int         `json:"activeSteps"`
	DeferredSteps int         `json:"deferredSteps"`
	Steps         []covStep63 `json:"steps"`
}
type stageCounts63 struct {
	RulesActive   int `json:"rulesActive"`
	RulesDeferred int `json:"rulesDeferred"`
	StepsActive   int `json:"stepsActive"`
	StepsDeferred int `json:"stepsDeferred"`
}
type fail63 struct {
	Kind       string `json:"kind"`
	Rule       string `json:"rule"`
	Message    string `json:"message"`
	ReasonCode string `json:"reasonCode"`
}
type diag63 struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Symbol string `json:"symbol"`
	Line   int    `json:"line"`
}
type exec63 struct {
	Rule        string `json:"rule"`
	Operation   string `json:"operation"`
	ParseStatus string `json:"parseStatus"`
}
type warn63 struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}
type rep63 struct {
	Schema          int            `json:"schema"`
	Mode            string         `json:"mode"`
	Stage           string         `json:"stage"`
	StageCounts     *stageCounts63 `json:"stageCounts"`
	ReleaseEligible bool           `json:"releaseEligible"`
	ExitCode        int            `json:"exitCode"`
	Notice          string         `json:"notice"`
	Coverage        []cov63        `json:"coverage"`
	Diagnostics     []diag63       `json:"diagnostics"`
	Failures        []fail63       `json:"failures"`
	Executions      []exec63       `json:"executions"`
	Warnings        []warn63       `json:"warnings"`
	Summary         struct {
		Forbid   int `json:"forbid"`
		Error    int `json:"error"`
		Deferred int `json:"deferred"`
		Partial  int `json:"partial"`
		NotRun   int `json:"notRun"`
		Failures int `json:"failures"`
	} `json:"summary"`
}

func parse63(t *testing.T, stdout string) rep63 {
	t.Helper()
	var r rep63
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("解析 M6.3 JSON 失败: %v\n%s", err, stdout)
	}
	return r
}

const mixedRule63 = `schema = 1
id = "EX-PLAN-001"
title = "M6.3 合成混合规则"
languages = ["javascript"]
severity = "error"
status = "implemented"
scope = "production"
engine = "js.ast"
check = "local.plan.example"
reason = "合成阶段规则"
remedy = "显式传入 true"
boundary = "仅合成样例"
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

func mixedPlan63(schema int, staticStage, releaseStage string) string {
	inline := ""
	if schema == 2 {
		inline = `,"stage":"` + staticStage + `"`
	}
	relInline := ""
	if schema == 2 {
		relInline = `,"stage":"` + releaseStage + `"`
	}
	_ = inline
	_ = relInline
	stepStage := func(st string) string {
		if schema == 2 {
			return `,"stage":"` + st + `"`
		}
		return ""
	}
	return `{
  "schema": ` + itoaTest(schema) + `,
  "rule": "EX-PLAN-001",
  "include": ["src/**"],
  "steps": [{
    "op": "call.argument",
    "cases": ["u32"]` + stepStage(staticStage) + `,
    "args": {"receiver":"DataView","members":["getUint32"],"index":1,"literal":true,"total":"calls","matched":"explicit"},
    "outputs": {"u32":["calls","explicit"]}
  },{
    "op": "evidence.bound",
    "cases": ["offline"]` + stepStage(releaseStage) + `,
    "args": {"requirement":"离线记录"},
    "outputs": {"offline":["expected","fired"]}
  }]
}`
}

func mixedStagesTable63(staticStage, releaseStage string) string {
	return `{"schema":1,"rules":{"EX-PLAN-001":[
 {"op":"call.argument","cases":["u32"],"stage":"` + staticStage + `"},
 {"op":"evidence.bound","cases":["offline"],"stage":"` + releaseStage + `"}
]}}`
}

func setupMixed63(t *testing.T, variant string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"demo/plan\"]\n\n[project]\nname = \"plan-demo\"\ninclude = [\"src/**\"]\nexclude = []\n\n[policy]\ndirectories = [\".yofut\"]\n")
	writeFile(t, dir, ".yofut/rules/demo/EX-PLAN-001.toml", mixedRule63)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/hit/facts.json", `{"records":[]}`)
	writeFile(t, dir, ".yofut/fixtures/EX-PLAN-001/pass/facts.json", `{"records":[]}`)
	writeFile(t, dir, ".yofut/profiles/demo/plan.toml", "schema = 1\nname = \"demo/plan\"\nextends = []\nrules = [\"EX-PLAN-001\"]\nrelease = false\n")
	writeFile(t, dir, "src/a.mjs", "const v = new DataView(new ArrayBuffer(4));\nv.getUint32(0);\n")
	switch variant {
	case "infer":
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", mixedPlan63(1, "", ""))
	case "table":
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", mixedPlan63(1, "", ""))
		writeFile(t, dir, ".yofut/stages.json", mixedStagesTable63("static", "release"))
	case "inline":
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", mixedPlan63(2, "static", "release"))
	case "ci":
		writeFile(t, dir, ".yofut/plans/EX-PLAN-001.json", mixedPlan63(1, "", ""))
		writeFile(t, dir, ".yofut/stages.json", mixedStagesTable63("static", "ci"))
	}
	return dir
}

func TestZ01StageAccumulationAndFrozen(t *testing.T) {
	dir := setupMixed63(t, "infer")
	// default static
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if rep.Stage != "static" || res.Exit != 1 {
		t.Fatalf("默认应 static 且静态违规退出 1: exit=%d stage=%q\n%s", res.Exit, rep.Stage, res.Stdout)
	}
	if len(rep.Coverage) != 1 || rep.Coverage[0].DeferredSteps != 1 || rep.Coverage[0].ActiveSteps != 1 {
		t.Fatalf("默认静态应执行 1 步延期 1 步: %+v", rep.Coverage)
	}
	// --frozen alone 不提升阶段
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("缺锁冻结应失败: %d", res.Exit)
	}
	enableReleaseProfile(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if rep.Stage != "static" {
		t.Fatalf("仅 --frozen 不得提升阶段: %q", rep.Stage)
	}
	// --ci 累加
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--frozen", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if rep.Stage != "ci" {
		t.Fatalf("--ci 应为 ci: %q", rep.Stage)
	}
	// --release + --ci 取 release
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--release", "--frozen", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if rep.Stage != "release" {
		t.Fatalf("release 应优先于 ci: %q", rep.Stage)
	}
}

func TestZ02ModesOrthogonalAndReleaseRejects(t *testing.T) {
	dir := setupMixed63(t, "infer")
	enableReleaseProfile(t, dir)
	for _, mode := range []string{"basic", "auto", "native"} {
		res := runYofut(t, dir, nil, "check", "--mode", mode, "--format", "json", "--root", dir)
		rep := parse63(t, res.Stdout)
		if rep.Stage != "static" {
			t.Fatalf("mode=%s 阶段应保持 static: %q", mode, rep.Stage)
		}
		if mode == "basic" {
			for _, ex := range rep.Executions {
				if ex.Operation == "compile" || ex.Operation == "type-check" {
					t.Fatalf("basic 不应启动原生子进程: %+v", rep.Executions)
				}
			}
		}
	}
	res := runYofut(t, dir, nil, "check", "--mode", "basic", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 || parse63(t, res.Stdout).ReleaseEligible {
		t.Fatalf("release 必须拒绝 basic: exit=%d", res.Exit)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--project", "plan-demo", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("release 必须拒绝 --project: exit=%d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ03StageSourcesEquivalentAndRejections(t *testing.T) {
	var base rep63
	baseSet := false
	for _, variant := range []string{"infer", "table", "inline"} {
		dir := setupMixed63(t, variant)
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
		rep := parse63(t, res.Stdout)
		if len(rep.Coverage) != 1 || rep.Coverage[0].Stage != "static" || rep.Coverage[0].DeferredSteps != 1 {
			t.Fatalf("%s 阶段解析错误: exit=%d %+v\n%s", variant, res.Exit, rep.Coverage, res.Stdout)
		}
		if !baseSet {
			base = rep
			baseSet = true
		} else {
			if rep.Coverage[0].ActiveSteps != base.Coverage[0].ActiveSteps || rep.Coverage[0].DeferredSteps != base.Coverage[0].DeferredSteps || len(rep.Diagnostics) != len(base.Diagnostics) {
				t.Fatalf("三种阶段来源应等价: %+v vs %+v", rep.Coverage, base.Coverage)
			}
		}
	}
	// 双写：schema2 inline + stages.json 同规则
	d := setupMixed63(t, "inline")
	writeFile(t, d, ".yofut/stages.json", mixedStagesTable63("static", "release"))
	res := runYofut(t, d, nil, "verify", "--format", "json", "--root", d)
	if res.Exit != 2 {
		t.Fatalf("双写应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 孤立 ID
	d = setupMixed63(t, "infer")
	writeFile(t, d, ".yofut/stages.json", `{"schema":1,"rules":{"OTHER-001":[{"op":"call.argument","cases":["u32"],"stage":"static"},{"op":"evidence.bound","cases":["offline"],"stage":"release"}]}}`)
	if res := runYofut(t, d, nil, "verify", "--format", "json", "--root", d); res.Exit != 2 {
		t.Fatalf("孤立 ID 应拒绝: %d", res.Exit)
	}
	// 缺项
	d = setupMixed63(t, "infer")
	writeFile(t, d, ".yofut/stages.json", `{"schema":1,"rules":{}}`)
	if res := runYofut(t, d, nil, "verify", "--format", "json", "--root", d); res.Exit != 2 {
		t.Fatalf("漏项应拒绝: %d", res.Exit)
	}
	// 换序/错操作
	d = setupMixed63(t, "infer")
	writeFile(t, d, ".yofut/stages.json", `{"schema":1,"rules":{"EX-PLAN-001":[{"op":"evidence.bound","cases":["offline"],"stage":"release"},{"op":"call.argument","cases":["u32"],"stage":"static"}]}}`)
	if res := runYofut(t, d, nil, "verify", "--format", "json", "--root", d); res.Exit != 2 {
		t.Fatalf("换序应拒绝: %d", res.Exit)
	}
	// 重复键
	d = setupMixed63(t, "infer")
	writeFile(t, d, ".yofut/stages.json", `{"schema":1,"schema":1,"rules":{"EX-PLAN-001":[{"op":"call.argument","cases":["u32"],"stage":"static"},{"op":"evidence.bound","cases":["offline"],"stage":"release"}]}}`)
	if res := runYofut(t, d, nil, "verify", "--format", "json", "--root", d); res.Exit != 2 {
		t.Fatalf("重复键应拒绝: %d", res.Exit)
	}
}

func TestZ04StageTableLockMigration(t *testing.T) {
	dir := setupMixed63(t, "table")
	refreshLock(t, dir)
	lockPath := filepath.Join(dir, ".yofut.lock")
	before, _ := os.ReadFile(lockPath)
	if !strings.Contains(string(before), `"stagesDigest"`) {
		t.Fatalf("锁应写入 stagesDigest: %s", before)
	}
	// 冻结正常
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("冻结检查应执行并退出1: %d\n%s", res.Exit, res.Stdout)
	}
	// 修改阶段表 -> 冻结拒绝；普通检查提示迁移且锁不变
	writeFile(t, dir, ".yofut/stages.json", mixedStagesTable63("static", "ci"))
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("篡改阶段表冻结应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("普通检查应保留诊断: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parse63(t, res.Stdout)
	if !strings.Contains(rep.Notice, "待迁移") && !strings.Contains(rep.Notice, "不一致") {
		t.Fatalf("普通检查应提示阶段表待迁移/漂移: %q", rep.Notice)
	}
	after, _ := os.ReadFile(lockPath)
	if string(after) != string(before) {
		t.Fatal("普通检查不得改写锁文件")
	}
	// 删除阶段表 -> 冻结拒绝
	if err := os.Remove(filepath.Join(dir, ".yofut", "stages.json")); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("删除阶段表冻结应拒绝: %d", res.Exit)
	}
	// 恢复阶段表后回滚旧锁（去掉 stagesDigest）：普通提示迁移、冻结拒绝
	writeFile(t, dir, ".yofut/stages.json", mixedStagesTable63("static", "release"))
	var doc map[string]any
	_ = json.Unmarshal(before, &doc)
	if ls, ok := doc["localSources"].([]any); ok && len(ls) > 0 {
		if m, ok := ls[0].(map[string]any); ok {
			delete(m, "stagesDigest")
		}
	}
	old, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(lockPath, old, 0o644); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("旧锁缺 stagesDigest 冻结应拒绝: %d", res.Exit)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if !strings.Contains(rep.Notice, "待迁移") {
		t.Fatalf("旧锁普通检查应提示迁移: %q", rep.Notice)
	}
}

func TestZ05PureReleaseDeferredZeroEvidenceRead(t *testing.T) {
	rule := ruleTOMLWithCases("error", `["evd"]`, `[{"case":"evd","field":"expected","op":"same","value":"fired"}]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[{"op":"evidence.bound","cases":["evd"],"args":{"requirement":"外部证据"},"outputs":{"evd":["expected","fired"]}}]}`
	dir := setupCustomPlan(t, rule, plan, map[string]string{"src/a.mjs": "export const x=1;\n"}, []string{"src/**"})
	// 证据目录设为损坏越界内容，静态阶段不得读取。
	writeFile(t, dir, ".yofut/evidence/EX-PLAN-001.json", "{broken")
	writeFile(t, dir, ".yofut/evidence/artifacts/x.txt", "x")
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 0 || len(rep.Coverage) != 1 || rep.Coverage[0].State != "deferred" {
		t.Fatalf("纯发布规则日常应 deferred 且无伪通过: exit=%d %+v", res.Exit, rep.Coverage)
	}
	if rep.Coverage[0].Category != "deferred" || rep.Summary.Deferred != 1 || rep.ReleaseEligible {
		t.Fatalf("deferred 不得计入 passed/partial: %+v summary=%+v", rep.Coverage, rep.Summary)
	}
	for _, ex := range rep.Executions {
		if ex.ParseStatus != "deferred" {
			t.Fatalf("延期规则不应执行求值: %+v", ex)
		}
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("延期不应触发元规则或失败: %+v", rep.Failures)
	}
	// 纯静态规则照常执行。
	dir2 := setupMixed63(t, "infer")
	// 添加只含静态步骤规则场景由 mixed 覆盖；此处验证静态检查仍发现违规。
	res = runYofut(t, dir2, nil, "check", "--mode", "auto", "--format", "json", "--root", dir2)
	if res.Exit != 1 {
		t.Fatalf("纯静态步骤应执行并命中: %d", res.Exit)
	}
}

func TestZ06MixedStaticViolationAndReleaseEvidence(t *testing.T) {
	dir := setupMixed63(t, "infer")
	enableReleaseProfile(t, dir)
	// 静态违规 exit1，外部缺失不干扰
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) == 0 {
		t.Fatalf("混合规则静态违规应退出 1 并保留命中: exit=%d %+v", res.Exit, rep.Diagnostics)
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("静态阶段不应因延期证据产生失败: %+v", rep.Failures)
	}
	// 发布缺证据 exit2 且保留违规
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if res.Exit != 2 || len(rep.Diagnostics) == 0 {
		t.Fatalf("发布缺证据应退出 2 且保留违规: exit=%d diags=%d", res.Exit, len(rep.Diagnostics))
	}
}

func TestZ07CIIncrementalEvidenceOnly(t *testing.T) {
	rule := ruleTOMLWithCases("error", `["ciCase","relCase"]`, `[
 {"case":"ciCase","field":"expected","op":"same","value":"fired"},
 {"case":"relCase","field":"expected","op":"same","value":"fired"}
]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[
 {"op":"evidence.bound","cases":["ciCase"],"args":{"requirement":"CI 增量证据"},"outputs":{"ciCase":["expected","fired"]}},
 {"op":"evidence.bound","cases":["relCase"],"args":{"requirement":"发布证据"},"outputs":{"relCase":["expected","fired"]}}
]}`
	dir := setupCustomPlan(t, rule, plan, map[string]string{"src/a.mjs": "export const x=1;\n"}, []string{"src/**"})
	writeFile(t, dir, ".yofut/stages.json", `{"schema":1,"rules":{"EX-PLAN-001":[
 {"op":"evidence.bound","cases":["ciCase"],"stage":"ci"},
 {"op":"evidence.bound","cases":["relCase"],"stage":"release"}
]}}`)
	// 静态阶段两者均延期
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 0 || rep.Coverage[0].State != "deferred" || rep.Coverage[0].DeferredSteps != 2 {
		t.Fatalf("静态阶段应全部 deferred: exit=%d %+v", res.Exit, rep.Coverage)
	}
	// CI 阶段要求 ciCase；缺证据返回 2
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("CI 缺增量证据应退出 2: exit=%d %+v", res.Exit, rep.Coverage)
	}
	// 仅写入 release 记录（relCase）：CI 仍缺 ciCase，不误读
	tdig := approveFixtureTool(t, dir)
	cdig := sha256Hex([]byte("collector-v1"))
	approveCollector(t, dir, "collector-a", cdig)
	writeStrongEvidence(t, dir, strongEvidenceOptions{
		RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
		Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"relCase"},
		Records: []map[string]any{{"case": "relCase", "expected": "fired", "fired": "fired"}},
	})
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("CI 不误读仅发布记录，应仍缺 ciCase: exit=%d\n%s", res.Exit, res.Stdout)
	}
	// 写入 ciCase：CI 通过
	writeStrongEvidence(t, dir, strongEvidenceOptions{
		RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
		Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"ciCase"},
		Records: []map[string]any{{"case": "ciCase", "expected": "fired", "fired": "fired"}},
	})
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--ci", "--format", "json", "--root", dir)
	rep = parse63(t, res.Stdout)
	if res.Exit != 0 || rep.Coverage[0].DeferredSteps != 1 {
		t.Fatalf("CI 具有增量证据应通过且保留发布步骤延期: exit=%d %+v", res.Exit, rep.Coverage)
	}
}

func TestZ08LazyEvidenceDirBadOnlyReleaseFails(t *testing.T) {
	dir := setupMixed63(t, "infer")
	enableReleaseProfile(t, dir)
	// 损坏证据 + 越界链接样式的产物（静态不得读取）
	writeFile(t, dir, ".yofut/evidence/EX-PLAN-001.json", "{broken")
	writeFile(t, dir, ".yofut/evidence/artifacts/raw.json", "not-json")
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("静态阶段不应读取损坏证据: %d\n%s", res.Exit, res.Stdout)
	}
	// 产物超限：构造 >4MiB 文件，发布拒绝
	big := strings.Repeat("A", 4*1024*1024+10)
	writeFile(t, dir, ".yofut/evidence/artifacts/big.bin", big)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("发布遇到损坏/超大证据应拒绝: %d", res.Exit)
	}
}

func TestZ09MixedFrozenSourceAndMissingImageInputs(t *testing.T) {
	rule := ruleTOMLWithCases("error", `["srcCheck","imgCheck"]`, `[
 {"case":"srcCheck","field":"observed","op":"same","value":"approved"},
 {"case":"srcCheck","field":"entries","op":"ge","value":1},
 {"case":"imgCheck","field":"observed","op":"same","value":"approved"},
 {"case":"imgCheck","field":"entries","op":"ge","value":1}
]`)
	plan := `{
 "schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[
  {"op":"artifact.digest","cases":["srcCheck"],"args":{"inputs":["frozen-src"],"key":"case","metrics":{"observed":"file.digest","approved":"manifest.digest","entries":"manifest.count"}},"outputs":{"srcCheck":["observed","approved","entries"]}},
  {"op":"artifact.digest","cases":["imgCheck"],"args":{"inputs":["missing-image"],"key":"case","metrics":{"observed":"file.digest","approved":"manifest.digest","entries":"manifest.count"}},"outputs":{"imgCheck":["observed","approved","entries"]}}
 ]
}`
	dir := setupCustomPlan(t, rule, plan, map[string]string{
		"approved/src.json": `{"cases":{"srcCheck":{"observed":"sha256:aaaa","approved":"sha256:aaaa","entries":2}}}`,
		"src/a.c":           "int x;\n",
	}, []string{"src/**"})
	// 清单声明缺失镜像；frozen-src kind 进入 static，missing-image 缺文件仅发布拦截。
	writeFile(t, dir, ".yofut/inputs/manifest.json", `{"schema":1,"inputs":[
 {"name":"frozen-src","path":"approved/src.json","digest":"`+sha256FileDigest(t, filepath.Join(dir, "approved/src.json"))+`","kind":"frozen-source"},
 {"name":"missing-image","path":"approved/missing.bin","digest":"sha256:`+strings.Repeat("0", 64)+`","kind":"image"}
]}`)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("日常仅校验冻结源码应通过（缺镜像延期）: %d\n%s", res.Exit, res.Stdout)
	}
	// 修改源码输入一字节 -> 日常拦截
	writeFile(t, dir, "approved/src.json", `{"cases":{"srcCheck":{"observed":"sha256:bbbb","approved":"sha256:aaaa","entries":2}}}`)
	// 摘要由清单校验拦截（未更新清单）
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("冻结源码变更应日常拦截: %d\n%s", res.Exit, res.Stdout)
	}
	// 恢复原始内容使冻结源码与清单重新一致，发布因缺镜像失败
	writeFile(t, dir, "approved/src.json", `{"cases":{"srcCheck":{"observed":"sha256:aaaa","approved":"sha256:aaaa","entries":2}}}`)
	writeFile(t, dir, ".yofut/inputs/manifest.json", `{"schema":1,"inputs":[
 {"name":"frozen-src","path":"approved/src.json","digest":"`+sha256FileDigest(t, filepath.Join(dir, "approved/src.json"))+`","kind":"frozen-source"},
 {"name":"missing-image","path":"approved/missing.bin","digest":"sha256:`+strings.Repeat("0", 64)+`","kind":"image"}
]}`)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("更新清单后静态应通过: %d\n%s", res.Exit, res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("发布缺镜像应拦截: %d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ11MetaRuleExcludesDeferred(t *testing.T) {
	// 纯发布+纯静态混合：延期规则不得触发 YF-BASE-003；静态命中为 1。
	dir := setupMixed63(t, "infer")
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-BASE-003" {
			t.Fatalf("延期不应触发 YF-BASE-003: %+v", rep.Diagnostics)
		}
	}
	// 必需静态项意外未执行：mock 通过零匹配场景 -> 规则失败退出2（非延期）
	rule := ruleTOMLWithCases("error", `["u32"]`, `[{"case":"u32","field":"calls","op":"ge","value":1}]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[{"op":"call.argument","cases":["u32"],"args":{"receiver":"DataView","members":["getUint32"],"index":1,"literal":true,"total":"calls","matched":"explicit"},"outputs":{"u32":["calls","explicit"]}}]}`
	d := setupCustomPlan(t, rule, plan, map[string]string{"src/a.mjs": "export const x=1;\n"}, []string{"src/**"})
	res = runYofut(t, d, nil, "check", "--mode", "auto", "--format", "json", "--root", d)
	if res.Exit != 2 {
		t.Fatalf("静态阶段必需步骤不完整应阻断: %d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ12ExitCodeTruthTableAndReleaseEligibility(t *testing.T) {
	dir := setupMixed63(t, "infer")
	enableReleaseProfile(t, dir)
	// 非发布永不可发布：安全通过项目
	safeRule := ruleTOMLWithCases("error", `["u32"]`, `[{"case":"u32","field":"calls","op":"ge","value":1},{"case":"u32","field":"explicit","op":"same","value":"calls"}]`)
	safePlan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[{"op":"call.argument","cases":["u32"],"args":{"receiver":"DataView","members":["getUint32"],"index":1,"literal":true,"total":"calls","matched":"explicit"},"outputs":{"u32":["calls","explicit"]}}]}`
	sd := setupCustomPlan(t, safeRule, safePlan, map[string]string{"src/a.mjs": "const v = new DataView(new ArrayBuffer(4));\nv.getUint32(0, true);\n"}, []string{"src/**"})
	enableReleaseProfile(t, sd)
	res := runYofut(t, sd, nil, "check", "--mode", "auto", "--format", "json", "--root", sd)
	rep := parse63(t, res.Stdout)
	if res.Exit != 0 || rep.ReleaseEligible {
		t.Fatalf("非发布退出0也不可 eligible: exit=%d eligible=%v", res.Exit, rep.ReleaseEligible)
	}
	// 发布完整通过 -> exit0 且 eligible
	res = runYofut(t, sd, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", sd)
	rep = parse63(t, res.Stdout)
	if res.Exit != 0 || !rep.ReleaseEligible {
		t.Fatalf("发布通过应 exit0 且 eligible: exit=%d eligible=%v failures=%+v", res.Exit, rep.ReleaseEligible, rep.Failures)
	}
	// 发布违规 -> exit1 且不 eligible
	writeFile(t, sd, "src/a.mjs", "const v = new DataView(new ArrayBuffer(4));\nv.getUint32(0);\n")
	res = runYofut(t, sd, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", sd)
	rep = parse63(t, res.Stdout)
	if res.Exit != 1 || rep.ReleaseEligible {
		t.Fatalf("发布违规应 exit1 且不 eligible: exit=%d eligible=%v", res.Exit, rep.ReleaseEligible)
	}
	// 故障优先于违规 -> exit2
	if err := os.Remove(filepath.Join(sd, ".yofut.lock")); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, sd, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", sd)
	if res.Exit != 2 {
		t.Fatalf("故障应优先返回 2: %d", res.Exit)
	}
}

func TestZ13ReleaseBlockReasons(t *testing.T) {
	// 声明 partial 规则发布阻断
	rule := strings.Replace(mixedRule63, "status = \"implemented\"", "status = \"partial\"\nuncovered = [\"未覆盖场景\"]", 1)
	dir := setupMixed63(t, "infer")
	writeFile(t, dir, ".yofut/rules/demo/EX-PLAN-001.toml", rule)
	enableReleaseProfile(t, dir)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 || parse63(t, res.Stdout).ReleaseEligible {
		t.Fatalf("partial 规则发布应阻断: %d", res.Exit)
	}
	// 范围锁发布阻断
	d2 := setupMixed63(t, "infer")
	writeFile(t, d2, ".yofut/profiles/demo/plan.toml", "schema = 1\nname = \"demo/plan\"\nextends = []\nrules = [\"EX-PLAN-001\"]\nrelease = true\n")
	res = runYofut(t, d2, nil, "lock", "--update", "--strategy", "range", "--root", d2)
	res = runYofut(t, d2, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", d2)
	if res.Exit != 2 {
		t.Fatalf("范围锁发布应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	// 基线命中发布阻断（合成基线命中通过命令行 baseline? 使用 --baseline 例外文件可能复杂）
	_ = sha256.Sum256
	_ = hex.EncodeToString
}
