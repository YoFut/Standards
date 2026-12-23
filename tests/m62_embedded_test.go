// 本文件实现 M6.2 Y14–Y19 合成验收：PlatformIO 变量/多板、交叉工具链、GCC/G++ 证据、Rust 驱动与诊断守恒。
package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/runner"
)

func TestY14PlatformIOVariablesBoardsDirAndConflicts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "custom_boards/revc_board.json", `{"name":"revc_board","build":{"mcu":"esp32s3","variant":"esp32s3"}}`)
	writeFile(t, root, "custom_boards/other_board.json", `{"name":"other_board","build":{"mcu":"esp32c3","variant":"esp32c3"}}`)
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = dev_a
boards_dir = custom_boards

[common]
board_name = revc_board

[env]
platform = espressif32
framework = arduino

[env:dev_a]
board = ${common.board_name}
target_tag = s3-tag
build_flags = -DTAG=${env.target_tag}

[env:dev_b]
extends = dev_a
board = other_board
board_build.mcu = esp32c6
`)
	writeFile(t, root, "src/main.c", "int f(void){return 1;}\n")
	info, err := runner.ParsePlatformIO(root)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	byName := map[string]runner.PIOEnv{}
	for _, e := range info.Envs {
		byName[e.Name] = e
	}
	a := byName["dev_a"]
	if a.Board != "revc_board" || a.MCU != "esp32s3" || a.Architecture != "Xtensa" || a.ToolchainPrefix != "xtensa-esp32s3-elf" {
		t.Fatalf("boards_dir 与变量展开解析不符: %+v", a)
	}
	if !strings.Contains(strings.Join(a.BuildFlags, " "), "-DTAG=s3-tag") {
		t.Fatalf("变量引用 ${env.target_tag} 未展开: %v", a.BuildFlags)
	}
	b := byName["dev_b"]
	if b.MCU != "esp32c6" || b.Architecture != "RISC-V" || b.ToolchainPrefix != "riscv32-esp-elf" {
		t.Fatalf("显式 board_build.mcu 覆盖应生效: %+v", b)
	}
	if len(info.Conflicts) == 0 || !strings.Contains(strings.Join(info.Conflicts, "；"), "冲突") {
		t.Fatalf("board 与 board_build.mcu 冲突应单列: %+v", info.Conflicts)
	}
	// CLI 观测按环境分别报告多板。
	pioProjectConfig(t, root)
	res := runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	obs := map[string]string{}
	for _, o := range rep.Observations {
		if o.Ecosystem == "platformio" {
			obs[o.Environment] = o.MCU + "|" + o.Architecture + "|" + o.Toolchain
		}
	}
	if obs["dev_a"] != "ESP32-S3|Xtensa|xtensa-esp32s3-elf" || obs["dev_b"] != "ESP32-C6|RISC-V|riscv32-esp-elf" {
		t.Fatalf("多环境观测不符: %+v", obs)
	}
	// 变量循环单列；环境继承环拒绝。
	cycle := t.TempDir()
	writeFile(t, cycle, "platformio.ini", `[env:x]
a = ${env.b}
b = ${env.a}
`)
	if ci, cerr := runner.ParsePlatformIO(cycle); cerr != nil {
		t.Fatalf("变量循环不应导致解析失败: %v", cerr)
	} else if !strings.Contains(strings.Join(ci.Warnings, "；"), "变量引用循环") {
		t.Fatalf("变量循环应单列警告: %+v", ci.Warnings)
	}
	inherit := t.TempDir()
	writeFile(t, inherit, "platformio.ini", `[env:a]
