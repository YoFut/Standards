// 本文件实现 TypeScript/Vue 原生工具增强：批准工具检查、临时副本执行与诊断映射。
package runner

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// copyProjectForTool 复制项目到临时目录用于原生工具执行，排除依赖缓存与版本库目录。
func copyProjectForTool(root string) (string, func(), error) {
	dst, err := os.MkdirTemp("", "yofut-ts-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dst) }
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel != "." {
			base := d.Name()
			if d.IsDir() {
				switch base {
				case ".git", "node_modules", "dist", "build", ".next", ".yofut", "target", "vendor":
					return filepath.SkipDir
				}
			}
			info, lerr := os.Lstat(p)
			if lerr != nil {
				return lerr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if merr := os.MkdirAll(filepath.Dir(target), 0o755); merr != nil {
			return merr
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return dst, cleanup, nil
}

// jsSpan 表示 TS 诊断行列。
type jsSpan struct {
	file string
	line int
	col  int
	code string
	msg  string
}

var tscDiagRe = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\):\s*(error|warning)\s+(TS\d+):\s*(.*)$`)

// parseTSCDiagnostics 解析 tsc/vue-tsc --pretty false 输出。
func parseTSCDiagnostics(out string) []jsSpan {
	var spans []jsSpan
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		m := tscDiagRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lineNo, _ := strconv.Atoi(m[2])
		colNo, _ := strconv.Atoi(m[3])
		if m[4] != "error" {
			continue
		}
		spans = append(spans, jsSpan{file: m[1], line: lineNo, col: colNo, code: m[5], msg: m[6]})
	}
	return spans
}

// runJSNative 探测并通过批准工具执行 TypeScript/Vue 原生诊断。
func runJSNative(ctx context.Context, root string, opt Options, res engineResult, byCheck map[string]planRule, matched []config.File) engineResult {
	mode := opt.analysisMode()
	needTS := false
	needVue := false
	for check := range byCheck {
		if strings.HasPrefix(check, "ts.") {
			needTS = true
		}
		if strings.HasPrefix(check, "vue.") {
			needVue = true
		}
	}
	hasVueFile := false
	hasTSFile := false
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		if ext == ".vue" {
			hasVueFile = true
		}
		if ext == ".ts" || ext == ".tsx" || ext == ".mts" || ext == ".cts" {
			hasTSFile = true
		}
	}
	if needVue && !hasVueFile {
		needVue = false
	}
	if !needTS && !needVue && !hasTSFile {
		return res
	}
	// 记录 Node 版本能力（静态分析不强制依赖 Node）。
	if ts, ok := resolveNativeTool(opt, "node", "node", []string{"--version"}); ok {
		res.Capabilities = append(res.Capabilities, report.Capability{
			Tool: "node", Name: "version/esm", Installed: ts.Available, Available: ts.Available,
			Optional: true, Version: ts.Version, Digest: ts.Digest, Reason: ts.Reason,
		})
	}
	type job struct {
		tool    string
		binName string
		args    []string
		need    bool
	}
	jobs := []job{
		{tool: "typescript", binName: "tsc", args: []string{"--noEmit", "--pretty", "false"}, need: needTS},
		{tool: "vue", binName: "vue-tsc", args: []string{"--noEmit", "--pretty", "false"}, need: needVue},
	}
	ranAny := false
	for _, j := range jobs {
		if !j.need {
			continue
		}
		ts, ok := resolveNativeTool(opt, j.tool, j.binName, []string{"--version"})
		if !ok || !ts.Available {
			reason := "未安装或不可用"
			if ok {
				reason = ts.Reason
			}
			res.Capabilities = append(res.Capabilities, report.Capability{
				Tool: j.tool, Name: "project-config/no-emit/diagnostics", Installed: false, Available: false,
				Optional: mode != "native", Reason: reason,
			})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "原生 " + j.binName + " 不可用: " + reason, ReasonCode: "tool_not_installed"})
			}
			continue
		}
		res.Capabilities = append(res.Capabilities, report.Capability{
			Tool: j.tool, Name: "project-config/no-emit/diagnostics", Installed: true, Available: true,
			Version: ts.Version, Digest: ts.Digest, Source: "PATH",
		})
		res.Tools = append(res.Tools, report.Tool{Name: j.tool, Version: ts.Version, Digest: ts.Digest})
		workDir, cleanup, copyErr := copyProjectForTool(root)
		if copyErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "准备 TypeScript 隔离目录失败: " + copyErr.Error(), ReasonCode: "tool_crashed"})
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		cmd := exec.CommandContext(runCtx, ts.Path, j.args...)
		cmd.Dir = workDir
		cmd.Env = sanitizedToolEnv()
		out, runErr := cmd.Output()
		cancel()
		cleanup()
		text := string(out)
		if len(text) > 4*1024*1024 {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 输出超过上限", ReasonCode: "tool_crashed"})
			continue
		}
		spans := parseTSCDiagnostics(text)
		if runErr != nil && len(spans) == 0 {
			if runCtx.Err() == context.DeadlineExceeded {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 执行超时", ReasonCode: "tool_timeout"})
			} else {
				msg := strings.TrimSpace(text)
				if msg == "" {
					msg = runErr.Error()
				}
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 执行失败或配置错误: " + truncateText(msg, 240), ReasonCode: "tool_crashed"})
			}
			continue
		}
		ranAny = true
		tsPr, hasTS := byCheck["ts.config"]
		for _, sp := range spans {
			rel := filepath.ToSlash(filepath.Clean(sp.file))
			rel = strings.TrimPrefix(rel, "./")
			if filepath.IsAbs(rel) {
				continue
			}
			if hasTS {
				key := fmt.Sprintf("%s|%s|%d|%d", tsPr.Rule.ID, rel, sp.line, sp.col)
				dup := false
				for _, d := range res.Diags {
					if fmt.Sprintf("%s|%s|%d|%d", d.RuleID, d.Path, d.Line, d.Column) == key {
						dup = true
						break
					}
				}
				if !dup {
					res.Diags = append(res.Diags, rawEngineDiag{RuleID: tsPr.Rule.ID, Path: rel, Line: sp.line, Column: sp.col, Symbol: ""})
				}
			} else {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: rel, Message: fmt.Sprintf("%s 编译失败 %s(%d,%d): %s %s", j.binName, rel, sp.line, sp.col, sp.code, truncateText(sp.msg, 200)), ReasonCode: "tool_crashed"})
			}
		}
	}
	if ranAny {
		res.Evidence = append(res.Evidence, report.Evidence{
			Engine: "js.ast", Kind: "native", Level: "compiler-diagnostics", Source: "tsc/vue-tsc --noEmit", Native: true,
		})
	}
	return res
}

// resolveNativeTool 从上层计划或系统 PATH 解析批准工具，拒绝位于项目根内的伪工具。
func resolveNativeTool(opt Options, key, binName string, versionArgs []string) (ToolSelection, bool) {
	if ts, ok := opt.toolSelection(key); ok {
		if ts.Available && ts.Path != "" && insideDir(opt.Root, ts.Path) {
			ts.Available = false
			ts.Reason = "工具位于项目根内，未列为批准工具"
		}
		return ts, true
	}
	p, ok := findSystemTool(binName)
	if !ok {
		return ToolSelection{Name: key, Available: false, Reason: "未在系统 PATH 找到 " + binName}, true
	}
	if insideDir(opt.Root, p) {
		return ToolSelection{Name: key, Available: false, Reason: "定位到的工具位于项目根内，未批准"}, true
	}
	raw, err := probeToolVersion(p, versionArgs...)
	if err != nil {
		return ToolSelection{Name: key, Path: p, Available: false, Reason: err.Error()}, true
	}
	ver, verr := compatExtract(versionArgs, raw)
	if verr != nil {
		return ToolSelection{Name: key, Path: p, Available: false, Reason: verr.Error()}, true
	}
	d, _ := fileDigestHex(p)
	return ToolSelection{Name: key, Path: p, Version: raw, Digest: d, Selected: ver, Available: true, Approved: true, Source: "PATH"}, true
}

// compatExtract 从版本输出提取稳定版本串（用于报告与能力边界）。
func compatExtract(args []string, raw string) (string, error) {
	// 版本解析由上层 compat 包负责；这里只做非空与稳定通道检查。
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "alpha") || strings.Contains(lower, "beta") {
		return "", fmt.Errorf("工具版本属于预览通道: %s", truncateText(raw, 80))
	}
	return raw, nil
}

func insideDir(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rootAbs, _ := filepath.Abs(root)
	pAbs, _ := filepath.Abs(path)
	return withinRootAbs(rootAbs, pAbs)
}

var _ = io.Discard
