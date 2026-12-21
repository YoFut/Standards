// 本文件生成规则参考页并读取夹具内容，供 docs generate/check 与 explain 使用。
package catalog

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// FixtureFile 表示夹具目录中的单个文件内容。
type FixtureFile struct {
	Path    string
	Content string
}

// FixtureFiles 读取规则夹具目录下按路径排序的全部普通文件。
//
// 参数：
//   - dir：相对资源根目录的夹具路径
//
// 返回：排序后的文件列表；路径非法或读取失败时返回错误。
func (c *Catalog) FixtureFiles(dir string) ([]FixtureFile, error) {
	return fixtureFiles(c.FS, dir)
}

// RuleFixtureFiles 按规则所属来源读取夹具文件，本地规则不会读取公共根下的同名路径。
func (c *Catalog) RuleFixtureFiles(r *Rule, dir string) ([]FixtureFile, error) {
	fsys := r.sourceFS
	if fsys == nil {
		fsys = c.FS
	}
	return fixtureFiles(fsys, dir)
}

// fixtureFiles 从指定受限文件系统读取夹具目录并统一换行为 LF。
func fixtureFiles(fsys fs.FS, dir string) ([]FixtureFile, error) {
	if err := ValidateRelativePath(dir); err != nil {
		return nil, err
	}
	var paths []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("读取夹具 %q 失败: %w", dir, err)
	}
	sort.Strings(paths)
	out := make([]FixtureFile, 0, len(paths))
	for _, p := range paths {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("读取夹具文件 %q 失败: %w", p, err)
		}
		out = append(out, FixtureFile{Path: p, Content: string(NormalizeLF(data))})
	}
	return out, nil
}

// NormalizeLF 将文本换行统一为 LF，保证摘要与生成结果跨平台一致。
func NormalizeLF(data []byte) []byte {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return []byte(s)
}

// RenderDocs 根据内嵌规则目录生成确定性的规则参考页。
//
// 返回：UTF-8 编码且使用 LF 换行的 Markdown 文本，不含时间戳与绝对路径。
func (c *Catalog) RenderDocs() string {
	var b strings.Builder
	b.WriteString("# YoFut 规则参考（自动生成）\n\n")
	b.WriteString("> 本文件由 `yofut docs generate` 根据内嵌规则目录生成，请勿手工编辑。\n")
	b.WriteString("> `yofut docs check` 用于校验生成结果是否与规则目录一致。\n\n")
	fmt.Fprintf(&b, "规则版本：`%s`\n\n", RulesVersion)

	ruleIDs := make([]string, 0, len(c.RuleOrder))
	for _, id := range c.RuleOrder {
		if r := c.Rules[id]; r != nil && r.IsPublic() {
			ruleIDs = append(ruleIDs, id)
		}
	}
	presetCount := 0
	for name, pr := range c.Presets {
		_ = name
		if pr.SourceKind == "" || pr.SourceKind == "builtin" {
			presetCount++
		}
	}

	statusCounts := map[string]int{"implemented": 0, "partial": 0, "planned": 0}
	langTotal := map[string]int{}
	langImpl := map[string]int{}
	for _, id := range ruleIDs {
		r := c.Rules[id]
		statusCounts[r.Status]++
		for _, lang := range r.Languages {
			langTotal[lang]++
			if r.Status == "implemented" {
				langImpl[lang]++
			}
		}
	}

	b.WriteString("## 索引\n\n")
	fmt.Fprintf(&b, "- 规则总数：%d\n", len(ruleIDs))
	fmt.Fprintf(&b, "- 已实现：%d\n", statusCounts["implemented"])
	fmt.Fprintf(&b, "- 部分实现：%d\n", statusCounts["partial"])
	fmt.Fprintf(&b, "- 计划中：%d\n", statusCounts["planned"])
	fmt.Fprintf(&b, "- 预设总数：%d\n\n", presetCount)

	b.WriteString("### 支持状态\n\n")
	b.WriteString("| 状态 | 数量 |\n|---|---|\n")
	for _, st := range []string{"implemented", "partial", "planned"} {
		fmt.Fprintf(&b, "| `%s` | %d |\n", st, statusCounts[st])
	}
	b.WriteString("\n### 按语言覆盖率\n\n")
	b.WriteString("| 语言 | 已实现 | 规则总数 | 覆盖率 |\n|---|---|---|---|\n")
	langOrder := []string{"go", "c", "cpp", "rust", "typescript", "javascript", "any"}
	for _, lang := range langOrder {
		total := langTotal[lang]
		if total == 0 {
			continue
		}
		impl := langImpl[lang]
		pct := 0.0
		if total > 0 {
			pct = float64(impl) * 100 / float64(total)
		}
		fmt.Fprintf(&b, "| `%s` | %d | %d | %.1f%% |\n", lang, impl, total, pct)
	}

	b.WriteString("\n### 规则总表\n\n")
	b.WriteString("| 规则 | 级别 | 状态 | 语言 | 引擎 | 检查器 | 标题 |\n|---|---|---|---|---|---|---|\n")
	for _, id := range ruleIDs {
		r := c.Rules[id]
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s | `%s` | `%s` | %s |\n",
			r.ID, r.Severity, r.Status, escapeCell(strings.Join(r.Languages, ", ")),
			r.Engine, r.Check, escapeCell(r.Title))
	}

	b.WriteString("\n## 规则参考\n")
	for _, id := range ruleIDs {
		r := c.Rules[id]
		fmt.Fprintf(&b, "\n### %s %s\n\n", r.ID, r.Title)
		fmt.Fprintf(&b, "- 级别：`%s`\n", r.Severity)
		fmt.Fprintf(&b, "- 状态：`%s`\n", r.Status)
		fmt.Fprintf(&b, "- 范围：`%s`\n", r.Scope)
		fmt.Fprintf(&b, "- 语言：%s\n", strings.Join(r.Languages, ", "))
		fmt.Fprintf(&b, "- 引擎：`%s`\n", r.Engine)
		fmt.Fprintf(&b, "- 检查器：`%s`\n", r.Check)
		fmt.Fprintf(&b, "- 原因：%s\n", r.Reason)
		fmt.Fprintf(&b, "- 修复：%s\n", r.Remedy)
		if r.Boundary != "" {
			fmt.Fprintf(&b, "- 边界说明：%s\n", r.Boundary)
		}
		if r.Positive != "" {
			fmt.Fprintf(&b, "- 命中示例：`%s`\n", r.Positive)
		}
		if r.Negative != "" {
			fmt.Fprintf(&b, "- 通过示例：`%s`\n", r.Negative)
		}
		if len(r.Uncovered) > 0 {
			b.WriteString("- 未覆盖条件：\n")
			for _, u := range r.Uncovered {
				fmt.Fprintf(&b, "  - %s\n", u)
			}
		}
		if len(r.MissingEvidence) > 0 {
			b.WriteString("- 缺失证据：\n")
			for _, m := range r.MissingEvidence {
				fmt.Fprintf(&b, "  - %s\n", m)
			}
		}
	}
	return b.String()
}

// escapeCell 转义 Markdown 表格单元中的竖线与换行。
func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}
