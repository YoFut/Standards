// 本文件实现 M6 执行元数据、引擎异常隔离与证据/能力/求解结果标记。
package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// ToolSelection 表示上层执行计划批准并解析出的单个外部工具。
type ToolSelection struct {
	Name           string
	Policy         string
	Path           string
	Version        string
	Digest         string
	Source         string
	Selected       string
	Available      bool
	Approved       bool
	Required       bool
	Reason         string
	Rejections     []string
	Capabilities   []string
	Platform       string
	RuntimePath    string
	RuntimeVersion string
	RuntimeDigest  string
	EntryKind      string
	Format         string
	Local          bool
	TrustedLocal   bool
	ToolchainRoot  string
	Channel        string
	RustTarget     string
	Provider       string
	ToolchainKind  string
	RustupHome     string
	CargoHome      string
}

// analysisMode 返回规范化的分析模式，默认 auto。
func (o Options) analysisMode() string {
	return normalizeAnalysisMode(o.AnalysisMode)
}

// toolSelection 返回指定工具的已批准选择；未由上层规划时返回 false。
func (o Options) toolSelection(name string) (ToolSelection, bool) {
	if o.ToolSelections == nil {
		return ToolSelection{}, false
	}
	ts, ok := o.ToolSelections[name]
	return ts, ok
}

// callEngineSafe 执行引擎并捕获 panic，保证单引擎故障不破坏完整 JSON 报告。
func callEngineSafe(name string, h engineHandler, ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) (out engineResult, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			ok = false
			out = engineResult{}
		}
	}()
	return h(ctx, root, opt, matched, rules), true
}

func tagFailures(in []report.Failure, opt Options) []report.Failure {
	out := make([]report.Failure, len(in))
	for i, f := range in {
		if f.Project == "" {
			f.Project = opt.Project
		}
		if f.Target == "" {
			f.Target = opt.Target
		}
		if f.ReasonCode == "" {
			f.ReasonCode = failureReasonCode(f.Kind, f.Message)
		}
		out[i] = f
	}
	return out
}

func tagEvidence(in []report.Evidence, opt Options) []report.Evidence {
	out := make([]report.Evidence, len(in))
	for i, e := range in {
		if e.Target == "" {
			e.Target = opt.Target
		}
		if e.Path == "" {
			e.Path = opt.Project
		}
		out[i] = e
	}
	return out
}

func tagCapabilities(in []report.Capability, opt Options) []report.Capability {
	out := make([]report.Capability, len(in))
	for i, c := range in {
		if c.Target == "" {
			c.Target = opt.Target
		}
		out[i] = c
	}
	return out
}

func tagResolution(in []report.ResolutionEntry, opt Options) []report.ResolutionEntry {
	out := make([]report.ResolutionEntry, len(in))
	for i, r := range in {
		if r.Target == "" {
			r.Target = opt.Target
		}
		out[i] = r
	}
	return out
}

// failureReasonCode 将故障归类为稳定原因码。
func failureReasonCode(kind, message string) string {
	lower := strings.ToLower(message)
	switch kind {
	case "parse":
		return "parse_error"
	case "compile":
		return "compile_error"
	case "package":
		if strings.Contains(lower, "未加载到") || strings.Contains(lower, "无匹配") {
			return "no_matching_files"
		}
		return "parse_error"
	case "coverage":
		if strings.Contains(message, "无匹配") {
			return "no_matching_files"
		}
		return "coverage_missing"
	case "config":
		return "config_error"
	case "lock":
		return "lock_drift"
	case "tool":
		switch {
		case strings.Contains(lower, "未找到") || strings.Contains(lower, "不可用") || strings.Contains(lower, "未安装"):
			return "tool_not_installed"
		case strings.Contains(lower, "版本") && (strings.Contains(lower, "低") || strings.Contains(lower, "不满足") || strings.Contains(lower, "冲突")):
			return "version_conflict"
		case strings.Contains(lower, "超时"):
			return "tool_timeout"
		default:
			return "tool_crashed"
		}
	default:
		return "execution_error"
	}
}

// findSystemTool 在系统 PATH 中定位已批准工具，不访问项目目录。
func findSystemTool(name string) (string, bool) {
	bin := name
	switch name {
	case "clippy":
		bin = "cargo-clippy"
	case "typescript":
		bin = "tsc"
	case "vue":
		bin = "vue-tsc"
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return "", false
	}
	return p, true
}

// probeToolVersion 运行工具的版本命令，带超时与输出上限。
func probeToolVersion(path string, args ...string) (string, error) {
	if len(args) == 0 {
		args = []string{"--version"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = sanitizedToolEnv()
	var lb limitedBuffer
	lb.limit = 64 * 1024
	cmd.Stdout = &lb
	cmd.Stderr = &lb
	err := cmd.Run()
	if lb.exceeded {
		return "", fmt.Errorf("工具输出超过 %d 字节限制", lb.limit)
	}
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("工具版本探测超时: %s", filepath.Base(path))
		}
		return "", fmt.Errorf("执行工具版本探测失败: %s", truncateText(string(lb.buf.Bytes()), 200))
	}
	text := strings.TrimSpace(string(catalogNormalizeLF(lb.buf.Bytes())))
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		text = strings.TrimSpace(text[:idx])
	}
	if text == "" {
		return "", fmt.Errorf("工具版本输出为空")
	}
	return text, nil
}

// sanitizedToolEnv 返回不含项目目录、禁用网络下载的最小工具环境。
func sanitizedToolEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		switch key {
		case "GOPROXY", "GOTOOLCHAIN", "GOWORK", "CARGO_NET_OFFLINE", "GOFLAGS":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off", "CARGO_NET_OFFLINE=true")
	return env
}

// fileDigestHex 返回文件 SHA-256 摘要。
func fileDigestHex(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ProbeSystemTool 在系统 PATH 中探测已批准工具，不查找项目目录内二进制。
func ProbeSystemTool(name string) (ToolSelection, bool) {
	p, ok := findSystemTool(name)
	if !ok {
		return ToolSelection{}, false
	}
	args := []string{"--version"}
	switch name {
	case "go":
		args = []string{"version"}
	case "node":
		args = []string{"--version"}
	case "typescript", "vue", "clippy":
		args = []string{"--version"}
	}
	raw, err := probeToolVersion(p, args...)
	if err != nil {
		return ToolSelection{Name: name, Path: p, Available: false, Reason: err.Error(), Approved: false}, true
	}
	d, derr := fileDigestHex(p)
	if derr != nil {
		return ToolSelection{Name: name, Path: p, Version: raw, Available: false, Reason: "读取工具摘要失败: " + derr.Error()}, true
	}
	return ToolSelection{Name: name, Path: p, Version: raw, Digest: d, Source: "PATH", Available: true, Approved: true}, true
}

// limitedBuffer 是带容量上限的输出缓冲，超出时记录并停止增长。
type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.exceeded {
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.limit {
		remain := b.limit - b.buf.Len()
		if remain > 0 {
			_, _ = b.buf.Write(p[:remain])
		}
		b.exceeded = true
		return len(p), nil
	}
	return b.buf.Write(p)
}
