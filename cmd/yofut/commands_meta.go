// 本文件实现只读元数据命令：version、rules、explain 与 docs。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
)

// docsGeneratedPath 返回规则参考页相对项目根的路径。
func docsGeneratedPath(root string) string {
	return filepath.Join(root, "docs", "rules.generated.md")
}

// cmdVersion 输出工具版本、内嵌规则版本与运行平台。
func cmdVersion(opt *cliOptions, stdout, stderr io.Writer) int {
	if opt.format == "json" {
		obj := struct {
			Schema       int    `json:"schema"`
			Tool         string `json:"tool"`
			Version      string `json:"version"`
			RulesVersion string `json:"rulesVersion"`
			Platform     string `json:"platform"`
		}{
			Schema:       1,
			Tool:         "yofut",
			Version:      toolVersion,
			RulesVersion: catalog.RulesVersion,
			Platform:     runtime.GOOS + "/" + runtime.GOARCH,
		}
		return writeJSON(stdout, stderr, obj)
	}
	fmt.Fprintf(stdout, "yofut %s\n", toolVersion)
	fmt.Fprintf(stdout, "规则版本: %s\n", catalog.RulesVersion)
	fmt.Fprintf(stdout, "平台: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	return 0
}

// writeJSON 使用不转义 HTML 的缩进 JSON 输出对象。
func writeJSON(stdout, stderr io.Writer, v any) int {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "错误: 编码 JSON 输出失败: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, sb.String())
	return 0
}

// cmdRules 列出规则最终等级、预设来源、来源、实现状态与检查器。
func cmdRules(opt *cliOptions, stdout, stderr io.Writer) int {
	type row struct {
		ID        string   `json:"id"`
		Severity  string   `json:"severity"`
		Status    string   `json:"status"`
		Engine    string   `json:"engine"`
		Check     string   `json:"check"`
		Preset    string   `json:"preset"`
		Presets   []string `json:"presets"`
		Source    string   `json:"source"`
		Title     string   `json:"title"`
		Languages []string `json:"languages"`
		Missing   []string `json:"missingEvidence,omitempty"`
	}

	var rows []row
	cfgPath := filepath.Join(opt.root, config.ConfigFileName)
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		cfg, _, cfgErr := config.Load(opt.root)
		if cfgErr != nil {
			return writeCommandError(opt.format, stdout, stderr, cfgErr.Error(), 2)
		}
		if cfg.IsSchema2() {
			locals, lerr := config.LocalSources(opt.root, cfg)
			if lerr != nil {
				return writeCommandError(opt.format, stdout, stderr, lerr.Error(), 2)
			}
			sources := []catalog.Source{{Kind: "builtin", Root: "builtin", FS: standards.Assets}}
			sources = append(sources, locals...)
			cat, cerr := catalog.LoadSources(sources)
			if cerr != nil {
				return writeCommandError(opt.format, stdout, stderr, cerr.Error(), 2)
			}
			byID := map[string]*row{}
			for _, proj := range cfg.Projects {
				sel, rerr := cat.Resolve(config.EffectiveExtends(cfg, proj), config.EffectiveRules(cfg, proj))
				if rerr != nil {
					return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("工程 %q 预设解析失败: %v", proj.Name, rerr), 2)
				}
				for _, sr := range sel.Rules {
					r := sr.Rule
					existing, ok := byID[r.ID]
					if !ok {
						existing = &row{ID: r.ID, Severity: sr.Severity, Status: r.Status, Engine: r.Engine, Check: r.Check,
							Source: r.SourceLabel(), Title: r.Title, Languages: r.Languages, Missing: r.MissingEvidence}
						byID[r.ID] = existing
					}
					for _, src := range sr.Sources {
						name := proj.Name + ":" + src
						if !containsString(existing.Presets, name) {
							existing.Presets = append(existing.Presets, name)
						}
					}
				}
			}
			ids := make([]string, 0, len(byID))
			for id := range byID {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				rw := byID[id]
				sort.Strings(rw.Presets)
				rw.Preset = strings.Join(rw.Presets, ",")
				rows = append(rows, *rw)
			}
		} else {
			pc, loadErr := loadProject(opt.root)
			if loadErr != nil {
				return writeCommandError(opt.format, stdout, stderr, loadErr.Error(), 2)
			}
			for _, sr := range pc.Sel.Rules {
				r := sr.Rule
				rows = append(rows, row{
					ID: r.ID, Severity: sr.Severity, Status: r.Status, Engine: r.Engine,
					Check: r.Check, Preset: strings.Join(sr.Sources, ","), Presets: sr.Sources,
					Source: r.SourceLabel(), Title: r.Title, Languages: r.Languages, Missing: r.MissingEvidence,
				})
			}
		}
	} else {
		cat, err := catalog.Load(standards.Assets)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, "加载内嵌规则目录失败: "+err.Error(), 2)
		}
		for _, id := range cat.RuleOrder {
			r := cat.Rules[id]
			rows = append(rows, row{
				ID: r.ID, Severity: r.Severity, Status: r.Status, Engine: r.Engine,
				Check: r.Check, Preset: "-", Presets: []string{}, Source: "builtin",
				Title: r.Title, Languages: r.Languages, Missing: r.MissingEvidence,
			})
		}
	}
	if opt.format == "json" {
		obj := struct {
			Schema       int    `json:"schema"`
			RulesVersion string `json:"rulesVersion"`
			Rules        []row  `json:"rules"`
		}{Schema: 1, RulesVersion: catalog.RulesVersion, Rules: rows}
		return writeJSON(stdout, stderr, obj)
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "规则 ID\t级别\t状态\t检查器\t预设来源\t来源\t引擎\t标题")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Severity, r.Status, r.Check, r.Preset, r.Source, r.Engine, r.Title)
	}
	tw.Flush()
	return 0
}

