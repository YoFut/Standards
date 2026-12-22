// 本文件实现 contract verify CLI 命令。
package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/contract"
)

// cmdContract 实现通用契约与黄金向量只读验证。
func cmdContract(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || args[0] != "verify" {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut contract verify --manifest <相对路径> [--expect-version N]", 2)
	}
	if opt.manifest == "" {
		return writeCommandError(opt.format, stdout, stderr, "contract verify 必须指定 --manifest <相对路径>", 2)
	}
	name, version, problems, err := contract.VerifyManifest(opt.root, opt.manifest, opt.expectVersion)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	if opt.format == "json" {
		obj := struct {
			Schema   int      `json:"schema"`
			Contract string   `json:"contract"`
			Version  int      `json:"version"`
			OK       bool     `json:"ok"`
			Problems []string `json:"problems"`
			ExitCode int      `json:"exitCode"`
		}{Schema: 1, Contract: name, Version: version, OK: len(problems) == 0, Problems: problems}
		if obj.Problems == nil {
			obj.Problems = []string{}
		}
		if len(problems) > 0 {
			obj.ExitCode = 2
		}
		if out := writeJSON(stdout, stderr, obj); out != 0 {
			return out
		}
		return obj.ExitCode
	}
	if len(problems) > 0 {
		fmt.Fprintf(stderr, "契约 %s v%d 验证失败：\n", name, version)
		for _, p := range problems {
			fmt.Fprintf(stderr, "  - %s\n", p)
		}
		return 2
	}
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	fmt.Fprintf(stdout, "%s 契约 %s v%d 验证通过（%s）\n", pal.Green("✔"), pal.Bold(pal.Cyan(name)), version, pal.Dim(strings.TrimSpace(opt.manifest)))
	return 0
}
