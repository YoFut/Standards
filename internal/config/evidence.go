// 本文件实现基线与精确例外的指纹、匹配、过期与非法审批校验。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/report"
)

// NormalizeSnippet 规范化源码行片段：去除首尾空白、折叠空白并移除常见行注释。
func NormalizeSnippet(line string) string {
	s := strings.TrimSpace(line)
	if idx := strings.Index(s, "//"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return strings.Join(strings.Fields(s), " ")
}

// DiagnosticSnippet 读取诊断所在源码行并返回规范化片段与原始行文本。
func DiagnosticSnippet(root string, d report.Diagnostic) (string, bool) {
	if d.Path == "" || d.Line <= 0 {
		return NormalizeSnippet(d.Message), false
	}
	rel := filepath.ToSlash(d.Path)
	if err := catalog.ValidateRelativePath(rel); err != nil {
		return "", false
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	lines := strings.Split(string(data), "\n")
	if d.Line > len(lines) {
		return "", false
	}
	return NormalizeSnippet(lines[d.Line-1]), true
}

// DiagnosticFingerprint 计算稳定指纹：规则 ID、项目相对路径、符号与规范化语法片段，忽略行号与空白。
func DiagnosticFingerprint(root string, d report.Diagnostic) string {
	snippet, ok := DiagnosticSnippet(root, d)
	if !ok {
		snippet = strings.Join(strings.Fields(d.Message), " ")
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", d.ID, filepath.ToSlash(d.Path), d.Symbol, snippet)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// ApplyEvidence 应用例外与基线并返回保留诊断、命中计数与非法证据故障。
//
// 语义：
//   - forbid 规则不可基线化也不可例外；
//   - 仅 error 诊断可基线化，基线按指纹出现次数匹配；
//   - 过期、非法、未匹配的审批/基线记录产生故障；
//   - 新增同指纹出现次数超过基线计数时仍保留为违规。
func ApplyEvidence(root string, cat *catalog.Catalog, diags []report.Diagnostic) (kept []report.Diagnostic, exHits, baseHits int, failures []report.Failure) {
	addFailure := func(kind, rule, path, msg string) {
		failures = append(failures, report.Failure{Kind: kind, Rule: rule, Path: path, Message: msg})
	}
	ef, err := LoadExceptions(root)
	if err != nil {
		addFailure("config", "", ExceptionsFileName, err.Error())
		return append([]report.Diagnostic{}, diags...), 0, 0, failures
	}
	bf, err := LoadBaseline(root)
	if err != nil {
		addFailure("config", "", BaselineFileName, err.Error())
		return append([]report.Diagnostic{}, diags...), 0, 0, failures
	}
	fingerprints := make([]string, len(diags))
	for i, d := range diags {
		fingerprints[i] = DiagnosticFingerprint(root, d)
	}
	// 校验例外声明。
	var exceptions []ExceptionEntry
	if ef != nil {
		for _, e := range ef.Exceptions {
			r, ok := cat.RuleByID(e.Rule)
			if !ok {
				addFailure("exceptions", e.Rule, ExceptionsFileName, "例外引用了未知规则 "+e.Rule)
				continue
			}
			if r.Severity == "forbid" {
				addFailure("exceptions", e.Rule, ExceptionsFileName, "forbid 规则不可例外放行: "+e.Rule)
				continue
			}
			exceptions = append(exceptions, e)
		}
	}
	// 例外匹配。
	remaining := make([]report.Diagnostic, 0, len(diags))
	exMatched := make([]bool, len(exceptions))
	for i, d := range diags {
		suppressed := false
		for j, e := range exceptions {
			if e.Rule == d.ID && filepath.ToSlash(e.File) == filepath.ToSlash(d.Path) &&
				e.Symbol == d.Symbol && e.Fingerprint == fingerprints[i] {
				suppressed = true
				exMatched[j] = true
				exHits++
				break
			}
		}
		if !suppressed {
			remaining = append(remaining, d)
		}
	}
	for j, e := range exceptions {
		if !exMatched[j] {
			addFailure("exceptions", e.Rule, e.File, "例外记录未匹配任何当前诊断，需要审阅或移除")
		}
	}
	// 基线校验与匹配。
	var entries []BaselineEntry
	if bf != nil {
		for _, e := range bf.Entries {
			r, ok := cat.RuleByID(e.Rule)
			if !ok {
				addFailure("baseline", e.Rule, BaselineFileName, "基线引用了未知规则 "+e.Rule)
				continue
			}
			if r.Severity == "forbid" {
				addFailure("baseline", e.Rule, BaselineFileName, "forbid 规则不可基线化: "+e.Rule)
				continue
			}
			if r.Severity != "error" {
				addFailure("baseline", e.Rule, BaselineFileName, "仅 error 规则诊断允许进入基线: "+e.Rule)
				continue
			}
			entries = append(entries, e)
		}
	}
	// 按条目与指纹计数。
	allowed := make([]int, len(remaining))
	entryUsed := make([]int, len(entries))
	for j, e := range entries {
		for i, d := range remaining {
			if e.Rule != d.ID || filepath.ToSlash(e.File) != filepath.ToSlash(d.Path) || e.Symbol != d.Symbol {
				continue
			}
			if d.Severity != "error" {
				continue
			}
			if fingerprints[matchDiagIndex(diags, d)] == e.Fingerprint {
				if entryUsed[j] < e.Count {
					allowed[i]++
					entryUsed[j]++
					baseHits++
				}
			}
		}
		if entryUsed[j] == 0 {
			addFailure("baseline", e.Rule, e.File, "基线记录未匹配任何当前诊断（需显式 prune）")
		}
	}
	for i, d := range remaining {
		if allowed[i] == 0 {
			kept = append(kept, d)
		}
	}
	if kept == nil {
		kept = []report.Diagnostic{}
	}
	return kept, exHits, baseHits, failures
}

// matchDiagIndex 在原始诊断列表中找到相同诊断的下标用于取指纹（诊断位置唯一）。
func matchDiagIndex(diags []report.Diagnostic, target report.Diagnostic) int {
	for i, d := range diags {
		if d.ID == target.ID && d.Path == target.Path && d.Line == target.Line && d.Column == target.Column && d.Symbol == target.Symbol {
			return i
		}
	}
	return 0
}

// BuildBaselineEntries 根据当前诊断构建确定性的基线条目（仅 error 规则）。
func BuildBaselineEntries(root string, cat *catalog.Catalog, diags []report.Diagnostic) ([]BaselineEntry, error) {
	counts := map[string]*BaselineEntry{}
	var order []string
	for _, d := range diags {
		if d.Severity != "error" {
			continue
		}
		r, ok := cat.RuleByID(d.ID)
		if !ok || r.Severity == "forbid" || r.Severity != "error" {
			continue
		}
		fp := DiagnosticFingerprint(root, d)
		key := d.ID + "|" + filepath.ToSlash(d.Path) + "|" + d.Symbol + "|" + fp
		if e, ok := counts[key]; ok {
			e.Count++
		} else {
			counts[key] = &BaselineEntry{Rule: d.ID, File: filepath.ToSlash(d.Path), Symbol: d.Symbol, Fingerprint: fp, Count: 1}
			order = append(order, key)
		}
	}
	entries := make([]BaselineEntry, 0, len(order))
	for _, key := range order {
		entries = append(entries, *counts[key])
	}
	// 按规则/文件/符号/指纹排序保证稳定。
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if a.Rule+"|"+a.File+"|"+a.Symbol+"|"+a.Fingerprint > b.Rule+"|"+b.File+"|"+b.Symbol+"|"+b.Fingerprint {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}
	return entries, nil
}
