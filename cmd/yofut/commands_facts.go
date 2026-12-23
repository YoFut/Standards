// 本文件实现 facts-v1 离线夹具验证命令（只读本地 fixtures/<ID>/{hit,pass}/facts.json）。
package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/facts"
)

// factsFixtureView 表示单个规则夹具自测结果。
type factsFixtureView struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok"`
	Hit      bool     `json:"hitFixture"`
	Pass     bool     `json:"passFixture"`
	Cases    []string `json:"cases"`
	Fields   []string `json:"fields"`
	HitHits  int      `json:"hitFixtureHits"`
	PassHits int      `json:"passFixtureHits"`
	Issues   []string `json:"issues,omitempty"`
}

// cmdFacts 处理 facts verify [--rule ID] [--root DIR]。
func cmdFacts(opt *cliOptions, rest []string, stdout, stderr io.Writer) int {
	if len(rest) == 0 || rest[0] != "verify" {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut facts verify [--rule ID] [--root DIR]", 2)
	}
	args := rest[1:]
	ruleFilter := ""
	if len(args) == 1 {
		ruleFilter = args[0]
	} else if len(args) > 1 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut facts verify [--rule ID]", 2)
	}
	root := opt.root
	var cfg *config.Config
	cfgPath := filepath.Join(root, config.ConfigFileName)
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		var err error
		cfg, _, err = config.Load(root)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
	}
	var locals []catalog.Source
	if cfg != nil {
		var err error
		locals, err = config.LocalSources(root, cfg)
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
	}
	sources := []catalog.Source{{Kind: "builtin", Root: "builtin", FS: standards.Assets}}
	sources = append(sources, locals...)
	cat, err := catalog.LoadSources(sources)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	var views []factsFixtureView
	found := false
	allOK := true
	for _, id := range cat.RuleOrder {
		r := cat.Rules[id]
		if r.Evaluator() != facts.EvaluatorName {
			continue
		}
		if ruleFilter != "" && r.ID != ruleFilter {
			continue
		}
		found = true
		view := verifyFactsRuleFixtures(r)
		if !view.OK {
			allOK = false
		}
		views = append(views, view)
	}
	if ruleFilter != "" && !found {
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未找到 facts-v1 规则 %q", ruleFilter), 2)
	}
	if opt.format == "json" {
		obj := struct {
			Schema int                `json:"schema"`
			OK     bool               `json:"ok"`
			Rules  []factsFixtureView `json:"rules"`
		}{Schema: 1, OK: allOK, Rules: views}
		if obj.Rules == nil {
			obj.Rules = []factsFixtureView{}
		}
		if code := writeJSON(stdout, stderr, obj); code != 0 {
			return code
		}
		if !allOK {
			return 2
		}
		return 0
	}
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	if len(views) == 0 {
		fmt.Fprintf(stdout, "%s 未加载到 facts-v1 规则（需显式 policy.directories 与本地规则）\n", pal.Yellow("!"))
		return 0
	}
	for _, v := range views {
		state := pal.Green("✔ 通过")
		if !v.OK {
			state = pal.Red("✖ 失败")
		}
		fmt.Fprintf(stdout, "%s %s 命中夹具=%t（%d 条） 通过夹具=%t（%d 条） 场景=%s 字段=%s\n",
			state, pal.Bold(v.ID), v.Hit, v.HitHits, v.Pass, v.PassHits, strings.Join(v.Cases, ","), strings.Join(v.Fields, ","))
		for _, issue := range v.Issues {
			fmt.Fprintf(stdout, "    %s %s\n", pal.Red("-"), issue)
		}
	}
	if !allOK {
		return 2
	}
	return 0
}

// verifyFactsRuleFixtures 在离线夹具上断言命中与通过行为，并检查场景/字段完整性。
func verifyFactsRuleFixtures(r *catalog.Rule) factsFixtureView {
	view := factsFixtureView{ID: r.ID}
	spec, err := facts.EvaluateParams(r.ID, r.Params)
	if err != nil {
		view.Issues = append(view.Issues, err.Error())
		return view
	}
	view.Cases = append([]string{}, spec.Cases...)
	seenField := map[string]bool{}
	for _, a := range spec.Assertions {
		if !seenField[a.Field] {
			seenField[a.Field] = true
			view.Fields = append(view.Fields, a.Field)
		}
		if a.Op == "same" || a.Op == "different" {
			if ref, ok := a.Value.(string); ok && !seenField[ref] {
				seenField[ref] = true
				view.Fields = append(view.Fields, ref)
			}
		}
	}
	fsys := r.SourceFS()
	if fsys == nil {
		view.Issues = append(view.Issues, "规则来源文件系统不可用")
		return view
	}
	evalFixture := func(dir string) (int, bool, []string) {
		rel := dir + "/facts.json"
		data, rerr := fs.ReadFile(fsys, rel)
		if rerr != nil {
			return 0, false, []string{"读取夹具失败: " + rel}
		}
		in, parseIssues := facts.ParseInput(data)
		res := facts.Evaluate(spec, in, parseIssues)
		return len(res.Hits), res.Complete, res.Issues
	}
	hitHits, hitComplete, hitIssues := evalFixture(r.Positive)
	passHits, passComplete, passIssues := evalFixture(r.Negative)
	view.HitHits, view.PassHits = hitHits, passHits
	view.Hit = hitComplete && hitHits > 0
	view.Pass = passComplete && passHits == 0
	if !view.Hit {
		if !hitComplete {
			view.Issues = append(view.Issues, "命中夹具证据不完整: "+strings.Join(hitIssues, "；"))
		} else {
			view.Issues = append(view.Issues, "命中夹具未产生任何命中")
		}
	}
	if !view.Pass {
		if !passComplete {
			view.Issues = append(view.Issues, "通过夹具证据不完整: "+strings.Join(passIssues, "；"))
		} else {
			view.Issues = append(view.Issues, fmt.Sprintf("通过夹具产生了 %d 条命中", passHits))
		}
	}
	view.OK = view.Hit && view.Pass && len(view.Issues) == 0
	return view
}
