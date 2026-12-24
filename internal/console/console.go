// Package console 实现文本模式终端渲染：颜色、串行流式进度与诊断分类分组。
//
// 文件类型：终端渲染与进度观察者
//
// 用法：
//
//	r := console.New(stdout, stderr, console.Options{Color: "auto", Progress: "auto"})
//	r.OnEvent(ev)
//	r.RenderReport(rep)
//	r.Close()
package console

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// Options 表示终端渲染配置。
type Options struct {
	Color     string // auto|always|never
	Progress  string // auto|tty|plain|none
	GroupBy   string // rule|file|kind
	Width     string // auto 或正整数列宽
	MaxIssues int
	Verbose   bool
	Quiet     bool
}

// Palette 输出 ANSI 颜色；未启用时直接返回原文。
type Palette struct {
	enabled bool
}

// NewPalette 按显式开关构造调色板，供 check 之外命令的文本输出复用。
func NewPalette(enabled bool) Palette {
	return Palette{enabled: enabled}
}

func (p Palette) wrap(code, s string) string {
	if !p.enabled || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p Palette) Red(s string) string     { return p.wrap("31", s) }
func (p Palette) Yellow(s string) string  { return p.wrap("33", s) }
func (p Palette) Green(s string) string   { return p.wrap("32", s) }
func (p Palette) Cyan(s string) string    { return p.wrap("36", s) }
func (p Palette) Magenta(s string) string { return p.wrap("35", s) }
func (p Palette) Dim(s string) string     { return p.wrap("2", s) }
func (p Palette) Bold(s string) string    { return p.wrap("1", s) }
func (p Palette) Severity(sev, s string) string {
	switch sev {
	case "forbid", "error", "failure", "failed":
		return p.Red(s)
	case "warn", "warning":
		return p.Yellow(s)
	case "passed", "ok", "findings":
		return p.Green(s)
	default:
		return p.Cyan(s)
	}
}

// IsTTY 判断 writer 是否连接到字符终端。
func IsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// ResolveColor 根据模式与环境解析是否启用颜色。
func ResolveColor(mode string, w io.Writer) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "always":
		return true
	case "never":
		return false
	case "", "auto":
		if os.Getenv("NO_COLOR") != "" {
			return false
		}
		if os.Getenv("FORCE_COLOR") != "" {
			return true
		}
		if strings.EqualFold(os.Getenv("TERM"), "dumb") || os.Getenv("CI") != "" {
			return false
		}
		return IsTTY(w)
	default:
		return false
	}
}

// ResolveProgress 解析进度模式；auto 在 TTY 且非 CI 时使用 TTY 动态进度，否则 plain。
func ResolveProgress(mode string, errOut io.Writer) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "none":
		return "none"
	case "plain":
		return "plain"
	case "tty":
		if IsTTY(errOut) {
			return "tty"
		}
		return "plain"
	case "", "auto":
		if os.Getenv("CI") != "" {
			return "plain"
		}
		if IsTTY(errOut) {
			return "tty"
		}
		return "plain"
	default:
		return "plain"
	}
}

// Renderer 实现 progress.Observer 并负责文本报告渲染。
type Renderer struct {
	out            io.Writer
	errOut         io.Writer
	opts           Options
	progress       string
	palOut         Palette
	palErr         Palette
	mu             sync.Mutex
	active         string
	activeDetail   string
	activeDone     int
	activeTotal    int
	activeLocal    int
	activeLocalMax int
	activeUnit     string
	started        time.Time
	spinnerIdx     int
	ticker         *time.Ticker
	stopCh         chan struct{}
	closed         bool
	liveErrors     int
	liveWarns      int
	widthOut       int
	widthErr       int
	capSeen        map[string]int
	failSeen       map[string]int
	plainLastAt    time.Time
	plainLastPct   int
	plainLastLabel string
}

// New 创建渲染器并解析颜色/进度模式。
func New(out, errOut io.Writer, opts Options) *Renderer {
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	if opts.GroupBy == "" {
		opts.GroupBy = "rule"
	}
	r := &Renderer{
		out:      out,
		errOut:   errOut,
		opts:     opts,
		progress: ResolveProgress(opts.Progress, errOut),
		palOut:   Palette{enabled: ResolveColor(opts.Color, out)},
		palErr:   Palette{enabled: ResolveColor(opts.Color, errOut)},
		widthOut: ResolveWidth(opts.Width, out),
		widthErr: ResolveWidth(opts.Width, errOut),
		stopCh:   make(chan struct{}),
		capSeen:  map[string]int{},
		failSeen: map[string]int{},
		started:  time.Now(),
	}
	if (r.progress == "tty" || r.progress == "plain") && !opts.Quiet {
		r.ticker = time.NewTicker(100 * time.Millisecond)
		go func() {
			for {
				select {
				case <-r.stopCh:
					return
				case <-r.ticker.C:
					r.mu.Lock()
					if r.active != "" {
						if r.progress == "tty" {
							r.spinnerIdx++
							r.drawActiveLocked()
						} else if time.Since(r.plainLastAt) >= 10*time.Second {
							r.plainLastAt = time.Now()
							r.printPlainActiveLocked()
						}
					}
					r.mu.Unlock()
				}
			}
		}()
	}
	return r
}

// Close 停止动态进度刷新并清理当前行。
func (r *Renderer) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	if r.progress == "tty" && r.active != "" {
		_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
	}
	r.clearActiveLocked()
	r.mu.Unlock()
	close(r.stopCh)
	if r.ticker != nil {
		r.ticker.Stop()
	}
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (r *Renderer) clearActiveLocked() {
	r.active = ""
	r.activeDetail = ""
	r.activeDone = 0
	r.activeTotal = 0
	r.activeLocal = 0
	r.activeLocalMax = 0
	r.activeUnit = ""
}

