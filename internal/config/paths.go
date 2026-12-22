// 本文件实现 ** 通配匹配、项目文件扫描与越界链接拒绝。
package config

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// File 表示扫描得到的项目内文件。
type File struct {
	// Rel 为相对项目根且统一使用 / 的路径。
	Rel string
	// Abs 为文件系统绝对路径。
	Abs string
}

// Pattern 表示编译后的安全匹配模式。
type Pattern struct {
	raw      string
	segments []string
}

// CompilePattern 校验并编译匹配模式；** 匹配零到多级目录。
//
// 参数：
//   - pattern：使用 / 分隔的相对模式
//
// 返回：拒绝绝对路径、反斜杠、. 或 .. 段以及非法通配语法。
func CompilePattern(pattern string) (*Pattern, error) {
	if pattern == "" {
		return nil, fmt.Errorf("模式为空")
	}
	if strings.Contains(pattern, "\\") {
		return nil, fmt.Errorf("模式必须使用 / 分隔")
	}
	if strings.ContainsRune(pattern, 0) {
		return nil, fmt.Errorf("模式含非法字符")
	}
	if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, ":") {
		return nil, fmt.Errorf("不允许绝对路径")
	}
	segs := strings.Split(pattern, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return nil, fmt.Errorf("模式含非法段 %q", seg)
		}
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, "probe"); err != nil {
			return nil, fmt.Errorf("通配语法错误: %v", err)
		}
	}
	return &Pattern{raw: pattern, segments: segs}, nil
}

// Match 判断规范化相对路径是否命中模式。
func (p *Pattern) Match(rel string) bool {
	return matchSegments(p.segments, strings.Split(rel, "/"))
}

// matchSegments 递归匹配路径段，其中 ** 匹配零到多级目录。
func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		if matchSegments(pat[1:], segs) {
			return true
		}
		if len(segs) > 0 {
			return matchSegments(pat, segs[1:])
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], segs[1:])
}

// MatchFiles 扫描项目根并返回符合 include/exclude 的普通文件。
//
// 参数：
//   - root：项目根目录绝对路径
//   - include、exclude：匹配模式列表
//
// 返回：按相对路径排序的文件；发现指向项目外部的链接时返回错误。
func MatchFiles(root string, include, exclude []string) ([]File, error) {
	inc, err := compileAll(include)
	if err != nil {
		return nil, err
	}
	exc, err := compileAll(exclude)
	if err != nil {
		return nil, err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析项目根目录失败: %w", err)
	}
	absRoot = filepath.Clean(absRoot)

	var files []File
	err = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("扫描文件 %s 失败: %w", relativePath(absRoot, p), walkErr)
		}
		if p == absRoot {
			return nil
		}
		rel := relativePath(absRoot, p)
		info, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("读取文件信息 %s 失败: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(p)
			if err != nil {
				return fmt.Errorf("解析链接 %s 失败: %w", rel, err)
			}
			if !withinRoot(absRoot, target) {
				return fmt.Errorf("发现指向项目外部的链接: %s", rel)
			}
			if d.IsDir() || isDir(target) {
				return filepath.SkipDir
			}
			if matches(inc, rel) && !matchesAny(exc, rel) {
				files = append(files, File{Rel: rel, Abs: p})
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if matches(inc, rel) && !matchesAny(exc, rel) {
			files = append(files, File{Rel: rel, Abs: p})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return files, nil
}

// compileAll 编译模式列表。
func compileAll(patterns []string) ([]*Pattern, error) {
	out := make([]*Pattern, 0, len(patterns))
	for _, p := range patterns {
		cp, err := CompilePattern(p)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

// matches 判断路径是否命中任意模式。
func matches(patterns []*Pattern, rel string) bool {
	for _, p := range patterns {
		if p.Match(rel) {
			return true
		}
	}
	return false
}

// matchesAny 与 matches 相同，用于排除模式的可读别名。
func matchesAny(patterns []*Pattern, rel string) bool {
	return matches(patterns, rel)
}

// relativePath 计算使用 / 分隔的相对路径。
func relativePath(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return filepath.ToSlash(rel)
}

// withinRoot 判断目标路径是否位于项目根内。
func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isDir 判断目标是否为目录。
func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// SafeSingleFile 校验单文件目标位于项目根内且为普通文件，返回相对根路径。
func SafeSingleFile(root, target string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("解析项目根失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)
	p := target
	if !filepath.IsAbs(p) {
		p = filepath.Join(rootAbs, p)
	}
	p = filepath.Clean(p)
	if !withinRoot(rootAbs, p) {
		return "", fmt.Errorf("单文件目标 %q 越出项目根", target)
	}
	info, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("单文件目标 %q 不存在或不可读: %w", target, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("单文件目标 %q 不允许符号链接", target)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("单文件目标 %q 不是普通文件", target)
	}
	rel, err := filepath.Rel(rootAbs, p)
	if err != nil {
		return "", fmt.Errorf("计算单文件相对路径失败: %w", err)
	}
	return filepath.ToSlash(rel), nil
}
