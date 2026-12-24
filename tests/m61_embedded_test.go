// 本文件实现 M6.1 P0 嵌入式工具链验收 X15–X23（PlatformIO、自定义 Rust、告警聚合与去重审计）。
package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/runner"
)

// fakeCrossGCCSource 生成伪交叉编译器：响应版本与 -dumpmachine，记录调用参数。
func fakeCrossGCCSource(version, triple, logPath string) string {
	return fmt.Sprintf(`package main
import ("fmt";"os";"strings";"time")
func main(){
  args := strings.Join(os.Args[1:], " ")
  if lf := %q; lf != "" {
    if f, err := os.OpenFile(lf, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
      fmt.Fprintf(f, "%%s\n", args); f.Close()
    }
  }
  for _, a := range os.Args[1:] {
    if a == "--version" { fmt.Println(%q); return }
    if a == "-dumpmachine" { fmt.Println(%q); return }
  }
  _ = time.Now()
  os.Exit(0)
}`, logPath, version, triple)
}

func fakeCompilerName(prefix string) string {
	name := prefix + "-gcc"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// writePIOBoard 写入项目 board JSON。
func writePIOBoard(t *testing.T, root, board, mcu, variant, extra string) {
	t.Helper()
	writeFile(t, root, "boards/"+board+".json", fmt.Sprintf(`{"name":%q,"build":{"mcu":%q,"variant":%q,"extra_flags":%q}}`, board, mcu, variant, extra))
}

func pioProjectConfig(t *testing.T, root string) {
	writeFile(t, root, ".yofut.toml", `schema = 1
extends = ["c"]

[project]
name = "fw"
include = ["src/**/*.c"]
exclude = []
`)
}

// TestX15X16PlatformIOEnvBoardResolution 验证多环境继承、default_envs 与自定义 board/MCU 解析。
func TestX15X16PlatformIOEnvBoardResolution(t *testing.T) {
	root := t.TempDir()
	writePIOBoard(t, root, "demo_rev", "esp32s3", "esp32s3", "-DBOARD_HAS_PSRAM")
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = demo_rev

[env]
platform = espressif32
framework = arduino

[env:base_esp32]
board = demo_rev
build_flags = -DBASE_FLAG=1

[env:demo_rev]
extends = base_esp32
build_flags =
  -DAPP_ENV=revc
  -Iinclude
build_unflags = -DOLD_FLAG

[env:other_board]
board = other
`)
	writePIOBoard(t, root, "other", "esp32c3", "esp32c3", "")
	writeFile(t, root, "src/main.c", "int main(void){return 0;}\n")
	pioProjectConfig(t, root)
	// 直接解析验证继承与 default_envs。
	t.Setenv("PLATFORMIO_PACKAGES_DIR", t.TempDir())
	info, err := runner.ParsePlatformIO(root)
	if err != nil {
		t.Fatalf("解析 platformio.ini 失败: %v", err)
	}
	if len(info.DefaultEnvs) != 1 || info.DefaultEnvs[0] != "demo_rev" {
		t.Fatalf("default_envs 应解析为 demo_rev: %+v", info.DefaultEnvs)
	}
	if info.Primary == nil || info.Primary.Name != "demo_rev" {
		t.Fatalf("Primary 应为 default_envs: %+v", info.Primary)
	}
	byName := map[string]runner.PIOEnv{}
	for _, e := range info.Envs {
		byName[e.Name] = e
	}
	revc := byName["demo_rev"]
	if revc.MCU != "esp32s3" || revc.Architecture != "Xtensa" || revc.ToolchainPrefix != "xtensa-esp32s3-elf" ||
		revc.Variant != "esp32s3" || revc.Platform != "espressif32" || len(revc.Framework) == 0 || revc.Framework[0] != "arduino" {
		t.Fatalf("继承后的环境/MCU/框架解析不符: %+v", revc)
	}
	flags := strings.Join(revc.BuildFlags, " ")
	if !strings.Contains(flags, "-DBASE_FLAG=1") || !strings.Contains(flags, "-DAPP_ENV=revc") {
		t.Fatalf("extends 与 build_flags 合并不符: %v", revc.BuildFlags)
	}
	if !strings.Contains(strings.Join(revc.BuildUnflags, " "), "-DOLD_FLAG") {
		t.Fatalf("build_unflags 未解析: %v", revc.BuildUnflags)
	}
	// CLI 观测：PlatformIO 环境树字段。
	res := runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	found := false
	for _, o := range rep.Observations {
		if o.Ecosystem == "platformio" && o.Environment == "demo_rev" {
			if o.MCU == "ESP32-S3" && o.Architecture == "Xtensa" && o.Toolchain == "xtensa-esp32s3-elf" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("CLI 报告应包含 PlatformIO 环境/MCU/架构/工具链观测: %+v", rep.Observations)
	}
	// X16：自定义 board 的 MCU 解析（ESP32-C3 -> RISC-V/riscv32-esp-elf）。
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = other_board

[env:other_board]
platform = espressif32
board = other
framework = arduino
`)
	res = runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	c3 := false
	for _, o := range rep.Observations {
		if o.Ecosystem == "platformio" && o.Environment == "other_board" &&
			o.MCU == "ESP32-C3" && o.Architecture == "RISC-V" && o.Toolchain == "riscv32-esp-elf" {
			c3 = true
		}
	}
	if !c3 {
		t.Fatalf("自定义 board MCU 解析不符: %+v", rep.Observations)
	}
	// 非默认环境覆盖常见芯片：ESP32-S2 / ESP32-C6 / ESP32-H2。
	cases := []struct {
		mcu, arch, prefix, display string
	}{
		{"esp32s2", "Xtensa", "xtensa-esp32s2-elf", "ESP32-S2"},
		{"esp32c6", "RISC-V", "riscv32-esp-elf", "ESP32-C6"},
		{"esp32h2", "RISC-V", "riscv32-esp-elf", "ESP32-H2"},
		{"esp32", "Xtensa", "xtensa-esp32-elf", "ESP32"},
	}
	for _, c := range cases {
		arch, prefix, ok := runner.MCUTarget(c.mcu)
		if !ok || arch != c.arch || prefix != c.prefix || runner.MCUDisplayName(c.mcu) != c.display {
			t.Fatalf("MCU %s 初始适配不符: %s/%s/%s", c.mcu, arch, prefix, runner.MCUDisplayName(c.mcu))
		}
	}
	_ = byName
}

