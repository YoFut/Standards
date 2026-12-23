// 本文件实现 A16 合成 PlatformIO 主机接入证据与 A18 本地候选包/模板验证。
package tests

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/packaging"
)

// TestA16HostFirmwareExample 验证 PlatformIO 接入示例不递归构建，并给出主机回归证据。
func TestA16HostFirmwareExample(t *testing.T) {
	root := repoRoot(t)
	script := mustRead(t, filepath.Join(root, "examples", "platformio", "tools", "yofut_prelint.py"))
	lower := strings.ToLower(script)
	if strings.Contains(lower, "pio run") || strings.Contains(lower, "platformio run") {
		t.Fatal("PlatformIO 前置钩子禁止递归启动完整构建")
	}
	mustContains(t, "PlatformIO 脚本", script, "yofut")
	// 主机 C 检查回归（不依赖 PlatformIO/Xtensa）。
	dir := t.TempDir()
	writeFile(t, dir, "src/main.c", mustRead(t, filepath.Join(root, "examples", "platformio", "src", "main.c")))
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"c\"]\n\n[project]\nname = \"pio-host\"\ninclude = [\"src/**/*.c\"]\nexclude = []\n")
	// c 预设包含 C007，需要 .su 或显式跳过；宿主回归只检查普通 C 规则集合时提供空预算报告。
	writeFile(t, dir, "stack.su", "src/main.c:3:1:firmware_ready\t16\tstatic\n")
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("PlatformIO 主机 C 回归失败: exit=%d\n%s", res.Exit, res.Stdout)
	}
	if _, err := exec.LookPath("platformio"); err != nil {
		if _, err2 := exec.LookPath("pio"); err2 != nil {
			t.Log("未安装 PlatformIO/Xtensa 工具链：A16 固件 A/B 构建、ELF/map 对照与实板验证未执行，仅记录宿主机接入回归证据")
		}
	}
}

// extractZipTo 将 zip 解压到指定目录并校验条目路径安全。
func extractZipTo(t *testing.T, archivePath, dst string) {
	t.Helper()
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "/") || strings.Contains(f.Name, "..") {
			t.Fatalf("zip 含非法路径: %s", f.Name)
		}
		target := filepath.Join(dst, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(f.Mode().Perm())
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(target, data, mode); err != nil {
			t.Fatal(err)
		}
	}
}

