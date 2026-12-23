// 本文件实现 M6.2 Y01–Y05 合成验收：候选筛选、终端/进度、缺失证据聚合与可信部分求值。
package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/facts"
)

func TestY01GoCandidateGroupingAndNoUnapprovedLaunch(t *testing.T) {
	dir := setupGoVersionProject(t, "1.26.9")
	cache := t.TempDir()
	pathDir := t.TempDir()
	oldGo := buildFakeTool(t, "go", fakeGoSource("1.22.2", ""))
	copyFile(t, oldGo, filepath.Join(pathDir, filepath.Base(oldGo)))
	marker := filepath.Join(t.TempDir(), "unapproved-ran")
	var chosen string
	versions := []string{"1.26.0", "1.26.1", "1.26.2", "1.26.3", "1.26.4", "1.26.5", "1.26.6", "1.26.7", "1.26.8", "1.26.9", "1.26.10", "1.26.11", "1.25.0", "1.25.1", "1.25.2"}
	for _, v := range versions {
		m := ""
		if v != "1.26.11" {
			m = marker + "." + v
		}
		bin := cacheGoTool(t, cache, v, m)
		if v == "1.26.11" {
			chosen = bin
		}
	}
	// 额外加入跨系列 1.27.4 与低版本 1.26.8 等已在上方覆盖，1.27.4 未批准也不得启动。
	extra := cacheGoTool(t, cache, "1.27.4", marker+".1.27.4")
	_ = extra
	approveTool(t, dir, "go", chosen)
	env := goCheckEnv(pathDir, cache)
	res := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--verbose", "--root", dir)
	rep := parseM61(t, res.Stdout)
	goRes := findResolution61(rep, "go")
	if goRes.Selected != "1.26.11" || goRes.Source != "go-toolchain-cache" {
		t.Fatalf("应选择已批准同系列最高补丁 1.26.11: %+v", goRes)
	}
	joined := strings.Join(goRes.Rejections, "；")
	if !strings.Contains(joined, "跨系列") {
		t.Fatalf("1.27.4 不应混入同系列: %s", joined)
	}
	if !strings.Contains(joined, "低于项目最低要求") {
		t.Fatalf("低版本应被项目下限拒绝: %s", joined)
	}
	if _, err := os.Stat(marker + ".1.26.10"); err == nil {
		t.Fatal("未授权缓存程序不得被探测或启动")
	}
	if _, err := os.Stat(marker + ".1.27.4"); err == nil {
		t.Fatal("跨系列未授权缓存程序不得被探测或启动")
	}
	// 默认文本只给一条工具候选摘要，拒绝明细仅在 verbose/JSON。
	envNoVerbose := env
	res = runYofutEnv(t, dir, envNoVerbose, "check", "--mode", "auto", "--format", "text", "--progress", "none", "--root", dir)
	if strings.Count(res.Stdout, "go-toolchain-cache") > 2 {
		t.Fatalf("默认文本不应展开逐个候选拒绝路径:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "候选") || !strings.Contains(res.Stdout, "1.26.11") {
		t.Fatalf("默认文本应展示最佳候选与候选汇总:\n%s", res.Stdout)
	}
	if strings.Contains(res.Stdout+res.Stderr, "toolchain@v0.0.1-go1.26.10") {
		t.Fatalf("默认输出不应展开逐个候选绝对路径:\n%s", res.Stdout+res.Stderr)
	}
	resVerbose := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--verbose", "--progress", "none", "--width", "1000", "--root", dir)
	if !strings.Contains(resVerbose.Stdout, "toolchain@v0.0.1-go1.26.10") {
		t.Fatalf("verbose 应保留完整拒绝明细:\n%s", resVerbose.Stdout)
	}
	// 未批准任何缓存候选时仍应展示最佳候选与下一步，且不执行、不展开路径。
	if err := os.Remove(filepath.Join(dir, ".yofut.trust.json")); err != nil {
		t.Fatal(err)
	}
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "plain", "--root", dir)
	if !strings.Contains(res.Stdout+res.Stderr, "最佳候选 1.26.11") || !strings.Contains(res.Stdout+res.Stderr, "未批准") {
		t.Fatalf("未批准场景应展示最佳候选与未批准状态:\n%s\n%s", res.Stdout, res.Stderr)
	}
	if strings.Contains(res.Stdout+res.Stderr, "toolchain@v0.0.1-go1.26.10") {
		t.Fatalf("未批准场景默认输出不应展开逐个候选绝对路径:\n%s\n%s", res.Stdout, res.Stderr)
	}
}