func writePIOProjectNoFramework(t *testing.T, mcu string) (root string) {
	t.Helper()
	root = t.TempDir()
	writePIOBoard(t, root, "board_s3", mcu, "esp32s3", "")
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = app

[env:app]
platform = espressif32
board = board_s3
`)
	writeFile(t, root, "src/main.c", "int f(void){return 1;}\n")
	pioProjectConfig(t, root)
	return root
}

func m61BaseEnv(t *testing.T) []string {
	env := envWithoutPath(t.TempDir())
	emptyHome := t.TempDir()
	env = setEnv(env, "HOME", emptyHome)
	env = setEnv(env, "USERPROFILE", emptyHome)
	for _, k := range []string{"PLATFORMIO_PACKAGES_DIR", "PLATFORMIO_CORE_DIR", "GOMODCACHE", "GOPATH"} {
		env = removeEnvVar(env, k)
	}
	return env
}

// TestX17PlatformIOToolchainDiscoveryPriority 验证用户指定、compile_commands、platform_packages 与各级包目录/PATH 优先级。
func TestX17PlatformIOToolchainDiscoveryPriority(t *testing.T) {
	compilerSource := fakeCrossGCCSource("xtensa-esp32s3-elf-gcc (crosstool-NG) 8.4.0", "xtensa-esp32s3-elf", "")
	buildCompiler := func() []byte {
		bin := buildFakeTool(t, "cc", compilerSource)
		return mustReadBytes(t, bin)
	}
	compilerBytes := buildCompiler()
	installCompiler := func(dir string) string {
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "bin", fakeCompilerName("xtensa-esp32s3-elf"))
		if err := os.WriteFile(p, compilerBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("用户显式指定优先", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		explicitDir := filepath.Join(root, ".tools", "gcc")
		explicit := installCompiler(explicitDir)
		approveTool(t, root, "gcc", explicit)
		pkgDir := t.TempDir()
		other := installCompiler(filepath.Join(pkgDir, "toolchain-xtensa-esp32s3"))
		approveTool(t, root, "gcc", other)
		writeFile(t, root, ".yofut.toml", fmt.Sprintf(`schema = 2
[workspace]
name = "fw"
extends = ["base"]

[toolchains.gcc]
path = %q

[[projects]]
name = "fw"
root = "."
kind = "platformio"
extends = ["c"]
include = ["src/**/*.c"]
exclude = []
`, ".tools/gcc/bin/"+fakeCompilerName("xtensa-esp32s3-elf")))
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		gcc := findResolution61(rep, "gcc")
		if gcc.Status != "selected" || !strings.Contains(gcc.Source, "显式") {
			t.Fatalf("应优先用户显式指定工具链: %+v stdout=%s", gcc, res.Stdout)
		}
		if !strings.Contains(gcc.Reason+gcc.Selected, "8.4.0") && gcc.Version == "" {
			t.Fatalf("应校验实际版本: %+v", gcc)
		}
	})
	t.Run("可信编译数据库优先于包目录", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		pkgDir := t.TempDir()
		comp := installCompiler(filepath.Join(pkgDir, "toolchain-xtensa-esp32s3"))
		approveTool(t, root, "gcc", comp)
		writeFile(t, root, "include/a.h", "int f(void);\n")
		writeFile(t, root, "compile_commands.json", fmt.Sprintf(`[{"directory":".","file":"src/main.c","arguments":[%q,"-Iinclude","src/main.c"]}]`, comp))
		// 同时放更低优先级的另一编译器。
		other := installCompiler(filepath.Join(pkgDir, "toolchain-xtensa-esp32s3-alt"))
		approveTool(t, root, "gcc", other)
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		gcc := findResolution61(rep, "gcc")
		if gcc.Status != "selected" || gcc.Source != "compile_commands.json" {
			t.Fatalf("应优先可信 compile_commands.json: %+v", gcc)
		}
	})
	t.Run("项目platform_packages", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		writeFile(t, root, "platformio.ini", `[platformio]
default_envs = app

[env:app]
platform = espressif32
board = board_s3
platform_packages = toolchain-esp32s3@1.2.3
`)
		pkgDir := t.TempDir()
		comp := installCompiler(filepath.Join(pkgDir, "toolchain-esp32s3"))
		approveTool(t, root, "gcc", comp)
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		gcc := findResolution61(rep, "gcc")
		if gcc.Status != "selected" || gcc.Source != "platform_packages" {
			t.Fatalf("应识别项目 platform_packages: %+v", gcc)
		}
	})
	t.Run("PLATFORMIO_PACKAGES_DIR", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		pkgDir := t.TempDir()
		comp := installCompiler(filepath.Join(pkgDir, "toolchain-xtensa-esp32s3"))
		approveTool(t, root, "gcc", comp)
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		if gcc := findResolution61(rep, "gcc"); gcc.Status != "selected" || gcc.Source != "PLATFORMIO_PACKAGES_DIR" {
			t.Fatalf("应发现 PLATFORMIO_PACKAGES_DIR: %+v", gcc)
		}
	})
	t.Run("PLATFORMIO_CORE_DIR", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		coreDir := t.TempDir()
		comp := installCompiler(filepath.Join(coreDir, "packages", "toolchain-xtensa-esp32s3"))
		approveTool(t, root, "gcc", comp)
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_CORE_DIR", coreDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		if gcc := findResolution61(rep, "gcc"); gcc.Status != "selected" || gcc.Source != "PLATFORMIO_CORE_DIR/packages" {
			t.Fatalf("应发现 PLATFORMIO_CORE_DIR/packages: %+v", gcc)
		}
	})
	t.Run("默认platformio目录", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		home := t.TempDir()
		comp := installCompiler(filepath.Join(home, ".platformio", "packages", "toolchain-xtensa-esp32s3"))
		approveTool(t, root, "gcc", comp)
		env := m61BaseEnv(t)
		env = setEnv(env, "HOME", home)
		env = setEnv(env, "USERPROFILE", home)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		if gcc := findResolution61(rep, "gcc"); gcc.Status != "selected" || gcc.Source != "~/.platformio/packages" {
			t.Fatalf("应发现默认 ~/.platformio/packages: %+v", gcc)
		}
	})
	t.Run("系统PATH且校验信任", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		pathDir := t.TempDir()
		name := fakeCompilerName("xtensa-esp32s3-elf")
		comp := filepath.Join(pathDir, name)
		if err := os.WriteFile(comp, compilerBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		// 未批准：不执行，报告未批准。
		env := m61BaseEnv(t)
		env = setEnv(env, "PATH", pathDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "auto", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		gcc := findResolution61(rep, "gcc")
		if gcc.Selected != "" || gcc.Status != "unapproved_candidate" {
			t.Fatalf("PATH 交叉编译器未批准不得执行: %+v", gcc)
		}
		approveTool(t, root, "gcc", comp)
		res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep = parseM61(t, res.Stdout)
		if gcc := findResolution61(rep, "gcc"); gcc.Status != "selected" || gcc.Source != "system PATH" {
			t.Fatalf("批准后应选择 PATH 交叉编译器: %+v", gcc)
		}
	})
	t.Run("架构不匹配拒绝", func(t *testing.T) {
		root := writePIOProjectNoFramework(t, "esp32s3")
		wrong := buildFakeTool(t, "cc", fakeCrossGCCSource("xtensa-esp32-elf-gcc 8.4.0", "xtensa-esp32-elf", ""))
		pkgDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pkgDir, "toolchain-xtensa-esp32s3", "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		comp := filepath.Join(pkgDir, "toolchain-xtensa-esp32s3", "bin", fakeCompilerName("xtensa-esp32s3-elf"))
		copyFile(t, wrong, comp)
		approveTool(t, root, "gcc", comp)
		env := m61BaseEnv(t)
		env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
		res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
		rep := parseM61(t, res.Stdout)
		gcc := findResolution61(rep, "gcc")
		if gcc.Selected != "" || !strings.Contains(strings.Join(gcc.Rejections, "；")+gcc.Reason, "目标架构不匹配") {
			t.Fatalf("架构不匹配应拒绝: %+v", gcc)
		}
	})
}

// TestX18PlatformIOCompileArgs 验证交叉编译器目标参数、框架头文件目录、宏定义与危险参数拒绝。
func TestX18PlatformIOCompileArgs(t *testing.T) {
	root := writePIOProjectNoFramework(t, "esp32s3")
	logFile := filepath.Join(t.TempDir(), "gcc-args.log")
	compilerSource := fakeCrossGCCSource("xtensa-esp32s3-elf-gcc 8.4.0", "xtensa-esp32s3-elf", logFile)
	compilerBytes := mustReadBytes(t, buildFakeTool(t, "cc", compilerSource))
	pkgDir := t.TempDir()
	// 伪 Arduino/ESP-IDF 框架包头文件目录。
	writeFile(t, pkgDir, "framework-arduinoespressif32/cores/esp32/Arduino.h", "#pragma once\n")
	writeFile(t, pkgDir, "framework-arduinoespressif32/variants/esp32s3/pins_arduino.h", "#pragma once\n")
	writeFile(t, pkgDir, "framework-arduinoespressif32/libraries/WiFi/src/WiFi.h", "#pragma once\n")
	writeFile(t, pkgDir, "framework-espidf/components/esp_common/include/esp_err.h", "#pragma once\n")
	comp := filepath.Join(pkgDir, "toolchain-xtensa-esp32s3", "bin", fakeCompilerName("xtensa-esp32s3-elf"))
	if err := os.MkdirAll(filepath.Dir(comp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(comp, compilerBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	approveTool(t, root, "gcc", comp)
	writePIOBoard(t, root, "board_s3", "esp32s3", "esp32s3", "-DBOARD_HAS_PSRAM")
	writeFile(t, root, "include/project_cfg.h", "#define CFG 1\n")
	writeFile(t, root, "src/main.c", "#include \"Arduino.h\"\nint f(void){return 1;}\n")
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = app

[env:app]
platform = espressif32
board = board_s3
framework = arduino
build_flags =
  -DAPP_FEATURE=1
  -DREMOVED_FLAG
  -Iinclude
  -Wno-unused-parameter
  -mfix-esp32-psram-cache-issue
build_unflags = -DREMOVED_FLAG
`)
	env := m61BaseEnv(t)
	env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
	res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("PlatformIO 原生检查应通过: %d %s", res.Exit, res.Stdout)
	}
	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("伪编译器未被调用: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(logData)), "\n")
	compileArgs := ""
	for _, line := range lines {
		if strings.Contains(line, "-fsyntax-only") {
			compileArgs = line
		}
	}
	if compileArgs == "" {
		t.Fatalf("应执行 -fsyntax-only 目标编译，日志: %s", logData)
	}
	for _, want := range []string{
		"-DARDUINO=10812", "-DPLATFORMIO=60100", "-DAPP_FEATURE=1", "-DBOARD_HAS_PSRAM", "-mfix-esp32-psram-cache-issue",
		"cores", "variants", "libraries", "WiFi", "include", "src/main.c",
	} {
		if !strings.Contains(compileArgs, want) {
			t.Fatalf("目标编译参数缺少 %q: %s", want, compileArgs)
		}
	}
	if strings.Contains(compileArgs, "-DREMOVED_FLAG") {
		t.Fatalf("build_unflags 未移除标记: %s", compileArgs)
	}
	// 执行证据记录真实目标工具链。
	execOK := false
	for _, ex := range rep.Executions {
		if ex.Tool == "gcc" && ex.Operation == "syntax" && ex.ActualMode == "native" && ex.ToolchainTarget == "xtensa-esp32s3-elf" &&
			ex.ParseStatus == "ok" && ex.ExitCode == 0 {
			execOK = true
		}
	}
	if !execOK {
		t.Fatalf("应记录交叉编译器执行证据: %+v", rep.Executions)
	}
	// 危险参数拒绝且不执行编译。
	_ = os.Remove(logFile)
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = app

[env:app]
platform = espressif32
board = board_s3
framework = arduino
build_flags = -fplugin=evil.so
`)
	res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("危险 PlatformIO 编译参数应失败: %d %s", res.Exit, res.Stdout)
	}
	if data, err := os.ReadFile(logFile); err == nil && strings.Contains(string(data), "-fsyntax-only") {
		t.Fatalf("危险参数不得执行编译: %s", data)
	}
	// 缺失框架头文件包时不执行裸编译（避免误报大量缺失头文件）。
	_ = os.Remove(logFile)
	emptyPkg := t.TempDir()
	comp2 := filepath.Join(emptyPkg, "toolchain-xtensa-esp32s3", "bin", fakeCompilerName("xtensa-esp32s3-elf"))
	if err := os.MkdirAll(filepath.Dir(comp2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(comp2, compilerBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	approveTool(t, root, "gcc", comp2)
	writeFile(t, root, "platformio.ini", `[platformio]
default_envs = app

[env:app]
platform = espressif32
board = board_s3
framework = arduino
`)
	env2 := m61BaseEnv(t)
	env2 = setEnv(env2, "PLATFORMIO_PACKAGES_DIR", emptyPkg)
	res = runYofutEnv(t, root, env2, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 || len(rep.Failures) == 0 {
		t.Fatalf("缺框架包在 native 应报告根因: %d %s", res.Exit, res.Stdout)
	}
	if data, err := os.ReadFile(logFile); err == nil && strings.Contains(string(data), "-fsyntax-only") {
		t.Fatalf("缺框架头文件时不得执行裸编译: %s", data)
	}
}

// fakeRustToolSource 生成按文件名分派的 Rust 伪工具（rustc/cargo/cargo-clippy）。
func fakeRustToolSource() string {
	return `package main
import ("fmt";"os";"path/filepath";"strings")
func main(){
  base := strings.ToLower(filepath.Base(os.Args[0]))
  if strings.Contains(base, "clippy") {
    for _, a := range os.Args[1:] { if a == "--version" { fmt.Println("clippy 0.1.90 (custom)"); return } }
    return
  }
  if strings.Contains(base, "cargo") {
    for _, a := range os.Args[1:] {
      if a == "--version" { fmt.Println("cargo 1.90.0 (custom)"); return }
    }
    if lf := os.Getenv("YOFUT_FAKE_RUST_LOG"); lf != "" {
      if f, err := os.OpenFile(lf, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
        fmt.Fprintf(f, "ARGS=%s\nRUSTUP_HOME=%s\nCARGO_HOME=%s\nRUSTC=%s\nPATH=%s\n",
          strings.Join(os.Args[1:], " "), os.Getenv("RUSTUP_HOME"), os.Getenv("CARGO_HOME"), os.Getenv("RUSTC"), os.Getenv("PATH"))
        f.Close()
      }
    }
    n := 1
    if v := os.Getenv("YOFUT_FAKE_RUST_DUP"); v != "" { fmt.Sscanf(v, "%d", &n) }
    if n < 1 { n = 1 }
    line := ` + "`" + `{"reason":"compiler-message","message":{"level":"warning","code":{"code":"clippy::indexing_slicing"},"message":"indexing may panic","spans":[{"file_name":"src/lib.rs","line_start":3,"column_start":5,"is_primary":true}]}}` + "`" + `
    for i := 0; i < n; i++ { fmt.Println(line) }
    return
  }
  for _, a := range os.Args[1:] {
    if a == "--version" { fmt.Println("rustc 1.90.0 (custom)"); return }
    if a == "--print" { fmt.Println("xtensa-esp32s3-none-elf"); fmt.Println("x86_64-unknown-linux-gnu"); return }
  }
}
`
}

func setupRustToolchainWorkspace(t *testing.T, target string, allowCustom bool) (root, rustc, cargo, clippy string) {
	t.Helper()
	root = t.TempDir()
	toolBytes := mustReadBytes(t, buildFakeTool(t, "rusttool", fakeRustToolSource()))
	binDir := filepath.Join(root, ".tools", "rustup", "toolchains", "demo-esp-1.90.0.0", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".tools", "cargo"), 0o755); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	rustc = filepath.Join(binDir, "rustc"+ext)
	cargo = filepath.Join(binDir, "cargo"+ext)
	clippy = filepath.Join(binDir, "cargo-clippy"+ext)
	for _, p := range []string{rustc, cargo, clippy} {
		if err := os.WriteFile(p, toolBytes, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, root, "Cargo.toml", "[package]\nname=\"fw\"\nversion=\"0.1.0\"\nedition=\"2021\"\n")
	writeFile(t, root, "src/lib.rs", "pub fn f(x: i32) -> i32 {\n    let y = x + 1;\n    y\n}\n")
	writeFile(t, root, "rust-toolchain.toml", "channel = \"demo-esp-1.90.0.0\"\n")
	allowCustomValue := "false"
	if allowCustom {
		allowCustomValue = "true"
	}
	allowlist := append([]string{}, config.DefaultEnvironmentAllow()...)
	allowlist = append(allowlist, "YOFUT_FAKE_RUST_LOG", "YOFUT_FAKE_RUST_DUP")
	quotedAllow := make([]string, len(allowlist))
	for i, name := range allowlist {
		quotedAllow[i] = fmt.Sprintf("%q", name)
	}
	writeFile(t, root, ".yofut.toml", fmt.Sprintf(`schema = 2
[execution]
environmentAllow = [%s]

[workspace]
name = "rustws"
extends = ["base"]

[toolchains.rust]
provider = "rustup"
channel = "demo-esp-1.90.0.0"
target = %q
rustup_home = ".tools/rustup"
cargo_home = ".tools/cargo"
allow_custom = %s

[[projects]]
name = "fw"
root = "."
kind = "cargo"
extends = ["rust"]
include = ["src/**/*.rs"]
exclude = []
`, strings.Join(quotedAllow, ", "), target, allowCustomValue))
	return root, rustc, cargo, clippy
}

// TestX19X20X21RustCustomToolchain 验证自定义 Rust 分类、批准、目标能力、隔离环境与 Xtensa Clippy 执行。
func TestX19X20X21RustCustomToolchain(t *testing.T) {
	target := "xtensa-esp32s3-none-elf"
	root, rustc, cargo, clippy := setupRustToolchainWorkspace(t, target, true)
	logFile := filepath.Join(t.TempDir(), "rust-log.txt")
	env := envWithoutPath(t.TempDir())
	env = setEnv(env, "YOFUT_FAKE_RUST_LOG", logFile)
	sentinelCargo := t.TempDir()
	env = setEnv(env, "CARGO_HOME", sentinelCargo)
	env = setEnv(env, "RUSTUP_HOME", sentinelCargo)
	// 未批准：只报告，不执行。
	res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("未批准自定义 Rust 工具链应失败: %d %s", res.Exit, res.Stdout)
	}
	if ts := findResolution61(rep, "rustc"); ts.Status != "unapproved_candidate" || ts.Selected != "" {
		t.Fatalf("未批准自定义工具链只报告候选: %+v", ts)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Fatal("未批准 Rust 工具链不得被执行")
	}
	hasWarn := false
	for _, w := range rep.Warnings {
		if w.Engine == "rust.clippy" && strings.Contains(w.Title, "自定义 Rust 工具链") && strings.Contains(w.Title, "尚未批准") {
			hasWarn = true
		}
	}
	if !hasWarn {
		t.Fatalf("应聚合一次 rust.clippy 未批准警告: %+v", rep.Warnings)
	}
	obsOK := false
	for _, o := range rep.Observations {
		if o.Ecosystem == "rust" && o.Channel == "demo-esp-1.90.0.0" && o.RustTarget == target && o.Provider == "project-local" && !o.Approved {
			obsOK = true
		}
	}
	if !obsOK {
		t.Fatalf("Rust 工具链观测不符: %+v", rep.Observations)
	}
	// 文本树与聚合警告仅一次。
	tres := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "text", "--progress", "none", "--width", "300", "--root", root)
	tplain := stripANSI(tres.Stdout)
	for _, want := range []string{"Rust", "Channel", "demo-esp-1.90.0.0", "Target", target, "Provider", "project-local", "⚠ rust.clippy", "已发现自定义 Rust 工具链，尚未批准", "已使用基础分析"} {
		if !strings.Contains(tplain, want) {
			t.Fatalf("终端树/警告缺少 %q:\n%s", want, tplain)
		}
	}
	if strings.Count(tplain, "已发现自定义 Rust 工具链，尚未批准") != 1 {
		t.Fatalf("未批准警告应只输出一次:\n%s", tplain)
	}
	// 批准三个真实路径与摘要。
	approveTool(t, root, "rustc", rustc)
	approveTool(t, root, "cargo", cargo)
	approveTool(t, root, "clippy", clippy)
	res = runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("批准后自定义 Rust 检查应通过（warn 诊断）: %d %s", res.Exit, res.Stdout)
	}
	foundDiag := false
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-RS-006" && d.Path == "src/lib.rs" && d.Line == 3 {
			foundDiag = true
		}
	}
	if !foundDiag {
		t.Fatalf("Xtensa Clippy 原生诊断未映射: %+v", rep.Diagnostics)
	}
	execOK := false
	for _, ex := range rep.Executions {
		if ex.Tool == "clippy" && ex.Operation == "clippy" && ex.ActualMode == "native" &&
			ex.ToolchainTarget == target && ex.Source == "project-local" && ex.ParseStatus == "ok_json" && ex.ValidDiagnostics >= 1 {
			execOK = true
		}
	}
	if !execOK {
		t.Fatalf("应记录自定义 Rust Clippy 执行证据: %+v", rep.Executions)
	}
	// X20：项目隔离 RUSTUP_HOME/CARGO_HOME 与 target 参数。
	logData := mustRead(t, logFile)
	absRoot, _ := filepath.Abs(root)
	for _, want := range []string{
		"--target " + target,
		"RUSTUP_HOME=" + filepath.Join(absRoot, ".tools", "rustup"),
		"CARGO_HOME=" + filepath.Join(absRoot, ".tools", "cargo"),
		"RUSTC=" + realPathForTest(t, rustc),
	} {
		if !strings.Contains(logData, want) {
			t.Fatalf("隔离执行环境/参数缺少 %q:\n%s", want, logData)
		}
	}
	if strings.Contains(logData, sentinelCargo) {
		t.Fatalf("不得使用系统 CARGO_HOME/RUSTUP_HOME: %s", logData)
	}
}

// TestX19RustToolchainRejections 验证自定义别名未允许、未知通道与目标能力不支持均拒绝且不执行。
func TestX19RustToolchainRejections(t *testing.T) {
	target := "xtensa-esp32s3-none-elf"
	// allow_custom=false。
	root, _, _, _ := setupRustToolchainWorkspace(t, target, false)
	env := envWithoutPath(t.TempDir())
	res := runYofut(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 || !strings.Contains(failureTextM61(rep), "allow_custom") {
		t.Fatalf("自定义别名未 allow_custom 应拒绝: %d %s", res.Exit, res.Stdout)
	}
	// 未知通道。
	cfg := strings.Replace(mustRead(t, filepath.Join(root, ".yofut.toml")), `channel = "demo-esp-1.90.0.0"`, `channel = "nightly"`, 1)
	writeFile(t, root, ".yofut.toml", cfg)
	res = runYofut(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 || !strings.Contains(failureTextM61(rep), "不支持的 Rust 通道") {
		t.Fatalf("未知预览通道应拒绝: %d %s", res.Exit, res.Stdout)
	}
	// 目标能力不支持。
	root2, rustc2, cargo2, clippy2 := setupRustToolchainWorkspace(t, "unsupported-target-xyz", true)
	approveTool(t, root2, "rustc", rustc2)
	approveTool(t, root2, "cargo", cargo2)
	approveTool(t, root2, "clippy", clippy2)
	log2 := filepath.Join(t.TempDir(), "rust2.log")
	env2 := envWithoutPath(t.TempDir())
	env2 = setEnv(env2, "YOFUT_FAKE_RUST_LOG", log2)
	res = runYofut(t, root2, env2, "check", "--mode", "native", "--format", "json", "--root", root2)
	rep = parseM61(t, res.Stdout)
	if res.Exit != 2 || !strings.Contains(failureTextM61(rep), "不支持目标") {
		t.Fatalf("定制目标不支持应拒绝: %d %s", res.Exit, res.Stdout)
	}
	if _, err := os.Stat(log2); err == nil {
		t.Fatal("目标能力校验失败后不得执行 cargo clippy")
	}
}

func failureTextM61(rep m61Report) string {
	var parts []string
	for _, f := range rep.Failures {
		parts = append(parts, f.Kind+":"+f.Message)
	}
	return strings.Join(parts, "\n")
}

// TestX22TranslationUnitWarningAggregation 验证交叉编译器未批准告警按翻译单元聚合且只输出一次。
func TestX22TranslationUnitWarningAggregation(t *testing.T) {
	root := writePIOProjectNoFramework(t, "esp32s3")
	for i := 1; i <= 3; i++ {
		writeFile(t, root, fmt.Sprintf("src/unit%d.c", i), fmt.Sprintf("int f%d(void){return %d;}\n", i, i))
	}
	pkgDir := t.TempDir()
	compilerBytes := mustReadBytes(t, buildFakeTool(t, "cc", fakeCrossGCCSource("xtensa-esp32s3-elf-gcc 8.4.0", "xtensa-esp32s3-elf", "")))
	comp := filepath.Join(pkgDir, "toolchain-xtensa-esp32s3", "bin", fakeCompilerName("xtensa-esp32s3-elf"))
	if err := os.MkdirAll(filepath.Dir(comp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(comp, compilerBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	// 未批准：auto 保留基础分析并输出一次聚合警告。
	env := m61BaseEnv(t)
	env = setEnv(env, "PLATFORMIO_PACKAGES_DIR", pkgDir)
	res := runYofutEnv(t, root, env, "check", "--mode", "auto", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("auto 未批准交叉编译器应降级而非失败: %d %s", res.Exit, res.Stdout)
	}
	if len(rep.Warnings) != 1 {
		t.Fatalf("应聚合为 1 条警告: %+v", rep.Warnings)
	}
	w := rep.Warnings[0]
	if w.Engine != "gcc.syntax" || !strings.Contains(w.Title, "已发现 ESP32-S3 交叉编译器，尚未批准") ||
		w.Count != 4 || !strings.Contains(w.Impact, "影响 4 个翻译单元，已使用基础分析") {
		t.Fatalf("翻译单元警告内容/计数不符: %+v", w)
	}
	obsOK := false
	for _, o := range rep.Observations {
		if o.Ecosystem == "platformio" && o.MCU == "ESP32-S3" && !o.Approved {
			obsOK = true
		}
	}
	if !obsOK {
		t.Fatalf("未批准工具链观测应标 Approved=false: %+v", rep.Observations)
	}
	// 终端只输出一次聚合警告与一次树节点。
	tres := runYofutEnv(t, root, env, "check", "--mode", "auto", "--format", "text", "--progress", "none", "--width", "300", "--root", root)
	tplain := stripANSI(tres.Stdout)
	for _, want := range []string{"PlatformIO", "Environment", "app", "MCU", "ESP32-S3", "Architecture", "Xtensa", "Toolchain", "xtensa-esp32s3-elf", "⚠ gcc.syntax", "已发现 ESP32-S3 交叉编译器，尚未批准", "影响 4 个翻译单元，已使用基础分析"} {
		if !strings.Contains(tplain, want) {
			t.Fatalf("终端树/警告缺少 %q:\n%s", want, tplain)
		}
	}
	if strings.Count(tplain, "已发现 ESP32-S3 交叉编译器，尚未批准") != 1 {
		t.Fatalf("聚合警告应仅出现一次:\n%s", tplain)
	}
	if strings.Count(tplain, "影响 4 个翻译单元") != 1 {
		t.Fatalf("影响范围应仅出现一次:\n%s", tplain)
	}
}

// TestX23RustDiagnosticDuplicateAudit 验证大量重复 Clippy 诊断去重与误报审计分母记录。
func TestX23RustDiagnosticDuplicateAudit(t *testing.T) {
	target := "xtensa-esp32s3-none-elf"
	root, rustc, cargo, clippy := setupRustToolchainWorkspace(t, target, true)
	approveTool(t, root, "rustc", rustc)
	approveTool(t, root, "cargo", cargo)
	approveTool(t, root, "clippy", clippy)
	logFile := filepath.Join(t.TempDir(), "rust23.log")
	env := envWithoutPath(t.TempDir())
	env = setEnv(env, "YOFUT_FAKE_RUST_LOG", logFile)
	env = setEnv(env, "YOFUT_FAKE_RUST_DUP", "3442")
	res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 0 {
		t.Fatalf("重复 warn 诊断应去重后保持退出码 0: %d %s", res.Exit, res.Stdout)
	}
	count := 0
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-RS-006" && d.Path == "src/lib.rs" && d.Line == 3 {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("3442 条重复诊断应去重为 1 条，实际 %d", count)
	}
	seen := map[string]int{}
	for _, d := range rep.Diagnostics {
		key := fmt.Sprintf("%s|%s|%d|%d|%s|%s", d.ID, d.Path, d.Line, d.Column, d.Project, d.Target)
		seen[key]++
		if seen[key] > 1 {
			t.Fatalf("最终报告存在重复诊断: %s", key)
		}
	}
	execSeen := false
	for _, ex := range rep.Executions {
		if ex.Tool == "clippy" {
			execSeen = true
			if ex.ValidDiagnostics > 1 {
				t.Fatalf("执行证据有效诊断应为去重后数量，实际 %d", ex.ValidDiagnostics)
			}
		}
	}
	if !execSeen {
		t.Fatal("缺少 Rust Clippy 执行证据")
	}
	// 审计记录：合成 3442 条重复，保留 1；真实样本分母未授权。
	t.Logf("X23-AUDIT rule=YF-RS-006 emitted=3442 retained=%d duplicates=%d unknown=0 real_sample_denominator=unknown(未授权真实样本)", count, 3442-count)
	var auditOut []byte
	auditOut, _ = json.MarshalIndent(map[string]any{
		"rule": "YF-RS-006", "emitted": 3442, "retained": count, "duplicates": 3442 - count,
		"falsePositiveClaims": 0, "unknown": 0, "realSampleDenominator": "unknown",
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(t.TempDir(), "x23-audit.json"), auditOut, 0o644); err != nil {
		t.Fatal(err)
	}
}

func realPathForTest(t *testing.T, p string) string {
	t.Helper()
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
