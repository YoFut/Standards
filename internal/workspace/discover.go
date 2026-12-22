// Package workspace 实现 M6 多工程发现：显式工程优先、清单探测、目标归属与冲突说明。
//
// 只读取声明性元数据与目录名，不执行发现到的程序，不访问工作区外路径。
package workspace

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/config"
)

// Target 表示一个待检查工程目标（相对工作区根）。
type Target struct {
	Name        string
	Project     string
	Root        string // 相对工作区根，使用 /，"." 表示工作区根
	AbsRoot     string
	Kind        string
	Presets     []string
	Include     []string
	Exclude     []string
	Toolchain   map[string]string
	Rules       map[string]string
	Languages   []string
	Ownership   string // explicit/config/manifest/extension
	Criteria    string
	Recommended bool // 无配置时使用内置推荐基础子集
	Ambiguous   bool
}

// Conflict 表示重叠作用域或归属歧义。
type Conflict struct {
	Path    string   `json:"path"`
	Targets []string `json:"targets"`
	Reason  string   `json:"reason"`
}

// GraphNode 表示工程图中一个以生态与声明文件定位的节点。
type GraphNode struct {
	Key       string   `json:"key"`
	Root      string   `json:"root"`
	Ecosystem string   `json:"ecosystem"`
	Configs   []string `json:"configs"`
	Target    string   `json:"target,omitempty"`
	Edges     []string `json:"edges,omitempty"`
}

// Result 表示一次声明式工程发现结果。
type Result struct {
	Root          string
	WorkspaceName string
	Explicit      bool
	Targets       []Target
	Conflicts     []Conflict
	Graph         []GraphNode
}

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true, "dist": true,
	"build": true, ".yofut": true, ".pio": true, ".venv": true, ".uv-cache": true,
	"__pycache__": true, ".next": true, ".idea": true, ".vscode": true,
}

// Discover 根据配置与声明性清单发现检查目标。
func Discover(root string, cfg *config.Config) (*Result, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析工作区根失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)
	res := &Result{Root: rootAbs}
	if cfg != nil && cfg.IsSchema2() {
		res.Explicit = true
		res.WorkspaceName = cfg.Workspace.Name
		for _, p := range cfg.Projects {
			abs, err := config.ValidateProjectRoot(rootAbs, p.Root)
			if err != nil {
				return nil, err
			}
			t := Target{
				Name:      p.Name,
				Project:   cfg.Workspace.Name,
				Root:      p.Root,
				AbsRoot:   abs,
				Kind:      p.Kind,
				Presets:   config.EffectiveExtends(cfg, p),
				Include:   append([]string{}, p.Include...),
				Exclude:   append([]string{}, p.Exclude...),
				Toolchain: cloneMap(p.Toolchain),
				Rules:     cloneMap(p.Rules),
				Languages: languagesForKind(p.Kind),
				Ownership: "explicit",
				Criteria:  "schema 2 显式工程声明",
			}
			res.Targets = append(res.Targets, t)
		}
		sort.SliceStable(res.Targets, func(i, j int) bool { return res.Targets[i].Name < res.Targets[j].Name })
		res.Targets = excludeNestedTargets(rootAbs, res.Targets)
		res.Conflicts = detectConflicts(rootAbs, res.Targets)
		res.Graph = buildExplicitGraph(res.Targets)
		return res, nil
	}
	if cfg != nil {
		// schema 1 保持既有单工程选择与冻结语义，不改写旧锁。
		res.Explicit = true
		res.WorkspaceName = cfg.Project.Name
		kind := inferKind(rootAbs)
		res.Targets = []Target{{
			Name:      cfg.Project.Name,
			Project:   cfg.Project.Name,
			Root:      ".",
			AbsRoot:   rootAbs,
			Kind:      kind,
			Presets:   append([]string{}, cfg.Extends...),
			Include:   append([]string{}, cfg.Project.Include...),
			Exclude:   append([]string{}, cfg.Project.Exclude...),
			Rules:     cloneMap(cfg.Rules),
			Languages: languagesForKind(kind),
			Ownership: "config",
			Criteria:  "schema 1 项目配置",
		}}
		return res, nil
	}
	// 无配置：从声明性元数据探测候选工程。
	res.WorkspaceName = filepath.Base(rootAbs)
	found, err := scanManifests(rootAbs)
	if err != nil {
		return nil, err
	}
	targets := buildDiscoveredTargets(rootAbs, found)
	if len(targets) == 0 {
		kind := "generic"
		langs := []string{"any"}
		targets = []Target{{
			Name:        res.WorkspaceName,
			Project:     res.WorkspaceName,
			Root:        ".",
			AbsRoot:     rootAbs,
			Kind:        kind,
			Include:     []string{"**/*"},
			Exclude:     []string{},
			Languages:   langs,
			Ownership:   "extension",
			Criteria:    "未发现工程清单，按扩展名兜底",
			Recommended: true,
		}}
	}
	for i := range targets {
		targets[i].Recommended = true
	}
	sort.SliceStable(targets, func(i, j int) bool { return targets[i].Root < targets[j].Root })
	targets = excludeNestedTargets(rootAbs, targets)
	res.Targets = targets
	res.Conflicts = detectConflicts(rootAbs, res.Targets)
	res.Graph = buildManifestGraph(found, res.Targets)
	return res, nil
}

