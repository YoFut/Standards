// 本文件实现 Go 工程级语义事实提取：构建上下文摘要、符号/调用目标与未知边。
package runner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
)

// goToolIdentity 描述已批准 Go 工具链身份。
type goToolIdentity struct {
	Path    string
	Version string
	Digest  string
	Source  string
}

var goVersionPattern = regexp.MustCompile(`(?:go)?(\d+)\.(\d+)(?:\.(\d+))?`)

// parseGoVersion 从 "go version go1.26.10 ..." 或 "go1.26.10" 解析主次版本。
func parseGoVersion(s string) (major, minor int, ok bool) {
	m := goVersionPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	fmt.Sscanf(m[1], "%d", &major)
	fmt.Sscanf(m[2], "%d", &minor)
	return major, minor, true
}

// goToolchainRequirement 扫描项目 go.mod/go.work 的 go 与 toolchain 指令，返回最高要求版本。
func goToolchainRequirement(root string) (required string, detail string) {
	modPaths := collectGoModPaths(root)
	type ver struct {
		major, minor int
		raw          string
	}
	var best ver
	consider := func(raw string, source string) {
		maj, min, ok := parseGoVersion(raw)
		if !ok {
			return
		}
		if best.raw == "" || maj > best.major || (maj == best.major && min > best.minor) {
			best = ver{major: maj, minor: min, raw: strings.TrimSpace(raw)}
			detail = source
		}
	}
	for _, p := range modPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			line = strings.Trim(line, `"`)
			switch {
			case strings.HasPrefix(line, "go "):
				consider(strings.TrimSpace(strings.TrimPrefix(line, "go ")), rel+" go 指令")
			case strings.HasPrefix(line, "toolchain "):
				consider(strings.TrimSpace(strings.TrimPrefix(line, "toolchain ")), rel+" toolchain 指令")
			}
		}
	}
	if w := filepath.Join(root, "go.work"); fileExists(w) {
		if data, err := os.ReadFile(w); err == nil {
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if strings.HasPrefix(line, "go ") {
					consider(strings.TrimSpace(strings.TrimPrefix(line, "go ")), "go.work go 指令")
				}
			}
		}
	}
	return best.raw, detail
}

