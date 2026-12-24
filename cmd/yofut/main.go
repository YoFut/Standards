// Package main 提供 yofut 命令行入口，负责参数解析、退出码与输出层。
//
// 文件类型：CLI 入口与参数解析
//
// 用法：
//
//	yofut [全局参数] <命令> [命令参数]
//
// 依赖方向：本包仅调用内部 catalog/config/runner/report，工具自身标准输出只在本包出现。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/console"
)

// toolVersion 表示 CLI 版本，随发布构建可覆盖。
var toolVersion = "0.6.3-dev"

// cliOptions 保存命令行全局参数与位置参数。
type cliOptions struct {
	root          string
	rootSet       bool
	format        string
	ci            bool
	frozen        bool
	release       bool
	preset        string
	update        bool
	manifest      string
	expectVersion int
	analysisMode  string
	project       string
	strategy      string
	timeoutSec    int
	colorMode     string
	progressMode  string
	widthMode     string
	groupBy       string
	maxIssues     int
	verbose       bool
	quiet         bool
	deep          bool
	showHelp      bool
	positions     []string
}

// parseArgs 解析全局参数与位置参数，允许参数出现在命令任意位置。
func parseArgs(args []string) (*cliOptions, error) {
	opt := &cliOptions{root: ".", format: "text"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			opt.showHelp = true
		case a == "--ci":
			opt.ci = true
		case a == "--frozen":
			opt.frozen = true
		case a == "--release":
			opt.release = true
		case a == "--update":
			opt.update = true
		case a == "--deep":
			opt.deep = true
		case a == "--verbose":
			opt.verbose = true
		case a == "--quiet":
			opt.quiet = true
		case a == "--no-color":
			opt.colorMode = "never"
		case a == "--no-progress":
			opt.progressMode = "none"
		case a == "--color":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --color 缺少值")
			}
			i++
			opt.colorMode = args[i]
		case strings.HasPrefix(a, "--color="):
			opt.colorMode = strings.TrimPrefix(a, "--color=")
		case a == "--width":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --width 缺少值")
			}
			i++
			opt.widthMode = args[i]
		case strings.HasPrefix(a, "--width="):
			opt.widthMode = strings.TrimPrefix(a, "--width=")
		case a == "--progress":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --progress 缺少值")
			}
			i++
			opt.progressMode = args[i]
		case strings.HasPrefix(a, "--progress="):
			opt.progressMode = strings.TrimPrefix(a, "--progress=")
		case a == "--group-by":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --group-by 缺少值")
			}
			i++
			opt.groupBy = args[i]
		case strings.HasPrefix(a, "--group-by="):
			opt.groupBy = strings.TrimPrefix(a, "--group-by=")
		case a == "--max-issues":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --max-issues 缺少值")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return nil, fmt.Errorf("参数 --max-issues 必须是非负整数")
			}
			opt.maxIssues = n
		case strings.HasPrefix(a, "--max-issues="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--max-issues="))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("参数 --max-issues 必须是非负整数")
			}
			opt.maxIssues = n
		case a == "--root":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --root 缺少值")
			}
			i++
			opt.root = args[i]
			opt.rootSet = true
		case strings.HasPrefix(a, "--root="):
			opt.root = strings.TrimPrefix(a, "--root=")
			opt.rootSet = true
		case a == "--mode":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --mode 缺少值")
			}
			i++
			opt.analysisMode = args[i]
		case strings.HasPrefix(a, "--mode="):
			opt.analysisMode = strings.TrimPrefix(a, "--mode=")
		case a == "--project":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --project 缺少值")
			}
			i++
			opt.project = args[i]
		case strings.HasPrefix(a, "--project="):
			opt.project = strings.TrimPrefix(a, "--project=")
		case a == "--strategy":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --strategy 缺少值")
			}
			i++
			opt.strategy = args[i]
		case strings.HasPrefix(a, "--strategy="):
			opt.strategy = strings.TrimPrefix(a, "--strategy=")
		case a == "--timeout":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --timeout 缺少值")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("参数 --timeout 必须是正整数秒")
			}
			opt.timeoutSec = n
		case strings.HasPrefix(a, "--timeout="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--timeout="))
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("参数 --timeout 必须是正整数秒")
			}
			opt.timeoutSec = n
		case a == "--format":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --format 缺少值")
			}
			i++
			opt.format = args[i]
		case strings.HasPrefix(a, "--format="):
			opt.format = strings.TrimPrefix(a, "--format=")
		case a == "--preset":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --preset 缺少值")
			}
			i++
			opt.preset = args[i]
		case strings.HasPrefix(a, "--preset="):
			opt.preset = strings.TrimPrefix(a, "--preset=")
		case a == "--manifest":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --manifest 缺少值")
			}
			i++
			opt.manifest = args[i]
		case strings.HasPrefix(a, "--manifest="):
			opt.manifest = strings.TrimPrefix(a, "--manifest=")
		case a == "--expect-version":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("参数 --expect-version 缺少值")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return nil, fmt.Errorf("参数 --expect-version 必须是非负整数")
			}
			opt.expectVersion = n
		case strings.HasPrefix(a, "--expect-version="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--expect-version="))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("参数 --expect-version 必须是非负整数")
			}
			opt.expectVersion = n
		case strings.HasPrefix(a, "-"):
			return nil, fmt.Errorf("未知参数 %q", a)
		default:
			opt.positions = append(opt.positions, a)
		}
	}
	if opt.format != "text" && opt.format != "json" {
		return nil, fmt.Errorf("参数 --format 仅支持 text 或 json，收到 %q", opt.format)
	}
	if opt.colorMode != "" && opt.colorMode != "auto" && opt.colorMode != "always" && opt.colorMode != "never" {
		return nil, fmt.Errorf("参数 --color 仅支持 auto、always 或 never，收到 %q", opt.colorMode)
	}
	if opt.widthMode != "" && !strings.EqualFold(opt.widthMode, "auto") {
		n, err := strconv.Atoi(opt.widthMode)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("参数 --width 仅支持 auto 或正整数，收到 %q", opt.widthMode)
		}
	}
	if opt.progressMode != "" && opt.progressMode != "auto" && opt.progressMode != "tty" && opt.progressMode != "plain" && opt.progressMode != "none" {
		return nil, fmt.Errorf("参数 --progress 仅支持 auto、tty、plain 或 none，收到 %q", opt.progressMode)
	}
	if opt.groupBy != "" && opt.groupBy != "rule" && opt.groupBy != "file" && opt.groupBy != "kind" {
		return nil, fmt.Errorf("参数 --group-by 仅支持 rule、file 或 kind，收到 %q", opt.groupBy)
	}
	abs, err := filepath.Abs(opt.root)
	if err != nil {
		return nil, fmt.Errorf("解析工作根失败: %w", err)
	}
	opt.root = filepath.Clean(abs)
	if st, err := os.Stat(opt.root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("工作根目录不存在或不是目录: %s", opt.root)
	}
	return opt, nil
}

