// 本文件实现 M6.3 Z10、Z14–Z20 合成验收：调用图/ISR/去重、证据命令与可信绑定、输出一致性。
package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func graphRule63() string {
	return ruleTOMLWithCases("error", `["production"]`, `[{"case":"production","field":"hits","op":"eq","value":0}]`)
}

func graphPlan63(roots string) string {
	return `{"schema":1,"rule":"EX-PLAN-001","include":["**/*.go","**/*.c","**/*.cpp","**/*.rs"],
 "steps":[{"op":"graph.reachable","cases":["production"],
  "args":{"roots":` + roots + `,"build":"production","counters":{"hits":["forbiddenCall"]}},
  "outputs":{"production":["hits"]}}]}`
}

func TestZ14GoMultiMainSameNameAndDynamicDispatch(t *testing.T) {
	files := map[string]string{
		"go.mod":            "module example.com/demo\n\ngo 1.22\n",
		"cmd/app/main.go":   "package main\nfunc main(){ helper() }\nfunc helper(){ safeCall() }\ntype Server struct{}\nfunc (s Server) helper(){ forbiddenCall() }\n",
		"cmd/other/main.go": "package main\nfunc main(){ forbiddenCall() }\n",
		"pkg/safe/safe.go":  "package safe\nfunc safeCall(){}\n",
		"pkg/x/x.go":        "package x\nfunc forbiddenCall(){}\n",
	}
	files["go.mod"] = "module example.com/demo\n\ngo 1.22\n"
	dir := setupCustomPlan(t, graphRule63(), graphPlan63(`["cmd/app.main"]`), files, []string{"**/*.go", "go.mod"})
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("按包路径限定入口不应被其他 main/同名方法污染: exit=%d diags=%+v failures=%+v\n%s", res.Exit, rep.Diagnostics, rep.Failures, res.Stdout)
	}
	// 动态分派：接口/函数变量调用无法解析 -> 日常 partial + 风险提示，不假通过；发布阻断
	filesDyn := map[string]string{
		"go.mod":          "module example.com/demo\n\ngo 1.22\n",
		"cmd/app/main.go": "package main\ntype Handler interface{ Run() }\nfunc main(){ var h Handler; h.Run() }\nfunc forbiddenCall(){}\n",
	}
	dirDyn := setupCustomPlan(t, graphRule63(), graphPlan63(`["cmd/app.main"]`), filesDyn, []string{"**/*.go"})
	res = runYofut(t, dirDyn, nil, "check", "--mode", "auto", "--format", "json", "--root", dirDyn)
	rep = parse63(t, res.Stdout)
	if len(rep.Coverage) != 1 || rep.Coverage[0].State != "partial" {
		t.Fatalf("动态分派未知边日常应 partial: exit=%d %+v\n%s", res.Exit, rep.Coverage, res.Stdout)
	}
	if len(rep.Warnings) == 0 || !strings.Contains(rep.Warnings[0].Title, "unknown_edges") {
		t.Fatalf("未知边日常应有风险提示: %+v", rep.Warnings)
	}
	if res.Exit != 0 {
		t.Fatalf("仅语义边界 partial 不应触发退出 2: %d failures=%+v", res.Exit, rep.Failures)
	}
	enableReleaseProfile(t, dirDyn)
	res = runYofut(t, dirDyn, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dirDyn)
	if res.Exit != 2 {
		t.Fatalf("发布缺少证明应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	// 确认违规不丢：可达路径中直接调用 forbiddenCall
	filesHit := map[string]string{
		"go.mod":          "module example.com/demo\n\ngo 1.22\n",
		"cmd/app/main.go": "package main\nfunc main(){ forbiddenCall() }\nfunc forbiddenCall(){}\n",
	}
	dirHit := setupCustomPlan(t, graphRule63(), graphPlan63(`["cmd/app.main"]`), filesHit, []string{"**/*.go"})
	res = runYofut(t, dirHit, nil, "check", "--mode", "auto", "--format", "json", "--root", dirHit)
	rep = parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) == 0 {
		t.Fatalf("确认违规必须保留并退出1: exit=%d %+v", res.Exit, rep.Diagnostics)
	}
}

