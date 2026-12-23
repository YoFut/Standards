// 本文件实现 M6.1 X08–X09：facts-v1 解释器、夹具自测与生产证据绑定安全。
package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/facts"
)

const factsRuleID = "EX-FACT-001"

func factsRuleTOML() string {
	return `schema = 1
id = "EX-FACT-001"
title = "facts-v1 合成规则"
languages = ["go"]
severity = "error"
status = "implemented"
scope = "production"
engine = "facts.v1"
check = "local.facts.example"
reason = "合成 facts 断言用于公共解释器验收"
remedy = "修正 facts 场景数据"
boundary = "仅处理受限声明式 facts 数据，不执行规则代码"
positive = "fixtures/EX-FACT-001/hit"
negative = "fixtures/EX-FACT-001/pass"

[params]
evaluator = "facts-v1"
cases = ["eqcase", "necase", "rangecase", "samecase", "diffcase"]

[[params.assertions]]
case = "eqcase"
field = "actual"
op = "eq"
value = 1

[[params.assertions]]
case = "necase"
field = "actual"
op = "ne"
value = "blocked"

[[params.assertions]]
case = "rangecase"
field = "actual"
op = "le"
value = 10

[[params.assertions]]
case = "rangecase"
field = "actual"
op = "ge"
value = 1

[[params.assertions]]
case = "samecase"
field = "actual"
op = "same"
value = "expected"

[[params.assertions]]
case = "diffcase"
field = "actual"
op = "different"
value = "expected"
`
}

const factsHitJSON = `{"records":[
 {"case":"eqcase","actual":2},
 {"case":"necase","actual":"blocked"},
 {"case":"rangecase","actual":100},
 {"case":"samecase","actual":"x","expected":"y"},
 {"case":"diffcase","actual":"x","expected":"x"}
]}`

const factsPassJSON = `{"records":[
 {"case":"eqcase","actual":1},
 {"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},
 {"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"}
]}`