func (r *Renderer) drawActiveLocked() {
	if r.progress != "tty" || r.active == "" {
		return
	}
	frame := spinnerFrames[r.spinnerIdx%len(spinnerFrames)]
	elapsed := formatElapsed(time.Since(r.started))
	parts := []string{r.palErr.Cyan(frame)}
	if r.activeTotal > 0 {
		parts = append(parts, fmt.Sprintf("%3d%%", progressPercent(r.activeDone, r.activeTotal)))
	}
	parts = append(parts, elapsed, r.active)
	line := strings.Join(parts, " ")
	if r.activeDetail != "" {
		line += " · " + r.activeDetail
	}
	if r.activeLocalMax > 0 {
		line += fmt.Sprintf(" · %d/%d %s", r.activeLocal, r.activeLocalMax, r.activeUnit)
	}
	_, _ = fmt.Fprintf(r.errOut, "\r\x1b[2K%s", line)
}

func progressPercent(done, total int) int {
	if total <= 0 {
		return 0
	}
	if done < 0 {
		done = 0
	}
	if done >= total {
		return 100
	}
	pct := done * 100 / total
	if pct >= 100 {
		pct = 99
	}
	return pct
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, (total%3600)/60, total%60)
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

func (r *Renderer) writeLineLocked(text string) {
	if r.progress == "tty" && r.active != "" {
		// 清除活动行、输出完成/故障行、再重绘活动行。
		_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
		fmt.Fprintln(r.errOut, text)
		r.drawActiveLocked()
		return
	}
	fmt.Fprintln(r.errOut, text)
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// OnEvent 消费执行事件；JSON 模式由上层不安装渲染器，确保 stdout 纯净。
func (r *Renderer) OnEvent(ev progress.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	quiet := r.opts.Quiet
	if quiet {
		if ev.Kind == progress.KindFailure {
			r.writeFailureLocked(ev)
		}
		return
	}
	if r.progress == "none" {
		return
	}
	switch ev.Kind {
	case progress.KindPlan:
		if r.progress == "tty" {
			r.active = r.palErr.Bold(ev.Message)
			r.activeDetail = ""
			r.activeTotal = ev.Total
			r.activeDone = ev.Done
			r.drawActiveLocked()
		} else {
			fmt.Fprintln(r.errOut, r.palErr.Bold("▶ "+ev.Message))
		}
	case progress.KindTargetStart:
		text := fmt.Sprintf("%s (%s, %d files, %d rules)", ev.Target, ev.KindName, ev.Files, ev.Rules)
		if r.progress == "tty" {
			r.active = r.palErr.Cyan("target ") + text
			r.activeDetail = ""
			r.activeLocal, r.activeLocalMax, r.activeUnit = 0, 0, ""
			r.activeDone, r.activeTotal = ev.Done, ev.Total
			r.drawActiveLocked()
		} else {
			r.plainLastLabel = ""
			r.active = text
			r.activeDetail = ""
			r.activeLocal, r.activeLocalMax, r.activeUnit = 0, 0, ""
			r.activeDone, r.activeTotal = ev.Done, ev.Total
			fmt.Fprintln(r.errOut, r.palErr.Cyan("▶ "+text))
		}
	case progress.KindEngineStart:
		text := fmt.Sprintf("%s [%s] (%d rules)", ev.Target, ev.Engine, ev.Rules)
		if r.progress == "tty" {
			r.active = r.palErr.Cyan("engine ") + text
			r.activeDetail = ""
			r.activeLocal, r.activeLocalMax, r.activeUnit = 0, 0, ""
			r.activeDone, r.activeTotal = ev.Done, ev.Total
			r.drawActiveLocked()
		} else {
			r.plainLastLabel = ""
			r.active = r.palErr.Cyan("engine ") + text
			r.activeDetail = ""
			r.activeLocal, r.activeLocalMax, r.activeUnit = 0, 0, ""
			r.activeDone, r.activeTotal = ev.Done, ev.Total
			fmt.Fprintln(r.errOut, "  "+r.palErr.Cyan("▶ "+text))
		}
	case progress.KindProgress:
		r.onProgressLocked(ev)
	case progress.KindEngineEnd:
		ok := ev.Failures == 0
		icon := "✔"
		if !ok {
			icon = "✖"
		}
		line := fmt.Sprintf("%s [%s] %s · %d diagnostics · %d failures", ev.Target, ev.Engine, formatDuration(ev.Duration), ev.Diagnostics, ev.Failures)
		if r.progress == "tty" {
			_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
		}
		r.clearActiveLocked()
		if ok {
			r.writeCompletedLocked("  " + r.palErr.Green(icon+" "+line))
		} else {
			r.writeCompletedLocked("  " + r.palErr.Red(icon+" "+line))
		}
	case progress.KindTargetEnd:
		ok := ev.Failures == 0 && ev.Errors == 0 && ev.Forbids == 0
		icon := "✔"
		if !ok {
			icon = "✖"
		}
		line := fmt.Sprintf("%s (%s) · %s · forbid=%d error=%d warn=%d failures=%d", ev.Target, ev.KindName, formatDuration(ev.Duration), ev.Forbids, ev.Errors, ev.Warns, ev.Failures)
		if r.progress == "tty" {
			_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
		}
		r.clearActiveLocked()
		r.plainLastLabel = ""
		if ok {
			r.writeCompletedLocked(r.palErr.Green(icon + " " + line))
		} else {
			r.writeCompletedLocked(r.palErr.Red(icon + " " + line))
		}
	case progress.KindDiagnostic:
		if ev.Severity == "warn" {
			r.liveWarns++
		} else if ev.Severity == "forbid" || ev.Severity == "error" {
			r.liveErrors++
		}
		if r.opts.Verbose {
			line := diagnosticLine(r.palErr, ev.Path, ev.Line, ev.Column, ev.Severity, ev.RuleID, ev.Symbol, ev.Message)
			r.writeLineLocked("  " + line)
		}
	case progress.KindFailure:
		r.writeFailureLocked(ev)
	case progress.KindCapability:
		if ev.State == "available" {
			return
		}
		key := strings.Join([]string{ev.Project, ev.Target, ev.Tool, ev.Capability, ev.State, ev.Message}, "|")
		if _, seen := r.capSeen[key]; seen {
			r.capSeen[key]++
			return
		}
		r.capSeen[key] = 1
		line := fmt.Sprintf("⚠ %s: %s", ev.Tool, ev.Message)
		if ev.Optional {
			line = r.palErr.Yellow(line + "（可选增强）")
		} else {
			line = r.palErr.Red(line + "（强制能力缺失）")
		}
		r.writeLineLocked(line)
	case progress.KindNotice:
		if ev.Message != "" {
			r.writeLineLocked(r.palErr.Dim(ev.Message))
		}
	}
}

// onProgressLocked 更新当前动态行或输出低频 plain 进度。
func (r *Renderer) onProgressLocked(ev progress.Event) {
	if ev.Total > 0 {
		r.activeDone, r.activeTotal = ev.Done, ev.Total
	}
	if ev.LocalTotal > 0 {
		r.activeLocal, r.activeLocalMax, r.activeUnit = ev.LocalDone, ev.LocalTotal, ev.Unit
	}
	if ev.Phase == "prepare" {
		r.active = r.palErr.Cyan("准备检查")
		r.activeDetail = ev.Message
	} else if ev.Message != "" {
		r.activeDetail = ev.Message
	}
	if r.progress == "tty" {
		r.drawActiveLocked()
		return
	}
	r.writePlainProgressLocked(ev)
}

// printPlainActiveLocked 输出 plain/CI 的周期心跳，保持长时间等待时的耗时可见。
func (r *Renderer) printPlainActiveLocked() {
	if r.active == "" {
		return
	}
	elapsed := formatElapsed(time.Since(r.started))
	var b strings.Builder
	b.WriteString("  … ")
	if r.activeTotal > 0 {
		b.WriteString(fmt.Sprintf("%3d%% ", progressPercent(r.activeDone, r.activeTotal)))
	}
	b.WriteString(elapsed)
	b.WriteString(" ")
	b.WriteString(r.active)
	if r.activeDetail != "" {
		b.WriteString(" · " + r.activeDetail)
	}
	if r.activeLocalMax > 0 {
		b.WriteString(fmt.Sprintf(" · %d/%d %s", r.activeLocal, r.activeLocalMax, r.activeUnit))
	}
	fmt.Fprintln(r.errOut, r.palErr.Dim(b.String()))
}

// writePlainProgressLocked 在 plain/CI 模式输出低频进度，避免逐文件刷屏。
func (r *Renderer) writePlainProgressLocked(ev progress.Event) {
	now := time.Now()
	pct := progressPercent(ev.Done, ev.Total)
	key := ev.Phase + "|" + ev.Target + "|" + ev.Engine
	if ev.Phase == "prepare" {
		key += "|" + ev.Message
	}
	first := key != r.plainLastLabel
	if !first {
		if ev.Total <= 0 || ev.Done < ev.Total {
			if now.Sub(r.plainLastAt) < 10*time.Second && pct < r.plainLastPct+10 {
				return
			}
		}
	}
	r.plainLastLabel = key
	r.plainLastAt = now
	r.plainLastPct = pct
	elapsed := formatElapsed(time.Since(r.started))
	var b strings.Builder
	b.WriteString("  … ")
	if ev.Total > 0 {
		b.WriteString(fmt.Sprintf("%3d%% ", pct))
	}
	b.WriteString(elapsed)
	if ev.Phase == "prepare" {
		b.WriteString(" " + ev.Message)
	} else {
		ctx := ev.Target
		if ev.Engine != "" {
			ctx += " [" + ev.Engine + "]"
		}
		if ctx != "" {
			b.WriteString(" " + ctx)
		}
		if ev.Message != "" {
			b.WriteString(" · " + ev.Message)
		}
		if ev.LocalTotal > 0 {
			b.WriteString(fmt.Sprintf(" · %d/%d %s", ev.LocalDone, ev.LocalTotal, ev.Unit))
		}
	}
	fmt.Fprintln(r.errOut, r.palErr.Dim(b.String()))
}

func (r *Renderer) writeCompletedLocked(line string) {
	if r.progress == "tty" && r.active != "" {
		_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
		fmt.Fprintln(r.errOut, line)
		r.drawActiveLocked()
		return
	}
	fmt.Fprintln(r.errOut, line)
}

func (r *Renderer) writeFailureLocked(ev progress.Event) {
	key := strings.Join([]string{ev.Project, ev.Target, ev.Path, ev.RuleID, ev.ReasonCode, ev.Message}, "|")
	if _, seen := r.failSeen[key]; seen {
		r.failSeen[key]++
		return
	}
	r.failSeen[key] = 1
	icon := r.palErr.Red("✖")
	code := ev.ReasonCode
	if code == "" {
		code = "failure"
	}
	loc := ""
	if ev.Target != "" {
		loc = ev.Target + ": "
	}
	if ev.Path != "" {
		loc += ev.Path + " "
	}
	prefixPlain := fmt.Sprintf("✖ [%s] %s", code, loc)
	prefixColored := fmt.Sprintf("%s [%s] %s", icon, code, loc)
	lines := wrapWithPrefix(prefixPlain, prefixColored, ev.Message, r.widthErr, "  ")
	for _, line := range lines {
		if r.progress == "tty" && r.active != "" {
			_, _ = fmt.Fprint(r.errOut, "\r\x1b[2K")
			fmt.Fprintln(r.errOut, line)
			r.drawActiveLocked()
		} else {
			fmt.Fprintln(r.errOut, line)
		}
	}
}

func diagnosticLine(p Palette, path string, line, col int, severity, ruleID, symbol, message string) string {
	loc := path
	if line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", path, line, col)
	}
	sev := p.Severity(severity, "["+strings.ToUpper(severity)+"]")
	rule := p.Cyan(ruleID)
	sym := ""
	if symbol != "" {
		sym = " " + p.Magenta(symbol)
	}
	return fmt.Sprintf("%s %s %s%s %s", p.Cyan(loc), sev, rule, sym, message)
}