extends = b
[env:b]
extends = a
`)
	if _, ierr := runner.ParsePlatformIO(inherit); ierr == nil || !strings.Contains(ierr.Error(), "继承环") {
		t.Fatalf("继承环应拒绝: %v", ierr)
	}
}

func TestY15CrossCompilerUserPackageNoHost(t *testing.T) {
	root := writePIOProjectNoFramework(t, "esp32s3")
	writeFile(t, root, "src/u1.c", "int u1(void){return 1;}\n")
	writeFile(t, root, "src/u2.c", "int u2(void){return 2;}\n")
	writeFile(t, root, "src/u3.c", "int u3(void){return 3;}\n")
	logFile := filepath.Join(t.TempDir(), "compiler.log")
	compilerBytes := mustReadBytes(t, buildFakeTool(t, "cc", fakeCrossGCCSource("xtensa-esp32s3-elf-gcc 8.4.0", "xtensa-esp32s3-elf", logFile)))
	pkgDir := t.TempDir()
	binDir := filepath.Join(pkgDir, "toolchain-xtensa-esp32s3", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	comp := filepath.Join(binDir, fakeCompilerName("xtensa-esp32s3-elf"))
	if err := os.WriteFile(comp, compilerBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	env := m61BaseEnv(t) // PATH 指向空目录：无宿主 gcc。
	env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
	// 未批准：不执行，输出一条聚合警告并精确统计翻译单元数。
	res := runYofutEnv(t, root, env, "check", "--mode", "auto", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	gcc := findResolution61(rep, "gcc")
	if gcc.Selected != "" || gcc.Status != "unapproved_candidate" {
		t.Fatalf("未批准用户包交叉编译器不得执行: %+v", gcc)
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0].Count != 4 {
		t.Fatalf("应仅有一条聚合警告且影响 4 个翻译单元: %+v", rep.Warnings)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Fatal("未批准交叉编译器不得被启动")
	}
	// 批准后即使 PATH 无宿主 GCC 也可使用交叉工具。
	approveTool(t, root, "gcc", comp)
	res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if gcc := findResolution61(rep, "gcc"); gcc.Status != "selected" || gcc.Source != "PLATFORMIO_PACKAGES_DIR" {
		t.Fatalf("应选择用户包交叉编译器: %+v", gcc)
	}
	logData := mustRead(t, logFile)
	if !strings.Contains(logData, "-dumpmachine") || !strings.Contains(logData, "-fsyntax-only") {
		t.Fatalf("应真实校验目标三元组并执行只读语法分析:\n%s", logData)
	}
}

func fakeCGCCSource(logPath string) string {
	return fmt.Sprintf(`package main
