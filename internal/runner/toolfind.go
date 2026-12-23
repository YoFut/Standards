// 本文件实现 M6.1 本地工具发现：Go 缓存工具链枚举、项目本地 TypeScript 发现与信任校验。
//
// 只枚举声明性候选；未批准候选不探测、不执行。探测与执行分离，且全程离线。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/trust"
)

// GoToolDiscovery 保存 Go 工具候选与拒绝说明。
type GoToolDiscovery struct {
	Candidates []compat.Candidate
	Rejections []string
	Min        *compat.Version
	Suggestion *compat.Version
}

var (
	goMinRe        = regexp.MustCompile(`(?m)^\s*go\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)\s*$`)
	goToolchainRe  = regexp.MustCompile(`(?m)^\s*toolchain\s+go([0-9]+\.[0-9]+(?:\.[0-9]+)?)\s*$`)
	goCacheDirRe   = regexp.MustCompile(`^toolchain@v0\.0\.1-go([0-9]+\.[0-9]+\.[0-9]+)\.([a-z0-9]+)-([a-z0-9]+)$`)
	goVersionLine  = regexp.MustCompile(`go version go([0-9]+\.[0-9]+(?:\.[0-9]+)?) `)
	archiveSuffix  = []string{".cmd", ".bat", ".ps1", ".com", ".vbs", ".sh"}
	errPathEscape  = fmt.Errorf("路径越出授权根")
	probeTimeoutGo = 10 * time.Second
)

// ParseGoModRequirements 读取项目 go 下限与 toolchain 建议；仅解析文本。
func ParseGoModRequirements(dir string) (min, suggestion *compat.Version) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil, nil
	}
	text := string(data)
	if m := goMinRe.FindStringSubmatch(text); m != nil {
		if v, err := parseGoVersionLoose(m[1]); err == nil {
			min = &v
		}
	}
	if m := goToolchainRe.FindStringSubmatch(text); m != nil {
		if v, err := parseGoVersionLoose(m[1]); err == nil {
			suggestion = &v
		}
	}
	return min, suggestion
}

func parseGoVersionLoose(s string) (compat.Version, error) {
	s = strings.TrimSpace(s)
	if strings.Count(s, ".") == 1 {
		s += ".0"
	}
	return compat.ParseVersion(s)
}