// RenderReport 将最终报告渲染为分组、可着色的文本。
func (r *Renderer) RenderReport(rep *report.Report) string {
	var b strings.Builder
	p := r.palOut
	width := r.widthOut
	if width <= 0 {
		width = 100
	}
	mode := rep.Mode
	if mode == "" {
		mode = "check"
	}
	b.WriteString(p.Bold(fmt.Sprintf("yofut %s", mode)))
	if rep.AnalysisMode != "" {
		b.WriteString(" · " + p.Cyan("mode="+rep.AnalysisMode))
	}
	b.WriteString(fmt.Sprintf(" · exit=%d\n", rep.ExitCode))
	if rep.Notice != "" && !r.opts.Quiet {
		for _, line := range WrapText("说明: "+rep.Notice, width, "  ") {
			b.WriteString(p.Dim(line) + "\n")
		}
	}
	// 计数摘要。
	b.WriteString(fmt.Sprintf("%s %d · %s %d · %s %d · %s %d\n",
		p.Red("forbid"), rep.Summary.Forbid,
		p.Red("error"), rep.Summary.Error,
		p.Yellow("warn"), rep.Summary.Warn,
		p.Red("failures"), rep.Summary.Failures))
	if rep.Summary.Violations > 0 || rep.Summary.Planned > 0 || rep.Summary.Partial > 0 || rep.Summary.NotRun > 0 || rep.Summary.ExecutionFailed > 0 {
		b.WriteString(fmt.Sprintf("%s %d · %s %d · %s %d · %s %d · %s %d\n",
			p.Red("违规"), rep.Summary.Violations,
			p.Yellow("planned"), rep.Summary.Planned,
			p.Yellow("partial"), rep.Summary.Partial,
			p.Dim("未执行"), rep.Summary.NotRun,
			p.Red("执行失败"), rep.Summary.ExecutionFailed))
	}
	if rep.LockDigest != "" && !r.opts.Quiet {
		for _, line := range WrapText("锁摘要: "+rep.LockDigest, width, "  ") {
			b.WriteString(p.Dim(line) + "\n")
		}
	}
	if len(rep.Tools) > 0 && !r.opts.Quiet {
		names := make([]string, 0, len(rep.Tools))
		for _, t := range rep.Tools {
			names = append(names, t.Name+" "+t.Version)
		}
		for _, line := range WrapText("工具: "+strings.Join(names, "；"), width, "  ") {
			b.WriteString(p.Dim(line) + "\n")
		}
	}
	if len(rep.Resolution) > 0 && !r.opts.Quiet {
		var lines []string
		seenRes := map[string]bool{}
		for _, re := range rep.Resolution {
			if re.CandidateCount <= 0 && re.RejectedCount <= 0 {
				continue
			}
			key := re.Target + "|" + re.Tool + "|" + re.Policy
			if seenRes[key] {
				continue
			}
			seenRes[key] = true
			label := re.Tool
			if re.Target != "" {
				label = re.Target + " " + re.Tool
			}
			var line string
			if re.Selected != "" {
				line = fmt.Sprintf("%s: 候选 %d（符合 %d，拒绝 %d），已选 %s", label, re.CandidateCount, re.EligibleCount, re.RejectedCount, re.Selected)
			} else if re.BestCandidate != "" {
				line = fmt.Sprintf("%s: 候选 %d（最佳候选 %s，%s；符合 %d，拒绝 %d），已选 无",
					label, re.CandidateCount, re.BestCandidate, bestStatusText(re.BestStatus), re.EligibleCount, re.RejectedCount)
			} else {
				line = fmt.Sprintf("%s: 候选 %d（符合 %d，拒绝 %d），已选 无", label, re.CandidateCount, re.EligibleCount, re.RejectedCount)
			}
			if re.NextStep != "" {
				line += "；下一步: " + re.NextStep
			}
			lines = append(lines, line)
			if r.opts.Verbose {
				for i, rj := range re.Rejections {
					if i >= 20 {
						break
					}
					lines = append(lines, "  拒绝: "+rj)
				}
			}
		}
		if len(lines) > 0 {
			b.WriteString("\n" + p.Dim("工具候选") + "\n")
			for _, line := range lines {
				for _, w := range WrapText(line, width-2, "  ") {
					b.WriteString("  " + p.Dim(w) + "\n")
				}
			}
		}
	}
	if len(rep.Targets) > 0 && !r.opts.Quiet {
		parts := make([]string, 0, len(rep.Targets))
		for _, t := range rep.Targets {
			parts = append(parts, fmt.Sprintf("%s(%s, %s, %d files)", t.Name, t.Project, t.Kind, t.Files))
		}
		for _, line := range WrapText("目标: "+strings.Join(parts, "；"), width, "  ") {
			b.WriteString(p.Dim(line) + "\n")
		}
	}

	// 工程生态与隔离工具链树。
	if len(rep.Observations) > 0 && !r.opts.Quiet {
		renderObservationTree(&b, p, rep, width)
	}
	// 聚合工具链警告：同一工具/原因仅输出一次。
	if len(rep.Warnings) > 0 && !r.opts.Quiet {
		for _, w := range rep.Warnings {
			b.WriteString("\n" + p.Yellow("⚠ "+w.Engine) + "\n")
			for _, line := range WrapText(w.Title, width-2, "  ") {
				b.WriteString("  " + p.Yellow(line) + "\n")
			}
			if w.Impact != "" {
				for _, line := range WrapText(w.Impact, width-2, "  ") {
					b.WriteString("  " + p.Dim(line) + "\n")
				}
			}
			if r.opts.Verbose && w.Detail != "" {
				for _, line := range WrapText(w.Detail, width-2, "  ") {
					b.WriteString("  " + p.Dim(line) + "\n")
				}
			}
		}
	}

	// 执行故障优先输出并归类。
	if len(rep.Failures) > 0 {
		b.WriteString("\n" + p.Red(p.Bold(fmt.Sprintf("故障 (%d)", len(rep.Failures)))) + "\n")
		byCode := map[string][]report.Failure{}
		for _, f := range rep.Failures {
			code := f.ReasonCode
			if code == "" {
				code = f.Kind
			}
			byCode[code] = append(byCode[code], f)
		}
		codes := make([]string, 0, len(byCode))
		for c := range byCode {
			codes = append(codes, c)
		}
		sort.Strings(codes)
		for _, code := range codes {
			list := byCode[code]
			b.WriteString("  " + p.Red(fmt.Sprintf("[%s] × %d", code, len(list))) + "\n")
			if len(list) > 1 && code == "evidence_missing" {
				norm := strings.TrimPrefix(list[0].Message, "["+code+"] ")
				// 去掉首个规则的具体证据文件路径，统一为 <规则> 占位。
				if list[0].Rule != "" {
					norm = strings.ReplaceAll(norm, list[0].Rule, "<规则>")
				}
				var rules []string
				seenRule := map[string]bool{}
				for _, f := range list {
					if f.Rule != "" && !seenRule[f.Rule] {
						seenRule[f.Rule] = true
						rules = append(rules, f.Rule)
					}
				}
				sort.Strings(rules)
				head := fmt.Sprintf("%d 条规则缺失证据: %s", len(list), norm)
				if len(rules) > 0 {
					head += "（规则: " + strings.Join(rules, ", ") + "）"
				}
				for _, line := range WrapText(head, width-6, "  ") {
					b.WriteString("    " + p.Red("✖") + " " + p.Red(line) + "\n")
				}
				continue
			}
			for _, f := range list {
				loc := ""
				if f.Target != "" {
					loc = f.Target + ": "
				}
				if f.Path != "" {
					loc += f.Path + " "
				}
				if f.Rule != "" {
					loc += "(" + f.Rule + ") "
				}
				msg := strings.TrimPrefix(f.Message, "["+code+"] ")
				for _, line := range WrapText(loc+msg, width-6, "  ") {
					b.WriteString("    " + p.Red("✖") + " " + p.Red(line) + "\n")
				}
			}
		}
	}

	// 错误/阻断诊断与警告：规则级折叠 + 宽度感知排版。
	hard, warns := splitDiagnostics(rep.Diagnostics)
	displayed := 0
	limit := r.opts.MaxIssues
	if r.opts.Verbose {
		limit = 0
	}
	renderSection := func(title, sevKey string, list []report.Diagnostic) {
		if len(list) == 0 {
			return
		}
		header := p.Red(p.Bold(title))
		if sevKey == "warn" {
			header = p.Yellow(p.Bold(title))
		}
		b.WriteString("\n" + header + "\n")
		groups := groupDiagnostics(list, r.opts.GroupBy)
		for _, g := range groups {
			icon := "✖"
			if g.severity == "warn" {
				icon = "⚠"
			}
			switch r.opts.GroupBy {
			case "file":
				headPlain := fmt.Sprintf("%s %s × %d", icon, g.label, len(g.items))
				for _, line := range WrapText(headPlain, width-2, "  ") {
					b.WriteString("  " + p.Severity(g.severity, line) + "\n")
				}
				for _, d := range g.items {
					if limit > 0 && displayed >= limit {
						continue
					}
					displayed++
					b.WriteString("    " + r.occurrenceCompact(d, width, false) + "\n")
					if r.opts.Verbose {
						b.WriteString("      " + p.Dim("规则: "+d.ID+" "+d.Message+"；修复: "+d.Remedy) + "\n")
					}
				}
			case "kind":
				headPlain := fmt.Sprintf("%s %s × %d", icon, g.label, len(g.items))
				for _, line := range WrapText(headPlain, width-2, "  ") {
					b.WriteString("  " + p.Severity(g.severity, line) + "\n")
				}
				for _, d := range g.items {
					if limit > 0 && displayed >= limit {
						continue
					}
					displayed++
					b.WriteString("    " + r.occurrenceCompact(d, width, true) + "\n")
					if r.opts.Verbose {
						b.WriteString("      " + p.Dim("规则: "+d.ID+" "+d.Message+"；修复: "+d.Remedy) + "\n")
					}
				}
			default:
				first := g.items[0]
				hint := ""
				if len(g.items) > 1 {
					hint = "（展开: --verbose 或 --max-issues 0）"
				}
				headPlain := fmt.Sprintf("%s %s × %d [%s] %s%s", icon, g.label, len(g.items), strings.ToUpper(g.severity), first.Message, hint)
				for _, line := range WrapText(headPlain, width-2, "  ") {
					b.WriteString("  " + p.Severity(g.severity, line) + "\n")
				}
				if first.Remedy != "" {
					for _, line := range WrapText("修复: "+first.Remedy, width-4, "  ") {
						b.WriteString("    " + p.Dim(line) + "\n")
					}
				}
				for _, d := range g.items {
					if limit > 0 && displayed >= limit {
						continue
					}
					displayed++
					if r.opts.Verbose {
						b.WriteString("    " + diagnosticLine(p, d.Path, d.Line, d.Column, d.Severity, d.ID, d.Symbol, d.Message) + "\n")
						if d.Remedy != "" {
							b.WriteString("      " + p.Dim("修复: "+d.Remedy) + "\n")
						}
					} else {
						b.WriteString("    " + r.occurrenceCompact(d, width, true) + "\n")
					}
				}
			}
		}
	}
	renderSection(fmt.Sprintf("错误与阻断 (%d)", len(hard)), "hard", hard)
	if !r.opts.Quiet {
		renderSection(fmt.Sprintf("警告 (%d)", len(warns)), "warn", warns)
	}
	if limit > 0 && displayed < len(hard)+len(warns) {
		for _, line := range WrapText(fmt.Sprintf("... 其余 %d 条诊断已省略（使用 --verbose 或 --max-issues 0 查看全部）", len(hard)+len(warns)-displayed), width, "  ") {
			b.WriteString(p.Dim(line) + "\n")
		}
	}

	// 能力与覆盖概要。
	var missingCaps []string
	seenCap := map[string]bool{}
	for _, c := range rep.Capabilities {
		if c.Available {
			continue
		}
		tag := "可选"
		if !c.Optional {
			tag = "强制"
		}
		line := fmt.Sprintf("%s(%s): %s", c.Tool, tag, c.Reason)
		if c.Target != "" {
			line = c.Target + " " + line
		}
		if toolWarningCovers(rep, c.Tool) || degradedCovers(rep, c.Target, c.Tool) {
			continue
		}
		key := c.Target + "|" + c.Tool + "|" + tag + "|" + c.Reason
		if seenCap[key] {
			continue
		}
		seenCap[key] = true
		missingCaps = append(missingCaps, line)
	}
	if len(missingCaps) > 0 && !r.opts.Quiet {
		b.WriteString("\n" + p.Yellow("能力提示") + "\n")
		for _, m := range missingCaps {
			for i, line := range WrapText("⚠ "+m, width-2, "  ") {
				if i == 0 {
					b.WriteString("  " + p.Yellow(line) + "\n")
				} else {
					b.WriteString("  " + p.Yellow(line) + "\n")
				}
			}
		}
	}
	if len(rep.Coverage) > 0 && !r.opts.Quiet {
		counts := map[string]int{}
		var nonPassed []string
		for _, c := range rep.Coverage {
			counts[c.State]++
			if c.State != "passed" && c.State != "findings" {
				label := c.ID
				if c.Target != "" {
					label = c.Target + ":" + c.ID
				}
				reason := c.Reason
				if reason != "" {
					label += " (" + reason + ")"
				}
				nonPassed = append(nonPassed, label)
			}
		}
		order := []string{"passed", "findings", "failed", "unsupported", "skipped", "not_applicable"}
		var parts []string
		for _, st := range order {
			if n := counts[st]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s=%d", st, n))
			}
		}
		for _, line := range WrapText("规则覆盖 · "+strings.Join(parts, " · "), width, "  ") {
			b.WriteString(p.Bold(line) + "\n")
		}
		if len(nonPassed) > 0 && r.opts.Verbose {
			sort.Strings(nonPassed)
			for _, line := range WrapText(strings.Join(nonPassed, "；"), width-2, "  ") {
				b.WriteString("  " + p.Dim(line) + "\n")
			}
		} else if len(nonPassed) > 0 {
			type covGroup struct {
				count int
				first string
				rules []string
			}
			groups := map[string]*covGroup{}
			var codes []string
			for _, c := range rep.Coverage {
				if c.State == "passed" || c.State == "findings" {
					continue
				}
				code := coverageReasonCode(c)
				g, ok := groups[code]
				if !ok {
					g = &covGroup{first: c.Reason}
					groups[code] = g
					codes = append(codes, code)
				}
				g.count++
				label := c.ID
				if c.Target != "" {
					label = c.Target + ":" + c.ID
				}
				g.rules = append(g.rules, label)
			}
			sort.Strings(codes)
			for _, code := range codes {
				g := groups[code]
				sort.Strings(g.rules)
				desc := fmt.Sprintf("%s ×%d（首个原因: %s）", code, g.count, truncateReason(g.first, 80))
				for _, line := range WrapText("覆盖缺口: "+desc, width-2, "  ") {
					b.WriteString("  " + p.Dim(line) + "\n")
				}
				for _, line := range WrapText("规则: "+strings.Join(g.rules, ", ")+"（--verbose 展开逐规则原因）", width-4, "  ") {
					b.WriteString("    " + p.Dim(line) + "\n")
				}
			}
		}
	}
	if len(rep.Degraded) > 0 && !r.opts.Quiet {
		seen := map[string]bool{}
		var lines []string
		for _, d := range rep.Degraded {
			if toolWarningCovers(rep, d.Tool) {
				continue
			}
			key := d.Target + "|" + d.Tool + "|" + d.Reason
			if seen[key] {
				continue
			}
			seen[key] = true
			loc := d.Target
			if d.Project != "" && d.Target == "" {
				loc = d.Project
			}
			lines = append(lines, fmt.Sprintf("%s %s 降级为基础分析：%s", loc, d.Tool, d.Reason))
		}
		b.WriteString("\n" + p.Yellow("降级提示") + "\n")
		for _, line := range lines {
			for _, w := range WrapText("⚠ "+line, width-2, "  ") {
				b.WriteString("  " + p.Yellow(w) + "\n")
			}
		}
	}
	if len(rep.Executions) > 0 && (r.opts.Verbose || !r.opts.Quiet) {
		b.WriteString("\n" + p.Bold("执行证据") + "\n")
		if r.opts.Verbose {
			for _, e := range rep.Executions {
				label := e.Tool
				if e.Target != "" {
					label = e.Target + " " + e.Tool
				}
				rulePart := ""
				if e.Rule != "" {
					rulePart = " 规则=" + e.Rule
				}
				line := fmt.Sprintf("%s/%s%s 请求=%s 实际=%s 版本=%s 文件=%d 退出=%d 解析=%s 有效诊断=%d",
					label, e.Operation, rulePart, e.RequestedMode, e.ActualMode, e.ToolVersion, e.Files, e.ExitCode, e.ParseStatus, e.ValidDiagnostics)
				if e.FailureCode != "" {
					line += " 故障码=" + e.FailureCode
				}
				line += fmt.Sprintf(" 摘要=%s 入口=%s 开始=%s 结束=%s", e.ToolDigest, e.Entry, e.StartedAt, e.FinishedAt)
				for _, w := range WrapText(line, width-2, "  ") {
					b.WriteString("  " + p.Dim(w) + "\n")
				}
			}
		} else {
			type execGroup struct {
				label    string
				req      string
				actual   string
				version  string
				files    int
				exitCode int
				count    int
				diags    int
				statuses map[string]int
				codes    map[string]int
				rules    []string
			}
			groups := map[string]*execGroup{}
			var order []string
			for _, e := range rep.Executions {
				label := e.Tool
				if e.Target != "" {
					label = e.Target + " " + e.Tool
				}
				label += "/" + e.Operation
				key := strings.Join([]string{label, e.RequestedMode, e.ActualMode, e.ToolVersion, itoaInt(e.ExitCode)}, "|")
				g, ok := groups[key]
				if !ok {
					g = &execGroup{
						label: label, req: e.RequestedMode, actual: e.ActualMode, version: e.ToolVersion,
						files: e.Files, exitCode: e.ExitCode, statuses: map[string]int{}, codes: map[string]int{},
					}
					groups[key] = g
					order = append(order, key)
				}
				g.count++
				g.diags += e.ValidDiagnostics
				if e.ParseStatus != "" {
					g.statuses[e.ParseStatus]++
				}
				if e.FailureCode != "" {
					g.codes[e.FailureCode]++
				}
				if e.Rule != "" {
					g.rules = append(g.rules, e.Rule)
				}
			}
			for _, key := range order {
				g := groups[key]
				line := fmt.Sprintf("%s 请求=%s 实际=%s", g.label, g.req, g.actual)
				if g.version != "" {
					line += " 版本=" + g.version
				}
				if g.count > 1 {
					line += fmt.Sprintf(" · %d 规则", g.count)
				}
				if len(g.statuses) > 0 {
					if len(g.statuses) == 1 && g.count == 1 {
						for st := range g.statuses {
							line += " 解析=" + st
						}
					} else {
						var sts []string
						for st, n := range g.statuses {
							sts = append(sts, fmt.Sprintf("%s=%d", st, n))
						}
						sort.Strings(sts)
						line += " 解析=" + strings.Join(sts, ", ")
					}
				}
				if g.diags > 0 {
					line += fmt.Sprintf(" 有效诊断=%d", g.diags)
				}
				if g.exitCode != 0 {
					line += fmt.Sprintf(" 退出=%d", g.exitCode)
				}
				if len(g.codes) > 0 {
					var cs []string
					for code, n := range g.codes {
						cs = append(cs, fmt.Sprintf("%s×%d", code, n))
					}
					sort.Strings(cs)
					line += " 故障码=" + strings.Join(cs, ",")
				}
				for _, w := range WrapText(line, width-2, "  ") {
					b.WriteString("  " + p.Dim(w) + "\n")
				}
				if len(g.rules) > 0 {
					sort.Strings(g.rules)
					for _, w := range WrapText("规则: "+strings.Join(g.rules, ", "), width-4, "  ") {
						b.WriteString("    " + p.Dim(w) + "\n")
					}
				}
			}
		}
	}
	if len(rep.Skipped) > 0 && !r.opts.Quiet {
		b.WriteString(p.Yellow("跳过项") + "\n")
		for _, s := range rep.Skipped {
			b.WriteString("  " + s.ID + ": " + s.Reason + "\n")
		}
	}
	b.WriteString(fmt.Sprintf("例外命中: %d，基线命中: %d\n", rep.Exceptions.Hits, rep.Baseline.Hits))
	return b.String()
}

