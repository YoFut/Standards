// 本文件实现 M6.1 X05–X09：分析模式、隔离执行、原生证据与 facts-v1。
package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// writeTSPackageLocal 在项目内写入 node_modules/typescript 包与自定义 node 脚本入口。
func writeTSPackageLocal(t *testing.T, root, version, scriptBody string) string {
	t.Helper()
	pkgDir := filepath.Join(root, "node_modules", "typescript")
	writeFile(t, pkgDir, "package.json", fmt.Sprintf(`{"name":"typescript","version":%q,"bin":{"tsc":"./bin/tsc"}}`, version))
	script := "#!/usr/bin/env node\nconst fs=require('fs');\nconst path=require('path');\n" + scriptBody
	writeFile(t, pkgDir, "bin/tsc", script)
	return filepath.Join(pkgDir, "bin", "tsc")
}

func nodeEnv(t *testing.T, extra ...string) (string, []string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机无 node 运行时，记录为环境阻塞")
	}
	env := envWithoutPath(filepath.Dir(node))
	for i := 0; i+1 < len(extra); i += 2 {
		env = setEnv(env, extra[i], extra[i+1])
	}
	return node, env
}

func typescriptProjectConfig() string {
	return "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"ts\"\ninclude = [\"**/*.ts\"]\nexclude = []\n"
}

