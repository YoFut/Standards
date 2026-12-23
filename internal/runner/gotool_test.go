// 本文件验证工具环境键覆盖与已选 Go 可执行文件被真实调用。
package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func envKeysFold(env []string, key string) []string {
	var out []string
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.EqualFold(kv[:i], key) {
			out = append(out, kv[i+1:])
		}
	}
	return out
}

func TestSetEnvWindowsCaseInsensitive(t *testing.T) {
	env := []string{"Path=old", "OTHER=1"}
	out := setEnv(env, "PATH", "new")
	vals := envKeysFold(out, "PATH")
	if runtime.GOOS == "windows" {
		if len(vals) != 1 || vals[0] != "new" {
			t.Fatalf("Windows 下应覆盖原有 Path 且不产生重复: %v", out)
		}
	} else {
		if len(vals) != 2 {
			t.Fatalf("非 Windows 下大小写敏感，应新增 PATH: %v", out)
		}
	}
	if len(envKeysFold(out, "OTHER")) != 1 {
		t.Fatalf("其他变量应保留: %v", out)
	}
}

func TestWithGoBinPathPrependsSelectedGo(t *testing.T) {
	dir := t.TempDir()
	name := "go"
	if runtime.GOOS == "windows" {
		name = "go.exe"
	}
	fake := filepath.Join(dir, name)
	if err := os.WriteFile(fake, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	err := withGoBinPath(fake, func(string) error {
		got, lerr := exec.LookPath("go")
		if lerr != nil {
			t.Fatalf("应能在临时 PATH 中找到 go: %v", lerr)
		}
		if realPathForTest(t, got) != realPathForTest(t, fake) {
			t.Fatalf("应解析到已选 go 可执行文件: got=%s want=%s", got, fake)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PATH") != oldPath {
		t.Fatalf("调用后必须恢复进程 PATH")
	}
}

func realPathForTest(t *testing.T, p string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		abs, _ := filepath.Abs(p)
		return abs
	}
	abs, _ := filepath.Abs(real)
	return abs
}