// occurrenceCompact 输出单条命中的紧凑定位行，按显示宽度截断路径/符号。
func (r *Renderer) occurrenceCompact(d report.Diagnostic, width int, includePath bool) string {
	p := r.palOut
	budget := width - 4
	if budget < 20 {
		budget = 20
	}
	symW := DisplayWidth(d.Symbol)
	loc := d.Path
	if d.Line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", d.Path, d.Line, d.Column)
	}
	if includePath {
		maxLoc := budget
		if d.Symbol != "" {
			maxLoc = budget - symW - 2
		}
		if maxLoc < 16 {
			maxLoc = 16
		}
		locPlain := EllipsizeMiddle(loc, maxLoc)
		out := p.Cyan(locPlain)
		if d.Symbol != "" {
			sym := d.Symbol
			if DisplayWidth(locPlain)+2+symW > budget {
				sym = TruncateDisplay(sym, budget-DisplayWidth(locPlain)-3)
			}
			out += "  " + p.Magenta(sym)
		}
		return out
	}
	headPlain := fmt.Sprintf("[%s] %s ", strings.ToUpper(d.Severity), d.ID)
	avail := budget - DisplayWidth(headPlain)
	if d.Symbol != "" {
		avail -= symW + 2
	}
	if avail < 12 {
		avail = 12
	}
	locPlain := EllipsizeMiddle(loc, avail)
	out := p.Severity(d.Severity, "["+strings.ToUpper(d.Severity)+"]") + " " + p.Cyan(d.ID)
	if d.Symbol != "" {
		out += "  " + p.Magenta(d.Symbol)
	}
	out += "  " + p.Cyan(locPlain)
	return out
}