// extractTarGzTo 将 tar.gz 解压到指定目录并保留执行位。
func extractTarGzTo(t *testing.T, archivePath, dst string) {
	t.Helper()
	f, err := os.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(hdr.Name, "/") || strings.Contains(hdr.Name, "..") {
			t.Fatalf("tar 含非法路径: %s", hdr.Name)
		}
		target := filepath.Join(dst, filepath.FromSlash(hdr.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, os.FileMode(hdr.Mode)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestA18PackagingAndTemplates 验证本地候选包归档、摘要、篡改拒绝、中文空格路径冒烟与 CI 模板。
func TestA18PackagingAndTemplates(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	res, err := packaging.BuildLocal(repoRoot(t), out, "0.1.0-dev")
	if err != nil {
		t.Fatalf("本地打包失败: %v", err)
	}
	if len(res.Artifacts) != 2 {
		t.Fatalf("应生成两个平台归档，实际 %+v", res.Artifacts)
	}
	if _, err := packaging.VerifyDistribution(out); err != nil {
		t.Fatalf("归档校验失败: %v", err)
	}
	zipPath := filepath.Join(out, "yofut_0.1.0-dev_windows_amd64.zip")
	tgzPath := filepath.Join(out, "yofut_0.1.0-dev_linux_amd64.tar.gz")
	if _, err := packaging.VerifyDistribution(out); err != nil {
		t.Fatal(err)
	}

	// 中文与空格路径解压并运行 Windows 二进制。
	cnDir := filepath.Join(t.TempDir(), "中文 路径 解压")
	if err := os.MkdirAll(cnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extractZipTo(t, zipPath, cnDir)
	for _, required := range []string{"README.md", "LICENSE", "THIRD_PARTY_NOTICES.txt", "yofut.exe"} {
		if _, err := os.Stat(filepath.Join(cnDir, required)); err != nil {
			t.Fatalf("zip 缺少 %s: %v", required, err)
		}
	}
	exe := filepath.Join(cnDir, "yofut.exe")
	if runtime.GOOS == "windows" {
		ver := runBinary(t, exe, cnDir, nil, "version")
		if ver.Exit != 0 {
			t.Fatalf("解压后 Windows 二进制 version 失败: %+v", ver)
		}
		mustContains(t, "Windows 包版本", ver.Stdout, "windows/amd64")
		rules := runBinary(t, exe, cnDir, nil, "rules")
		if rules.Exit != 0 {
			t.Fatalf("解压后 Windows 二进制 rules 失败: %+v", rules)
		}
		mustContains(t, "Windows 包规则", rules.Stdout, "YF-GO-009")
		// 临时项目检查冒烟。
		proj := newGoModule(t)
		writeFile(t, proj, "service.go", "package service\n\nfunc Serve() error { return nil }\n")
		initRes := runBinary(t, exe, proj, nil, "init", "--preset", "starter-go", "--root", proj)
		if initRes.Exit != 0 {
			t.Fatalf("包内二进制 init 失败: %+v", initRes)
		}
		checkRes := runBinary(t, exe, proj, nil, "check", "--ci", "--frozen", "--format", "json", "--root", proj)
		if checkRes.Exit != 0 {
			t.Fatalf("包内二进制 check 失败: exit=%d %s", checkRes.Exit, checkRes.Stdout)
		}
	}

	// Linux 归档解压与权限校验（可执行位）。
	linuxDir := filepath.Join(t.TempDir(), "Linux 解压 目录")
	if err := os.MkdirAll(linuxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extractTarGzTo(t, tgzPath, linuxDir)
	st, err := os.Stat(filepath.Join(linuxDir, "yofut"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		t.Fatal("Linux 归档可执行文件缺少执行权限")
	}

	// 篡改归档必须被拒绝。
	tamperDir := filepath.Join(t.TempDir(), "tamper")
	if err := os.MkdirAll(tamperDir, 0o755); err != nil {
		t.Fatal(err)
	}
	zdata, _ := os.ReadFile(zipPath)
	if err := os.WriteFile(filepath.Join(tamperDir, filepath.Base(zipPath)), zdata, 0o644); err != nil {
		t.Fatal(err)
	}
	tdata, _ := os.ReadFile(tgzPath)
	if err := os.WriteFile(filepath.Join(tamperDir, filepath.Base(tgzPath)), append(tdata, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	sums, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
	if err := os.WriteFile(filepath.Join(tamperDir, "SHA256SUMS"), sums, 0o644); err != nil {
		t.Fatal(err)
	}
	// 修改校验和文件中的一个归档字节。
	zp := filepath.Join(tamperDir, filepath.Base(zipPath))
	zd, _ := os.ReadFile(zp)
	zd[len(zd)-1] ^= 0xff
	if err := os.WriteFile(zp, zd, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := packaging.VerifyDistribution(tamperDir); err == nil {
		t.Fatal("被篡改的归档必须被摘要校验拒绝")
	}

	// 合成私有标记不得进入归档文件名/内容。
	for _, p := range []string{zipPath, tgzPath} {
		data, _ := os.ReadFile(p)
		if strings.Contains(string(data), "SYNTHETIC_PRIVATE_MARKER") {
			t.Fatalf("归档 %s 含合成私有标记", filepath.Base(p))
		}
	}
	// 摘要文件格式与计算核对。
	sumBytes, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
	for _, line := range strings.Split(strings.TrimSpace(string(sumBytes)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("SHA256SUMS 行非法: %q", line)
		}
		data, _ := os.ReadFile(filepath.Join(out, fields[1]))
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != fields[0] {
			t.Fatalf("SHA256SUMS 摘要不符: %s", fields[1])
		}
	}

	// CI 模板检查：GitHub 与 Gitea 使用相同检查命令且发布依赖完整检查。
	ghCI := mustRead(t, filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	giteaCI := mustRead(t, filepath.Join(repoRoot(t), ".gitea", "workflows", "ci.yml"))
	for _, wanted := range []string{"go test ./...", "go vet ./...", "docs check"} {
		mustContains(t, "GitHub CI", ghCI, wanted)
		mustContains(t, "Gitea CI", giteaCI, wanted)
	}
	ghRel := mustRead(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	mustContains(t, "发布工作流", ghRel, "needs:")
	mustContains(t, "发布工作流", ghRel, "go test ./...")
	if strings.Contains(ghCI, "continue-on-error: true") || strings.Contains(ghRel, "continue-on-error: true") {
		t.Fatal("CI/发布工作流不得允许忽略失败")
	}
}