func TestY02TypeScriptCandidateReasons(t *testing.T) {
	node, err := execLookPathNode()
	if err != nil {
		t.Skip("本机无 node 运行时")
	}
	_ = node
	nodeDir := filepath.Dir(node)
	oldTSDir := t.TempDir()
	oldTSBin := buildFakeTool(t, "tsc", "package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"Version 5.9.2\") }\n")
	copyFile(t, oldTSBin, filepath.Join(oldTSDir, filepath.Base(oldTSBin)))
	envNode := envWithoutPath(nodeDir + string(os.PathListSeparator) + oldTSDir)

	// 1) 未批准本地 TS 7：按目标报告未批准候选，不执行。
	dirA := t.TempDir()
	writeFile(t, dirA, "package.json", `{"name":"a","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, dirA, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dirA, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"a\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	markerA := filepath.Join(t.TempDir(), "a-ran")
	writeFakeLocalTS(t, dirA, "7.0.2", "", markerA)
	res := runYofutEnv(t, dirA, envNode, "check", "--mode", "native", "--format", "json", "--root", dirA)
	rep := parseM61(t, res.Stdout)
	tsA := findResolution61(rep, "typescript")
	if tsA.Status != "unapproved_candidate" || !strings.Contains(tsA.Reason, "未批准") {
		t.Fatalf("应报告未批准本地 TS 候选: %+v", tsA)
	}
	if _, err := os.Stat(markerA); err == nil {
		t.Fatal("未批准本地 TS 不得执行")
	}
	// 2) 伪入口（shell 包装器）应给出具体原因，不执行。
	dirB := t.TempDir()
	writeFile(t, dirB, "package.json", `{"name":"b","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, dirB, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dirB, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"b\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	writeFile(t, dirB, "node_modules/typescript/package.json", `{"name":"typescript","version":"7.0.2","bin":{"tsc":"./bin/tsc.cmd"}}`)
	markerB := filepath.Join(t.TempDir(), "b-ran")
	writeFile(t, dirB, "node_modules/typescript/bin/tsc.cmd", "@echo off\necho ran>"+markerB+"\n")
	res = runYofutEnv(t, dirB, envNode, "check", "--mode", "native", "--format", "json", "--root", dirB)
	rep = parseM61(t, res.Stdout)
	tsB := findResolution61(rep, "typescript")
	if !strings.Contains(tsB.Reason, "包装器") && !strings.Contains(tsB.Reason, "bin") {
		t.Fatalf("伪入口应给出具体拒绝原因: %+v", tsB)
	}
	if _, err := os.Stat(markerB); err == nil {
		t.Fatal("包装器不得被启动")
	}
	// 3) 本地 TS 5.8 与项目约束 6.x 不符：版本不符原因，不能悄悄改用 PATH。
	dirC := t.TempDir()
	writeFile(t, dirC, "package.json", `{"name":"c","devDependencies":{"typescript":"^6.0.0"}}`)
	writeFile(t, dirC, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dirC, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"c\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	writeFakeLocalTS(t, dirC, "5.8.3", "bad.ts(1,1): error TS2322: x", "")
	res = runYofutEnv(t, dirC, envNode, "check", "--mode", "native", "--format", "json", "--root", dirC)
	rep = parseM61(t, res.Stdout)
	tsC := findResolution61(rep, "typescript")
	if tsC.Selected != "" {
		t.Fatalf("约束不符时不得选择本地 TS: %+v", tsC)
	}
	if !strings.Contains(tsC.Reason, "不兼容") && !strings.Contains(tsC.Reason, "TypeScript") {
		t.Fatalf("应报告版本约束原因: %+v", tsC)
	}
	// 4) 缺少 node 运行时：已批准本地 TS 但 PATH 无 node，报告 runtime_missing。
	dirD := t.TempDir()
	writeFile(t, dirD, "package.json", `{"name":"d","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, dirD, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dirD, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"d\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	entryD := writeFakeLocalTS(t, dirD, "7.0.2", "", "")
	approveTool(t, dirD, "typescript", entryD)
	emptyPath := t.TempDir()
	res = runYofutEnv(t, dirD, envWithoutPath(emptyPath), "check", "--mode", "native", "--format", "json", "--root", dirD)
	rep = parseM61(t, res.Stdout)
	tsD := findResolution61(rep, "typescript")
	if tsD.Status != "runtime_missing" || !strings.Contains(tsD.Reason, "node") {
		t.Fatalf("缺少运行时应有具体原因 runtime_missing: %+v", tsD)
	}
	// 5) pnpm 链接布局：真实路径在 workspace 内可发现（未批准仅候选）。
	dirE := t.TempDir()
	writeFile(t, dirE, "package.json", `{"name":"e","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, dirE, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dirE, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"e\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	pkgReal := filepath.Join(dirE, "node_modules", ".pnpm", "typescript@7.0.2", "node_modules", "typescript")
	writeFile(t, pkgReal, "package.json", `{"name":"typescript","version":"7.0.2","bin":{"tsc":"./bin/tsc"}}`)
	writeFile(t, pkgReal, "bin/tsc", "#!/usr/bin/env node\nconsole.log('Version 7.0.2')\n")
	if err := os.Symlink(pkgReal, filepath.Join(dirE, "node_modules", "typescript")); err != nil {
		t.Skipf("本环境无法创建符号链接: %v", err)
	}
	res = runYofutEnv(t, dirE, envNode, "check", "--mode", "native", "--format", "json", "--root", dirE)
	rep = parseM61(t, res.Stdout)
	tsE := findResolution61(rep, "typescript")
	if tsE.Status != "unapproved_candidate" {
		t.Fatalf("pnpm 真实链接应被发现为本地候选: %+v", tsE)
	}
	// 6) 子工程实际定位：根目录无 package.json/node_modules，web/ 下独立包应被识别。
	dirF := t.TempDir()
	writeFile(t, dirF, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"f\"\ninclude = [\"web/**/*.ts\"]\nexclude = []\n")
	writeFile(t, dirF, "web/package.json", `{"name":"web","devDependencies":{"typescript":"~7.0.2"}}`)
	writeFile(t, dirF, "web/app.ts", "export const n: number = 1;\n")
	writeFakeLocalTS(t, dirF+"/web", "7.0.2", "", "")
	res = runYofutEnv(t, dirF, envNode, "check", "--mode", "native", "--format", "json", "--root", dirF)
	rep = parseM61(t, res.Stdout)
	tsF := findResolution61(rep, "typescript")
	if tsF.Status != "unapproved_candidate" || !strings.Contains(tsF.Reason, "子工程 web") || tsF.BestCandidate != "7.0.2" {
		t.Fatalf("应定位并报告子工程 web 的 TypeScript 7.0.2 未批准候选: %+v", tsF)
	}
}

func TestY03TerminalModesAndOneRootCauseEvent(t *testing.T) {
	dir := setupGoVersionProject(t, "1.26.9")
	emptyPath := t.TempDir()
	env := goCheckEnv(emptyPath, t.TempDir())
	// JSON：stdout 单个 JSON，无 ANSI/进度；能力事件不在 stdout。
	res := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if strings.Contains(res.Stdout, "\x1b[") || rep.Mode != "check" {
		t.Fatalf("JSON 模式应纯净且无 ANSI: %q", res.Stdout[:minIntTest(len(res.Stdout), 120)])
	}
	// none：stderr 空。
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "none", "--root", dir)
	if strings.TrimSpace(res.Stderr) != "" {
		t.Fatalf("--progress none 时 stderr 应为空: %q", res.Stderr)
	}
	// plain：一项能力一条根因事件。
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "plain", "--root", dir)
	if strings.Count(res.Stderr, "go:") > 1 {
		t.Fatalf("同一能力不得重复输出根因事件:\n%s", res.Stderr)
	}
	// quiet：仅错误/故障。
	resQ := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "plain", "--quiet", "--root", dir)
	if strings.Contains(resQ.Stderr, "engine") || strings.Contains(resQ.Stderr, "target") {
		t.Fatalf("quiet 不应输出常规进度:\n%s", resQ.Stderr)
	}
	// tty：非 TTY 环境回退 plain，保证同等事件语义。
	resT := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "tty", "--root", dir)
	if strings.Count(resT.Stderr, "go:") > 1 {
		t.Fatalf("tty 模式同一能力应只输出一次:\n%s", resT.Stderr)
	}
	// verbose：附拒绝明细，仍不重复根因事件。
	resV := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "text", "--progress", "plain", "--verbose", "--root", dir)
	if strings.Count(resV.Stderr, "go:") > 1 {
		t.Fatalf("verbose 仍不得重复能力根因事件:\n%s", resV.Stderr)
	}
}

