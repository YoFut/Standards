// Package packaging 构建并校验本地候选发行包（Windows zip、Linux tar.gz 与 SHA256SUMS）。
//
// 文件类型：本地候选打包核心
//
// 用法：
//
//	res, err := packaging.BuildLocal(repoRoot, outDir, "0.1.0-dev")
package packaging

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Artifact 描述一个生成的发行归档。
type Artifact struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Result 描述一次本地打包结果。
type Result struct {
	Version    string     `json:"version"`
	OutDir     string     `json:"outDir"`
	Artifacts  []Artifact `json:"artifacts"`
	SHA256SUMS string     `json:"sha256sums"`
}

// forbiddenMarkers 是公开归档中禁止出现的合成私有标记。
var forbiddenMarkers = [][]byte{
	[]byte("SYNTHETIC_PRIVATE_MARKER"),
	[]byte("EX-API-001"),
	[]byte("EX-GO-001"),
}

// BuildLocal 交叉构建 Windows/Linux 二进制并生成归档与摘要，不修改仓库源码。
//
// 参数：
//   - root：Standards 仓库根目录
//   - outDir：输出目录，通常位于已忽略的 .tmp_overnight/ 下
//   - version：版本标识，写入归档名与说明
func BuildLocal(root, outDir, version string) (*Result, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	outAbs, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outAbs, 0o755); err != nil {
		return nil, fmt.Errorf("创建输出目录失败: %w", err)
	}
	readme, err := os.ReadFile(filepath.Join(rootAbs, "packaging", "README.md"))
	if err != nil {
		return nil, fmt.Errorf("读取打包说明失败: %w", err)
	}
	license, err := os.ReadFile(filepath.Join(rootAbs, "LICENSE"))
	if err != nil {
		return nil, fmt.Errorf("读取许可证失败: %w", err)
	}
	notices, err := collectNotices(rootAbs)
	if err != nil {
		return nil, err
	}
	buildTmp, err := os.MkdirTemp("", "yofut-package-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(buildTmp)
	winBin := filepath.Join(buildTmp, "yofut.exe")
	linuxBin := filepath.Join(buildTmp, "yofut")
	if err := goBuild(rootAbs, "windows", "amd64", winBin, version); err != nil {
		return nil, err
	}
	if err := goBuild(rootAbs, "linux", "amd64", linuxBin, version); err != nil {
		return nil, err
	}
	winBytes, err := os.ReadFile(winBin)
	if err != nil {
		return nil, err
	}
	linuxBytes, err := os.ReadFile(linuxBin)
	if err != nil {
		return nil, err
	}
	// 扫描公开归档文件内容，禁止混入合成私有标记。
	for name, data := range map[string][]byte{
		"README.md": readme, "LICENSE": license, "THIRD_PARTY_NOTICES.txt": notices,
		"yofut.exe": winBytes, "yofut": linuxBytes,
	} {
		for _, marker := range forbiddenMarkers {
			if bytes.Contains(data, marker) {
				return nil, fmt.Errorf("归档文件 %s 含禁止的私有标记 %q", name, string(marker))
			}
		}
	}
	zipName := fmt.Sprintf("yofut_%s_windows_amd64.zip", version)
	tgzName := fmt.Sprintf("yofut_%s_linux_amd64.tar.gz", version)
	zipPath := filepath.Join(outAbs, zipName)
	tgzPath := filepath.Join(outAbs, tgzName)
	if err := writeZip(zipPath, []archiveEntry{
		{"README.md", readme, 0o644},
		{"LICENSE", license, 0o644},
		{"THIRD_PARTY_NOTICES.txt", notices, 0o644},
		{"yofut.exe", winBytes, 0o755},
	}); err != nil {
		return nil, err
	}
	if err := writeTarGz(tgzPath, []archiveEntry{
		{"README.md", readme, 0o644},
		{"LICENSE", license, 0o644},
		{"THIRD_PARTY_NOTICES.txt", notices, 0o644},
		{"yofut", linuxBytes, 0o755},
	}); err != nil {
		return nil, err
	}
	sums, artifacts, err := writeSums(outAbs, []string{zipName, tgzName})
	if err != nil {
		return nil, err
	}
	for i := range artifacts {
		artifacts[i].Path = filepath.ToSlash(filepath.Join(filepath.Base(outAbs), artifacts[i].Name))
	}
	return &Result{Version: version, OutDir: outAbs, Artifacts: artifacts, SHA256SUMS: sums}, nil
}