func splitDiagnostics(list []report.Diagnostic) (hard, warns []report.Diagnostic) {
	for _, d := range list {
		if d.Severity == "warn" {
			warns = append(warns, d)
		} else {
			hard = append(hard, d)
		}
	}
	return hard, warns
}

type diagGroup struct {
	key      string
	label    string
	severity string
	items    []report.Diagnostic
}

func groupDiagnostics(list []report.Diagnostic, groupBy string) []diagGroup {
	byKey := map[string]*diagGroup{}
	rank := map[string]int{"forbid": 0, "error": 1, "warn": 2}
	for _, d := range list {
		var key, label, sev string
		switch groupBy {
		case "file":
			key = d.Path
			label = d.Path
			sev = "error"
			if d.Severity == "warn" {
				sev = "warn"
			}
		case "kind":
			key = d.Severity
			label = d.Severity
			sev = d.Severity
		default:
			key = d.Severity + "|" + d.ID
			label = d.ID
			sev = d.Severity
		}
		g, ok := byKey[key]
		if !ok {
			g = &diagGroup{key: key, label: label, severity: sev}
			byKey[key] = g
		}
		g.items = append(g.items, d)
		if rank[d.Severity] < rank[g.severity] {
			g.severity = d.Severity
		}
	}
	groups := make([]diagGroup, 0, len(byKey))
	for _, g := range byKey {
		sort.SliceStable(g.items, func(i, j int) bool {
			a, b := g.items[i], g.items[j]
			if a.Path != b.Path {
				return a.Path < b.Path
			}
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			if a.Column != b.Column {
				return a.Column < b.Column
			}
			return a.ID < b.ID
		})
		groups = append(groups, *g)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].severity != groups[j].severity {
			return rank[groups[i].severity] < rank[groups[j].severity]
		}
		if groups[i].label != groups[j].label {
			return groups[i].label < groups[j].label
		}
		return groups[i].key < groups[j].key
	})
	return groups
}

