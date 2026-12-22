// 本文件提供 check/lint 入口委托与报告输出辅助。
package main

import (
	"fmt"
	"io"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/report"
)

// cmdCheck 委托给 M6 共享执行计划实现。
func cmdCheck(opt *cliOptions, mode string, args []string, stdout, stderr io.Writer) int {
	return runCheckM6(opt, mode, args, stdout, stderr)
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
	renderer := console.New(stdout, stderr, console.Options{
		Color: opt.colorMode, Progress: "none", GroupBy: opt.groupBy, Width: opt.widthMode,
		MaxIssues: opt.maxIssues, Verbose: opt.verbose, Quiet: opt.quiet,
	})
	defer renderer.Close()
	fmt.Fprint(stdout, renderer.RenderReport(rep))
	return rep.ExitCode
}