// archiveEntry 表示归档中的单个条目。
type archiveEntry struct {
	name string
	data []byte
	mode int64
}

// goBuild 以指定 GOOS/GOARCH 离线构建 CLI。
func goBuild(root, goos, goarch, out, version string) error {
	args := []string{"build", "-trimpath"}
	if version != "" {
		invalid := false
		for _, r := range version {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '"' || r == '\'' || r == '`' {
				invalid = true
				break
			}
		}
		if invalid {
			return fmt.Errorf("版本标识含非法字符: %q", version)
		}
		args = append(args, "-ldflags=-X=main.toolVersion="+version)
	}
	args = append(args, "-o", out, "./cmd/yofut")
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	env := os.Environ()
	env = setEnv(env, "GOOS", goos)
	env = setEnv(env, "GOARCH", goarch)
	env = setEnv(env, "CGO_ENABLED", "0")
	env = setEnv(env, "GOTOOLCHAIN", "local")
	env = setEnv(env, "GOPROXY", "off")
	cmd.Env = env
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("构建 %s/%s 失败: %v\n%s", goos, goarch, err, truncateOutput(string(output)))
	}
	return nil
}

// setEnv 覆盖环境变量键值。
func setEnv(env []string, key, val string) []string {
	out := make([]string, 0, len(env)+1)
	prefix := key + "="
	for _, item := range env {
		if strings.HasPrefix(strings.ToUpper(item), strings.ToUpper(prefix)) {
			continue
		}
		out = append(out, item)
	}
	return append(out, prefix+val)
}

// collectNotices 汇总 Go 工具链与模块依赖的许可证文本。
func collectNotices(root string) ([]byte, error) {
	var b strings.Builder
	b.WriteString("YoFut Standards 第三方许可声明\n\n")
	b.WriteString("本二进制使用 Go 工具链构建；Go 标准库采用 BSD-3-Clause 许可证。\n\n")
	// Go 许可证。
	goEnv := func(key string) string {
		out, err := exec.Command("go", "env", key).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	if gr := goEnv("GOROOT"); gr != "" {
		if data, err := os.ReadFile(filepath.Join(gr, "LICENSE")); err == nil {
			b.WriteString("=== Go 工具链 ===\n")
			b.Write(data)
			b.WriteString("\n")
		}
	}
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = root
	cmd.Env = setEnv(os.Environ(), "GOTOOLCHAIN", "local")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("读取 go.mod 依赖清单失败: %v\n%s", err, truncateOutput(string(out)))
	}
	var modFile struct {
		Require []struct {
			Path     string `json:"Path"`
			Version  string `json:"Version"`
			Indirect bool   `json:"Indirect"`
		} `json:"Require"`
	}
	if err := json.Unmarshal(out, &modFile); err != nil {
		return nil, fmt.Errorf("解析 go.mod 依赖清单失败: %w", err)
	}
	modCache := goEnv("GOMODCACHE")
	sort.Slice(modFile.Require, func(i, j int) bool { return modFile.Require[i].Path < modFile.Require[j].Path })
	for _, m := range modFile.Require {
		fmt.Fprintf(&b, "=== %s %s ===\n", m.Path, m.Version)
		licenseFound := false
		if modCache != "" {
			dir := filepath.Join(modCache, escapeModulePath(m.Path)+"@"+escapeModulePath(m.Version))
			if entries, err := os.ReadDir(dir); err == nil {
				for _, e := range entries {
					name := strings.ToLower(e.Name())
					if strings.HasPrefix(name, "license") || strings.HasPrefix(name, "copying") {
						if data, rerr := os.ReadFile(filepath.Join(dir, e.Name())); rerr == nil {
							b.Write(data)
							if len(data) > 0 && data[len(data)-1] != '\n' {
								b.WriteString("\n")
							}
							licenseFound = true
						}
					}
				}
			}
		}
		if !licenseFound {
			b.WriteString("许可信息请参见该模块发布页。\n")
		}
		b.WriteString("\n")
	}
	return []byte(b.String()), nil
}