// wrapWithPrefix 输出带彩色前缀并按显示宽度换行的单条消息。
func wrapWithPrefix(prefixPlain, prefixColored, text string, width int, indent string) []string {
	if width <= 0 {
		return []string{prefixColored + text}
	}
	full := prefixPlain + text
	var out []string
	for i, line := range WrapText(full, width, indent) {
		if i == 0 && strings.HasPrefix(line, prefixPlain) {
			out = append(out, prefixColored+strings.TrimPrefix(line, prefixPlain))
		} else {
			out = append(out, line)
		}
	}
	return out
}

// toolWarningCovers 判断某工具是否已有聚合警告，避免能力/降级提示重复输出。
func toolWarningCovers(rep *report.Report, tool string) bool {
	for _, w := range rep.Warnings {
		if w.Tool == tool {
			return true
		}
		if w.Engine == "gcc.syntax" && (tool == "gcc" || strings.Contains(tool, "gcc")) {
			return true
		}
		if w.Engine == "rust.clippy" && (tool == "clippy" || tool == "cargo" || tool == "rustc") {
			return true
		}
	}
	return false
}

// renderObservationTree 渲染按工程分组的 PlatformIO/Rust 环境树。
func renderObservationTree(b *strings.Builder, p Palette, rep *report.Report, width int) {
	// 按工程分组，保持稳定顺序。
	projects := map[string][]report.ToolchainObservation{}
	var order []string
	for _, o := range rep.Observations {
		name := o.Project
		if name == "" {
			name = o.Target
		}
		if _, ok := projects[name]; !ok {
			order = append(order, name)
		}
		projects[name] = append(projects[name], o)
	}
	sort.Strings(order)
	for _, proj := range order {
		obs := projects[proj]
		b.WriteString("\n" + p.Bold(proj) + "\n")
		// 按生态分组。
		byEco := map[string][]report.ToolchainObservation{}
		var ecos []string
		for _, o := range obs {
			if _, ok := byEco[o.Ecosystem]; !ok {
				ecos = append(ecos, o.Ecosystem)
			}
			byEco[o.Ecosystem] = append(byEco[o.Ecosystem], o)
		}
		sort.SliceStable(ecos, func(i, j int) bool {
			rank := func(e string) int {
				switch e {
				case "platformio":
					return 0
				case "rust":
					return 1
				default:
					return 2
				}
			}
			return rank(ecos[i]) < rank(ecos[j])
		})
		for ei, eco := range ecos {
			branch := "├─"
			if ei == len(ecos)-1 {
				branch = "└─"
			}
			title := eco
			if eco == "platformio" {
				title = "PlatformIO"
			} else if eco == "rust" {
				title = "Rust"
			}
			b.WriteString("  " + p.Cyan(branch) + " " + p.Bold(title) + "\n")
			items := byEco[eco]
			var rows [][2]string
			switch eco {
			case "platformio":
				seenEnv := map[string]bool{}
				for _, o := range items {
					if o.Environment != "" && !seenEnv[o.Environment] {
						seenEnv[o.Environment] = true
						rows = append(rows, [2]string{"Environment", o.Environment})
					}
					if o.MCU != "" {
						rows = append(rows, [2]string{"MCU", o.MCU})
					}
					if o.Architecture != "" {
						rows = append(rows, [2]string{"Architecture", o.Architecture})
					}
					if o.Toolchain != "" {
						rows = append(rows, [2]string{"Toolchain", o.Toolchain})
					}
				}
			case "rust":
				for _, o := range items {
					if o.Channel != "" {
						rows = append(rows, [2]string{"Channel", o.Channel})
					}
					if o.RustTarget != "" {
						rows = append(rows, [2]string{"Target", o.RustTarget})
					}
					if o.Provider != "" {
						rows = append(rows, [2]string{"Provider", o.Provider})
					}
				}
			default:
				for _, o := range items {
					rows = append(rows, [2]string{"Target", o.Target})
				}
			}
			rows = uniqueRows(rows)
			for ri, row := range rows {
				pb := "│  ├─"
				if ri == len(rows)-1 {
					pb = "│  └─"
				}
				if ei == len(ecos)-1 {
					if ri == len(rows)-1 {
						pb = "   └─"
					} else {
						pb = "   ├─"
					}
				}
				plain := fmt.Sprintf("%s %-12s %s", pb, row[0], row[1])
				for _, line := range WrapText(plain, width-2, "     ") {
					b.WriteString("  " + p.Dim(line) + "\n")
				}
			}
		}
	}
}