func setupFactsProject(t *testing.T) (dir, rulePath, ruleDigest string) {
	t.Helper()
	dir = t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/facts\n\ngo 1.22\n")
	writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["demo/facts"]

[project]
name = "facts"
include = ["**/*.go"]
exclude = []

[policy]
directories = [".yofut"]
`)
	ruleText := factsRuleTOML()
	rulePath = writeFile(t, dir, ".yofut/rules/api/EX-FACT-001.toml", ruleText)
	ruleDigest = sha256Hex([]byte(ruleText))
	writeFile(t, dir, ".yofut/fixtures/EX-FACT-001/hit/facts.json", factsHitJSON)
	writeFile(t, dir, ".yofut/fixtures/EX-FACT-001/pass/facts.json", factsPassJSON)
	writeFile(t, dir, ".yofut/profiles/demo/facts.toml", `schema = 1
name = "demo/facts"
extends = ["starter-go"]
rules = ["EX-FACT-001"]
release = false
`)
	return dir, rulePath, ruleDigest
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// factsEvidenceFixture 保存生成证据所需上下文。
type factsEvidenceFixture struct {
	dir          string
	ruleDigest   string
	sourceDigest string
	artifactRel  string
	artifactSum  string
	collector    string
	collectorSum string
	toolDigest   string
}

func prepareFactsEvidenceFixture(t *testing.T, dir, ruleDigest string) factsEvidenceFixture {
	t.Helper()
	src, err := facts.SourceDigest(dir, []string{"service.go"})
	if err != nil {
		t.Fatal(err)
	}
	artRel := ".yofut/evidence/artifacts/EX-FACT-001.json"
	collectorSum := sha256Hex([]byte("collector-v1"))
	bin := yofutBin(t)
	binData, rerr := os.ReadFile(bin)
	if rerr != nil {
		t.Fatal(rerr)
	}
	toolDigest := sha256Hex(binData)
	fx := factsEvidenceFixture{
		dir: dir, ruleDigest: ruleDigest, sourceDigest: src,
		artifactRel: artRel, artifactSum: sha256Hex([]byte("unused-artifact-placeholder")),
		collector: "collector-a", collectorSum: collectorSum, toolDigest: toolDigest,
	}
	approve := runYofut(t, dir, nil, "trust", "approve-collector", fx.collector, collectorSum, "--root", dir)
	if approve.Exit != 0 {
		t.Fatalf("批准采集器失败: %d %s%s", approve.Exit, approve.Stdout, approve.Stderr)
	}
	approveTool := runYofut(t, dir, nil, "trust", "approve-tool", "private-collector-tool", bin, "--root", dir)
	if approveTool.Exit != 0 {
		t.Fatalf("批准工具失败: %d %s%s", approveTool.Exit, approveTool.Stdout, approveTool.Stderr)
	}
	return fx
}

// writeFactsEvidence 生成绑定当前目标的生产证据；mutate 可修改字段或删除（key 置 nil）。
func (fx factsEvidenceFixture) writeEvidence(t *testing.T, factsJSON string, mutate func(m map[string]any)) string {
	t.Helper()
	scenarios := []string{"eqcase", "necase", "rangecase", "samecase", "diffcase"}
	var rawFacts any
	if err := json.Unmarshal([]byte(factsJSON), &rawFacts); err != nil {
		// 损坏 facts 仍按原样写入 envelope，让被测验证逻辑报告 JSON 错误。
		rawFacts = nil
	}
	request := map[string]any{
		"rule": factsRuleID, "ruleDigest": fx.ruleDigest, "sourceDigest": fx.sourceDigest,
		"project": "facts", "target": "facts", "planDigest": "", "scenarios": scenarios,
	}
	raw := map[string]any{"request": request, "facts": rawFacts}
	artData, _ := json.MarshalIndent(raw, "", "  ")
	writeFile(t, fx.dir, fx.artifactRel, string(artData))
	artSum := sha256Hex(artData)
	m := map[string]any{
		"schema":          1,
		"rule":            factsRuleID,
		"ruleDigest":      fx.ruleDigest,
		"collector":       fx.collector,
		"collectorDigest": fx.collectorSum,
		"project":         "facts",
		"target":          "facts",
		"sourceDigest":    fx.sourceDigest,
		"tool":            "private-collector-tool",
		"toolDigest":      fx.toolDigest,
		"scenarios":       scenarios,
		"artifact":        map[string]any{"path": fx.artifactRel, "digest": artSum},
		"facts":           json.RawMessage(factsJSON),
	}
	if mutate != nil {
		mutate(m)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(fx.dir, ".yofut", "evidence", factsRuleID+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestX08FactsFixturesAndProductionEvidence 验证 facts-v1 六操作、夹具自测与生产证据命中/通过。
func TestX08FactsFixturesAndProductionEvidence(t *testing.T) {
	dir, _, ruleDigest := setupFactsProject(t)
	writeFile(t, dir, ".yofut/profiles/demo/facts.toml", "schema = 1\nname = \"demo/facts\"\nextends = []\nrules = [\"EX-FACT-001\"]\nrelease = true\n")
	// default static defers legacy external evidence rule
	defRes := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if defRes.Exit != 0 {
		t.Fatalf("default static defer exit=%d\n%s", defRes.Exit, defRes.Stdout)
	}
	// 离线夹具验证入口：断言 ID、场景、字段与命中/通过。
	res := runYofut(t, dir, nil, "facts", "verify", "--root", dir, "--format", "json")
	if res.Exit != 0 {
		t.Fatalf("facts verify 失败: %d %s", res.Exit, res.Stdout+res.Stderr)
	}
	var verify struct {
		OK    bool `json:"ok"`
		Rules []struct {
			ID       string   `json:"id"`
			OK       bool     `json:"ok"`
			Hit      bool     `json:"hitFixture"`
			Pass     bool     `json:"passFixture"`
			Cases    []string `json:"cases"`
			Fields   []string `json:"fields"`
			HitHits  int      `json:"hitFixtureHits"`
			PassHits int      `json:"passFixtureHits"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &verify); err != nil {
		t.Fatal(err)
	}
	if !verify.OK || len(verify.Rules) != 1 {
		t.Fatalf("夹具验证应成功且含 1 条规则: %s", res.Stdout)
	}
	vr := verify.Rules[0]
	if vr.ID != factsRuleID || !vr.Hit || !vr.Pass || vr.HitHits == 0 || vr.PassHits != 0 {
		t.Fatalf("夹具验证断言不符: %+v", vr)
	}
	for _, want := range []string{"eqcase", "necase", "rangecase", "samecase", "diffcase"} {
		if !containsStringSlice(vr.Cases, want) {
			t.Fatalf("夹具验证缺少场景 %s: %+v", want, vr.Cases)
		}
	}
	for _, want := range []string{"actual", "expected"} {
		if !containsStringSlice(vr.Fields, want) {
			t.Fatalf("夹具验证缺少字段 %s: %+v", want, vr.Fields)
		}
	}
	// 无证据时生产不得用夹具替代，必需规则阻断。
	refreshLock(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("缺少生产证据时必需规则应阻断: %d %s", res.Exit, res.Stdout)
	}
	partial := false
	for _, c := range rep.Coverage {
		if c.ID == factsRuleID && c.State == "partial" {
			partial = true
		}
	}
	if !partial {
		t.Fatalf("缺少可信采集器/证据应标 partial: %+v", rep.Coverage)
	}
	// 生产证据：命中。
	fx := prepareFactsEvidenceFixture(t, dir, ruleDigest)
	fx.writeEvidence(t, factsHitJSON, nil)
	refreshLock(t, dir)
	refreshLock(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 1 {
		t.Fatalf("facts 命中（error）应返回 1: %d %s", res.Exit, res.Stdout)
	}
	hitDiag := false
	for _, d := range rep.Diagnostics {
		if d.ID == factsRuleID && strings.Contains(d.Symbol, "eqcase:actual#") {
			hitDiag = true
		}
	}
	if !hitDiag {
		t.Fatalf("命中应包含规则 ID、场景与字段: %+v", rep.Diagnostics)
	}
	found := false
	for _, c := range rep.Coverage {
		if c.ID == factsRuleID && c.State == "findings" {
			found = true
		}
	}
	if !found {
		t.Fatalf("命中覆盖应为 findings: %+v", rep.Coverage)
	}
	// 生产证据：通过。
	fx.writeEvidence(t, factsPassJSON, nil)
	refreshLock(t, dir)
	refreshLock(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("facts 通过夹具应返回 0: %d %s", res.Exit, res.Stdout)
	}
	passed := false
	for _, c := range rep.Coverage {
		if c.ID == factsRuleID && c.State == "passed" {
			passed = true
		}
	}
	if !passed {
		t.Fatalf("通过覆盖应为 passed: %+v", rep.Coverage)
	}
	// 锁摘要纳管证据：变更证据后冻结失败且不自动重写。
	res = runYofut(t, dir, nil, "lock", "--update", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("lock --update 失败: %d %s", res.Exit, res.Stdout)
	}
	lockBytes := mustRead(t, filepath.Join(dir, ".yofut.lock"))
	if !strings.Contains(lockBytes, "evidenceDigest") {
		t.Fatalf("锁应包含 evidenceDigest: %s", lockBytes)
	}
	fx.writeEvidence(t, factsHitJSON, nil)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("证据变更后冻结应失败: %d %s", res.Exit, res.Stdout)
	}
	if mustRead(t, filepath.Join(dir, ".yofut.lock")) != lockBytes {
		t.Fatal("冻结检查不得自动重写锁")
	}
}