// collectGoModPaths 收集根 go.mod 与 go.work use 目录下的 go.mod。
func collectGoModPaths(root string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		if fileExists(p) {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(filepath.Join(root, "go.mod"))
	if w := filepath.Join(root, "go.work"); fileExists(w) {
		if data, err := os.ReadFile(w); err == nil {
			inBlock := false
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				line = strings.TrimSuffix(line, "//")
				if strings.HasPrefix(line, "use (") {
					inBlock = true
					continue
				}
				if inBlock && line == ")" {
					inBlock = false
					continue
				}
				var useDir string
				if inBlock && line != "" {
					useDir = strings.Trim(strings.Fields(line)[0], `"`)
				} else if strings.HasPrefix(line, "use ") {
					useDir = strings.Trim(strings.TrimPrefix(line, "use "), `"`)
				}
				if useDir != "" && !strings.HasPrefix(useDir, "/") && !strings.Contains(useDir, ":") {
					add(filepath.Join(root, filepath.FromSlash(useDir), "go.mod"))
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// checkGoToolchain 比较项目要求与选中 Go 工具版本；高于当前工具则返回不匹配。
func checkGoToolchain(root, actualVersion string) (bool, string) {
	required, source := goToolchainRequirement(root)
	if required == "" {
		return false, ""
	}
	rmaj, rmin, rok := parseGoVersion(required)
	amaj, amin, aok := parseGoVersion(actualVersion)
	if !rok || !aok {
		return false, ""
	}
	if rmaj > amaj || (rmaj == amaj && rmin > amin) {
		return true, fmt.Sprintf("项目要求 Go %s（%s），当前批准工具为 %s；禁止自动下载，请批准更高版本工具链", required, source, actualVersion)
	}
	return false, ""
}

// goLoadEnv 构造 Go 包加载环境：策略 allowlist + 项目内 go.work + 构建标签 + 离线禁用。
func goLoadEnv(opt Options, root, goBin string) []string {
	base := envForPolicy(executionPolicyFor(opt))
	tags := goEnvTags(os.Getenv("GOFLAGS"))
	flags := []string{"-mod=readonly"}
	if tags != "" {
		flags = append(flags, "-tags="+tags)
	}
	base = setEnv(base, "GOFLAGS", strings.Join(flags, " "))
	if w := filepath.Join(root, "go.work"); fileExists(w) {
		base = setEnv(base, "GOWORK", w)
	} else {
		base = setEnv(base, "GOWORK", "off")
	}
	if goBin != "" {
		dir := filepath.Dir(goBin)
		base = setEnv(base, "PATH", dir+string(os.PathListSeparator)+envValue(base, "PATH"))
	}
	return base
}

// goEnvTags 从 GOFLAGS 中提取 -tags 值（仅用于分析上下文，不执行任意脚本）。
func goEnvTags(flags string) string {
	var tags []string
	fields := strings.Fields(flags)
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch {
		case strings.HasPrefix(f, "-tags="):
			tags = append(tags, strings.TrimPrefix(f, "-tags="))
		case f == "-tags" && i+1 < len(fields):
			i++
			tags = append(tags, fields[i])
		}
	}
	return strings.Join(tags, ",")
}

func sha256Hex(items ...string) string {
	h := sha256.New()
	for _, s := range items {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// hashFiles 计算文件内容摘要；不存在或读取失败返回空串。
func hashFiles(paths ...string) string {
	var parts []string
	for _, p := range paths {
		if !fileExists(p) {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		parts = append(parts, filepath.ToSlash(p), string(data))
	}
	if len(parts) == 0 {
		return ""
	}
	return sha256Hex(parts...)
}

// goExecPathMu 串行化临时 PATH 前置，确保 go/packages 调用的 "go" 是已选工具链。
var goExecPathMu sync.Mutex

// withGoBinPath 在进程 PATH 前临时插入已选 go 目录并串行执行 fn。
//
// go/packages 内部通过 exec.Command("go") 按进程 PATH 解析可执行文件，仅设置
// Config.Env 不会改变被调用的二进制；因此必须临时前置 PATH 并串行化。
func withGoBinPath(goBin string, fn func(newPath string) error) error {
	if goBin == "" {
		return fn("")
	}
	dir := filepath.Dir(goBin)
	goExecPathMu.Lock()
	defer goExecPathMu.Unlock()
	oldPath, hadPath := os.LookupEnv("PATH")
	newPath := dir + string(os.PathListSeparator) + oldPath
	if err := os.Setenv("PATH", newPath); err != nil {
		return fn("")
	}
	defer func() {
		if hadPath {
			_ = os.Setenv("PATH", oldPath)
		} else {
			_ = os.Unsetenv("PATH")
		}
	}()
	return fn(newPath)
}

// loadGoPackages 使用已选 go 可执行文件执行 packages.Load。
func loadGoPackages(goBin string, cfg *packages.Config, patterns []string) ([]*packages.Package, error) {
	var pkgs []*packages.Package
	err := withGoBinPath(goBin, func(newPath string) error {
		if cfg.Env != nil && newPath != "" {
			cfg.Env = setEnv(cfg.Env, "PATH", newPath)
		}
		var lerr error
		pkgs, lerr = packages.Load(cfg, patterns...)
		return lerr
	})
	return pkgs, err
}

// goModuleInfo 汇总加载结果中的主模块与替换信息。
func goModuleInfo(root string, pkgs []*packages.Package) (modulePaths []string, goModDigest string, replaceDigest string, goVersion string) {
	modPaths := map[string]bool{}
	goMods := map[string]bool{}
	replaces := map[string]bool{}
	versions := map[string]bool{}
	for _, p := range pkgs {
		m := p.Module
		if m == nil {
			continue
		}
		seen := map[string]bool{}
		for cur := m; cur != nil; cur = cur.Replace {
			if cur.Path != "" && !seen[cur.Path] {
				seen[cur.Path] = true
				modPaths[cur.Path] = true
			}
			if cur.Replace != nil {
				rep := fmt.Sprintf("%s %s => %s %s", cur.Path, cur.Version, cur.Replace.Path, cur.Replace.Version)
				replaces[rep] = true
			}
		}
		if m.GoMod != "" {
			goMods[m.GoMod] = true
			if data, err := os.ReadFile(m.GoMod); err == nil {
				scanner := bufio.NewScanner(strings.NewReader(string(data)))
				for scanner.Scan() {
					line := strings.TrimSpace(scanner.Text())
					if strings.HasPrefix(line, "replace ") || strings.Contains(line, "=>") {
						replaces[line] = true
					}
				}
			}
		}
		if m.GoVersion != "" {
			versions[m.GoVersion] = true
		}
	}
	modulePaths = sortedKeysStringBool(modPaths)
	paths := sortedKeysStringBool(goMods)
	sort.Strings(paths)
	goModDigest = hashFiles(paths...)
	if len(replaces) > 0 {
		replaceDigest = sha256Hex(sortedKeysStringBool(replaces)...)
	}
	if len(versions) > 0 {
		vs := sortedKeysStringBool(versions)
		goVersion = vs[len(vs)-1]
	}
	return
}

func sortedKeysStringBool(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// extractGoFacts 从已加载包产出统一事实协议记录；覆盖/能力如实标记。
func extractGoFacts(ctx context.Context, root string, matchedGo []config.File, pkgs []*packages.Package, tool goToolIdentity, env []string, loadErr error) *factsproto.Facts {
	f := factsproto.New("go")
	f.Adapter = factsproto.Adapter{Name: "go-packages", Version: "1.0.0", Protocol: factsproto.ProtocolName}
	version := tool.Version
	raw := version
	if version == "" {
		version = "unknown"
		raw = "go toolchain (version unknown)"
	}
	digest := tool.Digest
	if digest == "" {
		digest = "builtin:go-packages"
	}
	f.Toolchain = factsproto.Toolchain{Name: "go", Version: version, RawVersion: raw, Digest: digest, Path: tool.Path, Source: tool.Source}

	tags := goEnvTags(os.Getenv("GOFLAGS"))
	var tagList []string
	for _, t := range strings.FieldsFunc(tags, func(r rune) bool { return r == ',' || r == ' ' }) {
		if t != "" {
			tagList = append(tagList, t)
		}
	}
	goos := envValue(env, "GOOS")
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := envValue(env, "GOARCH")
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	modulePaths, goModDigest, replaceDigest, moduleGoVersion := goModuleInfo(root, pkgs)
	workDigest := ""
	if w := filepath.Join(root, "go.work"); fileExists(w) {
		workDigest = hashFiles(w)
	}
	argsDigest := sha256Hex("goos="+goos, "goarch="+goarch, "tags="+tags, "cgo="+os.Getenv("CGO_ENABLED"))
	f.Context = factsproto.Context{
		Root:            ".",
		Target:          goos + "/" + goarch,
		ModulePath:      strings.Join(modulePaths, ","),
		GoVersion:       moduleGoVersion,
		GOOS:            goos,
		GOARCH:          goarch,
		BuildTags:       tagList,
		CGO:             os.Getenv("CGO_ENABLED") == "1",
		GoWorkDigest:    workDigest,
		ReplaceDigest:   replaceDigest,
		ConfigDigest:    goModDigest,
		ArgumentsDigest: argsDigest,
		Ext: map[string]any{
			"ext.go.toolVersion": version,
			"ext.go.goModDigest": goModDigest,
		},
	}
	if f.Context.ConfigDigest == "" {
		delete(f.Context.Ext, "ext.go.goModDigest")
	}

	// 覆盖统计：测试文件单独算 excluded，未加载生产文件算 unknown。
	total := len(matchedGo)
	testCount := 0
	prodRel := map[string]bool{}
	for _, mf := range matchedGo {
		rel := filepath.ToSlash(mf.Rel)
		if strings.HasSuffix(strings.ToLower(rel), "_test.go") {
			testCount++
			continue
		}
		prodRel[rel] = true
	}
	analyzed := map[string]bool{}
	basePKGs := 0
	pkgFailures := 0
	for _, p := range pkgs {
		if !isBasePackage(p) {
			continue
		}
		if len(p.Errors) > 0 || p.IllTyped {
			pkgFailures++
		}
		if p.TypesInfo == nil || p.Types == nil || p.Fset == nil {
			continue
		}
		basePKGs++
		for _, fn := range p.CompiledGoFiles {
			if rel, ok := relToRoot(root, fn); ok && prodRel[rel] {
				analyzed[rel] = true
			}
		}
		for _, fn := range p.GoFiles {
			if rel, ok := relToRoot(root, fn); ok && prodRel[rel] {
				analyzed[rel] = true
			}
		}
	}
	analyzedCount := len(analyzed)
	excluded := testCount
	unknown := total - analyzedCount - excluded
	if unknown < 0 {
		unknown = 0
	}
	cov := factsproto.Coverage{
		DiscoveredFiles: total,
		AnalyzedFiles:   analyzedCount,
		ExcludedFiles:   excluded,
		UnknownFiles:    unknown,
	}
	if unknown > 0 {
		cov.UnknownReasons = []string{"构建标签、平台约束或包加载失败导致部分生产文件未分析"}
	}
	for _, p := range pkgs {
		if p.PkgPath != "" && isBasePackage(p) {
			cov.Packages = append(cov.Packages, p.PkgPath)
		}
	}
	f.Coverage = cov

	// 能力状态：按加载完整度如实声明。
	capStatus := string(factsproto.StatusComplete)
	if loadErr != nil || basePKGs == 0 {
		capStatus = string(factsproto.StatusFailed)
	} else if pkgFailures > 0 || unknown > 0 {
		capStatus = string(factsproto.StatusPartial)
	}
	syntax := string(factsproto.StatusComplete)
	if basePKGs == 0 {
		syntax = string(factsproto.StatusPartial)
	} else if loadErr != nil {
		syntax = string(factsproto.StatusFailed)
	}
	native := capStatus
	if pkgFailures > 0 && basePKGs > 0 {
		native = string(factsproto.StatusComplete) // 已产生编译诊断即完成诊断输出
	}
	f.Capabilities = factsproto.Capabilities{
		Syntax:             syntax,
		NativeDiagnostics:  native,
		TypeInformation:    capStatus,
		ResolvedSymbols:    capStatus,
		ResolvedCalls:      capStatus,
		ConstantEvaluation: capStatus,
		CallGraph:          string(factsproto.StatusPartial),
		Dataflow:           string(factsproto.StatusUnavailable),
	}
	if capStatus == string(factsproto.StatusFailed) {
		f.Capabilities.CallGraph = string(factsproto.StatusUnavailable)
	}

	localModules := map[string]bool{}
	for _, m := range modulePaths {
		localModules[m] = true
	}
	// 未知文件记录。
	for rel := range prodRel {
		if !analyzed[rel] {
			f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
				Kind: "tool_limit", Site: factsproto.Location{Path: rel},
				Detail: "构建标签、平台约束或包加载失败导致该文件未进入类型检查",
			})
		}
	}
	seenSym := map[string]bool{}
	const maxGoFactsItems = 20000
	truncated := false
	for _, p := range pkgs {
		if !isBasePackage(p) || p.TypesInfo == nil || p.Types == nil || p.Fset == nil {
			continue
		}
		// 包级符号。
		for _, name := range p.Types.Scope().Names() {
			if len(f.Symbols) >= maxGoFactsItems {
				truncated = true
				break
			}
			obj := p.Types.Scope().Lookup(name)
			switch o := obj.(type) {
			case *types.Func:
				addSymbolWithFset(f, seenSym, o, "function", "", root, p.Fset)
			case *types.TypeName:
				addSymbolWithFset(f, seenSym, o, "type", "", root, p.Fset)
			}
		}
		// 方法符号。
		for _, file := range p.Syntax {
			ast.Inspect(file, func(n ast.Node) bool {
				fd, ok := n.(*ast.FuncDecl)
				if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
					return true
				}
				recvType := exprTypeString(p.TypesInfo, fd.Recv.List[0].Type)
				if obj, ok := p.TypesInfo.Defs[fd.Name].(*types.Func); ok {
					if len(f.Symbols) >= maxGoFactsItems {
						truncated = true
						return false
					}
					addSymbolWithFset(f, seenSym, obj, "method", recvType, root, p.Fset)
				}
				return true
			})
		}
		// 调用事实与调用图边：以函数为单位记录 From 边，动态/接口分派保留未知。
		collectCalls := func(fd *ast.FuncDecl) {
			fromID := ""
			if fd != nil {
				if obj, ok := p.TypesInfo.Defs[fd.Name].(*types.Func); ok {
					fromID = goSymbolID(obj)
				}
			}
			if fromID == "" {
				fromID = p.PkgPath + ".<package-init>"
			}
			walk := func(rootNode ast.Node) {
				ast.Inspect(rootNode, func(n ast.Node) bool {
					ce, isCall := n.(*ast.CallExpr)
					if !isCall {
						return true
					}
					call, edge, ok := classifyGoCall(root, p, ce, localModules)
					if !ok {
						return true
					}
					if len(f.Calls) >= maxGoFactsItems || len(f.CallGraph) >= maxGoFactsItems {
						truncated = true
						return false
					}
					f.Calls = append(f.Calls, call)
					to := call.Target.SymbolID
					status := call.Target.Status
					if to == "" {
						to = "<dynamic>"
					}
					switch status {
					case "resolved", "external":
					case "dynamic", "ambiguous", "unresolved":
						status = "dynamic"
					}
					f.CallGraph = append(f.CallGraph, factsproto.CallEdge{
						From: fromID, To: to, Site: call.Site, Status: status,
					})
					if edge != nil {
						f.UnknownEdges = append(f.UnknownEdges, *edge)
					}
					return true
				})
			}
			if fd != nil && fd.Body != nil {
				walk(fd.Body)
			}
		}
		for _, file := range p.Syntax {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					collectCalls(d)
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok {
							for _, val := range vs.Values {
								ast.Inspect(val, func(n ast.Node) bool {
									if ce, ok := n.(*ast.CallExpr); ok {
										call, edge, ok := classifyGoCall(root, p, ce, localModules)
										if ok {
											if len(f.Calls) >= maxGoFactsItems {
												truncated = true
												return false
											}
											f.Calls = append(f.Calls, call)
											to := call.Target.SymbolID
											if to == "" {
												to = "<dynamic>"
											}
											f.CallGraph = append(f.CallGraph, factsproto.CallEdge{
												From: p.PkgPath + ".<package-init>", To: to, Site: call.Site, Status: call.Target.Status,
											})
											if edge != nil {
												f.UnknownEdges = append(f.UnknownEdges, *edge)
											}
										}
									}
									return true
								})
							}
						}
					}
				}
			}
		}
	}
	if truncated {
		if f.Capabilities.ResolvedCalls == string(factsproto.StatusComplete) {
			f.Capabilities.ResolvedCalls = string(factsproto.StatusPartial)
		}
		if f.Capabilities.ResolvedSymbols == string(factsproto.StatusComplete) {
			f.Capabilities.ResolvedSymbols = string(factsproto.StatusPartial)
		}
		if f.Capabilities.CallGraph == string(factsproto.StatusComplete) {
			f.Capabilities.CallGraph = string(factsproto.StatusPartial)
		}
		f.Issues = append(f.Issues, factsproto.Issue{Kind: "tool_limit", Detail: "Go 语义事实条目达到上限，符号/调用/调用图不完整"})
		f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
			Kind: "tool_limit", Site: factsproto.Location{Path: "."},
			Detail: "Go 语义事实达到条目上限，调用图与符号结果不完整",
		})
	}
	// 编译诊断事实（与失败记录互补，不改变规则命中）。
	for _, p := range pkgs {
		if !isBasePackage(p) {
			continue
		}
		for _, e := range p.Errors {
			rel, line, col, ok := parsePkgErrPos(root, e.Pos)
			diag := factsproto.Diagnostic{
				Severity: "error", Path: rel, Line: line, Column: col,
				Message: truncateText(e.Msg, 300), Tool: "go", Confidence: "high",
			}
			if !ok {
				diag.Path = p.PkgPath
				if diag.Path == "" {
					diag.Path = "."
				}
			}
			f.Diagnostics = append(f.Diagnostics, diag)
		}
	}
	f.Normalize()
	return f
}

