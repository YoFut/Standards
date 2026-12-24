// 本文件解析编译数据库与 PlatformIO 目标信息，校验危险参数并按目标选择编译器。
package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/YoFut/Standards/internal/trust"
)

// cCompilePlan 表示一个翻译单元的安全编译计划。
type cCompilePlan struct {
	CompilerPath string
	Args         []string
	Tool         string
	SkipReason   string
}

// compileDBEntry 表示 compile_commands.json 的单个条目。
type compileDBEntry struct {
	Directory string   `json:"directory"`
	File      string   `json:"file"`
	Arguments []string `json:"arguments"`
	Command   string   `json:"command"`
	Output    string   `json:"output"`
}

// buildCCompilePlan 按编译数据库、PlatformIO 目标或宿主默认生成安全编译计划。
func buildCCompilePlan(root, rel, gccPath, workspaceRoot string, pio *PIOInfo) (cCompilePlan, error) {
	dbPath := filepath.Join(root, "compile_commands.json")
	if data, err := os.ReadFile(dbPath); err == nil {
		var entries []compileDBEntry
		if jerr := json.Unmarshal(data, &entries); jerr != nil {
			return cCompilePlan{}, fmt.Errorf("compile_commands.json 解析失败: %v", jerr)
		}
		for _, entry := range entries {
			if entry.Directory != "" {
				dir := entry.Directory
				if !filepath.IsAbs(dir) {
					dir = filepath.Join(root, dir)
				}
				rootAbs, _ := filepath.Abs(root)
				if !withinRootAbs(rootAbs, dir) {
					return cCompilePlan{}, fmt.Errorf("编译数据库 directory 越出批准根: %q", entry.Directory)
				}
			}
			entryFile := entry.File
			if !filepath.IsAbs(entryFile) {
				base := entry.Directory
				if base == "" {
					base = root
				}
				if !filepath.IsAbs(base) {
					base = filepath.Join(root, base)
				}
				entryFile = filepath.Join(base, entryFile)
			}
			entryAbs, err := filepath.Abs(entryFile)
			if err != nil {
				continue
			}
			wantAbs, _ := filepath.Abs(filepath.Join(root, filepath.FromSlash(rel)))
			if filepath.Clean(entryAbs) != filepath.Clean(wantAbs) {
				continue
			}
			return planFromCompileDB(root, workspaceRoot, entry)
		}
	}

	if pio == nil {
		if pioData, err := os.ReadFile(filepath.Join(root, "platformio.ini")); err == nil && strings.TrimSpace(string(pioData)) != "" {
			if parsed, perr := ParsePlatformIO(root); perr == nil {
				pio = parsed
			}
		}
	}
	if pio != nil && pio.Primary != nil {
		env := selectPIOEnvForFile(rel, pio)
		compiler := gccPath
		ext := strings.ToLower(filepath.Ext(rel))
		if ext == ".cc" || ext == ".cpp" || ext == ".cxx" {
			compiler = siblingCompiler(gccPath, "g++")
		}
		return planFromPlatformIOEnv(root, pio, env, compiler)
	}

	ext := strings.ToLower(filepath.Ext(rel))
	compiler := gccPath
	if ext == ".cc" || ext == ".cpp" || ext == ".cxx" {
		compiler = siblingCompiler(gccPath, "g++")
	}
	if compiler == "" {
		compiler = "gcc"
		if ext == ".cc" || ext == ".cpp" || ext == ".cxx" {
			compiler = "g++"
		}
	}
	if _, err := os.Stat(compiler); err != nil && !filepath.IsAbs(compiler) {
		// 继续交给 exec 查找相对命令名。
	}
	args := []string{"-fsyntax-only", "-Wvla", "-Walloca", "-Wformat=2", "-Wformat-security", "-Wreturn-type", "-Wreturn-local-addr",
		"-Wconversion", "-Wsign-conversion", "-Wdouble-promotion"}
	return cCompilePlan{CompilerPath: compiler, Args: args, Tool: "gcc"}, nil
}