// escapeModulePath 按 Go 模块缓存规则转义大写字母。
func escapeModulePath(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r + ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncateOutput 截断构建输出。
func truncateOutput(s string) string {
	if len(s) > 2000 {
		return s[:2000] + "..."
	}
	return s
}

// writeZip 写出确定性 zip 归档并设置可执行权限位。
func writeZip(path string, entries []archiveEntry) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.Modified = time.Unix(0, 0).UTC()
		h.SetMode(os.FileMode(e.mode))
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := w.Write(e.data); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

// writeTarGz 写出确定性 tar.gz 归档，保留可执行权限。
func writeTarGz(path string, entries []archiveEntry) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	gz.Header.ModTime = time.Unix(0, 0).UTC()
	gz.Header.OS = 255
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.data)), ModTime: time.Unix(0, 0).UTC(), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(e.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Close()
}

// writeSums 计算归档摘要并写入 SHA256SUMS。
func writeSums(dir string, names []string) (string, []Artifact, error) {
	sort.Strings(names)
	var b strings.Builder
	var artifacts []Artifact
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", nil, err
		}
		sum := sha256.Sum256(data)
		hexSum := hex.EncodeToString(sum[:])
		fmt.Fprintf(&b, "%s  %s\n", hexSum, name)
		st, _ := os.Stat(path)
		size := int64(0)
		if st != nil {
			size = st.Size()
		}
		artifacts = append(artifacts, Artifact{Name: name, Size: size, SHA256: hexSum})
	}
	sumsPath := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(b.String()), 0o644); err != nil {
		return "", nil, err
	}
	return filepath.ToSlash(sumsPath), artifacts, nil
}

// VerifyDistribution 校验输出目录中的 SHA256SUMS 与归档条目、权限和路径安全。
func VerifyDistribution(dir string) ([]Artifact, error) {
	dirAbs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	sumsData, err := os.ReadFile(filepath.Join(dirAbs, "SHA256SUMS"))
	if err != nil {
		return nil, fmt.Errorf("读取 SHA256SUMS 失败: %w", err)
	}
	var artifacts []Artifact
	for _, line := range strings.Split(strings.TrimSpace(string(sumsData)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("SHA256SUMS 行格式错误: %q", line)
		}
		path := filepath.Join(dirAbs, fields[1])
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取归档 %s 失败: %w", fields[1], err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != fields[0] {
			return nil, fmt.Errorf("归档 %s 摘要与 SHA256SUMS 不一致", fields[1])
		}
		entries, err := inspectArchive(path)
		if err != nil {
			return nil, err
		}
		required := []string{"README.md", "LICENSE", "THIRD_PARTY_NOTICES.txt"}
		if strings.HasSuffix(fields[1], ".zip") {
			required = append(required, "yofut.exe")
		} else {
			required = append(required, "yofut")
		}
		for _, req := range required {
			info, ok := entries[req]
			if !ok {
				return nil, fmt.Errorf("归档 %s 缺少条目 %s", fields[1], req)
			}
			if req == "yofut" && info.mode&0o111 == 0 {
				return nil, fmt.Errorf("归档 %s 的 Linux 可执行文件缺少执行权限", fields[1])
			}
		}
		if len(entries) != len(required) {
			return nil, fmt.Errorf("归档 %s 包含未列明条目", fields[1])
		}
		for name := range entries {
			if strings.HasPrefix(name, "/") || strings.Contains(name, "..") || strings.Contains(name, "\\") {
				return nil, fmt.Errorf("归档 %s 含不安全路径 %q", fields[1], name)
			}
		}
		artifacts = append(artifacts, Artifact{Name: fields[1], Path: filepath.ToSlash(path), Size: int64(len(data)), SHA256: fields[0]})
	}
	return artifacts, nil
}

// archiveInfo 表示归档条目摘要。
type archiveInfo struct {
	mode int64
	size int64
}

// inspectArchive 读取 zip 或 tar.gz 条目清单与权限。
func inspectArchive(path string) (map[string]archiveInfo, error) {
	out := map[string]archiveInfo{}
	if strings.HasSuffix(path, ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		for _, f := range zr.File {
			out[f.Name] = archiveInfo{mode: int64(f.Mode().Perm()), size: int64(f.UncompressedSize64)}
		}
		return out, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		out[hdr.Name] = archiveInfo{mode: hdr.Mode, size: hdr.Size}
	}
	return out, nil
}