func TestY04MissingEvidenceSummaryAndNoProgressStorm(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "src/a.c", "int x;\n")
	var ruleIDs []string
	var profileRules []string
	for i := 0; i < 22; i++ {
		id := fmt.Sprintf("EX-EVD-%03d", i+1)
		ruleIDs = append(ruleIDs, id)
		ruleText := `schema = 1
id = "` + id + `"
title = "证据缺失合成规则"
languages = ["c"]
severity = "error"
status = "implemented"
scope = "production"
engine = "c.ast"
check = "local.evd.rule` + fmt.Sprintf("%02d", i) + `"
reason = "合成证据缺失"
remedy = "提供批准生产证据"
boundary = "仅合成样例"
positive = "fixtures/` + id + `/hit"
negative = "fixtures/` + id + `/pass"

[params]
evaluator = "facts-v1"
cases = ["offline"]
assertions_json = '''[{"case":"offline","field":"expected","op":"same","value":"fired"}]'''
`
		writeFile(t, dir, ".yofut/rules/demo/"+id+".toml", ruleText)
		writeFile(t, dir, ".yofut/fixtures/"+id+"/hit/facts.json", `{"records":[{"case":"offline","expected":1,"fired":0}]}`)
		writeFile(t, dir, ".yofut/fixtures/"+id+"/pass/facts.json", `{"records":[{"case":"offline","expected":1,"fired":1}]}`)
		plan := `{"schema":1,"rule":"` + id + `","include":["src/**"],"steps":[{"op":"evidence.bound","cases":["offline"],"args":{"requirement":"离线记录"},"outputs":{"offline":["expected","fired"]}}]}`
		writeFile(t, dir, ".yofut/plans/"+id+".json", plan)
		profileRules = append(profileRules, fmt.Sprintf("%q", id))
	}
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"demo/evidence\"]\n\n[project]\nname = \"evd\"\ninclude = [\"src/**\"]\nexclude = []\n\n[policy]\ndirectories = [\".yofut\"]\n")
	writeFile(t, dir, ".yofut/profiles/demo/evidence.toml", "schema = 1\nname = \"demo/evidence\"\nextends = []\nrules = ["+strings.Join(profileRules, ", ")+"]\nrelease = false\n")
	resDefault := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if resDefault.Exit != 0 {
		t.Fatalf("default static deferred exit=%d\n%s", resDefault.Exit, resDefault.Stdout)
	}
	defRep := parseM61(t, resDefault.Stdout)
	deferred := 0
	for _, c := range defRep.Coverage {
		if c.State == "deferred" {
			deferred++
		}
	}
	if deferred != 22 || len(defRep.Failures) != 0 {
		t.Fatalf("default static should defer 22 rules without failures: deferred=%d failures=%+v", deferred, defRep.Failures)
	}
	writeFile(t, dir, ".yofut/profiles/demo/evidence.toml", "schema = 1\nname = \"demo/evidence\"\nextends = []\nrules = ["+strings.Join(profileRules, ", ")+"]\nrelease = true\n")
	refreshLock(t, dir)
	// JSON：22 条独立规则状态，故障码统一 evidence_missing。
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	partials := 0
	for _, c := range rep.Coverage {
		if c.State == "partial" && strings.Contains(c.Reason, "evidence_missing") {
			partials++
		}
	}
	if partials != 22 {
		t.Fatalf("应保留 22 条独立规则 partial 状态，实际 %d: %+v", partials, rep.Coverage)
	}
	if len(rep.Failures) != 22 {
		t.Fatalf("机器报告应保留 22 条独立规则状态: %d", len(rep.Failures))
	}
	for _, f := range rep.Failures {
		if f.ReasonCode != "evidence_missing" {
			t.Fatalf("缺文件故障码应为 evidence_missing: %+v", f)
		}
	}
	// 文本 plain：facts 进度只出现一次，缺失证据合并为一组摘要。
	res = runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "text", "--progress", "plain", "--root", dir)
	if strings.Count(res.Stderr, "[facts.v1]") > 2 {
		t.Fatalf("facts 进度不应逐规则输出风暴:\n%s", res.Stderr)
	}
	if strings.Count(res.Stderr, "evidence_missing") > 1 {
		t.Fatalf("同一原因码的失败进度应合并为一条:\n%s", res.Stderr)
	}
	if !strings.Contains(res.Stdout, "22 条规则缺失证据") {
		t.Fatalf("最终文本应将缺失证据汇总为一组:\n%s", res.Stdout)
	}
	if strings.Count(res.Stdout, "facts.v1/plan") != 1 {
		t.Fatalf("默认文本执行证据应将 facts 计划按组聚合一次:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "22 规则") {
		t.Fatalf("执行证据分组应体现规则数量:\n%s", res.Stdout)
	}
}

