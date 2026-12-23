// 本文件实现 baseline create 与 baseline prune 显式命令。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/runner"
)

// rawCheckResult 保存用于基线生成的原始执行结果（不应用现有基线/例外）。
type rawCheckResult struct {
	pc       *projectContext
	res      runner.Result
	failures []report.Failure
}

// collectRawCheck 执行与 check 相同的预检和规则收集，但不应用基线/例外。
func collectRawCheck(root string) (*rawCheckResult, error) {
	pc, err := loadProject(root)
	if err != nil {
		return nil, err
	}
	lock, _, err := config.ReadLock(root)
	if err != nil {
		return nil, err
	}
	expected, _, expErr := buildExpectedLock(pc.Cat, pc.Raw, pc.Sel)
	if expErr != nil {
		return nil, expErr
	}
	diffs := config.CompareLock(lock, expected)
	if len(diffs) > 0 {
		return nil, fmt.Errorf("锁文件漂移: %s；请显式运行 yofut lock --update", diffs[0])
	}
	res := runner.Run(context.Background(), runner.Options{Root: root, Config: pc.Cfg, Selection: pc.Sel, Mode: "check"})
	out := &rawCheckResult{pc: pc, res: res, failures: append([]report.Failure{}, res.Failures...)}
	if len(out.failures) > 0 {
		return nil, fmt.Errorf("存在执行故障，不能生成或裁剪基线（%s）", out.failures[0].Message)
	}
	return out, nil
}

// cmdBaseline 处理显式基线创建与收缩。
func cmdBaseline(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || (args[0] != "create" && args[0] != "prune") {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut baseline create|prune", 2)
	}
	raw, err := collectRawCheck(opt.root)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	baselinePath := filepath.Join(opt.root, config.BaselineFileName)
	switch args[0] {
	case "create":
		entries, err := config.BuildBaselineEntries(opt.root, raw.pc.Cat, raw.res.Diagnostics)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		bf := config.BaselineFile{Schema: config.SchemaVersion, Entries: entries}
		data, err := json.MarshalIndent(bf, "", "  ")
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "编码基线失败: "+err.Error(), 2)
		}
		data = append(data, '\n')
		if err := os.WriteFile(baselinePath, data, 0o644); err != nil {
			return writeCommandError(opt.format, stdout, stderr, "写入基线失败: "+err.Error(), 2)
		}
		if opt.format == "json" {
			obj := struct {
				Schema  int `json:"schema"`
				Entries int `json:"entries"`
				Count   int `json:"count"`
			}{Schema: 1, Entries: len(entries)}
			for _, e := range entries {
				obj.Count += e.Count
			}
			return writeJSON(stdout, stderr, obj)
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 已生成 %s：%d 条记录（共 %d 次出现），请人工审阅后提交\n", pal.Green("✔"), pal.Cyan(config.BaselineFileName), len(entries), totalCount(entries))
		return 0
	case "prune":
		existing, err := config.LoadBaseline(opt.root)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		if existing == nil {
			return writeCommandError(opt.format, stdout, stderr, "未找到基线文件 "+config.BaselineFileName, 2)
		}
		// 按当前诊断指纹与规则/路径/符号匹配。
		type key struct {
			rule, file, symbol, fp string
		}
		nowCounts := map[key]int{}
		for _, d := range raw.res.Diagnostics {
			if d.Severity != "error" {
				continue
			}
			k := key{rule: d.ID, file: filepath.ToSlash(d.Path), symbol: d.Symbol, fp: config.DiagnosticFingerprint(opt.root, d)}
			nowCounts[k]++
		}
		var kept []config.BaselineEntry
		removed := 0
		for _, e := range existing.Entries {
			r, ok := raw.pc.Cat.RuleByID(e.Rule)
			if !ok || r.Severity == "forbid" || r.Severity != "error" {
				return writeCommandError(opt.format, stdout, stderr, "基线包含非法或 forbid/非 error 条目: "+e.Rule, 2)
			}
			k := key{rule: e.Rule, file: filepath.ToSlash(e.File), symbol: e.Symbol, fp: e.Fingerprint}
			if nowCounts[k] == 0 {
				removed++
				continue
			}
			kept = append(kept, e)
		}
		if kept == nil {
			kept = []config.BaselineEntry{}
		}
		bf := config.BaselineFile{Schema: config.SchemaVersion, Entries: kept}
		newData, err := json.MarshalIndent(bf, "", "  ")
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "编码基线失败: "+err.Error(), 2)
		}
		newData = append(newData, '\n')
		oldData, _ := os.ReadFile(baselinePath)
		updated := !bytes.Equal(oldData, newData)
		if updated {
			if err := os.WriteFile(baselinePath, newData, 0o644); err != nil {
				return writeCommandError(opt.format, stdout, stderr, "写入基线失败: "+err.Error(), 2)
			}
		}
		if opt.format == "json" {
			obj := struct {
				Schema  int  `json:"schema"`
				Removed int  `json:"removed"`
				Kept    int  `json:"kept"`
				Updated bool `json:"updated"`
			}{Schema: 1, Removed: removed, Kept: len(kept), Updated: updated}
			return writeJSON(stdout, stderr, obj)
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 基线裁剪完成：移除 %d 条消失记录，保留 %d 条\n", pal.Green("✔"), removed, len(kept))
		return 0
	}
	return 2
}

// totalCount 汇总基线出现次数。
func totalCount(entries []config.BaselineEntry) int {
	n := 0
	for _, e := range entries {
		n += e.Count
	}
	return n
}
