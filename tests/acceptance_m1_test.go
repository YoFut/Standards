// 本文件实现 M1 验收 A04 至 A08 以及类型解析覆盖和命令行为测试。
package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestA04InitIdempotentAndRefuseOverwrite 验证 init 幂等、拒绝覆盖且不改业务文件。
func TestA04InitIdempotentAndRefuseOverwrite(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
	modBefore, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	srcBefore, _ := os.ReadFile(filepath.Join(dir, "service.go"))

	res := runYofut(t, dir, nil, "init", "--preset", "starter-go", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("首次 init 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	cfg1, err := os.ReadFile(filepath.Join(dir, ".yofut.toml"))
	if err != nil {
		t.Fatal(err)
	}
	lock1, err := os.ReadFile(filepath.Join(dir, ".yofut.lock"))
	if err != nil {
		t.Fatal(err)
	}
	mustContains(t, "配置内容", string(cfg1), `extends = ["starter-go"]`)
	if strings.Contains(string(lock1), dir) {
		t.Fatal("锁文件不得包含绝对路径")
	}
	if strings.Contains(string(lock1), "timestamp") || strings.Contains(string(lock1), "generatedAt") {
		t.Fatal("锁文件不得包含时间戳字段")
	}
	var lockObj map[string]any
	if err := json.Unmarshal(lock1, &lockObj); err != nil {
		t.Fatalf("锁文件应为合法 JSON: %v", err)
	}

	res = runYofut(t, dir, nil, "init", "--preset", "starter-go", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("相同输入两次 init 应幂等成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	cfg2, _ := os.ReadFile(filepath.Join(dir, ".yofut.toml"))
	lock2, _ := os.ReadFile(filepath.Join(dir, ".yofut.lock"))
	if string(cfg1) != string(cfg2) || string(lock1) != string(lock2) {
		t.Fatal("重复 init 不应改变配置或锁文件")
	}

	modifiedCfg := string(cfg1) + "\n# 用户修改\n"
	if err := os.WriteFile(filepath.Join(dir, ".yofut.toml"), []byte(modifiedCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "init", "--preset", "starter-go", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("配置不同时 init 应拒绝覆盖并返回 2，实际 %d", res.Exit)
	}
	mustContains(t, "拒绝覆盖消息", res.Stdout+res.Stderr, "拒绝覆盖")
	cfgAfter, _ := os.ReadFile(filepath.Join(dir, ".yofut.toml"))
	if string(cfgAfter) != modifiedCfg {
		t.Fatal("拒绝覆盖时不得改写已有配置")
	}
	modAfter, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	srcAfter, _ := os.ReadFile(filepath.Join(dir, "service.go"))
	if string(modBefore) != string(modAfter) || string(srcBefore) != string(srcAfter) {
		t.Fatal("init 不得修改业务 go.mod 或源码")
	}
}

// TestA05Go009AliasAndShadow 验证 fmt 调用、导入别名与局部同名函数的类型解析。
func TestA05Go009AliasAndShadow(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "direct.go", "package service\n\nimport \"fmt\"\n\nfunc Direct() {\n\tfmt.Println(\"x\")\n}\n")
	writeFile(t, dir, "alias.go", "package service\n\nimport out \"fmt\"\n\nfunc Aliased() {\n\tout.Printf(\"x\\n\")\n}\n")
	writeFile(t, dir, "shadow.go", "package service\n\nfunc Println(s string) {}\n\nfunc Shadow() {\n\tPrintln(\"x\")\n}\n")
	initStarter(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("仅警告应返回 0，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	if rep.ExitCode != 0 {
		t.Fatalf("报告 exitCode 应为 0，实际 %d", rep.ExitCode)
	}
	var got []jsonDiagnostic
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-GO-009" {
			got = append(got, jsonDiagnostic{Path: d.Path, Symbol: d.Symbol, Line: d.Line, Column: d.Column})
		}
	}
	if len(got) != 2 {
		t.Fatalf("YF-GO-009 诊断数应为 2，实际 %d: %+v", len(got), got)
	}
	seen := map[string]string{}
	for _, d := range got {
		seen[d.Path] = d.Symbol
	}
	if seen["direct.go"] != "Direct" || seen["alias.go"] != "Aliased" {
		t.Fatalf("诊断路径或符号不符: %+v", seen)
	}
	if _, ok := seen["shadow.go"]; ok {
		t.Fatal("局部同名函数不应命中 YF-GO-009")
	}
	if rep.Summary.Warn != 2 || rep.Summary.Error != 0 {
		t.Fatalf("摘要应为 warn=2 error=0，实际 %+v", rep.Summary)
	}
	// 删除后重新检查并再次确认零诊断，验证工具不缓存旧结果。
	writeFile(t, dir, "direct.go", "package service\n\nfunc Direct() {}\n")
	writeFile(t, dir, "alias.go", "package service\n\nfunc Aliased() {}\n")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("清零警告后应返回 0，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("清零后应零诊断，实际 %+v", rep.Diagnostics)
	}
}

// jsonDiagnostic 用于测试内比较位置与符号。
type jsonDiagnostic struct {
	Path   string
	Symbol string
	Line   int
	Column int
}

// TestA06Go001ScopeExclusions 验证 panic/os.Exit 命中、测试与 main.main 排除、main 包业务不豁免。
func TestA06Go001ScopeExclusions(t *testing.T) {
	t.Run("服务包与测试函数", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", `package service

import o "os"

func PanicFn() {
	panic("样例")
}

func ExitAlias() {
	o.Exit(1)
}
`)
		writeFile(t, dir, "service_test.go", `package service

import "testing"

func TestAssert(t *testing.T) {
	panic("测试断言允许")
}
`)
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 1 {
			t.Fatalf("违反 error 规则应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		var hits []string
		for _, d := range rep.Diagnostics {
			if d.ID == "YF-GO-001" {
				hits = append(hits, d.Path+":"+d.Symbol)
			}
			if strings.Contains(d.Path, "_test.go") {
				t.Fatalf("测试文件不应产生诊断: %+v", d)
			}
		}
		if len(hits) != 2 {
			t.Fatalf("YF-GO-001 诊断数应为 2，实际 %d: %v", len(hits), hits)
		}
		mustContains(t, "符号列表", strings.Join(hits, ","), "service.go:PanicFn")
		mustContains(t, "符号列表", strings.Join(hits, ","), "service.go:ExitAlias")
		if rep.Summary.Error != 2 || rep.Summary.Warn != 0 {
			t.Fatalf("摘要应为 error=2 warn=0，实际 %+v", rep.Summary)
		}
	})

	t.Run("main入口豁免与业务函数不豁免", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "main.go", `package main

import o "os"

func main() {
	panic("启动入口")
}

func Business() {
	o.Exit(1)
}
`)
		writeFile(t, dir, "main_test.go", `package main

import "testing"

func TestMainPanic(t *testing.T) {
	panic("测试断言允许")
}
`)
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 1 {
			t.Fatalf("main 包业务函数 panic 应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		var hits []string
		for _, d := range rep.Diagnostics {
			if d.ID == "YF-GO-001" {
				hits = append(hits, d.Path+":"+d.Symbol)
			}
		}
		if len(hits) != 1 || hits[0] != "main.go:Business" {
			t.Fatalf("期望仅 main.go:Business 命中，实际 %v", hits)
		}
	})
}

// TestFirstRoundExperiment 复现验收文档中的 Report/Stop 最小实验与删除后的两条路径。
func TestFirstRoundExperiment(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", `package service

import out "fmt"

func Report() { out.Println("样例") }
func Stop()   { panic("样例") }
`)
	initStarter(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("期望退出 1，实际 %d", res.Exit)
	}
	rep := decodeReport(t, res.Stdout)
	if rep.Summary.Warn != 1 || rep.Summary.Error != 1 {
		t.Fatalf("期望 warn=1 error=1，实际 %+v", rep.Summary)
	}
	writeFile(t, dir, "service.go", `package service

import out "fmt"

func Report() { out.Println("样例") }
`)
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("删除 Stop 后期望退出 0，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	if rep.Summary.Warn != 1 || rep.Summary.Error != 0 {
		t.Fatalf("删除 Stop 后期望 warn=1 error=0，实际 %+v", rep.Summary)
	}
	writeFile(t, dir, "service.go", `package service

func Report() {}
`)
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("移除 Report 后期望退出 0，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("移除 Report 后期望零诊断，实际 %+v", rep.Diagnostics)
	}
}

// TestGoTypeResolutionCoverage 覆盖点导入、函数变量直接别名、测试包、启动入口与局部类型同名。
func TestGoTypeResolutionCoverage(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service/alias.go", "package service\n\nimport out \"fmt\"\n\nfunc Alias() {\n\tout.Printf(\"x\\n\")\n}\n")
	writeFile(t, dir, "service/varalias.go", "package service\n\nimport \"fmt\"\n\nfunc VarAlias() {\n\tp := fmt.Println\n\tp(\"x\")\n}\n")
	writeFile(t, dir, "service/shadow.go", "package service\n\nfunc Println(s string) {}\n\nfunc Shadow() {\n\tPrintln(\"x\")\n}\n")
	writeFile(t, dir, "service/localfmt.go", "package service\n\ntype fakeFmt struct{ Println func(string) }\n\nfunc LocalField() {\n\tfmt := fakeFmt{Println: func(string) {}}\n\tfmt.Println(\"x\")\n}\n")
	writeFile(t, dir, "service/pkgvar.go", `package service

import "fmt"

var pkgPrint = fmt.Println

func PkgVarAlias() {
	pkgPrint("x")
}
`)
	writeFile(t, dir, "service/service_test.go", "package service\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\nfunc TestAssert(t *testing.T) {\n\tfmt.Println(\"test\")\n}\n")
	writeFile(t, dir, "dotpkg/dot.go", "package dotpkg\n\nimport . \"fmt\"\n\nfunc Dot() {\n\tPrintln(\"x\")\n}\n")
	writeFile(t, dir, "mainpkg/main.go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"启动入口\")\n}\n\nfunc Business() {\n\tfmt.Println(\"业务\")\n}\n")
	initStarter(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("期望仅警告退出 0，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	got := map[string]int{}
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-GO-009" {
			got[d.Path+":"+d.Symbol]++
		}
	}
	want := []string{"service/alias.go:Alias", "service/varalias.go:VarAlias", "service/pkgvar.go:PkgVarAlias", "dotpkg/dot.go:Dot", "mainpkg/main.go:Business"}
	if len(got) != len(want) {
		t.Fatalf("期望 %d 条诊断，实际 %v", len(want), got)
	}
	for _, w := range want {
		if got[w] != 1 {
			t.Fatalf("缺少诊断 %s，实际 %v", w, got)
		}
	}
}

// TestA07ToolAndLoadFailures 验证无源码、损坏包、工具缺失、输出损坏与故障违规并存。
func TestA07ToolAndLoadFailures(t *testing.T) {
	t.Run("无源码", func(t *testing.T) {
		dir := newGoModule(t)
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("无源码应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		if len(rep.Failures) == 0 || rep.Summary.Failures == 0 {
			t.Fatalf("无源码应包含故障信息: %+v", rep)
		}
		mustContains(t, "无源码故障", failureText(rep), "无匹配源码")
		for _, c := range rep.Coverage {
			if c.State == "passed" {
				t.Fatalf("无源码不得虚假标记 passed: %+v", c)
			}
		}
	})

	t.Run("损坏Go包", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "broken.go", "package service\n\nfunc Broken( {\n")
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("损坏 Go 包应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		if len(rep.Failures) == 0 {
			t.Fatal("损坏 Go 包应包含故障信息")
		}
		mustContains(t, "损坏包故障", failureText(rep), "Go 包")
		for _, c := range rep.Coverage {
			if c.State == "passed" {
				t.Fatalf("损坏包不得虚假标记 passed: %+v", c)
			}
		}
	})

	t.Run("工具缺失", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() {}\n")
		initStarter(t, dir)
		emptyPath := t.TempDir()
		env := envWithoutPath(emptyPath)
		res := runYofut(t, dir, env, "check", "--mode", "native", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("工具缺失应返回 2，实际 %d\nstdout=%s\nstderr=%s", res.Exit, res.Stdout, res.Stderr)
		}
		rep := decodeReport(t, res.Stdout)
		if len(rep.Failures) == 0 {
			t.Fatal("工具缺失应包含故障信息")
		}
		mustContains(t, "工具缺失故障", failureText(rep), "go 工具")
	})

	t.Run("输出损坏", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() {}\n")
		initStarter(t, dir)
		fakeDir := buildFakeGo(t)
		env := envWithoutPath(fakeDir)
		res := runYofut(t, dir, env, "check", "--mode", "native", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("工具输出损坏应返回 2，实际 %d\nstdout=%s\nstderr=%s", res.Exit, res.Stdout, res.Stderr)
		}
		rep := decodeReport(t, res.Stdout)
		if len(rep.Failures) == 0 {
			t.Fatal("输出损坏应包含故障信息")
		}
		mustContains(t, "输出损坏故障", failureText(rep), "输出损坏")
	})

	t.Run("故障与违规并存", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nimport \"fmt\"\n\nfunc Report() { fmt.Println(\"x\") }\n")
		writeFile(t, dir, "broken/broken.go", "package broken\n\nfunc Broken( {\n")
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("故障与违规并存应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		if len(rep.Failures) == 0 {
			t.Fatal("应保留故障信息")
		}
		foundWarn := false
		for _, d := range rep.Diagnostics {
			if d.ID == "YF-GO-009" && d.Path == "service.go" && d.Symbol == "Report" {
				foundWarn = true
			}
		}
		if !foundWarn {
			t.Fatalf("故障并存时应保留违规诊断，实际 %+v", rep.Diagnostics)
		}
		if rep.ExitCode != 2 || rep.Summary.Failures == 0 {
			t.Fatalf("报告应保留退出码 2 与故障计数: %+v", rep.Summary)
		}
	})
}

// failureText 拼接全部故障消息用于断言。
func failureText(rep jsonReport) string {
	var parts []string
	for _, f := range rep.Failures {
		parts = append(parts, f.Kind+":"+f.Message)
	}
	return strings.Join(parts, "\n")
}

// buildFakeGo 编译一个输出损坏 go 版本信息的伪 go 工具。
func buildFakeGo(t *testing.T) string {
	t.Helper()
	srcDir := t.TempDir()
	writeFile(t, srcDir, "go.mod", "module fakego\n\ngo 1.22\n")
	writeFile(t, srcDir, "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"这不是有效的 go 工具输出 <<<\")\n}\n")
	fakeDir := t.TempDir()
	name := "go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	outPath := filepath.Join(fakeDir, name)
	cmd := exec.Command("go", "build", "-o", outPath, ".")
	cmd.Dir = srcDir
	cmd.Env = setEnv(os.Environ(), "GOTOOLCHAIN", "local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建伪 go 失败: %v\n%s", err, out)
	}
	return fakeDir
}

// TestA08ReleaseAndLockAndLinks 验证发布拒绝、完整预设强制项、配置降级、锁漂移与越界链接。
func TestA08ReleaseAndLockAndLinks(t *testing.T) {
	t.Run("starter发布拒绝与普通检查", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
		initStarter(t, dir)
		res := runYofut(t, dir, nil, "check", "--release", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("starter release 应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		if rep.ReleaseEligible {
			t.Fatal("starter release 不得标记 releaseEligible")
		}
		mustContains(t, "发布拒绝消息", failureText(rep), "release=false")

		res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("普通 starter 检查应返回 0，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep = decodeReport(t, res.Stdout)
		if rep.ReleaseEligible {
			t.Fatal("普通 starter 检查必须标记无发布资格")
		}
		mustContains(t, "非发布说明", rep.Notice, "非发布用途")
		mustContains(t, "非发布说明", rep.Notice, "starter-go")
	})

	t.Run("完整预设与合成未实现强制项", func(t *testing.T) {
		// 公共 backend-go 预设现已全部实现，应能正常执行。
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", `package service

func Serve() error { return nil }
`)
		res := runYofut(t, dir, nil, "init", "--preset", "backend-go", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("init backend-go 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
		}
		res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("已实现的 backend-go 检查应成功，实际 %d stdout=%s", res.Exit, res.Stdout)
		}
		// 未实现强制项改用可控合成本地规则验证，不依赖公共预设保持未实现。
		synth := newGoModule(t)
		writeSyntheticLocalProject(t, synth, "error", "MARK_A08")
		writeFile(t, synth, ".yofut/rules/api/EX-API-002.toml", localRuleTOML("EX-API-002", "error", "local.missing-capability", "缺失能力", "合成", "合成", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
		writeFile(t, synth, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001", "EX-API-002"]
release = false
`)
		updateLockOK(t, synth)
		res = runYofut(t, synth, nil, "check", "--ci", "--frozen", "--format", "json", "--root", synth)
		if res.Exit != 2 {
			t.Fatalf("含合成未实现强制项应返回 2，实际 %d stdout=%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		hasUnsupported := false
		for _, c := range rep.Coverage {
			if c.State == "unsupported" {
				hasUnsupported = true
			}
			if c.ID == "EX-API-002" && c.State == "passed" {
				t.Fatal("未实现的强制项不得报告通过")
			}
		}
		if !hasUnsupported {
			t.Fatal("应包含 unsupported 覆盖状态")
		}
		mustContains(t, "强制项消息", failureText(rep), "未登记可信执行器")
	})

	t.Run("配置降级拒绝", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
		initStarter(t, dir)
		cfgPath := filepath.Join(dir, ".yofut.toml")
		cfg, _ := os.ReadFile(cfgPath)
		if err := os.WriteFile(cfgPath, []byte(string(cfg)+"\n[rules]\n\"YF-GO-001\" = \"warn\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("配置降级应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		mustContains(t, "降级消息", failureText(rep), "降级")
	})

	t.Run("锁漂移", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
		initStarter(t, dir)
		cfgPath := filepath.Join(dir, ".yofut.toml")
		cfg, _ := os.ReadFile(cfgPath)
		changed := strings.Replace(string(cfg), `exclude = ["vendor/**"]`, `exclude = ["vendor/**", "dist/**"]`, 1)
		if changed == string(cfg) {
			t.Fatal("未找到可修改的 exclude 配置")
		}
		if err := os.WriteFile(cfgPath, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		lockPath := filepath.Join(dir, ".yofut.lock")
		lockBefore, _ := os.ReadFile(lockPath)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("锁漂移应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		mustContains(t, "锁漂移消息", failureText(rep), "漂移")
		lockAfter, _ := os.ReadFile(lockPath)
		if string(lockBefore) != string(lockAfter) {
			t.Fatal("check 不得写回锁文件")
		}
		res = runYofut(t, dir, nil, "verify", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("verify 应检出锁漂移并返回 2，实际 %d", res.Exit)
		}
		res = runYofut(t, dir, nil, "lock", "--update", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("lock --update 应成功，实际 %d\n%s%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "锁更新差异", res.Stdout, "配置摘要漂移")
		res = runYofut(t, dir, nil, "verify", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("更新锁后 verify 应成功，实际 %d\n%s%s", res.Exit, res.Stdout, res.Stderr)
		}
	})

	t.Run("越界链接", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
		initStarter(t, dir)
		outside := t.TempDir()
		outsideFile := writeFile(t, outside, "secret.txt", "outside")
		linkPath := filepath.Join(dir, "outside-link.go")
		if err := os.Symlink(outsideFile, linkPath); err != nil {
			t.Fatalf("创建越界符号链接失败: %v", err)
		}
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("越界链接应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
		}
		rep := decodeReport(t, res.Stdout)
		mustContains(t, "越界链接消息", failureText(rep), "指向项目外部")
	})
}

// TestCommandsM1 验证 doctor、verify、lint、rules、explain 与未实现命令的显式错误。
func TestCommandsM1(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
	initStarter(t, dir)

	res := runYofut(t, dir, nil, "doctor", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("doctor 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	mustContains(t, "doctor 输出", res.Stdout, "Go 工具")

	res = runYofut(t, dir, nil, "verify", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("verify 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}

	res = runYofut(t, dir, nil, "lint", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("lint 应成功: exit=%d stdout=%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	if rep.Mode != "lint" || rep.ReleaseEligible {
		t.Fatalf("lint 报告模式或发布资格错误: mode=%s release=%v", rep.Mode, rep.ReleaseEligible)
	}
	mustContains(t, "lint 说明", rep.Notice, "不具发布资格")

	res = runYofut(t, dir, nil, "rules", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("rules 应成功: exit=%d", res.Exit)
	}
	mustContains(t, "rules 预设来源", res.Stdout, "starter-go")
	mustContains(t, "rules 检查器", res.Stdout, "go.direct-print")

	res = runYofut(t, dir, nil, "explain", "YF-GO-001", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("explain 已实现规则应成功: exit=%d", res.Exit)
	}
	mustContains(t, "explain 命中示例", res.Stdout, "fixtures/YF-GO-001/hit")

	res = runYofut(t, dir, nil, "explain", "YF-BASE-001", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("explain 公共规则应成功: exit=%d", res.Exit)
	}
	mustContains(t, "explain 来源", res.Stdout, "来源: builtin")
	mustContains(t, "explain 示例", res.Stdout, "命中示例: fixtures/YF-BASE-001/hit")

	res = runYofut(t, dir, nil, "version", "--format", "json")
	if res.Exit != 0 {
		t.Fatalf("version 应成功: exit=%d", res.Exit)
	}
	var ver map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &ver); err != nil {
		t.Fatalf("version JSON 无效: %v", err)
	}
	if ver["rulesVersion"] != "0.1" {
		t.Fatalf("version rulesVersion 不符: %v", ver["rulesVersion"])
	}

	res = runYofut(t, dir, nil, "baseline", "create", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("baseline create 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	mustContains(t, "baseline create 输出", res.Stdout, "已生成")

	res = runYofut(t, dir, nil, "unknown-cmd", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("未知命令应返回 2，实际 %d", res.Exit)
	}
}

// TestImplementedRuleFixtures 验证已实现规则的正反夹具在临时模块中实际命中与通过。
func TestImplementedRuleFixtures(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		rule string
		hit  int
	}{
		{rule: "YF-GO-001", hit: 2},
		{rule: "YF-GO-009", hit: 1},
	}
	for _, tc := range cases {
		t.Run(tc.rule+"/hit", func(t *testing.T) {
			dir := newGoModule(t)
			copyTreeStripIgnore(t, filepath.Join(root, "fixtures", tc.rule, "hit"), dir)
			initStarter(t, dir)
			res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
			rep := decodeReport(t, res.Stdout)
			count := 0
			for _, d := range rep.Diagnostics {
				if d.ID == tc.rule {
					count++
				}
			}
			if count != tc.hit {
				t.Fatalf("命中夹具 %s 期望 %d 条诊断，实际 %d: %+v", tc.rule, tc.hit, count, rep.Diagnostics)
			}
		})
		t.Run(tc.rule+"/pass", func(t *testing.T) {
			dir := newGoModule(t)
			copyTreeStripIgnore(t, filepath.Join(root, "fixtures", tc.rule, "pass"), dir)
			initStarter(t, dir)
			res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
			if res.Exit != 0 {
				t.Fatalf("通过夹具应返回 0，实际 %d stdout=%s", res.Exit, res.Stdout)
			}
			rep := decodeReport(t, res.Stdout)
			if len(rep.Diagnostics) != 0 {
				t.Fatalf("通过夹具 %s 不应产生诊断: %+v", tc.rule, rep.Diagnostics)
			}
		})
	}
}