// main 执行命令并以其退出码结束进程。
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 执行解析后的命令，返回退出码 0/1/2。
func run(args []string, stdout, stderr io.Writer) int {
	opt, err := parseArgs(args)
	if err != nil {
		return writeCommandError("text", stdout, stderr, err.Error(), 2)
	}
	if opt.showHelp || len(opt.positions) == 0 {
		usage := usageText()
		if opt.showHelp {
			pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
			fmt.Fprint(stdout, colorizeUsage(usage, pal))
			return 0
		}
		pal := console.NewPalette(console.ResolveColor(opt.colorMode, stderr))
		fmt.Fprint(stderr, colorizeUsage(usage, pal))
		return 2
	}
	commandColorMode = opt.colorMode
	cmd := opt.positions[0]
	rest := opt.positions[1:]
	switch cmd {
	case "version":
		return cmdVersion(opt, stdout, stderr)
	case "rules":
		return cmdRules(opt, stdout, stderr)
	case "explain":
		return cmdExplain(opt, rest, stdout, stderr)
	case "docs":
		return cmdDocs(opt, rest, stdout, stderr)
	case "init":
		return cmdInit(opt, stdout, stderr)
	case "doctor":
		return cmdDoctor(opt, stdout, stderr)
	case "verify":
		return cmdVerify(opt, stdout, stderr)
	case "lint":
		return cmdCheck(opt, "lint", rest, stdout, stderr)
	case "check":
		return cmdCheck(opt, "check", rest, stdout, stderr)
	case "discover":
		return cmdDiscover(opt, rest, stdout, stderr)
	case "trust":
		return cmdTrust(opt, rest, stdout, stderr)
	case "facts":
		return cmdFacts(opt, rest, stdout, stderr)
	case "evidence":
		return cmdEvidence(opt, rest, stdout, stderr)
	case "compatibility":
		return cmdCompatibility(opt, rest, stdout, stderr)
	case "lock":
		return cmdLock(opt, rest, stdout, stderr)
	case "baseline":
		return cmdBaseline(opt, rest, stdout, stderr)
	case "contract":
		return cmdContract(opt, rest, stdout, stderr)
	default:
		return writeCommandError(opt.format, stdout, stderr, fmt.Sprintf("未知命令 %q", cmd), 2)
	}
}

