// 本文件统一加载项目配置、受限本地来源、合并规则目录与预设选择。
package main

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/plan"
	"github.com/YoFut/Standards/internal/runner"
)

// projectContext 保存一次项目模式检查共用的合并结果。
type projectContext struct {
	Cat          *catalog.Catalog
	Cfg          *config.Config
	Raw          []byte
	Sel          *catalog.Selection
	LocalSources []catalog.Source
}

// loadPublicCatalog 只加载内嵌公共规则目录。
func loadPublicCatalog() (*catalog.Catalog, error) {
	return catalog.Load(standards.Assets)
}

// loadProject 加载配置、显式本地来源与合并规则目录，并解析预设。
//
// 未声明 policy.directories 时不读取任何本地目录，保持原有公共行为。
func loadProject(root string) (*projectContext, error) {
	cfg, raw, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	locals, err := config.LocalSources(root, cfg)
	if err != nil {
		return nil, err
	}
	sources := []catalog.Source{{Kind: "builtin", Root: "builtin", FS: standards.Assets}}
	sources = append(sources, locals...)
	cat, err := catalog.LoadSources(sources)
	if err != nil {
		return nil, err
	}
	sel, err := cat.Resolve(cfg.Extends, cfg.Rules)
	if err != nil {
		return nil, err
	}
	return &projectContext{Cat: cat, Cfg: cfg, Raw: raw, Sel: sel, LocalSources: locals}, nil
}

// localSourceLocks 计算每个本地来源的规则、预设与夹具摘要，按根目录排序。
func localSourceLocks(cat *catalog.Catalog) ([]config.LocalSourceLock, error) {
	var out []config.LocalSourceLock
	for _, src := range cat.Sources {
		if src.Kind != "local" {
			continue
		}
		rulesDigest, err := config.DigestFS(src.FS, "rules")
		if err != nil {
			return nil, fmt.Errorf("计算本地规则摘要失败（%s）: %w", src.Root, err)
		}
		presetsDigest, err := config.DigestFS(src.FS, "profiles")
		if err != nil {
			return nil, fmt.Errorf("计算本地预设摘要失败（%s）: %w", src.Root, err)
		}
		fixturesDigest, err := config.DigestFS(src.FS, "fixtures")
		if err != nil {
			return nil, fmt.Errorf("计算本地夹具摘要失败（%s）: %w", src.Root, err)
		}
		plansDigest, perr := localPlansDigest(src)
		if perr != nil {
			return nil, fmt.Errorf("计算本地分析计划摘要失败（%s）: %w", src.Root, perr)
		}
		stagesDigest, serr := localStagesDigest(src, cat)
		if serr != nil {
			return nil, fmt.Errorf("计算本地阶段摘要失败（%s）: %w", src.Root, serr)
		}
		out = append(out, config.LocalSourceLock{
			Root:           src.Root,
			RulesDigest:    rulesDigest,
			PresetsDigest:  presetsDigest,
			FixturesDigest: fixturesDigest,
			PlansDigest:    plansDigest,
			StagesDigest:   stagesDigest,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Root < out[j].Root })
	return out, nil
}

// adaptersDigest 计算当前工具版本与平台可执行摘要的稳定摘要。
func adaptersDigest(tools []config.ToolLock, platforms map[string]config.PlatformLock) string {
	entries := map[string][]byte{}
	for _, t := range tools {
		entries["tool/"+t.Name] = []byte(t.Version)
	}
	for plat, p := range platforms {
		for tool, digest := range p.Tools {
			entries["platform/"+plat+"/"+tool] = []byte(digest)
		}
	}
	return config.HashEntries(entries)
}

// applyLocalLockFields 在启用本地来源时补充锁扩展字段；未启用时保持旧锁格式。
func applyLocalLockFields(lock *config.Lock, cat *catalog.Catalog, tools []config.ToolLock, platforms map[string]config.PlatformLock) error {
	locks, err := localSourceLocks(cat)
	if err != nil {
		return err
	}
	if len(locks) == 0 {
		return nil
	}
	lock.LocalSources = locks
	lock.AdaptersDigest = adaptersDigest(tools, platforms)
	return nil
}

// probeSelectedTools 探测所选已实现规则需要的外部工具，返回锁工具列表、平台摘要与 Go 工具。
func probeSelectedTools(sel *catalog.Selection) ([]config.ToolLock, map[string]config.PlatformLock, *runner.GoTool, error) {
	need := map[string]bool{}
	for _, sr := range sel.Rules {
		if sr.Rule.Status != "implemented" && sr.Rule.Status != "partial" {
			continue
		}
		switch sr.Rule.Engine {
		case "go.types":
			need["go"] = true
		case "c.ast":
			need["gcc"] = true
		case "rust.diag":
			need["rustc"] = true
			need["cargo"] = true
			need["clippy"] = true
		}
	}
	var tools []config.ToolLock
	platformTools := map[string]string{}
	var goTool *runner.GoTool
	probed, err := runner.ProbeTools(need)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range probed {
		tools = append(tools, config.ToolLock{Name: t.Name, Version: t.Version})
		platformTools[t.Name] = t.Digest
		if t.Name == "go" {
			goTool = &runner.GoTool{Path: t.Path, Version: t.Version, Digest: t.Digest}
		}
	}
	platforms := map[string]config.PlatformLock{
		config.PlatformKey(): {Tools: platformTools},
	}
	return tools, platforms, goTool, nil
}

// localPlansDigest 计算本地来源 plans/*.json 的稳定摘要；无计划时返回空以兼容旧锁。
func localPlansDigest(src catalog.Source) (string, error) {
	paths, err := fs.Glob(src.FS, "plans/*.json")
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	return config.DigestFS(src.FS, "plans")
}

// localStagesDigest 计算显式阶段表与 schema 2 内联阶段的稳定摘要；无显式阶段返回空。
func localStagesDigest(src catalog.Source, cat *catalog.Catalog) (string, error) {
	entries := map[string][]byte{}
	if data, err := fs.ReadFile(src.FS, "stages.json"); err == nil {
		entries["stages.json"] = data
	}
	if cat != nil {
		ids := make([]string, 0, len(cat.RuleOrder))
		for _, id := range cat.RuleOrder {
			r := cat.Rules[id]
			if r == nil || r.SourceRoot != src.Root || r.Plan == nil || r.Plan.Schema != 2 {
				continue
			}
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			entries["inline/"+id] = []byte(strings.Join(plan.StepStages(cat.Rules[id].Plan), "\n"))
		}
	}
	if len(entries) == 0 {
		return "", nil
	}
	return config.HashEntries(entries), nil
}