// cmdExplain 输出单条规则的原因、修复方式与正反示例。
func cmdExplain(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut explain <规则ID>", 2)
	}
	id := args[0]
	var cat *catalog.Catalog
	if _, statErr := os.Stat(filepath.Join(opt.root, config.ConfigFileName)); statErr == nil {
		cfg, _, cfgErr := config.Load(opt.root)
		if cfgErr != nil {
			return writeCommandError(opt.format, stdout, stderr, cfgErr.Error(), 2)
		}
		locals, lerr := config.LocalSources(opt.root, cfg)
		if lerr != nil {
			return writeCommandError(opt.format, stdout, stderr, lerr.Error(), 2)
		}
		sources := []catalog.Source{{Kind: "builtin", Root: "builtin", FS: standards.Assets}}
		sources = append(sources, locals...)
		loaded, cerr := catalog.LoadSources(sources)
		if cerr != nil {
			return writeCommandError(opt.format, stdout, stderr, cerr.Error(), 2)
		}
		if !cfg.IsSchema2() {
			pc, loadErr := loadProject(opt.root)
			if loadErr != nil {
				return writeCommandError(opt.format, stdout, stderr, loadErr.Error(), 2)
			}
			cat = pc.Cat
		} else {
			cat = loaded
		}
	} else {
		publicCat, loadErr := catalog.Load(standards.Assets)
		if loadErr != nil {
			return writeCommandError(opt.format, stdout, stderr, "加载内嵌规则目录失败: "+loadErr.Error(), 2)
		}
		cat = publicCat
	}
	r, ok := cat.RuleByID(id)
	if !ok {
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知规则 ID: %s", id), 2)
	}
	var posFiles, negFiles []fixtureView
	if r.Positive != "" {
		files, ferr := cat.RuleFixtureFiles(r, r.Positive)
		if ferr != nil {
			return writeCommandError(opt.format, stdout, stderr, ferr.Error(), 2)
		}
		for _, f := range files {
			posFiles = append(posFiles, fixtureView{Path: f.Path, Content: f.Content})
		}
	}
	if r.Negative != "" {
		files, ferr := cat.RuleFixtureFiles(r, r.Negative)
		if ferr != nil {
			return writeCommandError(opt.format, stdout, stderr, ferr.Error(), 2)
		}
		for _, f := range files {
			negFiles = append(negFiles, fixtureView{Path: f.Path, Content: f.Content})
		}
	}
	if opt.format == "json" {
		obj := struct {
			Schema          int           `json:"schema"`
			ID              string        `json:"id"`
			Title           string        `json:"title"`
			Severity        string        `json:"severity"`
			Status          string        `json:"status"`
			Scope           string        `json:"scope"`
			Languages       []string      `json:"languages"`
			Engine          string        `json:"engine"`
			Check           string        `json:"check"`
			Source          string        `json:"source"`
			SourcePath      string        `json:"sourcePath"`
			Reason          string        `json:"reason"`
			Remedy          string        `json:"remedy"`
			Boundary        string        `json:"boundary,omitempty"`
			Positive        string        `json:"positive,omitempty"`
			Negative        string        `json:"negative,omitempty"`
			MissingEvidence []string      `json:"missingEvidence,omitempty"`
			Uncovered       []string      `json:"uncovered,omitempty"`
			PositiveFiles   []fixtureView `json:"positiveFiles"`
			NegativeFiles   []fixtureView `json:"negativeFiles"`
		}{
			Schema: 1, ID: r.ID, Title: r.Title, Severity: r.Severity, Status: r.Status,
			Scope: r.Scope, Languages: r.Languages, Engine: r.Engine, Check: r.Check,
			Source: r.SourceLabel(), SourcePath: r.SourcePath,
			Reason: r.Reason, Remedy: r.Remedy, Boundary: r.Boundary,
			Positive: r.Positive, Negative: r.Negative,
			MissingEvidence: r.MissingEvidence, Uncovered: r.Uncovered,
			PositiveFiles: posFiles, NegativeFiles: negFiles,
		}
		if obj.PositiveFiles == nil {
			obj.PositiveFiles = []fixtureView{}
		}
		if obj.NegativeFiles == nil {
			obj.NegativeFiles = []fixtureView{}
		}
		return writeJSON(stdout, stderr, obj)
	}
	fmt.Fprintf(stdout, "规则: %s\n", r.ID)
	fmt.Fprintf(stdout, "标题: %s\n", r.Title)
	fmt.Fprintf(stdout, "级别: %s\n", r.Severity)
	fmt.Fprintf(stdout, "状态: %s\n", r.Status)
	fmt.Fprintf(stdout, "范围: %s\n", r.Scope)
	fmt.Fprintf(stdout, "语言: %s\n", strings.Join(r.Languages, ", "))
	fmt.Fprintf(stdout, "引擎: %s\n", r.Engine)
	fmt.Fprintf(stdout, "检查器: %s\n", r.Check)
	fmt.Fprintf(stdout, "来源: %s\n", r.SourceLabel())
	fmt.Fprintf(stdout, "原因: %s\n", r.Reason)
	fmt.Fprintf(stdout, "修复: %s\n", r.Remedy)
	if r.Boundary != "" {
		fmt.Fprintf(stdout, "边界说明: %s\n", r.Boundary)
	}
	if r.Positive != "" {
		fmt.Fprintf(stdout, "命中示例: %s\n", r.Positive)
		printFixtureFiles(stdout, posFiles)
	}
	if r.Negative != "" {
		fmt.Fprintf(stdout, "通过示例: %s\n", r.Negative)
		printFixtureFiles(stdout, negFiles)
	}
	if len(r.Uncovered) > 0 {
		fmt.Fprintln(stdout, "未覆盖条件:")
		for _, u := range r.Uncovered {
			fmt.Fprintf(stdout, "  - %s\n", u)
		}
	}
	if len(r.MissingEvidence) > 0 {
		fmt.Fprintln(stdout, "缺失证据:")
		for _, m := range r.MissingEvidence {
			fmt.Fprintf(stdout, "  - %s\n", m)
		}
	}
	return 0
}