// usageText 返回中文命令行帮助。
func usageText() string {
	return `yofut - YoFut 主机质量检查工具

用法:
  yofut [全局参数] <命令> [命令参数]

全局参数:
  --root <目录>       指定工作根，默认当前目录；不能与 check 位置参数同时使用
  --format text|json  输出格式，默认 text
  --mode basic|auto|native  分析模式（默认 check=auto，lint=basic）
  --project <名称>    仅检查指定工程目标（仅 check/lint）
  --strategy range|exact    锁策略（仅 lock --update）
  --timeout <秒>     单目标执行超时（0 表示使用内建分阶段超时）
  --color auto|always|never  文本颜色（默认 auto，遵循 NO_COLOR/FORCE_COLOR/CI）
  --progress auto|tty|plain|none  串行进度输出（TTY 显示百分比/耗时/子阶段，无进度条；JSON 模式始终关闭）
  --group-by rule|file|kind   诊断分组方式（默认 rule）
  --width auto|N     文本排版宽度（默认 auto，读取终端宽度，回退 100）
  --max-issues <N>   最多显示的诊断条数（0 表示不截断）
  --verbose          实时逐条输出诊断并取消截断
  --quiet            仅输出错误/故障与最终摘要
  --no-color / --no-progress  等价于 --color never / --progress none
  --deep              doctor 深度探测（复用真实执行计划）
  --ci                在 static 基础上增加显式 ci 步骤；不改变 warn 级别
  --frozen            严格校验锁文件摘要（不提升阶段）
  --release           完整发布阶段与证据（仅 check；优先于 --ci；拒绝 basic/--project）
  --preset <名称>     init 使用的预设
  --update            显式更新锁文件（lock 命令）

命令:
  version             输出工具、内嵌规则版本与平台
  rules               列出最终等级、预设来源、实现状态和检查器
  explain <规则ID>    输出规则原因、修复方式、命中与通过示例
  init --preset <名>  生成 .yofut.toml 与 .yofut.lock
  doctor              检查工具可用性、版本、文件覆盖与目标环境（--deep 深度探测）
  verify              校验配置、锁、预设、例外、基线与适配器可用性
  discover            仅读取声明性元数据，输出现有/候选工程与冲突
  trust list|approve-tool|approve-collector|revoke-tool  管理本地工具与 facts 采集器信任审批
  facts verify [--rule ID]  离线验证本地 facts-v1 规则命中/通过夹具（仅自测，不进入生产）
  evidence list|status|verify  只读证据请求、状态与完整验证（--release 用于完整证据检查）
  evidence list|status|verify  只读证据请求、状态分类与完整验证（不调用采集器）
  lint                快速静态检查（默认 basic，不具发布资格）
  check [PATH]        执行所选预设全部要求（默认 auto；PATH 可为目录或单文件）
  docs generate|check 生成或只读核验规则参考页
  lock --update       显式生成锁差异并更新锁文件（可指定 --strategy）
  baseline create|prune  显式生成或收缩基线文件
  contract verify     只读校验通用契约与黄金向量
  compatibility [matrix|check]  兼容目标矩阵生成与校验

退出码: 0 成功（可含警告）；1 规则违反；2 调用、配置、锁、覆盖、工具或内部故障。
`
}

// writeCommandError 按输出格式写出命令级错误并返回给定退出码。
// commandColorMode 保存已解析的 --color 配置，供命令级错误输出复用。
var commandColorMode string

func writeCommandError(format string, stdout, stderr io.Writer, msg string, code int) int {
	if format == "json" {
		obj := struct {
			Schema   int    `json:"schema"`
			Error    string `json:"error"`
			ExitCode int    `json:"exitCode"`
		}{Schema: 1, Error: msg, ExitCode: code}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(obj)
		return code
	}
	pal := console.NewPalette(console.ResolveColor(commandColorMode, stderr))
	fmt.Fprintf(stderr, "%s %s\n", pal.Red("错误:"), msg)
	return code
}

// colorizeUsage 为帮助文本添加章节、命令与参数颜色。
func colorizeUsage(text string, pal console.Palette) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		switch {
		case i == 0 && strings.HasPrefix(trim, "yofut "):
			lines[i] = pal.Bold(pal.Cyan(line))
		case strings.HasSuffix(trim, ":") && !strings.HasPrefix(trim, "-"):
			lines[i] = pal.Bold(pal.Cyan(line))
		case strings.HasPrefix(trim, "退出码:"):
			lines[i] = pal.Dim(line)
		case strings.HasPrefix(line, "  ") && trim != "":
			// 两列布局：左侧参数/命令名加深色，右侧说明保持原文。
			body := line[2:]
			idx := strings.Index(body, "  ")
			if idx > 0 {
				name := strings.TrimSpace(body[:idx])
				rest := body[idx:]
				colored := name
				if strings.HasPrefix(name, "-") {
					colored = pal.Yellow(name)
				} else {
					colored = pal.Green(name)
				}
				lines[i] = "  " + colored + rest
			} else if strings.HasPrefix(trim, "--") {
				lines[i] = pal.Yellow(line)
			}
		}
	}
	return strings.Join(lines, "\n")
}