func addSymbolWithFset(f *factsproto.Facts, seen map[string]bool, obj types.Object, kind, recvType, root string, fset *token.FileSet) {
	if obj == nil || obj.Pkg() == nil {
		return
	}
	id := goSymbolID(obj)
	if id == "" || seen[id] {
		return
	}
	seen[id] = true
	sym := factsproto.Symbol{
		ID: id, Name: obj.Name(), QualifiedName: id, Kind: kind, Language: "go",
		Type: typeString(obj.Type()), ReceiverType: recvType,
		Source: &factsproto.SymbolSource{Kind: "local", Package: obj.Pkg().Path()},
	}
	if pos := obj.Pos(); pos.IsValid() && fset != nil {
		p := fset.Position(pos)
		if rel, ok := relToRoot(root, p.Filename); ok {
			sym.Declaration = &factsproto.Location{Path: rel, Line: p.Line, Column: p.Column}
		}
	}
	f.Symbols = append(f.Symbols, sym)
}

func relToRoot(root, filename string) (string, bool) {
	abs, err := filepath.Abs(filename)
	if err != nil {
		return "", false
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(rootAbs, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func typeString(t types.Type) string {
	if t == nil {
		return ""
	}
	return types.TypeString(t, func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Path()
	})
}

func exprTypeString(info *types.Info, expr ast.Expr) string {
	if info == nil || expr == nil {
		return ""
	}
	if tv, ok := info.Types[expr]; ok && tv.Type != nil {
		return typeString(tv.Type)
	}
	return ""
}

func qualifyTypeName(t types.Type) string {
	if t == nil {
		return ""
	}
	return types.TypeString(t, func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Path()
	})
}

func goSymbolID(obj types.Object) string {
	fn, ok := obj.(*types.Func)
	if !ok {
		if obj.Pkg() != nil {
			return obj.Pkg().Path() + "." + obj.Name()
		}
		return obj.Name()
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		return qualifyTypeName(sig.Recv().Type()) + "." + fn.Name()
	}
	if fn.Pkg() != nil {
		return fn.Pkg().Path() + "." + fn.Name()
	}
	return fn.Name()
}

func classifyGoPackage(path string, localModules map[string]bool) string {
	if path == "" {
		return "builtin"
	}
	for m := range localModules {
		if m != "" && (path == m || strings.HasPrefix(path, m+"/")) {
			return "local"
		}
	}
	first := path
	if i := strings.IndexByte(first, '/'); i > 0 {
		first = first[:i]
	}
	if !strings.Contains(first, ".") {
		return "stdlib"
	}
	return "external"
}

func unwrapCallFun(fun ast.Expr) ast.Expr {
	switch e := fun.(type) {
	case *ast.IndexExpr:
		return unwrapCallFun(e.X)
	case *ast.IndexListExpr:
		return unwrapCallFun(e.X)
	}
	return fun
}

// classifyGoCall 解析调用点目标；接口分派与函数值调用进入 unknownEdges。
func classifyGoCall(root string, p *packages.Package, call *ast.CallExpr, localModules map[string]bool) (factsproto.Call, *factsproto.UnknownEdge, bool) {
	info := p.TypesInfo
	if info == nil || p.Fset == nil {
		return factsproto.Call{}, nil, false
	}
	if tv, ok := info.Types[call.Fun]; ok && tv.IsType() {
		return factsproto.Call{}, nil, false
	}
	pos := p.Fset.Position(call.Pos())
	rel, ok := relToRoot(root, pos.Filename)
	if !ok {
		return factsproto.Call{}, nil, false
	}
	site := factsproto.Location{Path: rel, Line: pos.Line, Column: pos.Column}
	fun := unwrapCallFun(call.Fun)
	callee := ""
	switch e := fun.(type) {
	case *ast.Ident:
		callee = e.Name
	case *ast.SelectorExpr:
		callee = e.Sel.Name
	default:
		callee = ""
	}
	out := factsproto.Call{Site: site, CalleeName: callee, Arguments: len(call.Args)}
	unknown := func(kind, detail, recv string) (factsproto.Call, *factsproto.UnknownEdge, bool) {
		out.Target = factsproto.CallTarget{Status: "dynamic", Reason: detail}
		out.ReceiverType = recv
		out.Reason = detail
		return out, &factsproto.UnknownEdge{
			Kind: kind, Site: site, Detail: callee + ": " + detail,
		}, true
	}
	switch e := fun.(type) {
	case *ast.Ident:
		obj := info.Uses[e]
		if obj == nil {
			obj = info.Defs[e]
		}
		switch o := obj.(type) {
		case *types.Func:
			src := classifyGoPackage(pkgPathOf(o), localModules)
			out.Target = factsproto.CallTarget{Status: "resolved", SymbolID: goSymbolID(o), Source: src}
			return out, nil, true
		case *types.Builtin:
			out.Target = factsproto.CallTarget{Status: "external", SymbolID: "builtin:" + o.Name(), Source: "builtin"}
			return out, nil, true
		case *types.Var:
			if _, isSig := o.Type().Underlying().(*types.Signature); isSig {
				return unknown("dynamic_dispatch", "函数值调用，静态无法唯一确定目标", typeString(o.Type()))
			}
			return unknown("unresolved_call", "调用目标不是已知函数", typeString(o.Type()))
		case nil:
			return unknown("unresolved_call", "无法解析调用目标", "")
		default:
			return unknown("unresolved_call", "调用目标类型未知", typeString(obj.Type()))
		}
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[e]; ok {
			recv := sel.Recv()
			recvStr := typeString(recv)
			obj := sel.Obj()
			switch o := obj.(type) {
			case *types.Func:
				if sel.Kind() == types.MethodVal || sel.Kind() == types.MethodExpr {
					if isDynamicReceiver(recv) {
						return unknown("dynamic_dispatch", "接口或类型参数方法分派，静态无法唯一确定实现", recvStr)
					}
					src := classifyGoPackage(pkgPathOf(o), localModules)
					out.ReceiverType = recvStr
					out.Target = factsproto.CallTarget{Status: "resolved", SymbolID: goSymbolID(o), Source: src}
					return out, nil, true
				}
				src := classifyGoPackage(pkgPathOf(o), localModules)
				out.Target = factsproto.CallTarget{Status: "resolved", SymbolID: goSymbolID(o), Source: src}
				return out, nil, true
			case *types.Var:
				if _, isSig := o.Type().Underlying().(*types.Signature); isSig {
					return unknown("dynamic_dispatch", "方法值/函数字段调用，静态无法唯一确定目标", recvStr)
				}
				return unknown("unresolved_call", "选择器字段不是函数", recvStr)
			default:
				return unknown("unresolved_call", "选择器目标类型未知", recvStr)
			}
		}
		obj := info.Uses[e.Sel]
		switch o := obj.(type) {
		case *types.Func:
			src := classifyGoPackage(pkgPathOf(o), localModules)
			out.Target = factsproto.CallTarget{Status: "resolved", SymbolID: goSymbolID(o), Source: src}
			return out, nil, true
		case *types.Var:
			return unknown("dynamic_dispatch", "函数字段调用，静态无法唯一确定目标", "")
		case nil:
			return unknown("unresolved_call", "无法解析选择器调用目标", "")
		default:
			return unknown("unresolved_call", "选择器调用目标类型未知", "")
		}
	default:
		return unknown("dynamic_dispatch", "复杂调用表达式，静态无法唯一确定目标", "")
	}
}

func pkgPathOf(fn *types.Func) string {
	if fn == nil || fn.Pkg() == nil {
		return ""
	}
	return fn.Pkg().Path()
}

func isDynamicReceiver(t types.Type) bool {
	if t == nil {
		return false
	}
	switch t.(type) {
	case *types.TypeParam:
		return true
	}
	under := t.Underlying()
	if _, ok := under.(*types.Interface); ok {
		return true
	}
	if ptr, ok := t.(*types.Pointer); ok {
		_, isIface := ptr.Elem().Underlying().(*types.Interface)
		return isIface
	}
	return false
}

// factsContextDigests 提取事实上下文摘要，供执行证据绑定。
func factsContextDigests(f *factsproto.Facts) map[string]string {
	if f == nil {
		return nil
	}
	out := map[string]string{}
	add := func(k, v string) {
		if v != "" {
			out[k] = v
		}
	}
	add("config", f.Context.ConfigDigest)
	add("defines", f.Context.DefinesDigest)
	add("include", f.Context.IncludeDigest)
	add("arguments", f.Context.ArgumentsDigest)
	add("sdk", f.Context.SDKDigest)
	add("goWork", f.Context.GoWorkDigest)
	add("replace", f.Context.ReplaceDigest)
	if len(out) == 0 {
		return nil
	}
	return out
}

// factsCapabilityMap 提取事实能力状态，写入执行证据。
func factsCapabilityMap(f *factsproto.Facts) map[string]string {
	if f == nil {
		return nil
	}
	pairs := []struct{ k, v string }{
		{"syntax", f.Capabilities.Syntax},
		{"nativeDiagnostics", f.Capabilities.NativeDiagnostics},
		{"typeInformation", f.Capabilities.TypeInformation},
		{"resolvedSymbols", f.Capabilities.ResolvedSymbols},
		{"resolvedCalls", f.Capabilities.ResolvedCalls},
		{"callGraph", f.Capabilities.CallGraph},
		{"constantEvaluation", f.Capabilities.ConstantEvaluation},
		{"arrayBoundKind", f.Capabilities.ArrayBoundKind},
		{"dataflow", f.Capabilities.Dataflow},
	}
	out := map[string]string{}
	for _, p := range pairs {
		if p.v != "" {
			out[p.k] = p.v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// goCallFactsSummary 返回调用事实统计（供测试/进度使用）。
func goCallFactsSummary(f *factsproto.Facts) (resolved, dynamic, unresolved int) {
	if f == nil {
		return
	}
	for _, c := range f.Calls {
		switch c.Target.Status {
		case "resolved", "external":
			resolved++
		case "dynamic":
			dynamic++
		default:
			unresolved++
		}
	}
	return
}