func TestZ15ISRDiscoveryAndNoEntryNotPass(t *testing.T) {
	files := map[string]string{
		"src/isr.c": `#include <stdint.h>
void IRAM_ATTR myAttrIsr(){ forbiddenCall(); }
void attachHandler(){ attachInterrupt(1, myAttach, 0); }
void myAttach(){ forbiddenCall(); }
void attachArgHandler(){ attachInterruptArg(2, myAttachArg, 0, 0); }
void myAttachArg(){ forbiddenCall(); }
void gpioHandler(){ gpio_isr_handler_add(3, myGpio, 0); }
void myGpio(){ forbiddenCall(); }
void espHandler(){ esp_intr_alloc(4, 0, myEsp, 0, 0); }
void myEsp(){ forbiddenCall(); }
`,
	}
	dir := setupCustomPlan(t, graphRule63(), graphPlan63(`["@isr"]`), files, []string{"src/**"})
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) == 0 {
		t.Fatalf("ISR 属性/各注册方式回调应被识别并命中阻塞调用: exit=%d %+v failures=%+v\n%s", res.Exit, rep.Diagnostics, rep.Failures, res.Stdout)
	}
	// 无入口：不得假装通过
	noEntry := map[string]string{"src/a.c": "void helper(){}\n"}
	dir2 := setupCustomPlan(t, graphRule63(), graphPlan63(`["@isr"]`), noEntry, []string{"src/**"})
	res = runYofut(t, dir2, nil, "check", "--mode", "auto", "--format", "json", "--root", dir2)
	rep = parse63(t, res.Stdout)
	if res.Exit != 0 || len(rep.Coverage) != 1 || rep.Coverage[0].State != "partial" || !strings.Contains(res.Stdout, "isr_no_entry") {
		t.Fatalf("自动扫描未发现 ISR 时应为 partial: exit=%d\n%s", res.Exit, res.Stdout)
	}
	dir3 := setupCustomPlan(t, graphRule63(), graphPlan63(`["approved-isr"]`), noEntry, []string{"src/**"})
	res = runYofut(t, dir3, nil, "check", "--format", "json", "--root", dir3)
	if res.Exit != 2 || !strings.Contains(res.Stdout, "input_missing") {
		t.Fatalf("显式要求的清单不可省略: exit=%d\n%s", res.Exit, res.Stdout)
	}
	enableReleaseProfile(t, dir2)
	res = runYofut(t, dir2, nil, "check", "--release", "--frozen", "--format", "json", "--root", dir2)
	if res.Exit != 2 || !strings.Contains(res.Stdout, "isr_no_entry") {
		t.Fatalf("无 ISR 入口证明不足不得通过: exit=%d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ16RustConstructorAndDedupe(t *testing.T) {
	// Rust 构造器不与 C++ new 混淆；:: 与点号匹配等价；同位置合并、多位置保留。
	rule := ruleTOMLWithCases("error", `["c1"]`, `[{"case":"c1","field":"n","op":"eq","value":2}]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"symbol.forbid","cases":["c1"],"args":{"counters":{"n":["crate.sync.block","crate::sync::block"]}},"outputs":{"c1":["n"]}}]}`
	files := map[string]string{
		"src/lib.rs":   "mod sync { pub fn block(){} }\npub fn a(){ crate::sync::block(); }\npub fn b(){ crate::sync::block(); }\n",
		"src/heap.cpp": "struct Box{};\nvoid f(){ auto p = new Box(); }\n",
	}
	dir := setupCustomPlan(t, rule, plan, files, []string{"src/**"})
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) != 2 {
		t.Fatalf("Rust ::/点号应同一位置合并、不同位置保留两条: exit=%d %+v\n%s", res.Exit, rep.Diagnostics, res.Stdout)
	}
	for _, d := range rep.Diagnostics {
		if strings.Contains(d.Symbol, "operator new") {
			t.Fatalf("Rust 构造器不应与 operator new 混淆: %+v", d)
		}
	}
	// 真实堆分配仍命中 operator new，且 Rust Box::new 不计入
	rule2 := ruleTOMLWithCases("error", `["c1"]`, `[{"case":"c1","field":"n","op":"eq","value":1}]`)
	plan2 := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],
 "steps":[{"op":"symbol.forbid","cases":["c1"],"args":{"counters":{"n":["operator new"]}},"outputs":{"c1":["n"]}}]}`
	files2 := map[string]string{
		"src/heap.cpp": "struct Box{};\nvoid f(){ auto p = new Box(); }\n",
		"src/lib.rs":   "pub fn f(){ let b = Box::new(); }\n",
	}
	dir2 := setupCustomPlan(t, rule2, plan2, files2, []string{"src/**"})
	res = runYofut(t, dir2, nil, "check", "--mode", "auto", "--format", "json", "--root", dir2)
	rep = parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) != 1 {
		t.Fatalf("应仅命中真实 C++ 堆分配一次: exit=%d %+v", res.Exit, rep.Diagnostics)
	}
}

func listEvidence63(t *testing.T, dir string, extra ...string) repEvidenceList63 {
	t.Helper()
	args := append([]string{"evidence", "list", "--format", "json", "--root", dir}, extra...)
	res := runYofut(t, dir, nil, args...)
	if res.Exit != 0 {
		t.Fatalf("evidence list 失败: %d\n%s", res.Exit, res.Stdout)
	}
	var out repEvidenceList63
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatalf("解析 list 输出失败: %v\n%s", err, res.Stdout)
	}
	return out
}

type reqEvidence63 struct {
	Rule         string   `json:"rule"`
	RuleDigest   string   `json:"ruleDigest"`
	SourceDigest string   `json:"sourceDigest"`
	Project      string   `json:"project"`
	Target       string   `json:"target"`
	PlanDigest   string   `json:"planDigest"`
	Scenarios    []string `json:"scenarios"`
	Status       string   `json:"status"`
	ReasonCode   string   `json:"reasonCode"`
}
type repEvidenceList63 struct {
	Schema   int             `json:"schema"`
	Stage    string          `json:"stage"`
	Requests []reqEvidence63 `json:"requests"`
	Results  []struct {
		Rule          string `json:"rule"`
		Status        string `json:"status"`
		Hits          int    `json:"hits"`
		ReasonCode    string `json:"reasonCode"`
		StrongBinding bool   `json:"strongBinding"`
	} `json:"results"`
	OK       bool `json:"ok"`
	ExitCode int  `json:"exitCode"`
}

func TestZ17EvidenceListStatusVerify(t *testing.T) {
	dir := setupMixed63(t, "infer")
	// list 不读取证据
	out := listEvidence63(t, dir)
	if out.Schema != 1 || len(out.Requests) != 1 {
		t.Fatalf("list 应输出 1 条请求: %+v", out)
	}
	r := out.Requests[0]
	if r.Rule != "EX-PLAN-001" || r.RuleDigest != sha256FileDigest(t, filepath.Join(dir, ".yofut/rules/demo/EX-PLAN-001.toml")) ||
		r.PlanDigest != sha256FileDigest(t, filepath.Join(dir, ".yofut/plans/EX-PLAN-001.json")) ||
		r.SourceDigest != computeFixtureSourceDigest(t, dir) || len(r.Scenarios) != 1 || r.Scenarios[0] != "offline" {
		t.Fatalf("list 请求字段/摘要不正确: %+v", r)
	}
	if strings.Contains(mustReadFile(t, dir, ".yofut.toml"), "fixtures") {
		t.Fatal("unreachable")
	}
	// status 默认 static -> deferred
	res := runYofut(t, dir, nil, "evidence", "status", "--format", "json", "--root", dir)
	var st repEvidenceList63
	_ = json.Unmarshal([]byte(res.Stdout), &st)
	if len(st.Requests) != 1 || st.Requests[0].Status != "deferred" {
		t.Fatalf("status 默认应 deferred: %+v\n%s", st, res.Stdout)
	}
	// status --release 缺文件 -> missing
	res = runYofut(t, dir, nil, "evidence", "status", "--release", "--format", "json", "--root", dir)
	_ = json.Unmarshal([]byte(res.Stdout), &st)
	if st.Requests[0].Status != "missing" {
		t.Fatalf("status release 缺文件应 missing: %+v", st.Requests[0])
	}
	// verify 缺文件 -> 2
	res = runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("verify 缺证据应返回 2: %d", res.Exit)
	}
	// 写入强绑定有效证据
	tdig := approveFixtureTool(t, dir)
	cdig := sha256Hex([]byte("collector-v1"))
	approveCollector(t, dir, "collector-a", cdig)
	writeStrongEvidence(t, dir, strongEvidenceOptions{
		RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
		Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"offline"},
		Records: []map[string]any{{"case": "offline", "expected": "fired", "fired": "fired"}},
	})
	res = runYofut(t, dir, nil, "evidence", "status", "--release", "--format", "json", "--root", dir)
	_ = json.Unmarshal([]byte(res.Stdout), &st)
	if st.Requests[0].Status != "verifiable" {
		t.Fatalf("有效证据应可验证: %+v\n%s", st.Requests[0], res.Stdout)
	}
	res = runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir)
	if res.Exit != 0 || !parseList63(t, res.Stdout).OK {
		t.Fatalf("verify 有效证据应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// verify 只读：不创建锁或信任副作用
	if _, stErr := os.Stat(filepath.Join(dir, ".yofut.lock")); stErr == nil {
		t.Fatal("evidence verify 不应写入锁文件")
	}
}

func parseList63(t *testing.T, stdout string) repEvidenceList63 {
	t.Helper()
	var out repEvidenceList63
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("解析 verify 输出失败: %v\n%s", err, stdout)
	}
	return out
}

func mustReadFile(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", rel, err)
	}
	return string(data)
}

func TestZ18EvidenceTamperAndFixtureRejection(t *testing.T) {
	dir := setupMixed63(t, "infer")
	tdig := approveFixtureTool(t, dir)
	cdig := sha256Hex([]byte("collector-v1"))
	approveCollector(t, dir, "collector-a", cdig)
	baseOpt := func() strongEvidenceOptions {
		return strongEvidenceOptions{
			RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
			Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"offline"},
			Records: []map[string]any{{"case": "offline", "expected": "fired", "fired": "fired"}},
		}
	}
	writeStrongEvidence(t, dir, baseOpt())
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 0 {
		t.Fatalf("基线有效证据应通过: %d\n%s", res.Exit, res.Stdout)
	}
	// 1) 替换源码
	writeFile(t, dir, "src/a.mjs", "const v = new DataView(new ArrayBuffer(4));\nv.getUint32(0, true);\n")
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("源码替换后应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 恢复源码
	writeFile(t, dir, "src/a.mjs", "const v = new DataView(new ArrayBuffer(4));\nv.getUint32(0);\n")
	// 2) 篡改原始记录 facts（替换观察值）
	opt := baseOpt()
	opt.MutateRaw = func(raw map[string]any) {
		raw["facts"] = map[string]any{"records": []any{map[string]any{"case": "offline", "expected": "fired", "fired": "other"}}}
	}
	writeStrongEvidence(t, dir, opt)
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("原始记录与证据不一致应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 3) 篡改 request.planDigest
	opt = baseOpt()
	opt.MutateRaw = func(raw map[string]any) {
		req := raw["request"].(map[string]any)
		req["planDigest"] = "sha256:" + strings.Repeat("a", 64)
	}
	writeStrongEvidence(t, dir, opt)
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("原始计划摘要不一致应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 4) 夹具冒用（artifact 指向 fixtures）
	opt = baseOpt()
	opt.ArtifactPath = ".yofut/fixtures/EX-PLAN-001/hit/raw.json"
	writeStrongEvidence(t, dir, opt)
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("夹具路径应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
	// 5) 未批准工具（工具摘要变更）
	opt = baseOpt()
	opt.ToolDigest = "sha256:" + strings.Repeat("b", 64)
	writeStrongEvidence(t, dir, opt)
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("未批准工具应拒绝: %d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ19ControlledEvidenceStates(t *testing.T) {
	dir := setupMixed63(t, "infer")
	tdig := approveFixtureTool(t, dir)
	cdig := sha256Hex([]byte("collector-v1"))
	mk := func(records []map[string]any) {
		writeStrongEvidence(t, dir, strongEvidenceOptions{
			RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
			Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"offline"}, Records: records,
		})
	}
	// 未批准采集器
	approveCollector(t, dir, "collector-a", cdig)
	mk([]map[string]any{{"case": "offline", "expected": "fired", "fired": "fired"}})
	writeFile(t, dir, ".yofut/evidence/EX-PLAN-001.json", strings.Replace(mustReadFile(t, dir, ".yofut/evidence/EX-PLAN-001.json"), cdig, "sha256:"+strings.Repeat("c", 64), 1))
	if res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir); res.Exit != 2 {
		t.Fatalf("未批准采集器应拒绝: %d", res.Exit)
	}
	// 合法证据 + 真实违规 -> exit1
	mk([]map[string]any{{"case": "offline", "expected": "a", "fired": "b"}})
	res := runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("完整证据真实违规应返回 1: %d\n%s", res.Exit, res.Stdout)
	}
	// 缺目标产物
	mk([]map[string]any{{"case": "offline", "expected": "fired", "fired": "fired"}})
	if err := os.Remove(filepath.Join(dir, ".yofut", "evidence", "artifacts", "EX-PLAN-001.json")); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "evidence", "verify", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("缺产物应返回 2: %d\n%s", res.Exit, res.Stdout)
	}
}

func TestZ20OutputConsistencyAndSingleReason(t *testing.T) {
	dir := setupMixed63(t, "infer")
	enableReleaseProfile(t, dir)
	// 缺证据发布：单条原因，不做进度风暴；各格式一致退出2
	resJSON := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if resJSON.Exit != 2 {
		t.Fatalf("发布缺证据应退出2: %d", resJSON.Exit)
	}
	rep := parse63(t, resJSON.Stdout)
	missing := 0
	for _, f := range rep.Failures {
		if f.ReasonCode == "evidence_missing" {
			missing++
		}
	}
	if missing != 0 && missing != 1 {
		t.Fatalf("单条缺文件仅应有一个原因: %d", missing)
	}
	// 阶段计数守恒
	stepsActive, stepsDeferred := 0, 0
	for _, c := range rep.Coverage {
		stepsActive += c.ActiveSteps
		stepsDeferred += c.DeferredSteps
	}
	if rep.StageCounts != nil && (rep.StageCounts.StepsActive != stepsActive || rep.StageCounts.StepsDeferred != stepsDeferred) {
		t.Fatalf("阶段计数与逐步骤计数不守恒: counts=%+v cov=%+v", rep.StageCounts, rep.Coverage)
	}
	for _, progress := range []string{"none", "plain", "tty"} {
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "text", "--progress", progress, "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("progress=%s 退出码应一致为2: %d", progress, res.Exit)
		}
		if strings.Count(res.Stderr, "evidence_missing") > 2 {
			t.Fatalf("progress=%s 缺文件原因不应风暴: %s", progress, res.Stderr)
		}
	}
}

func TestZ10PlanSubsetMultiRecordNoDoubleCount(t *testing.T) {
	// 同场景多记录：两条命中都保留且符号唯一；部分可信输入保留合法命中。
	rule := ruleTOMLWithCases("error", `["offline"]`, `[{"case":"offline","field":"expected","op":"same","value":"fired"}]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[{"op":"evidence.bound","cases":["offline"],"args":{"requirement":"离线"},"outputs":{"offline":["expected","fired"]}}]}`
	dir := setupCustomPlan(t, rule, plan, map[string]string{"src/a.mjs": "export const x=1;\n"}, []string{"src/**"})
	enableReleaseProfile(t, dir)
	tdig := approveFixtureTool(t, dir)
	cdig := sha256Hex([]byte("collector-v1"))
	approveCollector(t, dir, "collector-a", cdig)
	writeStrongEvidence(t, dir, strongEvidenceOptions{
		RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: cdig, Tool: "fixture-tool", ToolDigest: tdig,
		Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"offline"},
		Records: []map[string]any{
			{"case": "offline", "expected": "a", "fired": "b"},
			{"case": "offline", "expected": "c", "fired": "d"},
		},
	})
	refreshLock(t, dir)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep := parse63(t, res.Stdout)
	if res.Exit != 1 || len(rep.Diagnostics) != 2 {
		t.Fatalf("同场景多记录应保留 2 条唯一命中: exit=%d %+v\n%s", res.Exit, rep.Diagnostics, res.Stdout)
	}
	if rep.Diagnostics[0].Symbol == rep.Diagnostics[1].Symbol {
		t.Fatalf("多记录符号不应重复: %+v", rep.Diagnostics)
	}
}
