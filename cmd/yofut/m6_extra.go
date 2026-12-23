// 本文件实现 M6 深度探测、verify、策略锁更新与兼容矩阵命令。
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/runner"
)

// verifyGoMinimalLoad 用临时模块验证 go 工具可读取标准库类型与编译最小入口。
func verifyGoMinimalLoad(goPath string) (string, error) {
	dir, err := os.MkdirTemp("", "yofut-go-check-")
	if err != nil {
		return "", fmt.Errorf("创建 Go 最小加载目录失败: %w", err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.invalid/min\n\ngo 1.22\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"ok\") }\n"), 0o644); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	bin := filepath.Join(dir, "checkbin")
	cmd := exec.CommandContext(ctx, goPath, "build", "-o", bin, ".")
	cmd.Dir = dir
	env := os.Environ()
	env = append(env, "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOFLAGS=-mod=readonly")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("Go 最小加载超时")
	}
	if err != nil {
		return "", fmt.Errorf("Go 最小加载失败: %s", strings.TrimSpace(string(out)))
	}
	return "标准库类型与最小编译通过", nil
}

// runVerifyM6 使用共享计划校验配置、规则、目标、能力与锁文件。
func runVerifyM6(opt *cliOptions, stdout, stderr io.Writer) int {
	mode := opt.analysisMode
	if mode == "" {
		mode = "auto"
	}
	opt.analysisMode = mode
	checks := []checkEntry{}
	plan, err := prepareM6Plan(opt.root, opt, "")
	if err != nil {
		checks = append(checks, checkEntry{Name: "项目配置与发现", OK: false, Detail: err.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	checks = append(checks, checkEntry{Name: "规则与预设目录", OK: true, Detail: fmt.Sprintf("规则 %d 条，预设 %d 个", len(plan.Cat.Rules), len(plan.Cat.Presets))})
	checks = append(checks, checkEntry{Name: "项目与目标", OK: true, Detail: fmt.Sprintf("工作区 %s，目标 %d 个（分析模式 %s）", plan.Discovery.WorkspaceName, len(plan.Targets), mode)})
	for _, tp := range plan.Targets {
		checks = append(checks, checkEntry{Name: "目标 " + tp.Target.Name, OK: true, Detail: fmt.Sprintf("root=%s kind=%s 规则 %d 条 文件 %d 个", tp.Target.Root, tp.Target.Kind, len(tp.Sel.Rules), tp.Files)})
		for _, re := range tp.Resolution {
			ok := re.Status == "selected" || re.Status == "declarative" || re.Status == "not_probed"
			detail := fmt.Sprintf("%s %s: %s（%s）", tp.Target.Name, re.Tool, re.Status, re.Policy)
			if re.Selected != "" {
				detail += " 选定版本 " + re.Selected
			}
			if re.Reason != "" {
				detail += "：" + re.Reason
			}
			checks = append(checks, checkEntry{Name: "工具求解", OK: ok, Detail: detail})
		}
		for _, c := range tp.Capabilities {
			if c.Available || c.Optional || mode == "basic" || c.Tool == "node" {
				continue
			}
			checks = append(checks, checkEntry{Name: "能力 " + c.Tool, OK: false, Detail: c.Reason})
		}
	}
	if len(plan.Local) == 0 {
		checks = append(checks, checkEntry{Name: "本地规则来源", OK: true, Detail: "未启用"})
	} else {
		roots := make([]string, 0, len(plan.Local))
		for _, src := range plan.Local {
			roots = append(roots, src.Root)
		}
		checks = append(checks, checkEntry{Name: "本地规则来源", OK: true, Detail: strings.Join(roots, ", ")})
	}
	if _, excErr := config.LoadExceptions(plan.Root); excErr != nil {
		checks = append(checks, checkEntry{Name: "例外文件", OK: false, Detail: excErr.Error()})
	} else {
		checks = append(checks, checkEntry{Name: "例外文件", OK: true, Detail: "有效（或未配置）"})
	}
	if _, baseErr := config.LoadBaseline(plan.Root); baseErr != nil {
		checks = append(checks, checkEntry{Name: "基线文件", OK: false, Detail: baseErr.Error()})
	} else {
		checks = append(checks, checkEntry{Name: "基线文件", OK: true, Detail: "有效（或未配置）"})
	}
	lock, rawLock, lockErr := config.ReadLock(plan.Root)
	if lockErr != nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: lockErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	strategy := ""
	if lock.Schema == config.LockSchemaVersionM6 {
		strategy = lock.Strategy
	}
	expected, expErr := buildExpectedLockM6(plan, lock, strategy, mode, stageFromOpt(opt))
	if expErr != nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: expErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	if diffs := config.CompareLock(lock, expected); len(diffs) > 0 {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: "检测到漂移: " + strings.Join(diffs, "；") + "；请显式运行 yofut lock --update"})
	} else {
		checks = append(checks, checkEntry{Name: "锁文件", OK: true, Detail: fmt.Sprintf("摘要一致（schema=%d strategy=%s %s）", lock.Schema, lock.Strategy, config.LockFileDigest(rawLock))})
	}
	return outputCheckEntries(opt, checks, stdout, stderr)
}

// runLockM6 按显式策略生成/更新锁文件，不修改业务清单或工具链。
func runLockM6(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if !opt.update || len(args) != 0 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut lock --update [--strategy range|exact]", 2)
	}
	if opt.strategy != "" && opt.strategy != "range" && opt.strategy != "exact" {
		return writeCommandError(opt.format, stdout, stderr, "参数 --strategy 仅支持 range 或 exact", 2)
	}
	mode := opt.analysisMode
	if mode == "" || mode == "basic" {
		mode = "auto"
	}
	opt.analysisMode = mode
	plan, err := prepareM6Plan(opt.root, opt, "")
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	oldBytes, readErr := os.ReadFile(filepath.Join(plan.Root, config.LockFileName))
	var oldLock *config.Lock
	if readErr == nil {
		oldLock, _ = config.UnmarshalLock(oldBytes)
	}
	strategy := opt.strategy
	if strategy == "" {
		if plan.Cfg != nil && plan.Cfg.IsSchema2() {
			strategy = "range"
		} else if oldLock != nil && oldLock.Schema == config.LockSchemaVersionM6 {
			strategy = oldLock.Strategy
		} else {
			strategy = "exact"
		}
	}
	expected, err := buildExpectedLockM6(plan, oldLock, strategy, mode, "release")
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	newBytes, err := expected.Marshal()
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	var diffs []string
	if readErr != nil {
		if !os.IsNotExist(readErr) {
			return writeCommandError(opt.format, stdout, stderr, "读取现有锁文件失败: "+readErr.Error(), 2)
		}
		diffs = []string{"原锁文件不存在，已生成新锁文件"}
	} else if bytes.Equal(oldBytes, newBytes) {
		if opt.format == "json" {
			obj := struct {
				Schema  int      `json:"schema"`
				Updated bool     `json:"updated"`
				Diff    []string `json:"diff"`
			}{Schema: 1, Updated: false, Diff: []string{}}
			return writeJSON(stdout, stderr, obj)
		}
		fmt.Fprintln(stdout, "锁文件已是最新，无差异")
		return 0
	} else if oldLock == nil {
		diffs = []string{"原锁文件无法解析（请显式更新）"}
	} else {
		diffs = config.CompareLock(oldLock, expected)
		if len(diffs) == 0 {
			diffs = []string{"锁文件文本格式或顺序变化"}
		}
	}
	if err := os.WriteFile(filepath.Join(plan.Root, config.LockFileName), newBytes, 0o644); err != nil {
		return writeCommandError(opt.format, stdout, stderr, "写入锁文件失败: "+err.Error(), 2)
	}
	if opt.format == "json" {
		obj := struct {
			Schema  int      `json:"schema"`
			Updated bool     `json:"updated"`
			Diff    []string `json:"diff"`
		}{Schema: 1, Updated: true, Diff: diffs}
		return writeJSON(stdout, stderr, obj)
	}
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	fmt.Fprintf(stdout, "%s 已更新 %s（策略 %s），差异如下：\n", pal.Green("✔"), pal.Cyan(config.LockFileName), pal.Magenta(strategy))
	for _, d := range diffs {
		fmt.Fprintf(stdout, "  %s %s\n", pal.Yellow("-"), d)
	}
	return 0
}