type manifestInfo struct {
	goMod       bool
	goWork      bool
	goWorkUse   []string
	cargo       bool
	platformio  bool
	compileDB   bool
	tsconfig    bool
	packageJSON bool
	react       bool
	vue         bool
	pnpm        bool
	tsRefs      []string
	configs     []string
	pnpmGlobs   []string
}

// scanManifests 仅读取工作区内声明性清单文件，不执行任何程序。
func scanManifests(root string) (map[string]*manifestInfo, error) {
	found := map[string]*manifestInfo{}
	get := func(dir string) *manifestInfo {
		if m, ok := found[dir]; ok {
			return m
		}
		m := &manifestInfo{}
		found[dir] = m
		return m
	}
	rootAbs, _ := filepath.Abs(root)
	err := filepath.WalkDir(rootAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == rootAbs {
			return nil
		}
		rel, err := filepath.Rel(rootAbs, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		dir := path.Dir(relSlash)
		if dir == "." {
			dir = "."
		}
		base := d.Name()
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		record := func(m *manifestInfo) {
			for _, existing := range m.configs {
				if existing == base {
					return
				}
			}
			m.configs = append(m.configs, base)
		}
		switch base {
		case "go.mod":
			m := get(dir)
			m.goMod = true
			record(m)
		case "go.work":
			m := get(dir)
			m.goWork = true
			record(m)
			if data, rerr := os.ReadFile(p); rerr == nil {
				m.goWorkUse = parseGoWorkUse(string(data))
			}
		case "Cargo.toml":
			m := get(dir)
			m.cargo = true
			record(m)
		case "platformio.ini":
			m := get(dir)
			m.platformio = true
			record(m)
		case "compile_commands.json":
			m := get(dir)
			m.compileDB = true
			record(m)
		case "tsconfig.json":
			m := get(dir)
			m.tsconfig = true
			record(m)
			if data, rerr := os.ReadFile(p); rerr == nil {
				m.tsRefs = parseTSConfigReferences(data)
			}
		case "package.json":
			m := get(dir)
			m.packageJSON = true
			record(m)
			if data, rerr := os.ReadFile(p); rerr == nil {
				var pkg struct {
					Dependencies    map[string]any `json:"dependencies"`
					DevDependencies map[string]any `json:"devDependencies"`
				}
				if json.Unmarshal(data, &pkg) == nil {
					for _, deps := range []map[string]any{pkg.Dependencies, pkg.DevDependencies} {
						if _, ok := deps["react"]; ok {
							m.react = true
						}
						if _, ok := deps["vue"]; ok {
							m.vue = true
						}
					}
				}
			}
		case "pnpm-workspace.yaml":
			m := get(dir)
			m.pnpm = true
			record(m)
			if data, rerr := os.ReadFile(p); rerr == nil {
				m.pnpmGlobs = parsePnpmWorkspacePackages(string(data))
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("扫描工作区清单失败: %w", err)
	}
	return found, nil
}

// parsePnpmWorkspacePackages 读取 pnpm-workspace.yaml 的 packages 列表，仅作声明性解析。
func parsePnpmWorkspacePackages(content string) []string {
	var out []string
	inPackages := false
	for _, line := range strings.Split(content, "\n") {
		raw := strings.TrimRight(line, "\r")
		trim := strings.TrimSpace(raw)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if !strings.HasPrefix(raw, " ") && !strings.HasPrefix(raw, "\t") && strings.HasPrefix(trim, "packages:") {
			inPackages = true
			rest := strings.TrimSpace(strings.TrimPrefix(trim, "packages:"))
			if strings.HasPrefix(rest, "[") {
				rest = strings.TrimSuffix(strings.TrimPrefix(rest, "["), "]")
				for _, part := range strings.Split(rest, ",") {
					if v := strings.Trim(strings.TrimSpace(part), `"'`); v != "" {
						out = append(out, v)
					}
				}
				inPackages = false
			}
			continue
		}
		if inPackages {
			if !strings.HasPrefix(raw, " ") && !strings.HasPrefix(raw, "\t") && strings.Contains(trim, ":") {
				inPackages = false
				continue
			}
			if strings.HasPrefix(trim, "-") {
				v := strings.TrimSpace(strings.TrimPrefix(trim, "-"))
				v = strings.Trim(v, `"'`)
				if v != "" && !strings.HasPrefix(v, "!") {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

func parseGoWorkUse(content string) []string {
	var out []string
	inUse := false
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "use") {
			rest := strings.TrimSpace(strings.TrimPrefix(t, "use"))
			if rest == "(" {
				inUse = true
				continue
			}
			if strings.HasPrefix(rest, "(") {
				inUse = true
				rest = strings.TrimSpace(strings.TrimPrefix(rest, "("))
			}
			if rest != "" {
				out = append(out, cleanUsePath(rest))
			}
			continue
		}
		if inUse {
			if t == ")" {
				inUse = false
				continue
			}
			if t != "" && !strings.HasPrefix(t, "//") {
				out = append(out, cleanUsePath(t))
			}
		}
	}
	return out
}

func cleanUsePath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"`)
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "."
	}
	return s
}

func parseTSConfigReferences(data []byte) []string {
	// 轻量 JSONC 处理：去除注释后解析 references[].path。
	s := string(data)
	var b strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		b.WriteByte(c)
	}
	var raw struct {
		References []struct {
			Path string `json:"path"`
		} `json:"references"`
	}
	if json.Unmarshal([]byte(b.String()), &raw) != nil {
		return nil
	}
	var out []string
	for _, r := range raw.References {
		if r.Path != "" {
			out = append(out, r.Path)
		}
	}
	return out
}

// buildDiscoveredTargets 将清单合并为工程目标，嵌套目录各自形成目标。
func buildDiscoveredTargets(root string, found map[string]*manifestInfo) []Target {
	dirs := make([]string, 0, len(found))
	for d := range found {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var out []Target
	for _, dir := range dirs {
		m := found[dir]
		abs := root
		if dir != "." {
			abs = filepath.Join(root, filepath.FromSlash(dir))
		}
		name := path.Base(dir)
		if dir == "." {
			name = filepath.Base(root)
		}
		// 同一目录多清单合并为单一目标，按优先级选择 kind 与预设。
		t := Target{Name: name, Project: filepath.Base(root), Root: dir, AbsRoot: abs, Ownership: "manifest"}
		switch {
		case m.goWork || m.goMod:
			t.Kind = "go-module"
			if m.goWork {
				t.Kind = "go-workspace"
			}
			t.Presets = []string{"go"}
			t.Include = []string{"**/*.go"}
			t.Languages = []string{"go"}
			t.Criteria = "发现 go.mod/go.work"
		case m.platformio:
			t.Kind = "platformio"
			t.Presets = []string{"embedded-esp32"}
			t.Include = []string{"src/**/*.c", "src/**/*.cpp", "src/**/*.h", "src/**/*.hpp", "include/**/*.h", "components/**/*.c", "components/**/*.cpp", "components/**/*.h", "lib/**/*.h"}
			t.Languages = []string{"c", "cpp"}
			t.Criteria = "发现 platformio.ini"
		case m.cargo:
			t.Kind = "cargo"
			t.Presets = []string{"rust"}
			t.Include = []string{"**/*.rs"}
			t.Languages = []string{"rust"}
			t.Criteria = "发现 Cargo.toml"
		case m.compileDB:
			t.Kind = "compile-db"
			t.Presets = []string{"cpp"}
			t.Include = []string{"**/*.c", "**/*.cc", "**/*.cpp", "**/*.cxx", "**/*.h", "**/*.hpp"}
			t.Languages = []string{"c", "cpp"}
			t.Criteria = "发现 compile_commands.json"
		case m.packageJSON || m.tsconfig:
			t.Kind = "node"
			if m.react {
				t.Kind = "react"
				t.Presets = []string{"frontend-react"}
			} else if m.vue {
				t.Kind = "vue"
				t.Presets = []string{"frontend-vue"}
			} else if m.tsconfig {
				t.Kind = "typescript"
				t.Presets = []string{"typescript"}
			} else {
				t.Presets = []string{"node"}
			}
			t.Include = []string{"**/*.ts", "**/*.tsx", "**/*.js", "**/*.jsx", "**/*.mjs", "**/*.cjs", "**/*.vue"}
			t.Languages = []string{"javascript", "typescript"}
			if t.Kind == "vue" {
				t.Languages = append(t.Languages, "vue")
			}
			if t.Kind == "react" {
				t.Languages = append(t.Languages, "react")
			}
			t.Criteria = "发现 package.json/tsconfig.json"
		default:
			continue
		}
		// 精确排除嵌套目标根，避免父子目标重复扫描同一源码（除非显式共享头文件场景）。
		out = append(out, t)
	}
	assignUniqueTargetNames(out)
	// 如果存在父目标覆盖子目标目录，记录尝试但不删除；归属冲突在 detectConflicts 中报告。
	for i := range out {
		if len(out[i].Presets) == 0 {
			out[i].Recommended = true
		}
	}
	return out
}

// assignUniqueTargetNames 为同名目录生成稳定唯一的工程目标名。
func assignUniqueTargetNames(targets []Target) {
	seen := map[string]int{}
	for i := range targets {
		name := targets[i].Name
		seen[name]++
		if seen[name] == 1 {
			continue
		}
		root := targets[i].Root
		if root == "." {
			root = "root"
		}
		candidate := strings.ReplaceAll(strings.ReplaceAll(root, "/", "-"), "\\", "-")
		base := candidate
		n := 2
		for {
			dup := false
			for j := range targets {
				if j != i && targets[j].Name == candidate {
					dup = true
					break
				}
			}
			if !dup {
				break
			}
			candidate = fmt.Sprintf("%s-%d", base, n)
			n++
		}
		targets[i].Name = candidate
	}
}

// excludeNestedTargets 让父目标排除独立子目标根，避免共享文件重复计数与重复诊断。
func excludeNestedTargets(root string, targets []Target) []Target {
	for i := range targets {
		parent := &targets[i]
		for j := range targets {
			if i == j {
				continue
			}
			child := &targets[j]
			if child.Root == parent.Root {
				continue
			}
			if !relUnder(parent.Root, child.Root) {
				continue
			}
			rel := child.Root
			if parent.Root != "." {
				rel = strings.TrimPrefix(child.Root, parent.Root+"/")
			}
			rel = strings.Trim(rel, "/")
			if rel == "" {
				continue
			}
			for _, pat := range []string{rel, rel + "/**"} {
				if !containsPattern(parent.Exclude, pat) {
					parent.Exclude = append(parent.Exclude, pat)
				}
			}
		}
	}
	return targets
}

func containsPattern(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// relUnder 判断 b 是否严格位于 a 之下（均为 / 分隔相对路径，"." 为根）。
func relUnder(a, b string) bool {
	if a == b {
		return false
	}
	if a == "." {
		return b != "." && !strings.HasPrefix(b, "../")
	}
	return strings.HasPrefix(b, a+"/")
}

// buildExplicitGraph 为显式配置工程构造节点图。
func buildExplicitGraph(targets []Target) []GraphNode {
	var nodes []GraphNode
	for _, t := range targets {
		nodes = append(nodes, GraphNode{
			Key:       t.Root + "|" + t.Kind + "|" + "explicit",
			Root:      t.Root,
			Ecosystem: t.Kind,
			Configs:   []string{config.ConfigFileName},
			Target:    t.Name,
		})
	}
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Key < nodes[j].Key })
	return nodes
}

// buildManifestGraph 将目录清单转换为工程图节点与依赖边。
func buildManifestGraph(found map[string]*manifestInfo, targets []Target) []GraphNode {
	targetByRoot := map[string]string{}
	for _, t := range targets {
		targetByRoot[t.Root] = t.Name
	}
	dirs := make([]string, 0, len(found))
	for d := range found {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var nodes []GraphNode
	for _, dir := range dirs {
		m := found[dir]
		baseKey := dir
		ecosystems := []string{}
		if m.goWork || m.goMod {
			ecosystems = append(ecosystems, "go")
		}
		if m.cargo {
			ecosystems = append(ecosystems, "rust")
		}
		if m.platformio {
			ecosystems = append(ecosystems, "platformio")
		}
		if m.compileDB {
			ecosystems = append(ecosystems, "c")
		}
		if m.packageJSON || m.tsconfig || m.pnpm {
			ecosystems = append(ecosystems, "js")
		}
		for _, eco := range ecosystems {
			var edges []string
			switch eco {
			case "go":
				for _, use := range m.goWorkUse {
					if p := path.Clean(path.Join(dir, use)); p != ".." && !strings.HasPrefix(p, "../") {
						edges = append(edges, p)
					}
				}
			case "js":
				for _, ref := range m.tsRefs {
					p := path.Clean(path.Join(dir, ref))
					if p != ".." && !strings.HasPrefix(p, "../") {
						edges = append(edges, p)
					}
				}
				for _, glob := range m.pnpmGlobs {
					if p := path.Clean(path.Join(dir, strings.TrimSuffix(glob, "/*"))); p != ".." && !strings.HasPrefix(p, "../") {
						edges = append(edges, p)
					}
				}
			}
			sort.Strings(edges)
			edges = dedupeStrings(edges)
			nodes = append(nodes, GraphNode{
				Key:       baseKey + "|" + eco + "|" + strings.Join(m.configs, "+"),
				Root:      dir,
				Ecosystem: eco,
				Configs:   append([]string{}, m.configs...),
				Target:    targetByRoot[dir],
				Edges:     edges,
			})
		}
	}
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Key < nodes[j].Key })
	return nodes
}

func dedupeStrings(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// inferKind 按清单存在性推断单工程类型。
func inferKind(root string) string {
	if fileExists(filepath.Join(root, "platformio.ini")) {
		return "platformio"
	}
	if fileExists(filepath.Join(root, "go.mod")) || fileExists(filepath.Join(root, "go.work")) {
		return "go-module"
	}
	if fileExists(filepath.Join(root, "Cargo.toml")) {
		return "cargo"
	}
	if fileExists(filepath.Join(root, "package.json")) {
		return "node"
	}
	if fileExists(filepath.Join(root, "compile_commands.json")) {
		return "compile-db"
	}
	return "generic"
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func languagesForKind(kind string) []string {
	switch kind {
	case "go-module", "go-workspace":
		return []string{"go"}
	case "cargo", "rust":
		return []string{"rust"}
	case "platformio", "cmake", "compile-db", "cpp", "c":
		return []string{"c", "cpp"}
	case "vite", "react":
		return []string{"javascript", "typescript", "react"}
	case "vue":
		return []string{"javascript", "typescript", "vue"}
	case "node", "typescript", "package":
		return []string{"javascript", "typescript"}
	default:
		return []string{"any"}
	}
}

func cloneMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// detectConflicts 说明重叠根与共享文件归属，不自动丢弃目标。
func detectConflicts(root string, targets []Target) []Conflict {
	var conflicts []Conflict
	for i := 0; i < len(targets); i++ {
		for j := i + 1; j < len(targets); j++ {
			a, b := targets[i], targets[j]
			if a.Root == b.Root {
				conflicts = append(conflicts, Conflict{
					Path:    a.Root,
					Targets: []string{a.Name, b.Name},
					Reason:  "工程根相同；共享文件按目标分别分析并在报告中标注归属来源",
				})
				targets[i].Ambiguous = true
				targets[j].Ambiguous = true
				continue
			}
			// 嵌套目标已由父目标显式排除，按最近有效配置独立归属，不视为冲突。
			if relUnder(a.Root, b.Root) || relUnder(b.Root, a.Root) {
				continue
			}
		}
	}
	return conflicts
}

func rootsOverlap(a, b string) bool {
	if a == b {
		return true
	}
	if a == "." || b == "." {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func commonRoot(a, b string) string {
	if strings.HasPrefix(a, b) {
		return b
	}
	return a
}