// DiscoverGoTool 枚举 Go 工具候选：批准缓存（优先级 3）与系统 PATH（优先级 4）。
//
// 显式配置策略交由上层 compat.Select 过滤；这里不下载、不自动切换工具链。
func DiscoverGoTool(workspaceRoot, projectRoot string) GoToolDiscovery {
	out := GoToolDiscovery{}
	out.Min, out.Suggestion = ParseGoModRequirements(projectRoot)
	workspaceReal, _ := filepath.EvalSymlinks(workspaceRoot)
	if workspaceReal == "" {
		workspaceReal = workspaceRoot
	}

	// 先探测 PATH Go，用于受信 go env 缓存根与最低优先级候选。
	pathCand, pathReject := probePathGo(workspaceReal)
	var pathGoBin string
	if pathCand != nil {
		pathGoBin = pathCand.Path
	}
	if pathReject != "" {
		out.Rejections = append(out.Rejections, pathReject)
	}

	cacheRoots := goCacheRoots(pathGoBin)
	if len(cacheRoots) > 0 {
		out.Candidates = append(out.Candidates, discoverGoCache(workspaceRoot, cacheRoots, &out.Rejections)...)
	}
	if pathCand != nil {
		out.Candidates = append(out.Candidates, *pathCand)
	}
	sort.SliceStable(out.Candidates, func(i, j int) bool {
		a, b := out.Candidates[i], out.Candidates[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if c := a.Version.Compare(b.Version); c != 0 {
			return c > 0
		}
		return a.Path < b.Path
	})
	return out
}

// probePathGo 探测系统 PATH 中的 go，拒绝脚本包装器与工作区内的未批准伪工具。
func probePathGo(workspaceReal string) (*compat.Candidate, string) {
	p, lookErr := exec.LookPath("go")
	if lookErr != nil {
		return nil, ""
	}
	if isWrapperScript(p) {
		return nil, fmt.Sprintf("system PATH 工具 %s 为脚本包装器，拒绝执行", p)
	}
	real, err := resolveToolPath(p)
	if err != nil {
		return nil, "system PATH go 路径无法解析: " + err.Error()
	}
	real, _ = filepath.Abs(real)
	if workspaceReal != "" && pathInside(workspaceReal, real) {
		return nil, "system PATH go 位于项目根内，未列为批准工具: " + p
	}
	raw, err := probeToolVersion(real, "version")
	if err != nil {
		if strings.Contains(err.Error(), "限制") {
			return nil, "system PATH go 工具输出损坏: " + err.Error()
		}
		return nil, "system PATH go 工具输出损坏: " + err.Error()
	}
	ver, verr := compat.ExtractVersion(raw)
	if verr != nil {
		return nil, "system PATH go 工具输出损坏: " + verr.Error()
	}
	d, derr := fileDigestHex(real)
	if derr != nil {
		return nil, "读取 go 工具摘要失败: " + derr.Error()
	}
	c := compat.Candidate{
		Tool: "go", Source: "system PATH", Priority: 4, Path: real, Digest: d,
		Raw: raw, Version: ver, Verified: true, Approved: true,
	}
	return &c, ""
}

// goCacheRoots 从环境或受信 PATH go 的 go env 推导 GOMODCACHE 根，不创建目录。
func goCacheRoots(pathGo string) []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		abs = filepath.Clean(abs)
		for _, existing := range roots {
			if samePathFold(existing, abs) {
				return
			}
		}
		roots = append(roots, abs)
	}
	if v := os.Getenv("GOMODCACHE"); v != "" {
		add(v)
		return roots
	}
	if v := os.Getenv("GOPATH"); v != "" {
		for _, part := range filepath.SplitList(v) {
			if part != "" {
				add(filepath.Join(part, "pkg", "mod"))
			}
		}
		if len(roots) > 0 {
			return roots
		}
	}
	if pathGo != "" {
		if got := goEnvValue(pathGo, "GOMODCACHE"); got != "" {
			add(got)
		}
	}
	return roots
}

// goEnvValue 使用已探测的 PATH go 读取单个 go env 值，带超时与输出限制。
func goEnvValue(goBin, key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "env", key)
	cmd.Env = sanitizedToolEnv()
	var lb limitedBuffer
	lb.limit = 8 * 1024
	cmd.Stdout = &lb
	cmd.Stderr = &lb
	if err := cmd.Run(); err != nil || lb.exceeded {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(lb.buf.Bytes()), "\n", 2)[0])
	if line == "" || !filepath.IsAbs(line) {
		return ""
	}
	return line
}