// cmdCompatibility 输出/校验兼容目标矩阵，不联网、不修改目标文件。
func cmdCompatibility(opt *cliOptions, rest []string, stdout, stderr io.Writer) int {
	sub := "matrix"
	if len(rest) == 1 {
		sub = rest[0]
	} else if len(rest) > 1 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut compatibility [matrix|check]", 2)
	}
	targets, err := compat.LoadTargets(standards.Assets)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	switch sub {
	case "check":
		if opt.format == "json" {
			return writeJSON(stdout, stderr, struct {
				Schema        int    `json:"schema"`
				OK            bool   `json:"ok"`
				AdapterDigest string `json:"adapterDigest"`
			}{Schema: 1, OK: true, AdapterDigest: compat.AdapterDigest(targets)})
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 兼容目标矩阵有效：工具 %d 个，平台 %s，适配器摘要 %s\n",
			pal.Green("✔"), len(targets.Tools), pal.Cyan(strings.Join(targets.Platforms, "、")), pal.Dim(compat.AdapterDigest(targets)))
		return 0
	case "matrix":
		var obs []compat.Observation
		for _, name := range []string{"go", "typescript", "node", "vue", "rust", "gcc", "clang"} {
			probeName := name
			reportTool := name
			if name == "rust" {
				probeName = "rustc"
			}
			ts, ok := runner.ProbeSystemTool(probeName)
			if !ok || !ts.Available {
				continue
			}
			obs = append(obs, compat.Observation{Platform: runtime.GOOS + "/" + runtime.GOARCH, Tool: reportTool, Version: ts.Version, Status: "detected", Source: "本机 PATH 探测"})
		}
		md := compat.RenderMatrix(targets, obs)
		if opt.format == "json" {
			type obsView struct {
				Platform string `json:"platform"`
				Tool     string `json:"tool"`
				Version  string `json:"version"`
				Status   string `json:"status"`
			}
			views := make([]obsView, 0, len(obs))
			for _, o := range obs {
				views = append(views, obsView{Platform: o.Platform, Tool: o.Tool, Version: o.Version, Status: o.Status})
			}
			return writeJSON(stdout, stderr, struct {
				Schema        int       `json:"schema"`
				Reviewed      string    `json:"reviewed"`
				Strategy      string    `json:"strategy"`
				Channel       string    `json:"channel"`
				Platforms     []string  `json:"platforms"`
				AdapterDigest string    `json:"adapterDigest"`
				Observations  []obsView `json:"observations"`
				Markdown      string    `json:"markdown"`
			}{Schema: 1, Reviewed: targets.Reviewed, Strategy: targets.Strategy, Channel: targets.Channel,
				Platforms: targets.Platforms, AdapterDigest: compat.AdapterDigest(targets), Observations: views, Markdown: md})
		}
		fmt.Fprint(stdout, md)
		return 0
	default:
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知 compatibility 子命令 %q", sub), 2)
	}
}
