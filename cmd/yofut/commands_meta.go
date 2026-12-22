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

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/console"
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
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	fmt.Fprintf(stdout, "%s %s\n", pal.Bold(pal.Cyan("yofut")), pal.Bold(pal.Green(toolVersion)))
	fmt.Fprintf(stdout, "%s %s\n", pal.Dim("规则版本:"), pal.Cyan(catalog.RulesVersion))
	fmt.Fprintf(stdout, "%s %s\n", pal.Dim("平台:"), pal.Cyan(runtime.GOOS+"/"+runtime.GOARCH))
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
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	headers := []string{"规则 ID", "级别", "状态", "检查器", "预设来源", "来源", "引擎", "标题"}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = console.DisplayWidth(h)
	}
	type tableRow struct {
		plain   []string
		colored []string
	}
	var table []tableRow
	for _, r := range rows {
		sev := pal.Severity(r.Severity, r.Severity)
		status := pal.Green(r.Status)
		switch r.Status {
		case "partial":
			status = pal.Yellow(r.Status)
		case "planned":
			status = pal.Red(r.Status)
		}
		source := r.Source
		if source == "builtin" {
			source = pal.Cyan(source)
		} else {
			source = pal.Magenta(source)
		}
		plain := []string{r.ID, r.Severity, r.Status, r.Check, r.Preset, r.Source, r.Engine, r.Title}
		colored := []string{pal.Cyan(r.ID), sev, status, pal.Cyan(r.Check), pal.Magenta(r.Preset), source, pal.Yellow(r.Engine), r.Title}
		for i, cell := range plain {
			if w := console.DisplayWidth(cell); w > widths[i] {
				widths[i] = w
			}
		}
		table = append(table, tableRow{plain: plain, colored: colored})
	}
	headerCells := make([]string, len(headers))
	for i, h := range headers {
		headerCells[i] = pal.Bold(console.PadDisplay(h, widths[i]))
	}
	fmt.Fprintln(stdout, strings.TrimRight(strings.Join(headerCells, "  "), " "))
	for _, row := range table {
		cells := make([]string, len(row.plain))
		for i := range row.plain {
			pad := widths[i] - console.DisplayWidth(row.plain[i])
			if pad < 0 {
				pad = 0
			}
			cells[i] = row.colored[i] + strings.Repeat(" ", pad)
		}
		fmt.Fprintln(stdout, strings.TrimRight(strings.Join(cells, "  "), " "))
	}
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
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	label := func(s string) string { return pal.Dim(s) }
	status := pal.Green(r.Status)
	switch r.Status {
	case "partial":
		status = pal.Yellow(r.Status)
	case "planned":
		status = pal.Red(r.Status)
	}
	fmt.Fprintf(stdout, "%s %s\n", label("规则:"), pal.Bold(pal.Cyan(r.ID)))
	fmt.Fprintf(stdout, "%s %s\n", label("标题:"), pal.Bold(r.Title))
	fmt.Fprintf(stdout, "%s %s\n", label("级别:"), pal.Severity(r.Severity, r.Severity))
	fmt.Fprintf(stdout, "%s %s\n", label("状态:"), status)
	fmt.Fprintf(stdout, "%s %s\n", label("范围:"), r.Scope)
	fmt.Fprintf(stdout, "%s %s\n", label("语言:"), strings.Join(r.Languages, ", "))
	fmt.Fprintf(stdout, "%s %s\n", label("引擎:"), pal.Yellow(r.Engine))
	fmt.Fprintf(stdout, "%s %s\n", label("检查器:"), pal.Cyan(r.Check))
	fmt.Fprintf(stdout, "%s %s\n", label("来源:"), pal.Magenta(r.SourceLabel()))
	fmt.Fprintf(stdout, "%s %s\n", label("原因:"), r.Reason)
	fmt.Fprintf(stdout, "%s %s\n", label("修复:"), pal.Green(r.Remedy))
	if r.Boundary != "" {
		fmt.Fprintf(stdout, "%s %s\n", label("边界说明:"), r.Boundary)
	}
	if r.Positive != "" {
		fmt.Fprintf(stdout, "%s %s\n", label("命中示例:"), pal.Cyan(r.Positive))
		printFixtureFilesColored(stdout, posFiles, pal)
	}
	if r.Negative != "" {
		fmt.Fprintf(stdout, "%s %s\n", label("通过示例:"), pal.Cyan(r.Negative))
		printFixtureFilesColored(stdout, negFiles, pal)
	}
	if len(r.Uncovered) > 0 {
		fmt.Fprintln(stdout, pal.Yellow("未覆盖条件:"))
		for _, u := range r.Uncovered {
			fmt.Fprintf(stdout, "  %s %s\n", pal.Yellow("-"), u)
		}
	}
	if len(r.MissingEvidence) > 0 {
		fmt.Fprintln(stdout, pal.Red("缺失证据:"))
		for _, m := range r.MissingEvidence {
			fmt.Fprintf(stdout, "  %s %s\n", pal.Red("-"), m)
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
	printFixtureFilesColored(w, files, console.NewPalette(false))
}

func printFixtureFilesColored(w io.Writer, files []fixtureView, pal console.Palette) {
	for _, f := range files {
		fmt.Fprintf(w, "%s\n", pal.Cyan("--- "+f.Path+" ---"))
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
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 已生成 %s\n", pal.Green("✔"), filepath.ToSlash(filepath.Join("docs", "rules.generated.md")))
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
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
		fmt.Fprintf(stdout, "%s 规则参考页与内嵌规则目录一致\n", pal.Green("✔"))
		return 0
	default:
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知 docs 子命令 %q", args[0]), 2)
	}
}