// TestX09FactsEvidenceSafety 验证缺场景、错型、重复键、越界、伪证据、过期摘要与缺采集器均不得通过。
func TestX09FactsEvidenceSafety(t *testing.T) {
	dir, _, ruleDigest := setupFactsProject(t)
	fx := prepareFactsEvidenceFixture(t, dir, ruleDigest)
	writeFile(t, dir, ".yofut/profiles/demo/facts.toml", "schema = 1\nname = \"demo/facts\"\nextends = []\nrules = [\"EX-FACT-001\"]\nrelease = true\n")
	// default static defers legacy external evidence rule
	defRes := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if defRes.Exit != 0 {
		t.Fatalf("default static defer exit=%d\n%s", defRes.Exit, defRes.Stdout)
	}
	runFail := func(name, wantSubstr string, factsJSON string, mutate func(map[string]any)) {
		t.Helper()
		fx.writeEvidence(t, factsJSON, mutate)
		refreshLock(t, dir)
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
		rep := parseM61(t, res.Stdout)
		if res.Exit != 2 {
			t.Fatalf("%s 应返回 2: %d %s", name, res.Exit, res.Stdout)
		}
		text := ""
		for _, f := range rep.Failures {
			text += f.Message + "\n"
		}
		if wantSubstr != "" && !strings.Contains(text, wantSubstr) {
			t.Fatalf("%s 故障应包含 %q: %s", name, wantSubstr, text)
		}
		passed := false
		for _, c := range rep.Coverage {
			if c.ID == factsRuleID && (c.State == "passed" || c.State == "findings") && strings.TrimSpace(c.Reason) == "" {
				passed = true
			}
		}
		if passed {
			t.Fatalf("%s 不得通过: %+v", name, rep.Coverage)
		}
	}
	// 缺场景：保留其他已发现命中。
	missingScenario := `{"records":[
 {"case":"eqcase","actual":2},
 {"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},
 {"case":"diffcase","actual":"x","expected":"y"}
]}`
	fx.writeEvidence(t, missingScenario, nil)
	refreshLock(t, dir)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("缺场景应返回 2: %d", res.Exit)
	}
	keptHit := false
	for _, d := range rep.Diagnostics {
		if d.ID == factsRuleID && strings.Contains(d.Symbol, "eqcase:actual#") {
			keptHit = true
		}
	}
	if !keptHit {
		t.Fatal("证据不完整时应保留其他已发现命中")
	}
	for _, f := range rep.Failures {
		if !strings.Contains(f.Message, "缺少必需场景") {
			t.Fatalf("缺场景故障原因不符: %+v", rep.Failures)
		}
	}
	// 错型：字符串用于数值比较。
	runFail("错型", "不是有符号 64 位整数", `{"records":[
 {"case":"eqcase","actual":1},{"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":"5"},{"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"}]}`, nil)
	// 重复键。
	runFail("重复键", "重复键", `{"records":[
 {"case":"eqcase","actual":2,"actual":1},{"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},{"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"}]}`, nil)
	// 越界类型：浮点与整数溢出。
	runFail("浮点", "仅允许", `{"records":[
 {"case":"eqcase","actual":1.5},{"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},{"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"}]}`, nil)
	runFail("整数溢出", "超出", `{"records":[
 {"case":"eqcase","actual":99999999999999999999},{"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},{"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"}]}`, nil)
	// 未知场景。
	runFail("未知场景", "未知场景", `{"records":[
 {"case":"eqcase","actual":1},{"case":"necase","actual":"ok"},
 {"case":"rangecase","actual":5},{"case":"samecase","actual":"x","expected":"x"},
 {"case":"diffcase","actual":"x","expected":"y"},{"case":"other","actual":1}]}`, nil)
	// 过期规则摘要。
	runFail("规则摘要过期", "规则摘要不一致", factsPassJSON, func(m map[string]any) {
		m["ruleDigest"] = sha256Hex([]byte("old-rule"))
	})
	// 源码摘要不一致。
	runFail("源码摘要不一致", "源码摘要与当前目标源码不一致", factsPassJSON, func(m map[string]any) {
		m["sourceDigest"] = sha256Hex([]byte("old-source"))
	})
	// 产物摘要不一致。
	runFail("产物摘要不一致", "证据产物摘要不一致", factsPassJSON, func(m map[string]any) {
		m["artifact"] = map[string]any{"path": fx.artifactRel, "digest": sha256Hex([]byte("tamper"))}
	})
	// 越界产物路径与夹具目录。
	runFail("路径穿越", "非法段", factsPassJSON, func(m map[string]any) {
		m["artifact"] = map[string]any{"path": ".yofut/evidence/artifacts/../../outside.txt", "digest": fx.artifactSum}
	})
	runFail("夹具不得进入生产", "不得引用夹具", factsPassJSON, func(m map[string]any) {
		m["artifact"] = map[string]any{"path": ".yofut/fixtures/EX-FACT-001/hit/facts.json", "digest": fx.artifactSum}
	})
	// 目标不匹配。
	runFail("目标不匹配", "与当前目标", factsPassJSON, func(m map[string]any) {
		m["target"] = "other"
	})
	// 采集器未批准。
	trustPath := filepath.Join(dir, ".yofut.trust.json")
	trustBackup := mustRead(t, trustPath)
	_ = os.Remove(trustPath)
	runFail("采集器未批准", "采集器", factsPassJSON, nil)
	writeFile(t, dir, ".yofut.trust.json", trustBackup)
	// 证据文件缺失且夹具存在：生产不得回退夹具。
	evPath := filepath.Join(dir, ".yofut", "evidence", factsRuleID+".json")
	_ = os.Remove(evPath)
	refreshLock(t, dir)
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("缺生产证据应阻断: %d %s", res.Exit, res.Stdout)
	}
	for _, d := range rep.Diagnostics {
		if d.ID == factsRuleID {
			t.Fatal("不得用夹具产生生产命中")
		}
	}
}

func containsStringSlice(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