// fixtureView 表示 explain 输出中的单个夹具文件。
type fixtureView struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// printFixtureFiles 输出夹具文件内容，便于开发者理解命中与通过边界。
func printFixtureFiles(w io.Writer, files []fixtureView) {
	for _, f := range files {
		fmt.Fprintf(w, "--- %s ---\n", f.Path)
		fmt.Fprint(w, f.Content)
		if !strings.HasSuffix(f.Content, "\n") {
			fmt.Fprintln(w)
		}
	}
}

// cmdDocs 实现 docs generate 与 docs check。
func cmdDocs(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut docs generate|check", 2)
	}
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, "加载内嵌规则目录失败: "+err.Error(), 2)
	}
	expected := []byte(cat.RenderDocs())
	target := docsGeneratedPath(opt.root)
	switch args[0] {
	case "generate":
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return writeCommandError(opt.format, stdout, stderr, "创建 docs 目录失败: "+err.Error(), 2)
		}
		if err := os.WriteFile(target, expected, 0o644); err != nil {
			return writeCommandError(opt.format, stdout, stderr, "写入规则参考页失败: "+err.Error(), 2)
		}
		fmt.Fprintf(stdout, "已生成 %s\n", filepath.ToSlash(filepath.Join("docs", "rules.generated.md")))
		return 0
	case "check":
		actual, err := os.ReadFile(target)
		if err != nil {
			if os.IsNotExist(err) {
				return writeCommandError(opt.format, stdout, stderr,
					"规则参考页 docs/rules.generated.md 不存在，请运行 yofut docs generate", 2)
			}
			return writeCommandError(opt.format, stdout, stderr, "读取规则参考页失败: "+err.Error(), 2)
		}
		if string(catalog.NormalizeLF(actual)) != string(catalog.NormalizeLF(expected)) {
			return writeCommandError(opt.format, stdout, stderr,
				"规则参考页 docs/rules.generated.md 与规则目录不一致（检测到漂移），请运行 yofut docs generate 后提交", 2)
		}
		fmt.Fprintln(stdout, "规则参考页与内嵌规则目录一致")
		return 0
	default:
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知 docs 子命令 %q", args[0]), 2)
	}
}
