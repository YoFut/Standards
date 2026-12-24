// 本文件验证执行策略环境隔离、超时/输出上限与源码只读校验证据。
package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

func envLookup(env []string, key string) (string, bool) {
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.EqualFold(kv[:i], key) {
			return kv[i+1:], true
		}
	}
	return "", false
}

func TestEnvForPolicyAllowlistAndOffline(t *testing.T) {
	t.Setenv("YOFUT_SECRET_TOKEN", "secret-value")
	t.Setenv("YOFUT_POLICY_CUSTOM", "custom-value")
	pol := config.ExecutionConfig{}.WithDefaults()
	env := envForPolicy(pol)
	if _, ok := envLookup(env, "YOFUT_SECRET_TOKEN"); ok {
		t.Fatalf("allowlist 模式不应继承未批准变量")
	}
	if v, ok := envLookup(env, "GOPROXY"); !ok || v != "off" {
		t.Fatalf("应设置 GOPROXY=off: %q %v", v, ok)
	}
	if v, ok := envLookup(env, "GOTOOLCHAIN"); !ok || v != "local" {
		t.Fatalf("应设置 GOTOOLCHAIN=local: %q %v", v, ok)
	}
	if v, ok := envLookup(env, "CARGO_NET_OFFLINE"); !ok || v != "true" {
		t.Fatalf("应设置 CARGO_NET_OFFLINE=true: %q %v", v, ok)
	}
	if v, ok := envLookup(env, "GOWORK"); !ok || v != "off" {
		t.Fatalf("隔离构建应设置 GOWORK=off: %q %v", v, ok)
	}
	// inherit 模式保留自定义变量但仍追加离线禁用。
	inherit := config.ExecutionConfig{EnvironmentInherit: "inherit"}.WithDefaults()
	env = envForPolicy(inherit)
	if v, ok := envLookup(env, "YOFUT_SECRET_TOKEN"); !ok || v != "secret-value" {
		t.Fatalf("inherit 模式应保留环境变量: %q %v", v, ok)
	}
	if v, ok := envLookup(env, "GOPROXY"); !ok || v != "off" {
		t.Fatalf("inherit 模式仍应禁网: %q %v", v, ok)
	}
	// 显式 allowlist 放行指定变量。
	custom := config.ExecutionConfig{EnvironmentAllow: []string{"PATH", "YOFUT_POLICY_CUSTOM"}}.WithDefaults()
	env = envForPolicy(custom)
	if v, ok := envLookup(env, "YOFUT_POLICY_CUSTOM"); !ok || v != "custom-value" {
		t.Fatalf("显式放行变量应继承: %q %v", v, ok)
	}
	if _, ok := envLookup(env, "YOFUT_SECRET_TOKEN"); ok {
		t.Fatalf("未放行变量仍不应继承")
	}
}

func TestDigestMatchedFilesDetectsSourceModification(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.go")
	if err := os.WriteFile(src, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []config.File{{Rel: "a.go", Abs: src}}
	before := digestMatchedFiles(dir, files)
	if err := os.WriteFile(src, []byte("package a // changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after := digestMatchedFiles(dir, files)
	changed := diffFileDigests(before, after)
	if len(changed) != 1 || changed[0] != "a.go" {
		t.Fatalf("应检测到源码变化: %v", changed)
	}
	pe := policyEvidence(config.ExecutionConfig{}.WithDefaults(), true, true)
	ev := strings.Join(pe.NotEnforced, ",")
	if !strings.Contains(ev, "source-readonly") {
		t.Fatalf("源码被修改时应记录未生效限制: %+v", pe)
	}
	pe = policyEvidence(config.ExecutionConfig{}.WithDefaults(), true, false)
	ev = strings.Join(pe.Enforced, ",")
	if !strings.Contains(ev, "source-readonly-verified") {
		t.Fatalf("源码未变应记录已校验: %+v", pe)
	}
}

func TestRunExternalPolicyTimeoutAndOutputLimit(t *testing.T) {
	pol := config.ExecutionConfig{}.WithDefaults()
	pol.TimeoutSeconds = 1
	pol.MaxOutputBytes = 4096
	if err := pol.Validate(); err != nil {
		t.Fatal(err)
	}
	res := runExternal(context.Background(), externalSpec{
		Path:   os.Args[0],
		Args:   []string{"-test.run=TestExecPolicyHelper", "--"},
		Env:    append(os.Environ(), "YOFUT_HELPER_MODE=sleep"),
		Policy: &pol,
	})
	if !res.TimedOut {
		t.Fatalf("超时应被终止: timedout=%v err=%v exit=%d", res.TimedOut, res.Err, res.ExitCode)
	}
	pol2 := config.ExecutionConfig{}.WithDefaults()
	pol2.MaxOutputBytes = 1024
	pol2.TimeoutSeconds = 10
	res = runExternal(context.Background(), externalSpec{
		Path:   os.Args[0],
		Args:   []string{"-test.run=TestExecPolicyHelper", "--"},
		Env:    append(os.Environ(), "YOFUT_HELPER_MODE=flood"),
		Policy: &pol2,
	})
	if !res.OutputExceeded || len(res.Output) > 2048 {
		t.Fatalf("超限输出应被截断并终止: exceeded=%v len=%d", res.OutputExceeded, len(res.Output))
	}
}

func TestExecPolicyHelper(t *testing.T) {
	mode := os.Getenv("YOFUT_HELPER_MODE")
	switch mode {
	case "sleep":
		time.Sleep(5 * time.Second)
	case "flood":
		chunk := strings.Repeat("x", 512)
		for i := 0; i < 1000; i++ {
			_, _ = os.Stdout.WriteString(chunk + "\n")
		}
		time.Sleep(2 * time.Second)
	}
}

func TestAttachExecutionPolicyRecord(t *testing.T) {
	opt := Options{Config: &config.Config{Execution: config.ExecutionConfig{Network: "deny", DependencyDownload: "deny", ToolchainAutoInstall: "deny"}}}
	execs := attachExecutionPolicy(opt, []report.Execution{{Tool: "go", Operation: "build"}}, true, false)
	if len(execs) != 1 || execs[0].Policy == nil {
		t.Fatalf("未附加策略证据: %+v", execs)
	}
	p := execs[0].Policy
	if p.Network != "deny" || !p.SourceReadonly || !p.BuildIsolated {
		t.Fatalf("策略字段异常: %+v", p)
	}
	enforced := strings.Join(p.Enforced, ",")
	for _, want := range []string{"env-allowlist", "network-env-disabled", "dependency-download-denied", "toolchain-auto-install-denied", "source-readonly-verified", "process-tree-kill", "output-limited"} {
		if !strings.Contains(enforced, want) {
			t.Fatalf("缺少已生效限制 %q: %v", want, p.Enforced)
		}
	}
	notEnforced := strings.Join(p.NotEnforced, ",")
	if !strings.Contains(notEnforced, "network-namespace") {
		t.Fatalf("应诚实记录未生效限制: %v", p.NotEnforced)
	}
}