// siblingCompiler 在同一工具目录推导 g++，缺失时回退 PATH 查找。
func siblingCompiler(gccPath, name string) string {
	dir := filepath.Dir(gccPath)
	base := filepath.Base(gccPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if strings.HasPrefix(strings.ToLower(stem), "gcc") {
		cand := filepath.Join(dir, "g"+strings.TrimPrefix(stem, "g")+ext)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if strings.HasSuffix(strings.ToLower(stem), "gcc") {
		prefix := stem[:len(stem)-3]
		cand := filepath.Join(dir, prefix+"g++"+ext)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if filepath.Base(name) == "g++" && strings.HasSuffix(strings.ToLower(stem), "-gcc") {
		cand := filepath.Join(dir, stem[:len(stem)-4]+"-g++"+ext)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

// planFromPlatformIO 解析 PlatformIO 环境并返回受限目标工具提示，不执行平台脚本。
func planFromPlatformIO(content string) cCompilePlan {
	platform := ""
	board := ""
	for _, line := range strings.Split(content, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "platform") && strings.Contains(trim, "=") {
			platform = strings.TrimSpace(strings.SplitN(trim, "=", 2)[1])
		}
		if strings.HasPrefix(trim, "board") && strings.Contains(trim, "=") {
			board = strings.TrimSpace(strings.SplitN(trim, "=", 2)[1])
		}
	}
	tool := "xtensa-esp32-elf-gcc"
	lower := strings.ToLower(platform + " " + board)
	switch {
	case strings.Contains(lower, "esp32s3") || strings.Contains(lower, "esp32-s3"):
		tool = "xtensa-esp32s3-elf-gcc"
	case strings.Contains(lower, "riscv") || strings.Contains(lower, "esp32c"):
		tool = "riscv32-esp-elf-gcc"
	}
	if p, err := exec.LookPath(tool); err == nil {
		return cCompilePlan{
			CompilerPath: p,
			Args:         []string{"-fsyntax-only", "-Wvla", "-Walloca", "-Wformat=2", "-Wformat-security", "-Wreturn-type", "-Wreturn-local-addr"},
			Tool:         tool,
		}
	}
	return cCompilePlan{
		Tool:       tool,
		SkipReason: fmt.Sprintf("PlatformIO 目标需要 %s，本机未安装；不以上述宿主 GCC 冒充交叉编译器", tool),
	}
}

var dangerousArgPrefixes = []string{
	"@", "-fplugin", "-specs=", "-B", "-wrapper", "-o", "--output", "-MF", "-MT", "-MQ", "-MD", "-MMD",
	"-save-temps", "-fdump", "-fprofile", "-ftest-coverage", "-coverage", "-E", "-S", "-c",
}

// validateCompileArgs 拒绝响应文件、插件、输出重定向、越界包含与未知输出参数。
func validateCompileArgs(root string, args []string) error {
	rootAbs, _ := filepath.Abs(root)
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, bad := range dangerousArgPrefixes {
			if strings.HasPrefix(a, bad) {
				// -c 等编译输入参数可安全忽略；这里仅对真正危险参数报错。
				if bad == "-c" || bad == "-E" || bad == "-S" {
					if a == bad {
						continue
					}
				}
				if bad == "-o" && (a == "-o" || strings.HasPrefix(a, "-o")) {
					return fmt.Errorf("编译数据库包含被拒绝的输出参数 %q", a)
				}
				if bad == "-MF" || bad == "-MT" || bad == "-MQ" || bad == "-MD" || bad == "-MMD" || bad == "-c" {
					if a == bad || strings.HasPrefix(a, bad+"=") {
						return fmt.Errorf("编译数据库包含被拒绝的写入/输出参数 %q", a)
					}
					continue
				}
				if strings.HasPrefix(a, "@") || strings.HasPrefix(a, "-fplugin") || strings.HasPrefix(a, "-specs=") ||
					a == "-B" || strings.HasPrefix(a, "-B") || strings.HasPrefix(a, "-wrapper") ||
					strings.HasPrefix(a, "-save-temps") || strings.HasPrefix(a, "-fdump") || strings.HasPrefix(a, "-fprofile") ||
					strings.Contains(a, "coverage") {
					return fmt.Errorf("编译数据库包含危险参数 %q", a)
				}
			}
		}
		checkPath := func(val string) error {
			if val == "" {
				return nil
			}
			p := val
			if !filepath.IsAbs(p) {
				p = filepath.Join(rootAbs, p)
			}
			if !withinRootAbs(rootAbs, p) {
				return fmt.Errorf("包含路径越出批准根: %q", val)
			}
			return nil
		}
		if a == "-I" || a == "-isystem" || a == "-include" || a == "-imacros" {
			if i+1 >= len(args) {
				return fmt.Errorf("编译参数 %s 缺少值", a)
			}
			if err := checkPath(args[i+1]); err != nil {
				return err
			}
			i++
			continue
		}
		if strings.HasPrefix(a, "-I") && len(a) > 2 {
			if err := checkPath(a[2:]); err != nil {
				return err
			}
		}
		if strings.HasPrefix(a, "-isystem") && len(a) > len("-isystem") {
			val := strings.TrimPrefix(a, "-isystem")
			val = strings.TrimPrefix(val, "=")
			if err := checkPath(val); err != nil {
				return err
			}
		}
	}
	return nil
}

func withinRootAbs(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	// Windows 临时目录可能以 8.3 短路径出现；对不存在的目标也要沿最近存在祖先解析，
	// 否则 root 被展开为长路径而 target 仍是短路径，Rel 会误判越界。
	if resolved, ok := evalPathWithExistingAncestor(root); ok {
		root = resolved
	}
	if resolved, ok := evalPathWithExistingAncestor(target); ok {
		target = resolved
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// evalPathWithExistingAncestor 解析路径中已存在的最近祖先，再拼回尚未创建的后缀。
func evalPathWithExistingAncestor(path string) (string, bool) {
	path = filepath.Clean(path)
	var suffix []string
	current := path
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", false
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

// planFromPlatformIOEnv 使用解析后的 PlatformIO 环境生成带框架头文件与目标参数的编译计划。
func planFromPlatformIOEnv(root string, pio *PIOInfo, env *PIOEnv, gccPath string) (cCompilePlan, error) {
	ctx := BuildPIOCompileContext(root, pio, env)
	for _, rej := range ctx.RejectedFlags {
		if strings.HasPrefix(rej, "拒绝危险") {
			return cCompilePlan{}, fmt.Errorf("PlatformIO 编译参数无效: %s", rej)
		}
	}
	tool := "gcc"
	if env.ToolchainPrefix != "" {
		tool = env.ToolchainPrefix + "-gcc"
	}
	if ctx.MissingFramework != "" {
		return cCompilePlan{Tool: tool, SkipReason: fmt.Sprintf("PlatformIO 框架头文件缺失（%s）；不执行会产生大量误报的裸编译", ctx.MissingFramework)}, nil
	}
	if gccPath == "" {
		return cCompilePlan{Tool: tool, SkipReason: "缺少目标编译器 " + tool}, nil
	}
	if strings.Contains(strings.ToLower(filepath.Base(gccPath)), "g++") {
		tool = strings.TrimSuffix(tool, "gcc") + "g++"
	}
	args := []string{"-fsyntax-only", "-Wvla", "-Walloca", "-Wformat=2", "-Wformat-security", "-Wreturn-type", "-Wreturn-local-addr",
		"-Wconversion", "-Wsign-conversion", "-Wdouble-promotion"}
	args = append(args, ctx.Args...)
	return cCompilePlan{CompilerPath: gccPath, Args: args, Tool: tool}, nil
}

// planFromCompileDB 按 arguments 数组构造安全计划，禁止 shell 拼接与 command 原样执行。
func planFromCompileDB(root, workspaceRoot string, entry compileDBEntry) (cCompilePlan, error) {
	if entry.Directory != "" {
		dir := entry.Directory
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		rootAbs, _ := filepath.Abs(root)
		if !withinRootAbs(rootAbs, dir) {
			return cCompilePlan{}, fmt.Errorf("编译数据库 directory 越出批准根: %q", entry.Directory)
		}
	}
	if len(entry.Arguments) == 0 {
		if entry.Command != "" {
			return cCompilePlan{}, fmt.Errorf("编译数据库条目仅含 command 字符串，拒绝 shell 解析；请提供 arguments 数组")
		}
		return cCompilePlan{}, fmt.Errorf("编译数据库条目缺少 arguments")
	}
	raw := append([]string{}, entry.Arguments...)
	compilerName := ""
	if len(raw) > 0 {
		compilerName = raw[0]
		raw = raw[1:]
	}
	// 拒绝来自项目目录的伪编译器与危险参数。
	base := strings.ToLower(filepath.Base(compilerName))
	crossTool := ""
	if strings.Contains(base, "xtensa") || strings.Contains(base, "riscv") || strings.Contains(base, "arm-none-eabi") || strings.Contains(base, "clang") {
		crossTool = filepath.Base(compilerName)
	}
	filtered := make([]string, 0, len(raw))
	skipNext := false
	for i, a := range raw {
		if skipNext {
			skipNext = false
			continue
		}
		// 源文件自身参数不传入（由调用方追加）。
		if strings.HasSuffix(strings.ToLower(a), ".c") || strings.HasSuffix(strings.ToLower(a), ".cc") ||
			strings.HasSuffix(strings.ToLower(a), ".cpp") || strings.HasSuffix(strings.ToLower(a), ".cxx") {
			continue
		}
		if a == "-c" || a == "-o" {
			if a == "-o" {
				if i+1 < len(raw) {
					skipNext = true
				}
				return cCompilePlan{}, fmt.Errorf("编译数据库包含被拒绝的输出参数 %q", a)
			}
			continue
		}
		filtered = append(filtered, a)
	}
	if err := validateCompileArgs(root, append([]string{compilerName}, filtered...)); err != nil {
		return cCompilePlan{}, err
	}
	compilerPath := ""
	toolName := "gcc"
	if crossTool != "" {
		// 交叉工具必须通过真实路径与摘要审批；未批准路径不得执行。
		var candidate string
		if filepath.IsAbs(compilerName) || strings.ContainsAny(compilerName, `/\`) {
			p := compilerName
			if !filepath.IsAbs(p) {
				p = filepath.Join(root, filepath.FromSlash(p))
			}
			candidate = p
		} else {
			p, err := exec.LookPath(compilerName)
			if err != nil {
				return cCompilePlan{Tool: crossTool, SkipReason: fmt.Sprintf("编译数据库需要目标工具 %s，本机未安装；不以上述宿主 GCC 冒充交叉编译器", crossTool)}, nil
			}
			candidate = p
		}
		real, rerr := filepath.EvalSymlinks(candidate)
		if rerr != nil {
			return cCompilePlan{Tool: crossTool, SkipReason: "编译数据库编译器路径无法解析: " + candidate}, nil
		}
		real, _ = filepath.Abs(real)
		digest, derr := fileDigestHex(real)
		if derr != nil {
			return cCompilePlan{Tool: crossTool, SkipReason: "读取编译数据库编译器摘要失败"}, nil
		}
		if !trust.IsApprovedTool(workspaceRoot, "gcc", real, digest) {
			return cCompilePlan{Tool: crossTool, SkipReason: "编译数据库交叉编译器尚未批准: " + real}, nil
		}
		compilerPath = real
		toolName = crossTool
	} else {
		if filepath.IsAbs(compilerName) || strings.ContainsAny(compilerName, `/\\`) {
			abs, _ := filepath.Abs(compilerName)
			rootAbs, _ := filepath.Abs(root)
			if !withinRootAbs(rootAbs, abs) {
				return cCompilePlan{}, fmt.Errorf("编译数据库编译器路径越出批准根: %q", compilerName)
			}
			// 项目内自带伪工具不得执行。
			return cCompilePlan{}, fmt.Errorf("编译数据库引用项目内工具 %q，拒绝执行", compilerName)
		}
		if strings.HasPrefix(base, "g++") || strings.HasPrefix(base, "gcc") {
			if strings.HasPrefix(base, "g++") {
				compilerPath = siblingCompiler(filepath.Join(filepath.Dir(mustLookPath("gcc")), "gcc"), "g++")
			} else {
				compilerPath = mustLookPath("gcc")
			}
			if compilerPath == "" {
				return cCompilePlan{Tool: "gcc", SkipReason: "本机未找到 gcc 工具"}, nil
			}
		} else {
			// 其他未知编译器不自动替换为宿主 GCC。
			return cCompilePlan{Tool: filepath.Base(compilerName), SkipReason: fmt.Sprintf("编译数据库指定工具 %s 不在批准列表", filepath.Base(compilerName))}, nil
		}
	}
	args := []string{"-fsyntax-only", "-Wvla", "-Walloca", "-Wformat=2", "-Wformat-security", "-Wreturn-type", "-Wreturn-local-addr",
		"-Wconversion", "-Wsign-conversion", "-Wdouble-promotion"}
	args = append(args, filtered...)
	return cCompilePlan{CompilerPath: compilerPath, Args: args, Tool: toolName}, nil
}

func mustLookPath(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

var cNarrowPattern = regexp.MustCompile(`\b(char|short|int8_t|uint8_t)\s+[A-Za-z_][A-Za-z0-9_]*\s*=\s*[A-Za-z_][A-Za-z0-9_]*\s*;`)

// checkCNarrowingBasic 在未运行编译器时提供 C005 的基础语法级证据。
func checkCNarrowingBasic(ruleID, rel string, data []byte, add func(string, string, int, int)) {
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		if cNarrowPattern.MatchString(line) {
			add(ruleID, rel, i+1, 1)
		}
	}
}
