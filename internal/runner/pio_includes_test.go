// 本文件验证 PlatformIO 组件/库/SDK include 发现与 platformio.ini 解析。
package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func touchFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPIOCompileContextIncludesComponentsLibdepsAndSDK(t *testing.T) {
	root := t.TempDir()
	pkgRoot := t.TempDir()
	t.Setenv("PLATFORMIO_PACKAGES_DIR", pkgRoot)
	// 项目组件/库目录。
	compInc := filepath.Join(root, "components", "revc_audio", "include")
	libSrc := filepath.Join(root, "lib", "LocalLib", "src")
	depSrc := filepath.Join(root, ".pio", "libdeps", "demo", "Dep", "src")
	touchFile(t, filepath.Join(compInc, "audio_engine.h"), "//")
	touchFile(t, filepath.Join(libSrc, "local.h"), "//")
	touchFile(t, filepath.Join(root, "lib", "LocalLib", "qrcodegen.h"), "//")
	touchFile(t, filepath.Join(depSrc, "dep.h"), "//")
	touchFile(t, filepath.Join(root, "include", "keep.h"), "//")
	touchFile(t, filepath.Join(root, "src", "main.cpp"), "#include <soc/soc_caps.h>\n#include <freertos/FreeRTOS.h>\n#include <mbedtls/sha256.h>\n#include <cJSON.h>\n#include \"FreeRTOSConfig.h\"\nint x;\n")
	// 框架包与 SDK 头。
	fw := filepath.Join(pkgRoot, "framework-arduinoespressif32")
	touchFile(t, filepath.Join(fw, "cores", "esp32", "Arduino.h"), "//")
	touchFile(t, filepath.Join(fw, "variants", "esp32s3", "pins.h"), "//")
	freertos := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "freertos", "include")
	cjson := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "json", "cJSON")
	sdkconfig := filepath.Join(fw, "tools", "sdk", "esp32s3", "qio_qspi", "include")
	socInc := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "soc", "esp32s3", "include")
	mbedInc := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "mbedtls", "mbedtls", "include")
	freertosConfig := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "freertos", "include", "esp_additions", "freertos")
	touchFile(t, filepath.Join(freertos, "freertos", "FreeRTOS.h"), "//")
	touchFile(t, filepath.Join(cjson, "cJSON.h"), "//")
	touchFile(t, filepath.Join(sdkconfig, "sdkconfig.h"), "//")
	touchFile(t, filepath.Join(socInc, "soc", "soc_caps.h"), "//")
	touchFile(t, filepath.Join(mbedInc, "mbedtls", "sha256.h"), "//")
	touchFile(t, filepath.Join(freertosConfig, "FreeRTOSConfig.h"), "//")

	env := &PIOEnv{
		Name: "demo", Framework: []string{"arduino"}, MCU: "esp32s3", Variant: "esp32s3",
		MemoryType: "qio_qspi", LibExtraDirs: []string{"components"},
	}
	ctx := BuildPIOCompileContext(root, &PIOInfo{Root: root}, env)
	if ctx.MissingFramework != "" {
		t.Fatalf("框架解析不应缺失: %s", ctx.MissingFramework)
	}
	has := func(dir string) bool {
		for _, d := range ctx.IncludeDirs {
			if samePathFold(d, dir) {
				return true
			}
		}
		return false
	}
	for _, want := range []string{filepath.Join(root, "include"), compInc, libSrc, filepath.Join(root, "lib", "LocalLib"), depSrc, freertos, cjson, sdkconfig, socInc, mbedInc, freertosConfig} {
		if !has(want) {
			t.Fatalf("include 目录缺失 %s\n全部: %v", want, ctx.IncludeDirs)
		}
	}
}

func TestParsePlatformIOMemoryTypeAndLibExtraDirs(t *testing.T) {
	root := t.TempDir()
	touchFile(t, filepath.Join(root, "platformio.ini"), `[env:demo]
platform = espressif32
board = demo-board
framework = arduino
lib_extra_dirs = components
board_build.arduino.memory_type = qio_qspi
`)
	info, err := ParsePlatformIO(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Envs) != 1 {
		t.Fatalf("环境数量异常: %+v", info.Envs)
	}
	e := info.Envs[0]
	if e.MemoryType != "qio_qspi" {
		t.Fatalf("memory_type 未解析: %+v", e)
	}
	if len(e.LibExtraDirs) != 1 || e.LibExtraDirs[0] != "components" {
		t.Fatalf("lib_extra_dirs 未解析: %+v", e.LibExtraDirs)
	}
}