// discoverGoCache 枚举 golang.org/toolchain@v* 目录；只探测已批准候选并校验真实版本。
func discoverGoCache(workspaceRoot string, roots []string, rejections *[]string) []compat.Candidate {
	var out []compat.Candidate
	goos, goarch := runtime.GOOS, runtime.GOARCH
	for _, root := range roots {
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		rootReal, err := filepath.EvalSymlinks(root)
		if err != nil {
			*rejections = append(*rejections, "Go 缓存根无法解析: "+root)
			continue
		}
		orgDir := filepath.Join(rootReal, "golang.org")
		entries, err := os.ReadDir(orgDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, "toolchain@") {
				continue
			}
			m := goCacheDirRe.FindStringSubmatch(name)
			if m == nil {
				*rejections = append(*rejections, "忽略不合规工具链缓存目录（预发布或伪装）: "+name)
				continue
			}
			dirVer, verr := parseGoVersionLoose(m[1])
			if verr != nil {
				continue
			}
			if m[2] != goos || m[3] != goarch {
				*rejections = append(*rejections, fmt.Sprintf("忽略架构不匹配的工具链缓存 %s（需要 %s-%s）", name, goos, goarch))
				continue
			}
			dirReal, err := filepath.EvalSymlinks(filepath.Join(orgDir, name))
			if err != nil {
				*rejections = append(*rejections, "工具链缓存目录无法解析: "+name)
				continue
			}
			if !pathInside(rootReal, dirReal) {
				*rejections = append(*rejections, "工具链缓存目录链接越界: "+name)
				continue
			}
			bin := filepath.Join(dirReal, "bin", "go")
			if runtime.GOOS == "windows" {
				bin += ".exe"
			}
			st, err := os.Stat(bin)
			if err != nil || !st.Mode().IsRegular() {
				*rejections = append(*rejections, "工具链缓存缺少可执行文件: "+name)
				continue
			}
			binReal, err := filepath.EvalSymlinks(bin)
			if err != nil {
				*rejections = append(*rejections, "工具链缓存可执行文件无法解析: "+name)
				continue
			}
			if !pathInside(rootReal, binReal) {
				*rejections = append(*rejections, "工具链缓存可执行文件链接越界: "+name)
				continue
			}
			// 未批准候选仅按目录元数据登记，不读取摘要、不探测、不执行。
			if !trust.IsAnyApprovedToolPath(workspaceRoot, "go", binReal) {
				out = append(out, compat.Candidate{
					Tool: "go", Source: "go-toolchain-cache", Priority: 3, Path: binReal,
					Version: dirVer, Verified: false, Approved: false, Platform: goos + "/" + goarch,
				})
				continue
			}
			digest, derr := fileDigestHex(binReal)
			if derr != nil {
				*rejections = append(*rejections, "读取缓存工具链摘要失败: "+name)
				continue
			}
			if !trust.IsApprovedTool(workspaceRoot, "go", binReal, digest) {
				out = append(out, compat.Candidate{
					Tool: "go", Source: "go-toolchain-cache", Priority: 3, Path: binReal,
					Version: dirVer, Verified: false, Approved: false, Platform: goos + "/" + goarch,
				})
				continue
			}
			raw, perr := probeToolVersion(binReal, "version")
			if perr != nil {
				*rejections = append(*rejections, fmt.Sprintf("缓存工具链 %s 探测失败: %v", name, perr))
				continue
			}
			actual, averr := compat.ExtractVersion(raw)
			if averr != nil {
				*rejections = append(*rejections, fmt.Sprintf("缓存工具链 %s 版本输出损坏: %v", name, averr))
				continue
			}
			if actual.String() != dirVer.String() {
				*rejections = append(*rejections, fmt.Sprintf("缓存目录 %s 与真实版本 %s 不一致（伪装目录）", name, actual.String()))
				continue
			}
			out = append(out, compat.Candidate{
				Tool: "go", Source: "go-toolchain-cache", Priority: 3, Path: binReal, Digest: digest,
				Raw: raw, Version: actual, Verified: true, Approved: true, Platform: goos + "/" + goarch,
			})
		}
	}
	return out
}

// LocalTSCandidate 表示项目本地发现的 TypeScript 工具候选（未批准时只报告）。
type LocalTSCandidate struct {
	Found          bool
	Usable         bool
	Approved       bool
	Major          int
	PackageVersion string
	Version        compat.Version
	Raw            string
	EntryPath      string
	EntryKind      string // js 或 native
	Digest         string
	RuntimePath    string
	RuntimeVersion string
	RuntimeDigest  string
	Format         string
	Source         string
	ProjectDir     string // 子工程相对目录（根目录为空）
	Reason         string
	Rejections     []string
}

