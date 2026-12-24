// 本文件实现执行隔离策略的运行时落地：环境 allowlist、离线变量、源码只读校验与执行证据。
package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// executionPolicyFor 返回当前目标生效的执行策略（含默认值）。
func executionPolicyFor(opt Options) config.ExecutionConfig {
	if opt.Config != nil {
		return opt.Config.Execution.WithDefaults()
	}
	return config.ExecutionConfig{}.WithDefaults()
}

// envForPolicy 构造受控工具环境：
//   - allowlist 模式只继承策略允许的变量（大小写不敏感匹配，兼容 Windows Path）；
//   - inherit 模式保留原环境但同样追加离线禁用变量；
//   - 默认追加 Go/Cargo/npm 离线变量，禁止自动下载依赖与工具链。
func envForPolicy(pol config.ExecutionConfig) []string {
	pol = pol.WithDefaults()
	allow := map[string]bool{}
	for _, name := range pol.EnvironmentAllow {
		allow[strings.ToUpper(name)] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if pol.EnvironmentInherit == "allowlist" && !allow[strings.ToUpper(key)] {
			continue
		}
		// 不论模式都剔除代理与工具链下载控制变量，避免继承到外部配置。
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
			"GOPROXY", "GOTOOLCHAIN", "GOWORK", "GOFLAGS", "CARGO_NET_OFFLINE", "NPM_CONFIG_OFFLINE":
			continue
		}
		env = append(env, kv)
	}
	if pol.Network == "deny" || pol.Network == "allowlist" {
		env = append(env, "HTTP_PROXY=", "HTTPS_PROXY=", "ALL_PROXY=", "NO_PROXY=", "GIT_TERMINAL_PROMPT=0")
	}
	if pol.DependencyDownload == "deny" {
		env = append(env, "GOPROXY=off", "GOFLAGS=-mod=readonly", "CARGO_NET_OFFLINE=true", "NPM_CONFIG_OFFLINE=true", "PIP_NO_INDEX=1")
	}
	if pol.ToolchainAutoInstall == "deny" {
		env = append(env, "GOTOOLCHAIN=local")
	}
	if pol.BuildFilesystem == "isolated" {
		// 禁用工作区模式，避免工具跨出目标读取外层 go.work；隔离构建目录由各引擎设置。
		env = append(env, "GOWORK=off")
	}
	return env
}

// digestMatchedFiles 计算受检文件内容摘要，用于检测执行期间源码是否被修改。
func digestMatchedFiles(root string, files []config.File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f.Rel))
		data, err := os.ReadFile(p)
		if err != nil {
			out[f.Rel] = "error"
			continue
		}
		sum := sha256.Sum256(data)
		out[f.Rel] = "sha256:" + hex.EncodeToString(sum[:])
	}
	return out
}

// diffFileDigests 返回内容发生变化或缺失的受检文件列表。
func diffFileDigests(before, after map[string]string) []string {
	var changed []string
	for rel, d := range before {
		if after[rel] != d {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	return changed
}

// policyEvidence 构造单次执行记录的实际生效/未生效策略证据。
func policyEvidence(pol config.ExecutionConfig, sourceVerified bool, sourceModified bool) *report.ExecutionPolicyEvidence {
	pol = pol.WithDefaults()
	ev := &report.ExecutionPolicyEvidence{
		Network:              pol.Network,
		DependencyDownload:   pol.DependencyDownload,
		ToolchainAutoInstall: pol.ToolchainAutoInstall,
		SourceReadonly:       pol.SourceFilesystem == "readonly",
		BuildIsolated:        pol.BuildFilesystem == "isolated",
		EnvironmentInherit:   pol.EnvironmentInherit,
		EnvironmentAllow:     append([]string{}, pol.EnvironmentAllow...),
		TimeoutSeconds:       pol.TimeoutSeconds,
		MaxOutputBytes:       pol.MaxOutputBytes,
	}
	ev.Enforced = append(ev.Enforced, "process-tree-kill", "timeout", "output-limited")
	if pol.EnvironmentInherit == "allowlist" {
		ev.Enforced = append(ev.Enforced, "env-allowlist")
	} else {
		ev.NotEnforced = append(ev.NotEnforced, "env-allowlist（environmentInherit=inherit）")
	}
	if pol.Network != "" {
		ev.Enforced = append(ev.Enforced, "network-env-disabled")
		ev.NotEnforced = append(ev.NotEnforced, "network-namespace")
	}
	if pol.DependencyDownload == "deny" {
		ev.Enforced = append(ev.Enforced, "dependency-download-denied")
	}
	if pol.ToolchainAutoInstall == "deny" {
		ev.Enforced = append(ev.Enforced, "toolchain-auto-install-denied")
	}
	if pol.SourceFilesystem == "readonly" {
		if sourceModified {
			ev.NotEnforced = append(ev.NotEnforced, "source-readonly（执行期间源码被修改）")
		} else if sourceVerified {
			ev.Enforced = append(ev.Enforced, "source-readonly-verified")
		} else {
			ev.NotEnforced = append(ev.NotEnforced, "source-readonly（未完成前后校验）")
		}
	}
	if pol.BuildFilesystem == "isolated" {
		ev.Enforced = append(ev.Enforced, "build-temp-dirs")
		ev.NotEnforced = append(ev.NotEnforced, "filesystem-namespace")
	}
	return ev
}

// attachExecutionPolicy 为本次目标产生的全部执行记录附加实际策略证据。
func attachExecutionPolicy(opt Options, execs []report.Execution, sourceVerified, sourceModified bool) []report.Execution {
	pol := executionPolicyFor(opt)
	pe := policyEvidence(pol, sourceVerified, sourceModified)
	for i := range execs {
		execs[i].Policy = pe
	}
	return execs
}
