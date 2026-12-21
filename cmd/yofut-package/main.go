// Package main 提供本地候选发行包构建与校验入口，不用于正式发布。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/YoFut/Standards/internal/packaging"
)

// main 解析参数并执行本地打包与校验。
func main() {
	root := flag.String("root", ".", "仓库根目录")
	out := flag.String("out", ".tmp_overnight/dist", "输出目录")
	version := flag.String("version", "0.1.0-dev", "版本标识")
	verifyOnly := flag.Bool("verify-only", false, "仅校验已有输出目录")
	flag.Parse()
	if *verifyOnly {
		arts, err := packaging.VerifyDistribution(*out)
		if err != nil {
			fmt.Fprintln(os.Stderr, "校验失败:", err)
			os.Exit(2)
		}
		printJSON(map[string]any{"ok": true, "artifacts": arts})
		return
	}
	res, err := packaging.BuildLocal(*root, *out, *version)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打包失败:", err)
		os.Exit(2)
	}
	arts, err := packaging.VerifyDistribution(res.OutDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "归档校验失败:", err)
		os.Exit(2)
	}
	res.Artifacts = arts
	printJSON(res)
}

// printJSON 输出缩进 JSON 结果。
func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
