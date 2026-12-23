// Package tests 提供基于编译产物黑盒执行的验收测试工具函数。
//
// 文件类型：验收测试公共夹具
//
// 用法：
//
//	func TestX(t *testing.T) { res := runYofut(t, dir, nil, "version") }
package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error
)

// TestMain 在测试开始前构建一次 yofut 二进制并结束后清理。
func TestMain(m *testing.M) {
	code := m.Run()
	if builtBin != "" {
		_ = os.RemoveAll(filepath.Dir(builtBin))
	}
	os.Exit(code)
}

// repoRoot 返回仓库根目录绝对路径。
func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("解析仓库根失败: %v", err)
	}
	return abs
}

// yofutBin 返回已构建的二进制路径，首次调用时执行一次 go build。
func yofutBin(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		root, err := filepath.Abs("..")
		if err != nil {
			buildErr = err
			return
		}
		tmp, err := os.MkdirTemp("", "yofut-test-bin-")
		if err != nil {
			buildErr = err
			return
		}
		name := "yofut"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := filepath.Join(tmp, name)
		cmd := exec.Command("go", "build", "-o", bin, "./cmd/yofut")
		cmd.Dir = root
		cmd.Env = setEnv(os.Environ(), "GOTOOLCHAIN", "local")
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("构建 yofut 失败: %v\n%s", err, out)
			return
		}
		builtBin = bin
	})
	if buildErr != nil {
		t.Fatalf("%v", buildErr)
	}
	return builtBin
}

// runResult 保存子进程输出与退出码。
type runResult struct {
	Stdout string
	Stderr string
	Exit   int
}

// runYofut 在指定目录执行编译后的二进制并返回输出与退出码。
func runYofut(t *testing.T, dir string, env []string, args ...string) runResult {
	t.Helper()
	return runBinary(t, yofutBin(t), dir, env, args...)
}

// runBinary 使用指定可执行文件运行命令，保留真实退出码。
func runBinary(t *testing.T, bin, dir string, env []string, args ...string) runResult {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	if env == nil {
		cmd.Env = os.Environ()
	} else {
		cmd.Env = env
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			t.Fatalf("执行 %s 失败: %v", bin, err)
		}
	}
	return runResult{Stdout: outBuf.String(), Stderr: errBuf.String(), Exit: code}
}

// writeFile 在目录下写入使用 LF 的文本文件，自动创建父目录。
func writeFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入文件 %s 失败: %v", rel, err)
	}
	return path
}

// newGoModule 创建带 go.mod 的临时 Go 模块目录。
// currentGoSeries 返回当前运行 Go 的主次版本，供测试夹具保持与运行工具链同系列。
func currentGoSeries() string {
	v := strings.TrimPrefix(runtime.Version(), "go")
	parts := strings.Split(v, ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return "1.26"
}

func newGoModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo "+currentGoSeries()+"\n")
	return dir
}

// initStarter 在临时模块内初始化 starter-go 并断言成功。
func initStarter(t *testing.T, dir string) {
	t.Helper()
	res := runYofut(t, dir, nil, "init", "--preset", "starter-go", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("init starter-go 失败: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
}

// jsonReport 是验收测试读取 JSON 报告的最小结构。
type jsonReport struct {
	Schema          int    `json:"schema"`
	Mode            string `json:"mode"`
	ReleaseEligible bool   `json:"releaseEligible"`
	ExitCode        int    `json:"exitCode"`
	Notice          string `json:"notice"`
	LockDigest      string `json:"lockDigest"`
	Coverage        []struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Files  int    `json:"files"`
		Reason string `json:"reason"`
	} `json:"coverage"`
	Diagnostics []struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Column   int    `json:"column"`
		Symbol   string `json:"symbol"`
		Message  string `json:"message"`
		Remedy   string `json:"remedy"`
		Engine   string `json:"engine"`
	} `json:"diagnostics"`
	Summary struct {
		Forbid   int `json:"forbid"`
		Error    int `json:"error"`
		Warn     int `json:"warn"`
		Failures int `json:"failures"`
	} `json:"summary"`
	Failures []struct {
		Kind    string `json:"kind"`
		Rule    string `json:"rule"`
		Path    string `json:"path"`
		Message string `json:"message"`
	} `json:"failures"`
	Skipped []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	Tools []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"tools"`
	Exceptions struct {
		Hits int `json:"hits"`
	} `json:"exceptions"`
	Baseline struct {
		Hits int `json:"hits"`
	} `json:"baseline"`
}

// decodeReport 解析单个 JSON 对象并校验没有额外尾随内容。
func decodeReport(t *testing.T, stdout string) jsonReport {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var rep jsonReport
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("JSON 报告解析失败: %v\n原始输出:\n%s", err, stdout)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("JSON 输出含额外内容: %v", err)
	}
	if rep.Schema != 1 {
		t.Fatalf("JSON schema=%d，期望 1", rep.Schema)
	}
	return rep
}

// mustContains 断言字符串包含指定子串。
func mustContains(t *testing.T, label, text, sub string) {
	t.Helper()
	if !strings.Contains(text, sub) {
		t.Fatalf("%s 期望包含 %q，实际为:\n%s", label, sub, text)
	}
}

// setEnv 覆盖环境变量指定键（Windows 键名大小写不敏感）。
func setEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		name := item
		if idx := strings.Index(item, "="); idx >= 0 {
			name = item[:idx]
		}
		if strings.EqualFold(name, key) {
			continue
		}
		out = append(out, item)
	}
	return append(out, key+"="+value)
}

// envWithoutPath 构造移除 PATH 并指向指定目录的环境，用于工具缺失或损坏测试。
func envWithoutPath(pathValue string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+1)
	for _, item := range base {
		name := item
		if idx := strings.Index(item, "="); idx >= 0 {
			name = item[:idx]
		}
		if strings.EqualFold(name, "PATH") {
			continue
		}
		out = append(out, item)
	}
	return append(out, "PATH="+pathValue)
}

// copyTree 递归复制目录内容用于规则注入测试。
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("复制目录 %s 失败: %v", src, err)
	}
}

// TSCONFIG 是合成 TypeScript 项目的有效严格配置。
const TSCONFIG = `{
  "compilerOptions": {
    "strict": true,
    "noImplicitReturns": true,
    "exactOptionalPropertyTypes": true
  }
}
`

// nextMajorGoVersion 返回当前 Go 系列的下一主/次版本（用于测试“最低版本高于本机工具”）。
func nextMajorGoVersion() string {
	parts := strings.Split(currentGoSeries(), ".")
	if len(parts) == 2 {
		var major, minor int
		if _, err := fmt.Sscanf(parts[0]+"."+parts[1], "%d.%d", &major, &minor); err == nil {
			return fmt.Sprintf("%d.%d.0", major, minor+1)
		}
	}
	return "99.0.0"
}