// DiscoverLocalTypeScript 从项目根向授权工作区根查找 typescript 包与真实入口。
//
// 不执行 .cmd/.bat/shell/安装器；未批准候选只报告不探测。
func DiscoverLocalTypeScript(workspaceRoot, projectRoot string) LocalTSCandidate {
	rootAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return LocalTSCandidate{}
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}
	projAbs, err := filepath.Abs(projectRoot)
	if err != nil {
		projAbs = rootAbs
	}
	if !pathInside(rootAbs, projAbs) {
		projAbs = rootAbs
	}
	cur := projAbs
	for {
		pkgDir := filepath.Join(cur, "node_modules", "typescript")
		if _, statErr := os.Lstat(pkgDir); statErr == nil {
			cand := inspectLocalTS(workspaceRoot, rootReal, pkgDir)
			cand.Source = "local:" + relSlash(rootAbs, pkgDir)
			return cand
		}
		if samePathFold(cur, rootAbs) {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || !pathInside(rootAbs, parent) {
			break
		}
		cur = parent
	}
	// 根目录未直接安装时，定位实际子工程（如带独立 package.json 的前端子目录）。
	var subDirs []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 2 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if name == "node_modules" || name == ".git" || name == "vendor" || name == "dist" || name == "build" || name == "target" || strings.HasPrefix(name, ".") {
				continue
			}
			child := filepath.Join(dir, name)
			if st, serr := os.Stat(filepath.Join(child, "package.json")); serr == nil && st.Mode().IsRegular() {
				if _, lerr := os.Lstat(filepath.Join(child, "node_modules", "typescript")); lerr == nil {
					subDirs = append(subDirs, child)
				}
			}
			walk(child, depth+1)
		}
	}
	walk(projAbs, 1)
	sort.Strings(subDirs)
	for _, sub := range subDirs {
		pkgDir := filepath.Join(sub, "node_modules", "typescript")
		cand := inspectLocalTS(workspaceRoot, rootReal, pkgDir)
		if cand.Found {
			cand.ProjectDir = relSlash(projAbs, sub)
			label := relSlash(rootAbs, pkgDir)
			if !pathInside(rootAbs, sub) {
				continue
			}
			cand.Source = "local:" + label
			return cand
		}
	}
	return LocalTSCandidate{}
}