func TestPIOBuildSrcFilterSelectsEnvironment(t *testing.T) {
	if !buildSrcFilterAllows([]string{"+<revc/*.cpp>", "+<ble_frames.cpp>", "-<demo/*>"}, "src/revc/main.cpp") {
		t.Fatal("revc 文件应选中")
	}
	if buildSrcFilterAllows([]string{"+<revc/*.cpp>", "+<ble_frames.cpp>"}, "src/demo/main.cpp") {
		t.Fatal("未匹配正include 的文件应排除")
	}
	if !buildSrcFilterAllows([]string{"-<demo/*>"}, "src/revc/main.cpp") {
		t.Fatal("仅排除规则时其余文件应保留")
	}
	if !buildSrcFilterAllows([]string{"+<revc/*.cpp>"}, "components/x/src/a.cpp") {
		t.Fatal("src 之外组件文件不受 build_src_filter 限制")
	}
	pio := &PIOInfo{
		Primary: &PIOEnv{Name: "revc", BuildSrcFilter: []string{"+<revc/*.cpp>"}, Active: true},
		Envs: []PIOEnv{
			{Name: "demo", BuildSrcFilter: []string{"+<demo/*.cpp>"}},
			{Name: "revc", BuildSrcFilter: []string{"+<revc/*.cpp>"}, Active: true},
		},
	}
	if env := selectPIOEnvForFile("src/demo/app.cpp", pio); env == nil || env.Name != "demo" {
		t.Fatalf("demo 源文件应选择 demo 环境: %+v", env)
	}
	if env := selectPIOEnvForFile("src/revc/main.cpp", pio); env == nil || env.Name != "revc" {
		t.Fatalf("revc 源文件应保持主环境: %+v", env)
	}
	if env := selectPIOEnvForFile("components/a/src/a.cpp", pio); env == nil || env.Name != "revc" {
		t.Fatalf("组件文件应使用主环境: %+v", env)
	}
}

func TestSiblingCompilerCrossGccToGxx(t *testing.T) {
	dir := t.TempDir()
	name := "xtensa-esp32s3-elf-gcc"
	gxxName := "xtensa-esp32s3-elf-g++"
	if runtime.GOOS == "windows" {
		name += ".exe"
		gxxName += ".exe"
	}
	gcc := filepath.Join(dir, name)
	gxx := filepath.Join(dir, gxxName)
	touchFile(t, gcc, "")
	touchFile(t, gxx, "")
	got := siblingCompiler(gcc, "g++")
	if !samePathFold(got, gxx) {
		t.Fatalf("C++ 应复用同工具链 g++: got=%s want=%s", got, gxx)
	}
}

func TestStandardHeadersNotResolvedFromSDKOverrides(t *testing.T) {
	root := t.TempDir()
	pkgRoot := t.TempDir()
	t.Setenv("PLATFORMIO_PACKAGES_DIR", pkgRoot)
	fw := filepath.Join(pkgRoot, "framework-arduinoespressif32")
	touchFile(t, filepath.Join(fw, "cores", "esp32", "Arduino.h"), "//")
	platformInc := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "newlib", "platform_include")
	touchFile(t, filepath.Join(platformInc, "errno.h"), "//")
	touchFile(t, filepath.Join(platformInc, "time.h"), "//")
	touchFile(t, filepath.Join(platformInc, "sys", "time.h"), "//")
	touchFile(t, filepath.Join(platformInc, "esp_newlib.h"), "//")
	// 项目代码只 include 标准名与 esp_newlib；不应把 platform_include/sys 或 lwip 加入 -I。
	lwipInc := filepath.Join(fw, "tools", "sdk", "esp32s3", "include", "lwip", "lwip", "src", "include", "lwip")
	touchFile(t, filepath.Join(lwipInc, "errno.h"), "//")
	touchFile(t, filepath.Join(root, "src", "main.cpp"), "#include <errno.h>\n#include <time.h>\n#include \"esp_newlib.h\"\nint x;\n")
	env := &PIOEnv{Name: "demo", Framework: []string{"arduino"}, MCU: "esp32s3", MemoryType: "qio_qspi"}
	ctx := BuildPIOCompileContext(root, &PIOInfo{Root: root}, env)
	has := func(dir string) bool {
		for _, d := range ctx.IncludeDirs {
			if samePathFold(d, dir) {
				return true
			}
		}
		return false
	}
	if !has(platformInc) {
		t.Fatalf("应通过 esp_newlib.h 加入 platform_include: %v", ctx.IncludeDirs)
	}
	if has(filepath.Join(platformInc, "sys")) {
		t.Fatalf("不应将 platform_include/sys 作为 include 根（会遮蔽 <time.h>）")
	}
	if has(lwipInc) {
		t.Fatalf("不应将 lwip 目录作为 include 根（会遮蔽 <errno.h>）")
	}
}