func TestY05EvidenceCodesAndTrustedPartialEvaluation(t *testing.T) {
	rule := ruleTOMLWithCases("error", `["a","b"]`, `[
 {"case":"a","field":"v","op":"eq","value":0},
 {"case":"b","field":"v","op":"eq","value":0}
]`)
	plan := `{"schema":1,"rule":"EX-PLAN-001","include":["src/**"],"steps":[{"op":"evidence.bound","cases":["a","b"],"args":{"requirement":"离线记录"},"outputs":{"a":["v"],"b":["v"]}}]}`
	dir := setupCustomPlan(t, rule, plan, map[string]string{"src/a.c": "int x;\n"}, []string{"src/**"})
	rulePath := filepath.Join(dir, ".yofut", "rules", "demo", "EX-PLAN-001.toml")
	ruleData, _ := os.ReadFile(rulePath)
	ruleDigest := sha256Hex(ruleData)
	srcDigest, err := facts.SourceDigest(dir, []string{"src/a.c"})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, ".yofut/evidence/artifacts/art.txt", "artifact\n")
	artData, _ := os.ReadFile(filepath.Join(dir, ".yofut", "evidence", "artifacts", "art.txt"))
	collectorDigest := sha256Hex([]byte("collector-v1"))
	approve := runYofut(t, dir, nil, "trust", "approve-collector", "collector-a", collectorDigest, "--root", dir)
	if approve.Exit != 0 {
		t.Fatalf("批准采集器失败: %d %s", approve.Exit, approve.Stdout)
	}
	writeEvidence := func(records string, mutate func(map[string]any)) {
		t.Helper()
		m := map[string]any{
			"schema": 1, "rule": "EX-PLAN-001", "ruleDigest": ruleDigest,
			"collector": "collector-a", "collectorDigest": collectorDigest,
			"project": "plan-demo", "target": "plan-demo", "sourceDigest": srcDigest,
			"tool": "collector-tool", "toolDigest": sha256Hex([]byte("tool-v1")),
			"scenarios": []string{"a", "b"},
			"artifact":  map[string]any{"path": ".yofut/evidence/artifacts/art.txt", "digest": sha256Hex(artData)},
			"facts":     json.RawMessage(records),
		}
		if mutate != nil {
			mutate(m)
		}
		data, _ := json.MarshalIndent(m, "", "  ")
		writeFile(t, dir, ".yofut/evidence/EX-PLAN-001.json", string(data))
	}
	enableReleaseProfile(t, dir)
	expectCode := func(name, wantCode string, expectExit int) m61Report {
		t.Helper()
		refreshLock(t, dir)
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != expectExit {
			t.Fatalf("%s 退出码期望 %d，实际 %d:\n%s", name, expectExit, res.Exit, res.Stdout)
		}
		rep := parseM61(t, res.Stdout)
		if wantCode != "" {
			found := false
			for _, f := range rep.Failures {
				if f.ReasonCode == wantCode || strings.Contains(f.Message, wantCode) {
					found = true
				}
			}
			for _, c := range rep.Coverage {
				if strings.Contains(c.Reason, wantCode) {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s 应包含原因码 %s: failures=%+v coverage=%+v", name, wantCode, rep.Failures, rep.Coverage)
			}
		}
		return rep
	}
	resDefault := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
	if resDefault.Exit != 0 {
		t.Fatalf("default static deferred exit=%d\n%s", resDefault.Exit, resDefault.Stdout)
	}
	// 缺文件 -> evidence_missing；对空输入不求值，无命中。
	if err := os.RemoveAll(filepath.Join(dir, ".yofut", "evidence")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, ".yofut/evidence/artifacts/art.txt", "artifact\n")
	expectCode("缺文件", "evidence_missing", 2)
	// 损坏 JSON -> evidence_corrupt。
	writeFile(t, dir, ".yofut/evidence/EX-PLAN-001.json", "{broken")
	expectCode("损坏", "evidence_corrupt", 2)
	// 未批准采集器 -> collector_unapproved。
	// 未批准采集器摘要。
	writeEvidence(`{"records":[{"case":"a","v":0},{"case":"b","v":0}]}`, func(m map[string]any) { m["collectorDigest"] = sha256Hex([]byte("other")) })
	expectCode("未批准采集器", "collector_unapproved", 2)
	// 摘要漂移（源码变化）-> evidence_expired。
	writeEvidence(`{"records":[{"case":"a","v":0},{"case":"b","v":0}]}`, func(m map[string]any) { m["sourceDigest"] = sha256Hex([]byte("old-src")) })
	expectCode("摘要漂移", "evidence_expired", 2)
	// 缺场景：保留其他场景可信命中。
	writeEvidence(`{"records":[{"case":"a","v":1}]}`, func(m map[string]any) { m["scenarios"] = []string{"a", "b"} })
	rep := expectCode("缺场景", "evidence_missing", 2)
	kept := false
	for _, d := range rep.Diagnostics {
		if strings.Contains(d.Symbol, "a:v#") {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("缺场景时应保留可信场景命中: %+v", rep.Diagnostics)
	}
	// 合法部分命中：a 命中、b 通过 -> 完整 findings 退出 1。
	tdig := approveFixtureTool(t, dir)
	writeStrongEvidence(t, dir, strongEvidenceOptions{
		RuleID: "EX-PLAN-001", Collector: "collector-a", CollectorDigest: collectorDigest, Tool: "fixture-tool", ToolDigest: tdig,
		Project: "plan-demo", Target: "plan-demo", Scenarios: []string{"a", "b"},
		Records: []map[string]any{{"case": "a", "v": int64(1)}, {"case": "b", "v": int64(0)}},
	})
	rep = expectCode("合法部分命中", "", 1)
	if len(rep.Diagnostics) == 0 || !strings.Contains(rep.Diagnostics[0].Symbol, "a:v#") {
		t.Fatalf("合法命中应保留: %+v", rep.Diagnostics)
	}
}

func execLookPathNode() (string, error) {
	return exec.LookPath("node")
}

func minIntTest(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = sha256.Sum256
var _ = hex.EncodeToString
var _ = runtime.GOOS
var _ = filepath.Join
