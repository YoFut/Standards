// 本文件实现 lint 与 check 命令的配置预检、锁漂移校验、执行与报告输出。
package main

import (
	"context"
	"fmt"
	"io"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/runner"
)

// cmdCheck 执行 lint 或 check，并按契约输出报告与退出码。
func cmdCheck(opt *cliOptions, mode string, stdout, stderr io.Writer) int {
	rep := report.New(mode)
	finishEarly := func() int {
		rep.Finalize(false)
		return outputReport(opt, rep, stdout, stderr)
	}
	if opt.release && mode == "lint" {
		rep.AddFailure("config", "", "", "lint 为快速静态检查，不能用于发布报告（请使用 check --release）")
		return finishEarly()
	}
	pc, err := loadProject(opt.root)
	if err != nil {
		rep.AddFailure("config", "", "", err.Error())
		return finishEarly()
	}
	sel := pc.Sel
	lock, lockRaw, err := config.ReadLock(opt.root)
	if err != nil {
		rep.AddFailure("lock", "", "", err.Error())
		return finishEarly()
	}
	rep.LockDigest = config.LockFileDigest(lockRaw)

	expected, _, expErr := buildExpectedLock(pc.Cat, pc.Raw, sel)
	if expErr == nil && expected != nil {
		diffs := config.CompareLock(lock, expected)
		if len(diffs) > 0 {
			for _, d := range diffs {
				rep.AddFailure("lock", "", "", d)
			}
			rep.AddFailure("lock", "", "", "锁文件与当前配置、规则或本地来源不一致，请显式运行 yofut lock --update 更新锁文件")
			return finishEarly()
		}
	}
	if opt.release {
		if !sel.ReleaseAllowed {
			rep.AddFailure("config", "", "", "所选预设包含 release=false 的预设，拒绝生成发布报告")
		}
		for _, sr := range sel.Rules {
			if sr.Rule.Status != "implemented" {
				rep.AddFailure("coverage", sr.Rule.ID, "", "发布报告要求全部选中规则已实现，规则状态为 "+sr.Rule.Status)
			}
		}
		if len(rep.Failures) > 0 {
			return finishEarly()
		}
	}

	res := runner.Run(context.Background(), runner.Options{
		Root:      opt.root,
		Config:    pc.Cfg,
		Selection: sel,
		Mode:      mode,
	})
	rep.Diagnostics = append(rep.Diagnostics, res.Diagnostics...)
	rep.Coverage = append(rep.Coverage, res.Coverage...)
	rep.Failures = append(rep.Failures, res.Failures...)
	rep.Skipped = append(rep.Skipped, res.Skipped...)
	rep.Tools = append(rep.Tools, res.Tools...)

	kept, exHits, baseHits, evidenceFailures := config.ApplyEvidence(opt.root, pc.Cat, rep.Diagnostics)
	rep.Diagnostics = kept
	rep.Exceptions.Hits += exHits
	rep.Baseline.Hits += baseHits
	rep.Failures = append(rep.Failures, evidenceFailures...)

	if mode == "lint" {
		rep.Notice = "快速静态检查报告，不具发布资格"
	} else if !opt.release {
		if hasPreset(sel, "starter-go") {
			rep.Notice = "非发布用途：starter-go 仅为最小可运行示例，未覆盖完整 backend-go 规则"
		} else {
			rep.Notice = "非发布用途：普通 check 报告不具发布资格"
		}
		if hasLocalRule(sel) {
			rep.Notice += "；包含本地规则（仅本项目可见）"
		}
	}

	releaseEligible := false
	if opt.release && mode == "check" {
		releaseEligible = sel.ReleaseAllowed && len(rep.Failures) == 0 && rep.Baseline.Hits == 0
		for _, sr := range sel.Rules {
			if sr.Rule.Status != "implemented" {
				releaseEligible = false
			}
		}
		for _, c := range rep.Coverage {
			if c.State != "passed" && c.State != "findings" {
				releaseEligible = false
			}
		}
		if !releaseEligible && rep.Notice == "" {
			rep.Notice = "发布报告未满足全部强制证据要求"
		}
	}
	rep.Finalize(releaseEligible)
	return outputReport(opt, rep, stdout, stderr)
}

// hasPreset 判断解析后的预设链是否包含指定名称。
func hasPreset(sel *catalog.Selection, name string) bool {
	for _, p := range sel.Presets {
		if p == name {
			return true
		}
	}
	return false
}

// hasLocalRule 判断选择中是否包含本地来源规则。
func hasLocalRule(sel *catalog.Selection) bool {
	for _, sr := range sel.Rules {
		if !sr.Rule.IsPublic() {
			return true
		}
	}
	return false
}

// outputReport 按格式输出报告，返回退出码。
func outputReport(opt *cliOptions, rep *report.Report, stdout, stderr io.Writer) int {
	if opt.format == "json" {
		data, err := rep.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "错误: %s\n", err.Error())
			return 2
		}
		_, _ = stdout.Write(data)
		return rep.ExitCode
	}
	fmt.Fprint(stdout, rep.Text())
	return rep.ExitCode
}