// TestX05AnalysisModesAndDegradation 验证 basic 零子进程、auto 降级、native 必需失败与冻结锁漂移。
func TestX05AnalysisModesAndDegradation(t *testing.T) {
	// basic 零子进程：PATH 中的伪 go/tsc 若被执行会写 marker。
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.22\n")
	writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, dir, "tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, dir, "app.ts", "export const n: number = 1;\n")
	writeFile(t, dir, "package.json", `{"name":"app","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\",\"**/*.ts\"]\nexclude = []\n")
	marker := filepath.Join(t.TempDir(), "tool-ran")
	goBin := buildFakeTool(t, "go", fakeGoSource("1.22.2", marker))
	pathDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(pathDir, filepath.Base(goBin)), mustReadBytes(t, goBin), 0o755)
	tsMarker := marker + ".tsc"
	tsBin := buildFakeTool(t, "tsc", fmt.Sprintf(`package main
import "os"
func main(){ _ = os.WriteFile(%q, []byte("x"), 0644) }
`, tsMarker))
	_ = os.WriteFile(filepath.Join(pathDir, filepath.Base(tsBin)), mustReadBytes(t, tsBin), 0o755)
	env := goCheckEnv(pathDir, "")
	res := runYofutEnv(t, dir, env, "check", "--mode", "basic", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("basic 模式不得启动外部工具")
	}
	if _, err := os.Stat(tsMarker); err == nil {
		t.Fatal("basic 模式不得探测 TypeScript 工具")
	}
	for _, ex := range rep.Executions {
		if ex.ActualMode != "basic" {
			t.Fatalf("basic 执行证据实际模式应为 basic: %+v", ex)
		}
	}
	// auto 缺工具：保留基础结果并标降级。
	emptyPath := t.TempDir()
	res = runYofutEnv(t, dir, goCheckEnv(emptyPath, ""), "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("auto 缺可选工具应保留基础结果且不失败: exit=%d %s", res.Exit, res.Stdout)
	}
	degGo := false
	for _, d := range rep.Degraded {
		if d.Tool == "go" {
			degGo = true
		}
	}
	if !degGo {
		t.Fatalf("auto 缺 go 应记录降级: %+v", rep.Degraded)
	}
	hasOptional := false
	for _, c := range rep.Capabilities {
		if c.Tool == "go" && !c.Available && c.Optional {
			hasOptional = true
		}
	}
	if !hasOptional {
		t.Fatalf("auto 应列出缺失的可选增强: %+v", rep.Capabilities)
	}
	// native 缺必需能力失败。
	res = runYofutEnv(t, dir, goCheckEnv(emptyPath, ""), "check", "--mode", "native", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 || len(rep.Failures) == 0 {
		t.Fatalf("native 缺必需工具应失败: exit=%d failures=%+v", res.Exit, rep.Failures)
	}
	// 冻结锁漂移失败且不自动重写。
	lockDir := t.TempDir()
	writeFile(t, lockDir, "go.mod", "module example.com/lock\n\ngo 1.22\n")
	writeFile(t, lockDir, "service.go", "package p\nfunc F() error { return nil }\n")
	initStarter(t, lockDir)
	beforeLock := mustRead(t, filepath.Join(lockDir, ".yofut.lock"))
	cfg := mustRead(t, filepath.Join(lockDir, ".yofut.toml"))
	writeFile(t, lockDir, ".yofut.toml", cfg+"\n# drift\n")
	res = runYofutEnv(t, lockDir, nil, "check", "--mode", "basic", "--frozen", "--format", "json", "--root", lockDir)
	if res.Exit != 2 {
		t.Fatalf("冻结锁漂移应失败: %d %s", res.Exit, res.Stdout)
	}
	if mustRead(t, filepath.Join(lockDir, ".yofut.lock")) != beforeLock {
		t.Fatal("冻结检查不得自动重写锁")
	}
}

func mustReadBytes(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestX06TypeOnlyDiagnosticsAndFix 验证 Go/TS 仅类型分析发现的错误、真实位置、执行证据与修复。
func TestX06TypeOnlyDiagnosticsAndFix(t *testing.T) {
	// Go 类型错误（go/parser 无法发现）。
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, dir, "service.go", "package p\nfunc F() int {\n\tvar x int = \"bad\"\n\treturn x\n}\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	res := runYofut(t, dir, nil, "check", "--mode", "native", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("Go 类型错误应失败: %d %s", res.Exit, res.Stdout)
	}
	foundPos := false
	for _, f := range rep.Failures {
		if f.Kind == "compile" && f.Path == "service.go" && strings.Contains(f.Message, "service.go:3:") {
			foundPos = true
		}
	}
	if !foundPos {
		t.Fatalf("应输出带真实位置的编译诊断: %+v", rep.Failures)
	}
	foundExec := false
	for _, ex := range rep.Executions {
		if ex.Tool == "go" && ex.Operation == "typecheck" && ex.ActualMode == "native" {
			if ex.ParseStatus == "failed" && ex.FailureCode == "compile_error" {
				foundExec = true
			}
		}
	}
	if !foundExec {
		t.Fatalf("Go 执行证据应记录编译失败分类: %+v", rep.Executions)
	}
	// 修复版。
	writeFile(t, dir, "service.go", "package p\nfunc F() int {\n\tvar x int = 1\n\treturn x\n}\n")
	res = runYofut(t, dir, nil, "check", "--mode", "native", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("Go 修复版应通过: %d %s", res.Exit, res.Stdout)
	}
	okExec := false
	for _, ex := range rep.Executions {
		if ex.Tool == "go" && ex.Operation == "typecheck" && ex.ActualMode == "native" && ex.ParseStatus == "ok" {
			okExec = true
		}
	}
	if !okExec {
		t.Fatalf("Go 修复版应有成功执行证据: %+v", rep.Executions)
	}

	// TypeScript 仅类型错误与修复版（本地批准 TS7，冒号诊断格式）。
	node, env := nodeEnv(t)
	_ = node
	tsDir := t.TempDir()
	writeFile(t, tsDir, "tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true,"exactOptionalPropertyTypes":true}}`)
	writeFile(t, tsDir, "package.json", `{"name":"app","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, tsDir, "package-lock.json", `{"name":"app","lockfileVersion":3,"packages":{}}`)
	writeFile(t, tsDir, "app.ts", "export const n: number = \"bad-type\";\n")
	writeFile(t, tsDir, ".yofut.toml", typescriptProjectConfig())
	entry := writeTSPackageLocal(t, tsDir, "7.0.2", `
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
const src = fs.readFileSync('app.ts', 'utf8');
if (src.includes('bad-type')) {
  console.log('app.ts:1:14 - error TS2322: Type string is not assignable to type number.');
  process.exit(1);
}
process.exit(0);
`)
	approveTool(t, tsDir, "typescript", entry)
	lockRes := runYofutEnv(t, tsDir, env, "lock", "--update", "--root", tsDir)
	if lockRes.Exit != 0 {
		t.Fatalf("TS lock --update 失败: %d %s", lockRes.Exit, lockRes.Stdout)
	}
	res = runYofutEnv(t, tsDir, env, "check", "--mode", "native", "--format", "json", "--root", tsDir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 1 {
		t.Fatalf("TS 类型错误应返回 1: %d %s", res.Exit, res.Stdout)
	}
	foundTS := false
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-TS-001" && d.Path == "app.ts" && d.Line == 1 && d.Column == 14 {
			foundTS = true
		}
	}
	if !foundTS {
		t.Fatalf("应映射 TS 真实诊断位置: %+v", rep.Diagnostics)
	}
	for _, ex := range rep.Executions {
		if ex.Tool == "typescript" && ex.ParseStatus == "diagnostics" && ex.ExitCode == 1 && ex.ValidDiagnostics == 1 {
			goto tsExecOK
		}
	}
	t.Fatalf("TS 执行证据应区分编译诊断与执行失败: %+v", rep.Executions)
tsExecOK:
	writeFile(t, tsDir, "app.ts", "export const n: number = 1;\n")
	res = runYofutEnv(t, tsDir, env, "check", "--mode", "native", "--format", "json", "--root", tsDir)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("TS 修复版应通过: %d %s", res.Exit, res.Stdout)
	}
	zeroOK := false
	for _, ex := range rep.Executions {
		if ex.Tool == "typescript" && ex.ParseStatus == "ok_zero" && ex.ValidDiagnostics == 0 {
			zeroOK = true
		}
	}
	if !zeroOK {
		t.Fatalf("合法零诊断应分类为 ok_zero: %+v", rep.Executions)
	}
}

func processAliveWindows(pid int) bool {
	out, _ := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH").Output()
	return strings.Contains(string(out), fmt.Sprintf("%d", pid))
}

func processAliveUnix(pid int) bool {
	return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil
}

// TestX07IsolationFailuresAndCleanup 验证超时、异常、空/损坏输出、零诊断、部分失败与无残留。
func TestX07IsolationFailuresAndCleanup(t *testing.T) {
	_, baseEnv := nodeEnv(t)
	tmpRoot := t.TempDir()
	env := append([]string{}, baseEnv...)
	env = setEnv(env, "TMP", tmpRoot)
	env = setEnv(env, "TEMP", tmpRoot)
	env = setEnv(env, "TMPDIR", tmpRoot)

	makeProject := func(body string) (string, string) {
		dir := t.TempDir()
		writeFile(t, dir, "tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
		writeFile(t, dir, "package.json", `{"name":"app","devDependencies":{"typescript":"7.0.2"}}`)
		writeFile(t, dir, "app.ts", "export const n: number = 1;\n")
		writeFile(t, dir, ".yofut.toml", typescriptProjectConfig())
		entry := writeTSPackageLocal(t, dir, "7.0.2", body)
		approveTool(t, dir, "typescript", entry)
		return dir, entry
	}

	t.Run("超时终止进程树并清理临时目录", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		dir, _ := makeProject(fmt.Sprintf(`
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
const {spawn} = require('child_process');
const child = spawn(process.execPath, ['-e', 'setInterval(()=>{}, 1000);'], {stdio:'ignore'});
fs.writeFileSync(%q, String(child.pid));
setInterval(()=>{}, 1000);
`, pidFile))
		res := runYofutEnv(t, dir, env, "check", "--mode", "native", "--timeout", "1", "--format", "json", "--root", dir)
		rep := parseM61(t, res.Stdout)
		if res.Exit != 2 {
			t.Fatalf("超时应返回 2: %d %s", res.Exit, res.Stdout)
		}
		timeoutOK := false
		for _, ex := range rep.Executions {
			if ex.Tool == "typescript" && ex.ParseStatus == "timeout" && ex.FailureCode == "tool_timeout" {
				timeoutOK = true
			}
		}
		if !timeoutOK {
			t.Fatalf("超时应记录 timeout 执行证据: %+v", rep.Executions)
		}
		// 子进程应被终止。
		if data, err := os.ReadFile(pidFile); err == nil {
			var pid int
			_, _ = fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid)
			if pid > 0 {
				alive := false
				if runtime.GOOS == "windows" {
					alive = processAliveWindows(pid)
				} else {
					alive = processAliveUnix(pid)
				}
				if alive {
					t.Fatalf("超时后子进程 %d 仍存活（进程树未终止）", pid)
				}
			}
		}
		// 临时副本不得残留。
		entries, _ := os.ReadDir(tmpRoot)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "yofut-ts-") {
				t.Fatalf("隔离临时目录未清理: %s", e.Name())
			}
		}
	})

	t.Run("损坏输出与空输出与零诊断区分", func(t *testing.T) {
		// 非法输出。
		dir, _ := makeProject(`
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
console.log('not a tsc diagnostic line');
process.exit(0);
`)
		res := runYofutEnv(t, dir, env, "check", "--mode", "native", "--format", "json", "--root", dir)
		rep := parseM61(t, res.Stdout)
		if res.Exit != 2 {
			t.Fatalf("损坏输出应失败: %d %s", res.Exit, res.Stdout)
		}
		corruptOK := false
		for _, ex := range rep.Executions {
			if ex.Tool == "typescript" && ex.ParseStatus == "corrupt_output" && ex.FailureCode == "corrupt_output" {
				corruptOK = true
			}
		}
		if !corruptOK {
			t.Fatalf("应记录 corrupt_output: %+v", rep.Executions)
		}
		// 非零退出且空输出。
		dir2, _ := makeProject(`
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
process.exit(3);
`)
		res = runYofutEnv(t, dir2, env, "check", "--mode", "native", "--format", "json", "--root", dir2)
		rep = parseM61(t, res.Stdout)
		crashOK := false
		for _, ex := range rep.Executions {
			if ex.Tool == "typescript" && ex.ParseStatus == "crashed_empty" && ex.ExitCode == 3 {
				crashOK = true
			}
		}
		if res.Exit != 2 || !crashOK {
			t.Fatalf("异常空输出应分类为执行失败: exit=%d execs=%+v", res.Exit, rep.Executions)
		}
		// 输出超限。
		dir3, _ := makeProject(`
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
fs.writeSync(1, 'x'.repeat(5 * 1024 * 1024));
process.exit(0);
`)
		res = runYofutEnv(t, dir3, env, "check", "--mode", "native", "--format", "json", "--root", dir3)
		rep = parseM61(t, res.Stdout)
		limitOK := false
		for _, ex := range rep.Executions {
			if ex.Tool == "typescript" && ex.ParseStatus == "output_limit" {
				limitOK = true
			}
		}
		if res.Exit != 2 || !limitOK {
			t.Fatalf("过量输出应被限制并分类: exit=%d execs=%+v", res.Exit, rep.Executions)
		}
		if len(res.Stdout) > 1024*1024 {
			t.Fatalf("报告不应回显过量输出: %d", len(res.Stdout))
		}
	})

	t.Run("部分失败不影响其他工程", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "bad/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
		writeFile(t, root, "bad/package.json", `{"name":"bad","devDependencies":{"typescript":"7.0.2"}}`)
		writeFile(t, root, "bad/app.ts", "export const n: number = 1;\n")
		writeFile(t, root, "good/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
		writeFile(t, root, "good/package.json", `{"name":"good","devDependencies":{"typescript":"7.0.2"}}`)
		writeFile(t, root, "good/app.ts", "export const n: number = 1;\n")
		writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "iso"
extends = ["base"]

[[projects]]
name = "bad"
root = "bad"
kind = "typescript"
extends = ["typescript"]
include = ["**/*.ts"]
exclude = []

[[projects]]
name = "good"
root = "good"
kind = "typescript"
extends = ["typescript"]
include = ["**/*.ts"]
exclude = []
`)
		badEntry := writeTSPackageLocal(t, filepath.Join(root, "bad"), "7.0.2", `
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
console.log('broken output');
process.exit(2);
`)
		goodEntry := writeTSPackageLocal(t, filepath.Join(root, "good"), "7.0.2", `
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
process.exit(0);
`)
		approveTool(t, root, "typescript", badEntry)
		approveTool(t, root, "typescript", goodEntry)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		if res.Exit != 2 {
			t.Fatalf("部分失败应返回 2: %d %s", res.Exit, res.Stdout)
		}
		badFailed, goodPassed := false, false
		for _, c := range rep.Coverage {
			if c.Target == "bad" && c.State == "failed" {
				badFailed = true
			}
			if c.Target == "good" && c.State == "passed" {
				goodPassed = true
			}
		}
		if !badFailed || !goodPassed {
			t.Fatalf("一个工程失败不得中断其他工程: %+v", rep.Coverage)
		}
	})
}