func inspectLocalTS(workspaceRoot, rootReal, pkgDir string) LocalTSCandidate {
	cand := LocalTSCandidate{Found: true}
	fail := func(reason string) LocalTSCandidate {
		cand.Reason = reason
		cand.Rejections = append(cand.Rejections, reason)
		return cand
	}
	pkgReal, err := filepath.EvalSymlinks(pkgDir)
	if err != nil {
		return fail("typescript 包路径无法解析: " + err.Error())
	}
	if !pathInside(rootReal, pkgReal) {
		return fail("typescript 包链接越界: " + pkgDir)
	}
	pkgJSONPath := filepath.Join(pkgReal, "package.json")
	data, err := os.ReadFile(pkgJSONPath)
	if err != nil {
		return fail("读取 typescript package.json 失败: " + err.Error())
	}
	var pkg struct {
		Version string          `json:"version"`
		Bin     json.RawMessage `json:"bin"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return fail("typescript package.json 解析失败: " + err.Error())
	}
	pkgVer, verr := compat.ParseVersion(pkg.Version)
	if verr != nil || pkgVer.Major < 5 {
		return fail("typescript 包版本无效或不受支持: " + pkg.Version)
	}
	cand.PackageVersion = pkgVer.String()
	cand.Major = pkgVer.Major

	binRel, berr := tsBinPath(pkg.Bin, pkgReal, pkgVer.Major)
	if berr != nil {
		return fail(berr.Error())
	}
	entryAbs := filepath.Clean(filepath.Join(pkgReal, filepath.FromSlash(binRel)))
	if !pathInside(pkgReal, entryAbs) {
		return fail("typescript bin 入口越出包目录: " + binRel)
	}
	entryReal, err := filepath.EvalSymlinks(entryAbs)
	if err != nil {
		return fail("typescript bin 入口无法解析: " + binRel)
	}
	if !pathInside(rootReal, entryReal) {
		return fail("typescript bin 入口链接越界: " + entryReal)
	}
	st, err := os.Stat(entryReal)
	if err != nil || !st.Mode().IsRegular() {
		return fail("typescript bin 入口不是普通文件: " + binRel)
	}
	kind := "native"
	lowerExt := strings.ToLower(filepath.Ext(entryReal))
	if lowerExt == ".js" || lowerExt == ".mjs" || lowerExt == ".cjs" {
		kind = "js"
	} else if isJSEntry(entryReal) {
		kind = "js"
	} else if !isNativeBinary(entryReal) {
		return fail("typescript 入口既非 JS 也非受支持原生可执行文件（拒绝脚本包装器）: " + entryReal)
	}
	digest, derr := fileDigestHex(entryReal)
	if derr != nil {
		return fail("读取 typescript 入口摘要失败: " + derr.Error())
	}
	cand.EntryPath = entryReal
	cand.EntryKind = kind
	cand.Digest = digest
	cand.Version = pkgVer
	if pkgVer.Major >= 7 {
		cand.Format = "ts7"
	} else {
		cand.Format = "ts5-6"
	}
	if !trust.IsApprovedTool(workspaceRoot, "typescript", entryReal, digest) {
		cand.Reason = fmt.Sprintf("本地 TypeScript %s 候选未批准（真实入口 %s）", pkgVer.String(), entryReal)
		cand.Rejections = append(cand.Rejections, cand.Reason)
		return cand
	}
	cand.Approved = true

	if kind == "js" {
		node, lookErr := exec.LookPath("node")
		if lookErr != nil {
			return fail("本地 TypeScript 需要 node 运行时，但系统 PATH 未找到 node")
		}
		if isWrapperScript(node) {
			return fail("node 为脚本包装器，拒绝执行: " + node)
		}
		nodeReal, nerr := filepath.EvalSymlinks(node)
		if nerr != nil {
			return fail("node 路径无法解析: " + nerr.Error())
		}
		if pathInside(rootReal, nodeReal) && !trust.IsApprovedTool(workspaceRoot, "node", nodeReal, mustDigest(nodeReal)) {
			return fail("node 位于工作区内且未批准: " + nodeReal)
		}
		nodeVerRaw, perr := probeToolVersion(nodeReal, "--version")
		if perr != nil {
			return fail("node 版本探测失败: " + perr.Error())
		}
		nodeVer, nverr := compat.ExtractVersion(nodeVerRaw)
		if nverr != nil {
			return fail("node 版本输出损坏: " + nverr.Error())
		}
		nodeDigest, _ := fileDigestHex(nodeReal)
		cand.RuntimePath = nodeReal
		cand.RuntimeVersion = nodeVerRaw
		cand.RuntimeDigest = nodeDigest
		_ = nodeVer
		raw, perr := probeNodeScript(nodeReal, entryReal, "--version")
		if perr != nil {
			return fail("本地 TypeScript 版本探测失败: " + perr.Error())
		}
		actual, averr := compat.ExtractVersion(raw)
		if averr != nil {
			return fail("本地 TypeScript 版本输出损坏: " + averr.Error())
		}
		if actual.Compare(pkgVer) != 0 {
			return fail(fmt.Sprintf("本地 TypeScript 真实版本 %s 与 package.json %s 不一致", actual.String(), pkgVer.String()))
		}
		cand.Version = actual
		cand.Raw = raw
	} else {
		raw, perr := probeToolVersion(entryReal, "--version")
		if perr != nil {
			return fail("本地原生 TypeScript 版本探测失败: " + perr.Error())
		}
		actual, averr := compat.ExtractVersion(raw)
		if averr != nil {
			return fail("本地原生 TypeScript 版本输出损坏: " + averr.Error())
		}
		if actual.Compare(pkgVer) != 0 {
			return fail(fmt.Sprintf("本地原生 TypeScript 真实版本 %s 与 package.json %s 不一致", actual.String(), pkgVer.String()))
		}
		cand.Version = actual
		cand.Raw = raw
	}
	cand.Usable = true
	return cand
}

// tsBinPath 解析 package.json bin 字段中的 tsc 相对入口。
func tsBinPath(raw json.RawMessage, pkgReal string, major int) (string, error) {
	if len(raw) > 0 && string(raw) != "null" {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return cleanBinRel(s)
		}
		var m map[string]string
		if json.Unmarshal(raw, &m) == nil {
			if v, ok := m["tsc"]; ok && v != "" {
				return cleanBinRel(v)
			}
		}
	}
	if major >= 7 {
		for _, candidate := range []string{"bin/tsc", "lib/tsc", "tsc"} {
			if runtime.GOOS == "windows" {
				candidate += ".exe"
			}
			if st, err := os.Stat(filepath.Join(pkgReal, filepath.FromSlash(candidate))); err == nil && st.Mode().IsRegular() {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("typescript package.json 缺少可解析的 bin.tsc 入口")
}

func cleanBinRel(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "./")
	s = filepath.ToSlash(s)
	if s == "" || strings.HasPrefix(s, "/") || strings.Contains(s, ":") {
		return "", fmt.Errorf("typescript bin 入口路径非法: %q", s)
	}
	clean := filepath.ToSlash(filepath.Clean(s))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("typescript bin 入口越出包目录: %q", s)
	}
	return clean, nil
}

// isNativeBinary 按魔数判断受支持的原生可执行文件，拒绝脚本包装器。
func isNativeBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [4]byte
	n, _ := f.Read(head[:])
	if n < 2 {
		return false
	}
	if head[0] == 'M' && head[1] == 'Z' {
		return true
	}
	if n >= 4 && head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
		return true
	}
	if n >= 4 && ((head[0] == 0xcf && head[1] == 0xfa && head[2] == 0xed && head[3] == 0xfe) ||
		(head[0] == 0xce && head[1] == 0xfa && head[2] == 0xed && head[3] == 0xfe) ||
		(head[0] == 0xca && head[1] == 0xfe && head[2] == 0xba && head[3] == 0xbe)) {
		return true
	}
	return false
}

// probeNodeScript 通过 node 运行时执行 JS 入口版本探测（不经过 shell）。
func probeNodeScript(nodePath, scriptPath string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeoutGo)
	defer cancel()
	cmdArgs := append([]string{scriptPath}, args...)
	cmd := exec.CommandContext(ctx, nodePath, cmdArgs...)
	cmd.Env = sanitizedToolEnv()
	var lb limitedBuffer
	lb.limit = 64 * 1024
	cmd.Stdout = &lb
	cmd.Stderr = &lb
	err := cmd.Run()
	if lb.exceeded {
		return "", fmt.Errorf("工具输出超过 %d 字节限制", lb.limit)
	}
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("工具版本探测超时: %s", filepath.Base(scriptPath))
		}
		return "", fmt.Errorf("执行工具版本探测失败: %s", truncateText(string(lb.buf.Bytes()), 200))
	}
	return firstNonEmptyLine(string(lb.buf.Bytes())), nil
}

func firstNonEmptyLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// TSProjectConstraint 解析 package.json 的 typescript 版本约束（简化语义）。
func TSProjectConstraint(dir string) (major, minor int, exact *compat.Version, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return 0, 0, nil, false
	}
	var pkg struct {
		Dependencies    map[string]any `json:"dependencies"`
		DevDependencies map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return 0, 0, nil, false
	}
	raw := ""
	for _, deps := range []map[string]any{pkg.Dependencies, pkg.DevDependencies} {
		if v, ok := deps["typescript"].(string); ok {
			raw = strings.TrimSpace(v)
			break
		}
	}
	if raw == "" || strings.HasPrefix(raw, "workspace:") || strings.HasPrefix(raw, "file:") {
		return 0, 0, nil, false
	}
	raw = strings.TrimLeft(raw, "^~>=< ")
	raw = strings.TrimSpace(strings.SplitN(raw, " ", 2)[0])
	parts := strings.Split(raw, ".")
	if len(parts) < 1 {
		return 0, 0, nil, false
	}
	nums := make([]int, 0, 3)
	for _, p := range parts {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		var n int
		if _, err := fmt.Sscanf(p, "%d", &n); err != nil {
			return 0, 0, nil, false
		}
		nums = append(nums, n)
	}
	if len(nums) == 0 {
		return 0, 0, nil, false
	}
	if len(nums) >= 3 {
		if v, err := compat.ParseVersion(fmt.Sprintf("%d.%d.%d", nums[0], nums[1], nums[2])); err == nil {
			return nums[0], nums[1], &v, true
		}
	}
	if len(nums) >= 2 {
		return nums[0], nums[1], nil, true
	}
	return nums[0], 0, nil, true
}

// ProbePathTypeScript 探测系统 PATH 的 tsc（拒绝 .cmd/.bat 包装器与工作区内伪工具）。
func ProbePathTypeScript(workspaceRoot string) (*compat.Candidate, string) {
	p, ok := findSystemTool("typescript")
	if !ok {
		return nil, ""
	}
	if isWrapperScript(p) {
		return nil, "system PATH tsc 为脚本包装器，拒绝执行: " + p
	}
	real, err := resolveToolPath(p)
	if err != nil {
		return nil, "system PATH tsc 路径无法解析: " + err.Error()
	}
	real, _ = filepath.Abs(real)
	if workspaceRoot != "" && pathInside(workspaceRoot, real) {
		return nil, "system PATH tsc 位于项目根内，未列为批准工具: " + p
	}
	raw, err := probeToolVersion(real, "--version")
	if err != nil {
		return nil, "system PATH tsc 工具输出损坏: " + err.Error()
	}
	ver, verr := compat.ExtractVersion(raw)
	if verr != nil {
		return nil, "system PATH tsc 工具输出损坏: " + verr.Error()
	}
	d, _ := fileDigestHex(real)
	c := compat.Candidate{
		Tool: "typescript", Source: "system PATH", Priority: 4, Path: real, Digest: d,
		Raw: raw, Version: ver, Verified: true, Approved: true,
	}
	return &c, ""
}

// resolveToolPath 解析 PATH 工具的真实路径。
// Go 1.23 起 Windows 把目录联接报告为 ModeIrregular，filepath.EvalSymlinks 无法
// 穿越联接（如 setup-go 的 hostedtoolcache 联接），会返回路径不存在；此时退回
// 绝对路径，执行与摘要仍由系统正常解析联接。
func resolveToolPath(p string) (string, error) {
	real, err := filepath.EvalSymlinks(p)
	if err == nil {
		return real, nil
	}
	if runtime.GOOS == "windows" {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			return abs, nil
		}
	}
	return "", err
}

func isWrapperScript(p string) bool {
	lower := strings.ToLower(p)
	for _, ext := range archiveSuffix {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func mustDigest(p string) string {
	d, _ := fileDigestHex(p)
	return d
}

// pathInside 判断目标是否位于根目录内（大小写按平台语义）。
func pathInside(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if samePathFold(root, target) {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func samePathFold(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func relSlash(base, target string) string {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	return filepath.ToSlash(rel)
}

// isJSEntry 识别无 .js 扩展名的 node 脚本入口（如 TypeScript 的 bin/tsc），拒绝 shell 包装器。
func isJSEntry(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if len(data) > 512*1024 {
		return false
	}
	head := string(data)
	if len(head) > 256 {
		head = head[:256]
	}
	trimmed := strings.TrimSpace(head)
	if strings.HasPrefix(trimmed, "#!") {
		firstLine := trimmed
		if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
			firstLine = firstLine[:idx]
		}
		lower := strings.ToLower(firstLine)
		if strings.Contains(lower, "node") && !strings.Contains(lower, " sh") && !strings.Contains(lower, "/sh") {
			return true
		}
		return false
	}
	// 无 shebang 时仅接受明显的 CommonJS/JS 语法文件，避免把 shell/bat 当脚本执行。
	for _, prefix := range []string{"\"use strict\"", "'use strict'", "require(", "const ", "var ", "let ", "function ", "//", "/*"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}
