// 本文件测试终端渲染包的颜色解析、诊断分组与流式事件输出。
package console

import (
	"bytes"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

func sampleReport() *report.Report {
	rep := report.New("check")
	rep.AnalysisMode = "auto"
	rep.Failures = []report.Failure{
		{Kind: "tool", ReasonCode: "tool_not_installed", Target: "api", Message: "未安装 go 工具"},
		{Kind: "lock", ReasonCode: "lock_drift", Message: "锁摘要漂移"},
	}
	rep.Diagnostics = []report.Diagnostic{
		{ID: "YF-GO-009", Severity: "warn", Path: "a.go", Line: 3, Column: 11, Symbol: "F", Message: "服务代码不直接打印", Remedy: "改用结构化日志", Engine: "go.types"},
		{ID: "YF-GO-001", Severity: "error", Path: "a.go", Line: 3, Column: 29, Symbol: "F", Message: "请求函数直接 panic", Remedy: "返回 error", Engine: "go.types"},
		{ID: "YF-BASE-001", Severity: "forbid", Path: "go.mod", Line: 1, Column: 1, Message: "依赖锁缺失", Remedy: "补锁文件", Engine: "base.policy"},
		{ID: "YF-GO-002", Severity: "error", Path: "b.go", Line: 9, Column: 2, Symbol: "G", Message: "忽略错误", Remedy: "检查错误", Engine: "go.types"},
	}
	rep.Coverage = []report.Coverage{{ID: "YF-GO-001", State: "findings", Files: 1}, {ID: "YF-GO-002", State: "passed", Files: 1, ReasonCode: "verified"}}
	rep.Capabilities = []report.Capability{{Tool: "typescript", Optional: true, Reason: "未安装 tsc"}}
	rep.Summary = report.Summary{Forbid: 1, Error: 2, Warn: 1, Failures: 2}
	rep.ExitCode = 2
	return rep
}

func TestResolveColorAndProgress(t *testing.T) {
	var buf bytes.Buffer
	if ResolveColor("always", &buf) != true || ResolveColor("never", &buf) != false {
		t.Fatal("显式颜色模式解析错误")
	}
	t.Setenv("NO_COLOR", "1")
	if ResolveColor("auto", &buf) {
		t.Fatal("NO_COLOR 应禁用颜色")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	if !ResolveColor("auto", &buf) {
		t.Fatal("FORCE_COLOR 应启用颜色")
	}
	t.Setenv("FORCE_COLOR", "")
	if ResolveColor("auto", &buf) {
		t.Fatal("非 TTY 的 auto 不应启用颜色")
	}
	if ResolveProgress("auto", &buf) != "plain" || ResolveProgress("none", &buf) != "none" {
		t.Fatal("非 TTY 进度模式应降级为 plain/none")
	}
	t.Setenv("CI", "true")
	if ResolveProgress("auto", &buf) != "plain" {
		t.Fatal("CI 环境 auto 应为 plain")
	}
}

func TestRenderReportGroupingAndTruncation(t *testing.T) {
	var out, errBuf bytes.Buffer
	r := New(&out, &errBuf, Options{Color: "never", Progress: "none", GroupBy: "rule"})
	text := r.RenderReport(sampleReport())
	for _, want := range []string{"故障 (2)", "[lock_drift] × 1", "[tool_not_installed] × 1", "错误与阻断 (3)", "YF-GO-001 × 1", "警告 (1)", "YF-GO-009 × 1", "规则覆盖", "能力提示"} {
		if !strings.Contains(text, want) {
			t.Fatalf("报告缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[") {
		t.Fatal("Color=never 不应输出 ANSI 转义")
	}
	if strings.Index(text, "错误与阻断") > strings.Index(text, "警告 (1)") {
		t.Fatal("错误诊断必须先于警告输出")
	}
	// 按文件分组。
	rFile := New(&out, &errBuf, Options{Color: "never", Progress: "none", GroupBy: "file"})
	fileText := rFile.RenderReport(sampleReport())
	for _, want := range []string{"a.go × 1", "b.go × 1", "go.mod × 1"} {
		if !strings.Contains(fileText, want) {
			t.Fatalf("按文件分组缺少 %q:\n%s", want, fileText)
		}
	}
	// 按级别分组。
	rKind := New(&out, &errBuf, Options{Color: "never", Progress: "none", GroupBy: "kind"})
	kindText := rKind.RenderReport(sampleReport())
	for _, want := range []string{"forbid × 1", "error × 2", "warn × 1"} {
		if !strings.Contains(kindText, want) {
			t.Fatalf("按级别分组缺少 %q:\n%s", want, kindText)
		}
	}
	// 截断与颜色。
	rLimit := New(&out, &errBuf, Options{Color: "always", Progress: "none", MaxIssues: 1})
	limitText := rLimit.RenderReport(sampleReport())
	if !strings.Contains(limitText, "\x1b[") {
		t.Fatal("Color=always 应输出 ANSI 颜色")
	}
	if !strings.Contains(limitText, "已省略") {
		t.Fatalf("MaxIssues=1 应提示截断:\n%s", limitText)
	}
	// quiet 仅保留错误/故障与摘要。
	rQuiet := New(&out, &errBuf, Options{Color: "never", Progress: "none", Quiet: true})
	quietText := rQuiet.RenderReport(sampleReport())
	if strings.Contains(quietText, "警告 (1)") || strings.Contains(quietText, "能力提示") || strings.Contains(quietText, "说明:") {
		t.Fatalf("quiet 模式不应显示警告/能力/说明:\n%s", quietText)
	}
	if !strings.Contains(quietText, "错误与阻断 (3)") || !strings.Contains(quietText, "故障 (2)") {
		t.Fatalf("quiet 模式应保留错误与故障:\n%s", quietText)
	}
}

func TestStreamingPlainAndTTYEvents(t *testing.T) {
	var out, errBuf bytes.Buffer
	r := New(&out, &errBuf, Options{Color: "never", Progress: "plain"})
	r.OnEvent(progress.Event{Kind: progress.KindPlan, Message: "check · auto · 1 targets"})
	r.OnEvent(progress.Event{Kind: progress.KindTargetStart, Target: "api", KindName: "go-module", Files: 3, Rules: 2})
	r.OnEvent(progress.Event{Kind: progress.KindEngineStart, Target: "api", Engine: "go.types", Rules: 2})
	r.OnEvent(progress.Event{Kind: progress.KindDiagnostic, Target: "api", RuleID: "YF-GO-001", Severity: "error", Path: "a.go", Line: 1, Column: 2, Message: "panic"})
	r.OnEvent(progress.Event{Kind: progress.KindEngineEnd, Target: "api", Engine: "go.types", Rules: 2, Diagnostics: 1, Errors: 1, Duration: 10 * 1000 * 1000})
	r.OnEvent(progress.Event{Kind: progress.KindTargetEnd, Target: "api", KindName: "go-module", Errors: 1, Duration: 20 * 1000 * 1000})
	r.OnEvent(progress.Event{Kind: progress.KindFailure, Target: "api", ReasonCode: "tool_not_installed", Message: "未安装 tsc"})
	r.OnEvent(progress.Event{Kind: progress.KindCapability, Target: "api", Tool: "typescript", Optional: true, State: "optional-missing", Message: "未安装"})
	r.Close()
	r.Close() // 幂等
	text := errBuf.String()
	for _, want := range []string{"▶ check", "api (go-module, 3 files, 2 rules)", "[go.types]", "✖ api", "[tool_not_installed]", "typescript", "可选增强"} {
		if !strings.Contains(text, want) {
			t.Fatalf("plain 流式输出缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[") {
		t.Fatal("plain 无颜色模式不应含 ANSI 转义")
	}
	// 强制 tty 分支应使用回车清行控制序列。
	out.Reset()
	errBuf.Reset()
	rt := New(&out, &errBuf, Options{Color: "never", Progress: "none"})
	rt.progress = "tty"
	rt.OnEvent(progress.Event{Kind: progress.KindTargetStart, Target: "api", KindName: "go-module", Files: 3, Rules: 2})
	rt.OnEvent(progress.Event{Kind: progress.KindTargetEnd, Target: "api", KindName: "go-module", Duration: 10 * 1000 * 1000})
	rt.Close()
	if !strings.Contains(errBuf.String(), "\r\x1b[2K") {
		t.Fatalf("TTY 进度应使用清行重绘序列: %q", errBuf.String())
	}
	// TTY 动态行包含百分比与经过时间，不使用进度条字符。
	out.Reset()
	errBuf.Reset()
	rp := New(&out, &errBuf, Options{Color: "never", Progress: "none"})
	rp.progress = "tty"
	rp.OnEvent(progress.Event{Kind: progress.KindProgress, Phase: "prepare", Message: "读取配置"})
	rp.OnEvent(progress.Event{Kind: progress.KindPlan, Message: "check · auto · 1 targets", Total: 100})
	rp.OnEvent(progress.Event{Kind: progress.KindTargetStart, Target: "api", KindName: "go-module", Files: 3, Rules: 2, Total: 100})
	rp.OnEvent(progress.Event{Kind: progress.KindEngineStart, Target: "api", Engine: "go.types", Rules: 2, Done: 10, Total: 100})
	rp.OnEvent(progress.Event{Kind: progress.KindProgress, Phase: "engine", Target: "api", Engine: "go.types", Message: "执行 Go 规则分析", Done: 31, Total: 100, LocalDone: 14, LocalTotal: 86, Unit: "files"})
	rp.Close()
	tty := errBuf.String()
	for _, want := range []string{"31%", "14/86 files", "go.types", "00:"} {
		if !strings.Contains(tty, want) {
			t.Fatalf("TTY 进度缺少 %q: %q", want, tty)
		}
	}
	if strings.ContainsAny(tty, "█░▶") {
		t.Fatalf("TTY 进度不应使用进度条字符: %q", tty)
	}
	// verbose 诊断逐条流式输出。
	out.Reset()
	errBuf.Reset()
	rv := New(&out, &errBuf, Options{Color: "never", Progress: "plain", Verbose: true})
	rv.OnEvent(progress.Event{Kind: progress.KindDiagnostic, Target: "api", RuleID: "YF-GO-001", Severity: "error", Path: "a.go", Line: 1, Column: 2, Symbol: "F", Message: "panic"})
	rv.Close()
	if !strings.Contains(errBuf.String(), "[ERROR]") || !strings.Contains(errBuf.String(), "a.go:1:2") {
		t.Fatalf("verbose 应逐条输出诊断: %s", errBuf.String())
	}
}