func uniqueRows(rows [][2]string) [][2]string {
	seen := map[string]bool{}
	var out [][2]string
	for _, r := range rows {
		key := r[0] + "|" + r[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

// degradedCovers 判断能力提示是否已由降级提示表达，避免同一原因重复展示。
func degradedCovers(rep *report.Report, target, tool string) bool {
	for _, d := range rep.Degraded {
		if d.Target == target && d.Tool == tool {
			return true
		}
	}
	return false
}

func bestStatusText(status string) string {
	switch status {
	case "selected":
		return "已选"
	case "unapproved":
		return "未批准"
	case "version_too_low":
		return "低于项目最低版本"
	case "version_rejected":
		return "不满足版本策略"
	case "runtime_missing":
		return "缺运行时"
	case "version_mismatch":
		return "版本不符"
	case "local_invalid":
		return "本地入口无效"
	default:
		return "不可用"
	}
}

func coverageReasonCode(c report.Coverage) string {
	r := strings.TrimSpace(c.Reason)
	if strings.HasPrefix(r, "[") {
		if i := strings.Index(r, "]"); i > 1 {
			return r[1:i]
		}
	}
	if strings.HasPrefix(r, "部分实现") {
		return "declared_partial"
	}
	if c.ReasonCode != "" {
		return c.ReasonCode
	}
	return c.State
}

func truncateReason(s string, max int) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "]"); i > 1 {
			s = strings.TrimSpace(s[i+1:])
		}
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
