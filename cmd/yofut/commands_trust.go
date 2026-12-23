// 本文件实现本地工具与 facts 采集器的显式信任审批命令（trust list/approve/revoke）。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/trust"
)

// cmdTrust 处理 trust list/approve-tool/approve-collector/revoke-tool/revoke-collector。
func cmdTrust(opt *cliOptions, rest []string, stdout, stderr io.Writer) int {
	if len(rest) == 0 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut trust list|approve-tool|approve-collector|revoke-tool|revoke-collector", 2)
	}
	sub := rest[0]
	args := rest[1:]
	switch sub {
	case "list":
		if len(args) != 0 {
			return writeCommandError(opt.format, stdout, stderr, "用法: yofut trust list", 2)
		}
		f, err := trust.Load(opt.root)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		if opt.format == "json" {
			return writeJSON(stdout, stderr, struct {
				Schema     int                       `json:"schema"`
				Tools      []trust.ToolApproval      `json:"tools"`
				Collectors []trust.CollectorApproval `json:"collectors"`
			}{Schema: 1, Tools: f.Tools, Collectors: f.Collectors})
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s %s\n", pal.Bold("工具审批:"), trust.FileName)
		if len(f.Tools) == 0 {
			fmt.Fprintln(stdout, "  （无）")
		}
		for _, t := range f.Tools {
			fmt.Fprintf(stdout, "  %s %s\n    path=%s\n    digest=%s", pal.Cyan(t.Name), pal.Dim(t.Version), t.Path, t.Digest)
			if t.Version != "" {
				fmt.Fprintf(stdout, " version=%s", t.Version)
			}
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "%s\n", pal.Bold("采集器审批:"))
		if len(f.Collectors) == 0 {
			fmt.Fprintln(stdout, "  （无）")
		}
		for _, c := range f.Collectors {
			fmt.Fprintf(stdout, "  %s %s\n", pal.Cyan(c.Name), c.Digest)
		}
		return 0
	case "approve-tool":
		if len(args) != 2 {
			return writeCommandError(opt.format, stdout, stderr, "用法: yofut trust approve-tool <名称> <可执行/入口路径>", 2)
		}
		name, pathArg := args[0], args[1]
		abs, err := filepath.Abs(pathArg)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "解析工具路径失败: "+err.Error(), 2)
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "解析工具真实路径失败: "+err.Error(), 2)
		}
		st, err := os.Stat(real)
		if err != nil || st.IsDir() {
			return writeCommandError(opt.format, stdout, stderr, "工具路径不是普通文件: "+pathArg, 2)
		}
		digest, err := digestFile(real)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "计算工具摘要失败: "+err.Error(), 2)
		}
		if err := trust.ApproveTool(opt.root, name, real, digest, ""); err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		if opt.format == "json" {
			return writeJSON(stdout, stderr, struct {
				Schema int    `json:"schema"`
				OK     bool   `json:"ok"`
				Name   string `json:"name"`
				Path   string `json:"path"`
				Digest string `json:"digest"`
			}{Schema: 1, OK: true, Name: name, Path: real, Digest: digest})
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 已批准工具 %s：%s（%s）\n", pal.Green("✔"), pal.Cyan(name), real, digest)
		return 0
	case "approve-collector":
		if len(args) != 2 {
			return writeCommandError(opt.format, stdout, stderr, "用法: yofut trust approve-collector <名称> <sha256:摘要>", 2)
		}
		name, digest := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
		if err := trust.ApproveCollector(opt.root, name, digest); err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		if opt.format == "json" {
			return writeJSON(stdout, stderr, struct {
				Schema int    `json:"schema"`
				OK     bool   `json:"ok"`
				Name   string `json:"name"`
				Digest string `json:"digest"`
			}{Schema: 1, OK: true, Name: name, Digest: digest})
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 已批准采集器 %s：%s\n", pal.Green("✔"), pal.Cyan(name), digest)
		return 0
	case "revoke-tool":
		if len(args) != 2 && len(args) != 1 {
			return writeCommandError(opt.format, stdout, stderr, "用法: yofut trust revoke-tool <名称> [路径]", 2)
		}
		f, err := trust.Load(opt.root)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		var targetReal string
		if len(args) == 2 {
			abs, _ := filepath.Abs(args[1])
			targetReal, _ = filepath.EvalSymlinks(abs)
		}
		kept := f.Tools[:0]
		removed := 0
		for _, t := range f.Tools {
			match := t.Name == args[0]
			if targetReal != "" {
				match = match && strings.EqualFold(filepath.Clean(t.Path), filepath.Clean(targetReal))
			}
			if match {
				removed++
				continue
			}
			kept = append(kept, t)
		}
		f.Tools = kept
		if err := trust.Save(opt.root, f); err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
		if opt.format == "json" {
			return writeJSON(stdout, stderr, struct {
				Schema  int  `json:"schema"`
				OK      bool `json:"ok"`
				Removed int  `json:"removed"`
			}{Schema: 1, OK: true, Removed: removed})
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 已撤销 %d 条工具审批\n", pal.Green("✔"), removed)
		return 0
	default:
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知 trust 子命令 %q", sub), 2)
	}
}

// digestFile 计算文件内容的 sha256: 摘要。
func digestFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
