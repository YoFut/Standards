// 本文件实现 TypeScript/Vue 原生工具增强：批准工具检查、隔离执行、诊断映射与执行证据。
package runner

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/trust"
)

// copyProjectForTool 复制项目到临时目录用于原生工具执行，排除依赖缓存与版本库目录。
func copyProjectForTool(root string) (string, func(), error) {
	dst, err := os.MkdirTemp("", "yofut-ts-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() {
		for i := 0; i < 10; i++ {
			if err := os.RemoveAll(dst); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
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

var (
	tscDiagRe       = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\):\s*(error|warning)\s+(TS\d+):\s*(.*)$`)
	tscDiagColonRe  = regexp.MustCompile(`^(.+?):(\d+):(\d+)\s*-\s*(error|warning)\s+(TS\d+):\s*(.*)$`)
	tscRecognizedRe = regexp.MustCompile(`(?m)^\s*.+?(?:\(\d+,\d+\):|\:\d+:\d+\s*-)\s*(?:error|warning)\s+TS\d+:`)
)

// tscExitWithDiagnostics 判断退出码是否表示“存在已解析诊断”。
// tsc 通常以 1 退出，TypeScript 7 观察到以 2 退出且输出完整诊断。
func tscExitWithDiagnostics(exitCode int) bool {
	return exitCode == 1 || exitCode == 2
}

// parseTSCDiagnostics 解析 tsc/vue-tsc --pretty false 输出（兼容经典与 TS7 定位格式）。
func parseTSCDiagnostics(out string) []jsSpan {
	var spans []jsSpan
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		m := tscDiagRe.FindStringSubmatch(line)
		if m == nil {
			m = tscDiagColonRe.FindStringSubmatch(line)
		}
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

// countTSCRecognized 统计原始输出中可识别的诊断行数（含警告）。
func countTSCRecognized(out string) int {
	norm := strings.ReplaceAll(out, "\r\n", "\n")
	n := 0
	for _, line := range strings.Split(norm, "\n") {
		t := strings.TrimSpace(line)
		if tscDiagRe.MatchString(t) || tscDiagColonRe.MatchString(t) {
			n++
		}
	}
	return n
}

// runJSNative 使用批准工具执行 TypeScript/Vue 原生诊断并记录执行证据。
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
			Optional: true, Version: ts.Version, Digest: ts.Digest, Source: ts.Source, Reason: ts.Reason,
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
		if ok && ts.Available && ts.TrustedLocal {
			if err := verifyLocalTrust(opt, ts); err != nil {
				ts.Available = false
				ts.Reason = err.Error()
			}
		}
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
			} else {
				res.Executions = append(res.Executions, report.Execution{
					Tool: j.tool, Operation: "typecheck", RequestedMode: mode, ActualMode: "basic",
					Files: len(matched), ParseStatus: "skipped", FailureCode: "tool_not_installed", Reason: reason,
				})
			}
			continue
		}
		res.Capabilities = append(res.Capabilities, report.Capability{
			Tool: j.tool, Name: "project-config/no-emit/diagnostics", Installed: true, Available: true,
			Version: ts.Version, Digest: ts.Digest, Source: ts.Source,
		})
		res.Tools = append(res.Tools, report.Tool{Name: j.tool, Version: ts.Version, Digest: ts.Digest})
		workDir, cleanup, copyErr := copyProjectForTool(root)
		if copyErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "准备 TypeScript 隔离目录失败: " + copyErr.Error(), ReasonCode: "tool_crashed"})
			continue
		}
		binPath := ts.Path
		args := j.args
		if ts.RuntimePath != "" && ts.EntryKind == "js" {
			binPath = ts.RuntimePath
			args = append([]string{ts.Path}, j.args...)
		}
		started := time.Now()
		pol := executionPolicyFor(opt)
		timeout := time.Duration(pol.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = defaultToolTimeout()
		}
		er := runExternal(ctx, externalSpec{
			Path: binPath, Args: args, Dir: workDir, Env: envForPolicy(pol),
			Timeout: timeout, OutputLimit: pol.MaxOutputBytes, Policy: &pol,
		})
		cleanup()
		exec := report.Execution{
			Tool: j.tool, Operation: "typecheck", RequestedMode: mode, ActualMode: "native",
			ToolVersion: ts.Version, ToolDigest: ts.Digest,
			Runtime: ts.RuntimePath, RuntimeDigest: ts.RuntimeDigest, Entry: ts.Path, Source: ts.Source,
			Files: len(matched), StartedAt: started.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
			DurationMs: time.Since(started).Milliseconds(), ExitCode: er.ExitCode,
		}
		if er.StartErr != nil {
			exec.ParseStatus = "start_error"
			exec.FailureCode = "tool_not_installed"
			exec.Reason = er.StartErr.Error()
			res.Executions = append(res.Executions, exec)
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 启动失败: " + er.StartErr.Error(), ReasonCode: "tool_not_installed"})
			continue
		}
		text := er.Output
		spans := parseTSCDiagnostics(text)
		recognized := countTSCRecognized(text)
		// 超时与输出超限是执行失败，不是编译诊断。
		if er.TimedOut {
			exec.ParseStatus = "timeout"
			exec.FailureCode = "tool_timeout"
			exec.Reason = "执行超时"
			res.Executions = append(res.Executions, exec)
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 执行超时", ReasonCode: "tool_timeout"})
			continue
		}
		if er.OutputExceeded {
			exec.ParseStatus = "output_limit"
			exec.FailureCode = "output_limit"
			exec.Reason = "输出超过上限"
			res.Executions = append(res.Executions, exec)
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 输出超过上限", ReasonCode: "output_limit"})
			continue
		}
		if er.Err != nil {
			if len(spans) > 0 {
				added := mapTSDiagnostics(&res, byCheck, spans, j.binName, exec.ExitCode)
				exec.ValidDiagnostics = added
				// tsc 在存在诊断时可能以 1 或 2 退出（TypeScript 7 为 2）；已解析出诊断不是工具崩溃。
				if tscExitWithDiagnostics(exec.ExitCode) {
					exec.ParseStatus = "diagnostics"
					ranAny = true
				} else {
					exec.ParseStatus = "partial_failure"
					exec.FailureCode = "tool_crashed"
					exec.Reason = fmt.Sprintf("异常退出码 %d（保留已解析诊断 %d 条）", exec.ExitCode, added)
					res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 异常退出码: " + strconv.Itoa(exec.ExitCode), ReasonCode: "tool_crashed"})
				}
				res.Executions = append(res.Executions, exec)
				continue
			}
			if strings.TrimSpace(text) == "" {
				exec.ParseStatus = "crashed_empty"
				exec.FailureCode = "tool_crashed"
				exec.Reason = er.Err.Error()
				res.Executions = append(res.Executions, exec)
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 执行失败或输出为空: " + truncateText(er.Err.Error(), 200), ReasonCode: "tool_crashed"})
				continue
			}
			exec.ParseStatus = "corrupt_output"
			exec.FailureCode = "corrupt_output"
			exec.Reason = truncateText(strings.TrimSpace(text), 200)
			res.Executions = append(res.Executions, exec)
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 输出损坏或配置错误: " + truncateText(strings.TrimSpace(text), 240), ReasonCode: "tool_crashed"})
			continue
		}
		// 退出码 0：空输出是合法零诊断；无法识别的非空输出记为损坏输出。
		if len(spans) > 0 {
			added := mapTSDiagnostics(&res, byCheck, spans, j.binName, 0)
			exec.ValidDiagnostics = added
			exec.ParseStatus = "diagnostics"
			ranAny = true
		} else if strings.TrimSpace(text) == "" {
			exec.ParseStatus = "ok_zero"
			ranAny = true
		} else if recognized > 0 {
			exec.ParseStatus = "ok"
			ranAny = true
		} else {
			exec.ParseStatus = "corrupt_output"
			exec.FailureCode = "corrupt_output"
			exec.Reason = truncateText(strings.TrimSpace(text), 200)
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: j.binName + " 输出损坏: " + truncateText(strings.TrimSpace(text), 240), ReasonCode: "tool_crashed"})
		}
		res.Executions = append(res.Executions, exec)
	}
	if ranAny {
		res.Evidence = append(res.Evidence, report.Evidence{
			Engine: "js.ast", Kind: "native", Level: "compiler-diagnostics", Source: "tsc/vue-tsc --noEmit", Native: true,
		})
	}
	return res
}

// mapTSDiagnostics 将 tsc 诊断映射为规则诊断或编译失败，返回新增有效诊断数。
func mapTSDiagnostics(res *engineResult, byCheck map[string]planRule, spans []jsSpan, binName string, exitCode int) int {
	added := 0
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
				added++
			}
		} else {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: rel, Message: fmt.Sprintf("%s 编译失败 %s(%d,%d): %s %s", binName, rel, sp.line, sp.col, sp.code, truncateText(sp.msg, 200)), ReasonCode: "compile_error"})
		}
	}
	_ = exitCode
	return added
}

// verifyLocalTrust 再次校验批准入口的真实路径与摘要绑定，变更后要求重新审批。
func verifyLocalTrust(opt Options, ts ToolSelection) error {
	root := opt.WorkspaceRoot
	if root == "" {
		root = opt.Root
	}
	real, err := filepath.EvalSymlinks(ts.Path)
	if err != nil {
		return fmt.Errorf("本地工具 %s 真实路径无法解析，需要重新审批", ts.Name)
	}
	real, _ = filepath.Abs(real)
	digest, err := fileDigestHex(real)
	if err != nil {
		return fmt.Errorf("读取本地工具 %s 摘要失败: %v", ts.Name, err)
	}
	if digest != ts.Digest {
		return fmt.Errorf("本地工具 %s 摘要已变更，需要重新审批", ts.Name)
	}
	if !trust.IsApprovedTool(root, ts.Name, real, digest) {
		return fmt.Errorf("本地工具 %s 不再处于批准状态，需要重新审批", ts.Name)
	}
	return nil
}

// resolveNativeTool 从上层计划或系统 PATH 解析批准工具；拒绝未批准的根内伪工具。
func resolveNativeTool(opt Options, key, binName string, versionArgs []string) (ToolSelection, bool) {
	if ts, ok := opt.toolSelection(key); ok {
		if ts.Available && ts.Path != "" && insideDir(opt.Root, ts.Path) && !ts.TrustedLocal && !ts.Approved {
			ts.Available = false
			ts.Reason = "工具位于项目根内，未列为批准工具"
		}
		return ts, true
	}
	p, ok := findSystemTool(binName)
	if !ok {
		return ToolSelection{Name: key, Available: false, Reason: "未在系统 PATH 找到 " + binName}, true
	}
	// 若上层计划未提供该工具，也拒绝执行脚本包装器。
	if isWrapperScript(p) {
		return ToolSelection{Name: key, Available: false, Reason: "系统 PATH 中的 " + binName + " 为脚本包装器，拒绝执行"}, true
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