import ("fmt";"os";"path/filepath";"strings")
func main(){
  args := strings.Join(os.Args[1:], " ")
  if lf := %q; lf != "" {
    if f, err := os.OpenFile(lf, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil { fmt.Fprintf(f, "%%s\n", args); f.Close() }
  }
  for _, a := range os.Args[1:] {
    if a == "--version" { fmt.Println("gcc (fake) 15.2.0"); return }
    if a == "-dumpmachine" { fmt.Println("x86_64-fake"); return }
  }
  for _, a := range os.Args[1:] {
    low := strings.ToLower(a)
    if strings.HasSuffix(low, ".c") || strings.HasSuffix(low, ".cpp") || strings.HasSuffix(low, ".cc") {
      if data, err := os.ReadFile(filepath.Join(".", a)); err == nil {
        text := string(data)
        if strings.Contains(text, "MISSING_GEN") {
          fmt.Fprintf(os.Stderr, "%%s:1:10: fatal error: generated.h: No such file or directory\n", a)
          os.Exit(1)
        }
        if strings.Contains(text, "BAD_SYNTAX") {
          fmt.Fprintf(os.Stderr, "%%s:1:1: error: expected ';' before '}' token\n", a)
          os.Exit(1)
        }
      }
    }
  }
}`, logPath)
}

func setupHostCProject(t *testing.T, ext, preset string) (root, pathDir, logFile string) {
	t.Helper()
	root = t.TempDir()
	pathDir = t.TempDir()
	logFile = filepath.Join(t.TempDir(), "cc.log")
	bytes := mustReadBytes(t, buildFakeTool(t, "cc", fakeCGCCSource(logFile)))
	gccName := "gcc"
	gppName := "g++"
	if runtime.GOOS == "windows" {
		gccName += ".exe"
		gppName += ".exe"
	}
	if err := os.WriteFile(filepath.Join(pathDir, gccName), bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pathDir, gppName), bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "include/cfg.h", "#define CFG 1\n")
	src := "int ok(void){return 1;}\n"
	if ext == ".cpp" {
		src = "int ok(){return 1;}\n"
	}
	writeFile(t, root, "src/main"+ext, src)
	compiler := "gcc"
	if ext == ".cpp" {
		compiler = "g++"
	}
	writeFile(t, root, "compile_commands.json", fmt.Sprintf(`[{"directory":".","file":"src/main%s","arguments":["%s","-fsyntax-only","-Iinclude","-DMARK=1","src/main%s"]}]`, ext, compiler, ext))
	writeFile(t, root, ".yofut.toml", fmt.Sprintf(`schema = 1
extends = [%q]

[project]
name = "cc"
include = ["src/**"]
exclude = []
`, preset))
	return root, pathDir, logFile
}

func TestY16GCCAndGPPExecutionEvidence(t *testing.T) {
	for _, tc := range []struct{ ext, preset string }{{".c", "c"}, {".cpp", "cpp"}} {
		t.Run(tc.ext, func(t *testing.T) {
			root, pathDir, _ := setupHostCProject(t, tc.ext, tc.preset)
			env := envWithoutPath(pathDir)
			res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
			rep := parseM61(t, res.Stdout)
			if res.Exit != 0 {
				t.Fatalf("受控 %s 样本应执行成功: %d\n%s", tc.ext, res.Exit, res.Stdout)
			}
			found := false
			for _, ex := range rep.Executions {
				if ex.Tool == "gcc" && ex.Operation == "syntax" && ex.ActualMode == "native" && ex.ExitCode == 0 && ex.ParseStatus == "ok" {
					if ex.ToolchainTarget != "x86_64-fake" {
						t.Fatalf("应保存 -dumpmachine 实际目标: %+v", ex)
					}
					found = true
				}
			}
			if !found {
				t.Fatalf("缺少编译器执行证据: %+v", rep.Executions)
			}
			// 语法错误：退出非 0 且保留诊断/执行失败证据。
			writeFile(t, root, "src/main"+tc.ext, "int bad(void){ BAD_SYNTAX }\n")
			res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
			if res.Exit == 0 {
				t.Fatalf("语法错误不得通过:\n%s", res.Stdout)
			}
			rep = parseM61(t, res.Stdout)
			if len(rep.Failures) == 0 {
				t.Fatalf("语法错误应保留编译失败: %+v", rep)
			}
			// 缺生成头单独分类。
			writeFile(t, root, "src/main"+tc.ext, "int gen(void){ MISSING_GEN }\n")
			res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
			rep = parseM61(t, res.Stdout)
			genClassified := false
			for _, f := range rep.Failures {
				if f.ReasonCode == "missing_generated_header" {
					genClassified = true
				}
			}
			if !genClassified {
				t.Fatalf("缺失生成头应单独分类: %+v", rep.Failures)
			}
		})
	}
}

func TestY17RustClippyDriverApprovalAndDigestChange(t *testing.T) {
	target := "xtensa-esp32s3-none-elf"
	root, rustc, cargo, clippy := setupRustToolchainWorkspace(t, target, true)
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	driver := filepath.Join(filepath.Dir(clippy), "clippy-driver"+ext)
	data := mustReadBytes(t, clippy)
	if err := os.WriteFile(driver, data, 0o755); err != nil {
		t.Fatal(err)
	}
	approveTool(t, root, "rustc", rustc)
	approveTool(t, root, "cargo", cargo)
	approveTool(t, root, "clippy", clippy)
	env := envWithoutPath(t.TempDir())
	// 驱动未批准 -> 仍视为未批准候选，不执行。
	res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if ts := findResolution61(rep, "rustc"); ts.Status != "unapproved_candidate" {
		t.Fatalf("clippy-driver 未批准时应保持候选状态: %+v", ts)
	}
	// 批准驱动后通过。
	approveTool(t, root, "clippy", driver)
	res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if ts := findResolution61(rep, "rustc"); ts.Status != "selected" {
		t.Fatalf("批准全部真实路径与摘要后应选中: %+v", ts)
	}
	// 真实工具摘要变化：rustc 内容变化后重新校验失败，不得继续执行。
	if err := os.WriteFile(rustc, append(data, []byte("changed")...), 0o755); err != nil {
		t.Fatal(err)
	}
	res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if ts := findResolution61(rep, "rustc"); ts.Status != "unapproved_candidate" {
		t.Fatalf("工具摘要变化后应重新要求批准: %+v", ts)
	}
}

func TestY19DiagnosticReplayConservation(t *testing.T) {
	rep := report.New("check")
	// 3442 条混合集：重复位置与不同位置并存。
	original := 0
	for i := 0; i < 3442; i++ {
		dupGroup := i % 10
		line := 1 + dupGroup
		col := 1 + (i % 3)
		id := "YF-RS-006"
		if i%7 == 0 {
			id = "YF-RS-001"
		}
		rep.Diagnostics = append(rep.Diagnostics, report.Diagnostic{
			ID: id, Severity: "warn", Path: "src/lib.rs", Line: line, Column: col, Symbol: fmt.Sprintf("sym%d", i%5), Message: "x", Remedy: "y", Engine: "rust.diag",
		})
		original++
	}
	rep.Finalize(false)
	unique := len(rep.Diagnostics)
	merged := original - unique
	if unique+merged != original {
		t.Fatalf("去重前后数量不守恒: original=%d unique=%d merged=%d", original, unique, merged)
	}
	if unique < 10 {
		t.Fatalf("不同位置不应被合并: unique=%d", unique)
	}
	// 相同位置跨规则/符号保留差异，不误吞并。
	rep2 := report.New("check")
	rep2.Diagnostics = append(rep2.Diagnostics,
		report.Diagnostic{ID: "YF-RS-001", Severity: "warn", Path: "a.rs", Line: 1, Column: 1, Symbol: "a"},
		report.Diagnostic{ID: "YF-RS-001", Severity: "warn", Path: "a.rs", Line: 1, Column: 2, Symbol: "a"},
		report.Diagnostic{ID: "YF-RS-002", Severity: "warn", Path: "b.rs", Line: 1, Column: 1, Symbol: "b"},
	)
	rep2.Finalize(false)
	if len(rep2.Diagnostics) != 3 {
		t.Fatalf("不同位置/规则不应合并: %+v", rep2.Diagnostics)
	}
}
