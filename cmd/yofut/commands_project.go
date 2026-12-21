// 本文件实现项目生命周期命令：init、doctor、verify 与 lock --update。
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/runner"
)

// checkEntry 表示 doctor 或 verify 的单项检查结果。
type checkEntry struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// buildExpectedLock 按当前内嵌规则、配置与工具计算期望锁，不修改任何文件。
//
// 参数：
//   - cat：已加载规则目录
//   - cfg：项目配置
//   - raw：配置文件原始内容
//   - sel：解析后的规则选择
//
// 返回：期望锁与探测到的 Go 工具；需要 Go 工具但不可用时返回错误。
func buildExpectedLock(cat *catalog.Catalog, raw []byte, sel *catalog.Selection) (*config.Lock, *runner.GoTool, error) {
	rulesDigest, err := config.DigestFS(standards.Assets, "rules")
	if err != nil {
		return nil, nil, err
	}
	presetsDigest, err := config.DigestFS(standards.Assets, "presets")
	if err != nil {
		return nil, nil, err
	}
	configDigest := config.DigestFile(config.ConfigFileName, raw)

	needGo := false
	for _, sr := range sel.Rules {
		if sr.Rule.Status == "implemented" && sr.Rule.Engine == "go.types" {
			needGo = true
			break
		}
	}
	var goTool *runner.GoTool
	tools := []config.ToolLock{}
	platformTools := map[string]string{}
	if needGo {
		goTool, err = runner.ProbeGo()
		if err != nil {
			return nil, nil, fmt.Errorf("所选规则需要 Go 工具链，但探测失败: %w", err)
		}
		tools = append(tools, config.ToolLock{Name: "go", Version: goTool.Version})
		platformTools["go"] = goTool.Digest
	}
	platforms := map[string]config.PlatformLock{
		config.PlatformKey(): {Tools: platformTools},
	}
	lock := config.NewLock(toolVersion, catalog.RulesVersion, rulesDigest, presetsDigest, configDigest, tools, platforms)
	return lock, goTool, nil
}

// cmdInit 在指定工作根生成 starter 配置与锁，拒绝覆盖不同内容。
func cmdInit(opt *cliOptions, stdout, stderr io.Writer) int {
	if opt.preset == "" {
		return writeCommandError(opt.format, stdout, stderr, "init 必须显式指定 --preset <预设名>", 2)
	}
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, "加载内嵌规则目录失败: "+err.Error(), 2)
	}
	sel, err := cat.Resolve([]string{opt.preset}, nil)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	projectName := filepath.Base(opt.root)
	if projectName == "" || projectName == "." || projectName == string(filepath.Separator) {
		projectName = "project"
	}
	desiredConfig := []byte(config.RenderInitialConfig(projectName, opt.preset))
	var lock *config.Lock
	var lockErr error
	if hasImplementedGo(sel) {
		lock, _, lockErr = buildExpectedLock(cat, desiredConfig, sel)
	} else {
		lock, lockErr = buildExpectedLockNoTool(cat, desiredConfig)
	}
	if lockErr != nil {
		return writeCommandError(opt.format, stdout, stderr, lockErr.Error(), 2)
	}
	lockBytes, err := lock.Marshal()
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}

	cfgPath := filepath.Join(opt.root, config.ConfigFileName)
	lockPath := filepath.Join(opt.root, config.LockFileName)
	existingCfg, cfgErr := os.ReadFile(cfgPath)
	cfgExists := cfgErr == nil
	if cfgErr != nil && !os.IsNotExist(cfgErr) {
		return writeCommandError(opt.format, stdout, stderr, "读取现有配置失败: "+cfgErr.Error(), 2)
	}
	existingLock, lockReadErr := os.ReadFile(lockPath)
	lockExists := lockReadErr == nil
	if lockReadErr != nil && !os.IsNotExist(lockReadErr) {
		return writeCommandError(opt.format, stdout, stderr, "读取现有锁文件失败: "+lockReadErr.Error(), 2)
	}
	if lockExists && !cfgExists {
		return writeCommandError(opt.format, stdout, stderr, "已存在 "+config.LockFileName+" 但缺少 "+config.ConfigFileName+"，拒绝初始化", 2)
	}
	if cfgExists && !bytes.Equal(existingCfg, desiredConfig) {
		return writeCommandError(opt.format, stdout, stderr, "已存在内容不同的 "+config.ConfigFileName+"，拒绝覆盖", 2)
	}
	if lockExists && !bytes.Equal(existingLock, lockBytes) {
		return writeCommandError(opt.format, stdout, stderr, "已存在内容不同的 "+config.LockFileName+"，拒绝覆盖；如需更新请显式运行 yofut lock --update", 2)
	}
	wrote := false
	if !cfgExists {
		if err := os.WriteFile(cfgPath, desiredConfig, 0o644); err != nil {
			return writeCommandError(opt.format, stdout, stderr, "写入配置失败: "+err.Error(), 2)
		}
		wrote = true
	}
	if !lockExists {
		if err := os.WriteFile(lockPath, lockBytes, 0o644); err != nil {
			return writeCommandError(opt.format, stdout, stderr, "写入锁文件失败: "+err.Error(), 2)
		}
		wrote = true
	}
	if opt.format == "json" {
		obj := struct {
			Schema  int    `json:"schema"`
			Preset  string `json:"preset"`
			Wrote   bool   `json:"wrote"`
			Config  string `json:"config"`
			Lock    string `json:"lock"`
			Message string `json:"message"`
		}{Schema: 1, Preset: opt.preset, Wrote: wrote, Config: config.ConfigFileName, Lock: config.LockFileName}
		if wrote {
			obj.Message = "初始化完成"
		} else {
			obj.Message = "配置与锁文件已存在且内容一致"
		}
		return writeJSON(stdout, stderr, obj)
	}
	if wrote {
		fmt.Fprintf(stdout, "初始化完成：写入 %s 与 %s（预设 %s）\n", config.ConfigFileName, config.LockFileName, opt.preset)
	} else {
		fmt.Fprintf(stdout, "初始化完成：%s 与 %s 已存在且内容一致（预设 %s）\n", config.ConfigFileName, config.LockFileName, opt.preset)
	}
	return 0
}

// hasImplementedGo 判断选择中是否包含需要 Go 工具链的已实现规则。
func hasImplementedGo(sel *catalog.Selection) bool {
	for _, sr := range sel.Rules {
		if sr.Rule.Status == "implemented" && sr.Rule.Engine == "go.types" {
			return true
		}
	}
	return false
}

// buildExpectedLockNoTool 为不含 Go 引擎的选择计算锁，不探测外部工具。
func buildExpectedLockNoTool(cat *catalog.Catalog, raw []byte) (*config.Lock, error) {
	rulesDigest, err := config.DigestFS(standards.Assets, "rules")
	if err != nil {
		return nil, err
	}
	presetsDigest, err := config.DigestFS(standards.Assets, "presets")
	if err != nil {
		return nil, err
	}
	configDigest := config.DigestFile(config.ConfigFileName, raw)
	platforms := map[string]config.PlatformLock{
		config.PlatformKey(): {Tools: map[string]string{}},
	}
	return config.NewLock(toolVersion, catalog.RulesVersion, rulesDigest, presetsDigest, configDigest,
		[]config.ToolLock{}, platforms), nil
}

// outputCheckEntries 渲染 doctor/verify 的检查项。
func outputCheckEntries(opt *cliOptions, checks []checkEntry, stdout, stderr io.Writer) int {
	ok := true
	for _, c := range checks {
		if !c.OK {
			ok = false
		}
	}
	code := 0
	if !ok {
		code = 2
	}
	if opt.format == "json" {
		obj := struct {
			Schema int          `json:"schema"`
			OK     bool         `json:"ok"`
			Checks []checkEntry `json:"checks"`
		}{Schema: 1, OK: ok, Checks: checks}
		if out := writeJSON(stdout, stderr, obj); out != 0 {
			return out
		}
		return code
	}
	for _, c := range checks {
		status := "OK"
		if !c.OK {
			status = "FAIL"
		}
		fmt.Fprintf(stdout, "[%s] %s: %s\n", status, c.Name, c.Detail)
	}
	return code
}

// cmdDoctor 检查工具可用性、版本、文件覆盖和目标环境，不自动下载。
func cmdDoctor(opt *cliOptions, stdout, stderr io.Writer) int {
	checks := []checkEntry{}
	checks = append(checks, checkEntry{
		Name:   "目标环境",
		OK:     true,
		Detail: runtime.GOOS + "/" + runtime.GOARCH,
	})
	cat, catErr := catalog.Load(standards.Assets)
	if catErr != nil {
		checks = append(checks, checkEntry{Name: "规则目录", OK: false, Detail: catErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	cfg, _, cfgErr := config.Load(opt.root)
	var sel *catalog.Selection
	if cfgErr != nil {
		checks = append(checks, checkEntry{Name: "项目配置", OK: false, Detail: cfgErr.Error()})
	} else {
		sel, cfgErr = cat.Resolve(cfg.Extends, cfg.Rules)
		if cfgErr != nil {
			checks = append(checks, checkEntry{Name: "项目配置", OK: false, Detail: cfgErr.Error()})
		} else {
			checks = append(checks, checkEntry{Name: "项目配置", OK: true, Detail: "预设: " + strings.Join(cfg.Extends, ", ")})
		}
	}
	tool, toolErr := runner.ProbeGo()
	if toolErr != nil {
		checks = append(checks, checkEntry{Name: "Go 工具", OK: false, Detail: toolErr.Error()})
	} else {
		checks = append(checks, checkEntry{Name: "Go 工具", OK: true, Detail: tool.Version})
	}
	if cfgErr == nil && cfg != nil && catErr == nil {
		files, matchErr := config.MatchFiles(opt.root, cfg.Project.Include, cfg.Project.Exclude)
		if matchErr != nil {
			checks = append(checks, checkEntry{Name: "文件覆盖", OK: false, Detail: matchErr.Error()})
		} else {
			goProd := 0
			for _, f := range files {
				if strings.HasSuffix(strings.ToLower(f.Rel), ".go") && !strings.HasSuffix(strings.ToLower(f.Rel), "_test.go") {
					goProd++
				}
			}
			if len(files) == 0 {
				checks = append(checks, checkEntry{Name: "文件覆盖", OK: false, Detail: "无匹配文件"})
			} else {
				checks = append(checks, checkEntry{Name: "文件覆盖", OK: true, Detail: fmt.Sprintf("匹配文件 %d 个，其中生产 Go 文件 %d 个", len(files), goProd)})
			}
		}
	}
	_ = sel
	return outputCheckEntries(opt, checks, stdout, stderr)
}

// cmdVerify 校验配置、锁、预设、例外、基线与适配器可用性，不执行规则。
func cmdVerify(opt *cliOptions, stdout, stderr io.Writer) int {
	checks := []checkEntry{}
	cat, catErr := catalog.Load(standards.Assets)
	if catErr != nil {
		checks = append(checks, checkEntry{Name: "规则与预设目录", OK: false, Detail: catErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	checks = append(checks, checkEntry{Name: "规则与预设目录", OK: true, Detail: fmt.Sprintf("规则 %d 条，预设 %d 个", len(cat.Rules), len(cat.Presets))})

	cfg, raw, cfgErr := config.Load(opt.root)
	var sel *catalog.Selection
	if cfgErr != nil {
		checks = append(checks, checkEntry{Name: "项目配置", OK: false, Detail: cfgErr.Error()})
	} else {
		sel, cfgErr = cat.Resolve(cfg.Extends, cfg.Rules)
		if cfgErr != nil {
			checks = append(checks, checkEntry{Name: "项目配置与预设", OK: false, Detail: cfgErr.Error()})
		} else {
			checks = append(checks, checkEntry{Name: "项目配置与预设", OK: true, Detail: fmt.Sprintf("规则 %d 条，预设: %s", len(sel.Rules), strings.Join(cfg.Extends, ", "))})
		}
	}

	if _, excErr := config.LoadExceptions(opt.root); excErr != nil {
		checks = append(checks, checkEntry{Name: "例外文件", OK: false, Detail: excErr.Error()})
	} else {
		checks = append(checks, checkEntry{Name: "例外文件", OK: true, Detail: "有效（或未配置）"})
	}
	if _, baseErr := config.LoadBaseline(opt.root); baseErr != nil {
		checks = append(checks, checkEntry{Name: "基线文件", OK: false, Detail: baseErr.Error()})
	} else {
		checks = append(checks, checkEntry{Name: "基线文件", OK: true, Detail: "有效（或未配置）"})
	}

	var tool *runner.GoTool
	var toolErr error
	if sel != nil && hasImplementedGo(sel) {
		tool, toolErr = runner.ProbeGo()
		if toolErr != nil {
			checks = append(checks, checkEntry{Name: "工具适配器", OK: false, Detail: toolErr.Error()})
		} else {
			checks = append(checks, checkEntry{Name: "工具适配器", OK: true, Detail: "go: " + tool.Version})
		}
	} else {
		checks = append(checks, checkEntry{Name: "工具适配器", OK: true, Detail: "所选规则暂无已实现引擎"})
	}

	if cfgErr != nil || sel == nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: "配置解析失败，无法核对锁文件"})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	if hasImplementedGo(sel) && tool == nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: "工具不可用，无法核对锁文件工具摘要"})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	lock, rawLock, lockErr := config.ReadLock(opt.root)
	if lockErr != nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: lockErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	expected, _, expErr := buildExpectedLock(cat, raw, sel)
	if expErr != nil {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: expErr.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	diffs := config.CompareLock(lock, expected)
	if len(diffs) > 0 {
		checks = append(checks, checkEntry{Name: "锁文件", OK: false, Detail: "检测到漂移: " + strings.Join(diffs, "；")})
	} else {
		checks = append(checks, checkEntry{Name: "锁文件", OK: true, Detail: "摘要一致（" + config.LockFileDigest(rawLock) + "）"})
	}
	return outputCheckEntries(opt, checks, stdout, stderr)
}

// cmdLock 处理 lock --update，显式打印差异并更新锁文件。
func cmdLock(opt *cliOptions, args []string, stdout, stderr io.Writer) int {
	if !opt.update || len(args) != 0 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut lock --update", 2)
	}
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, "加载内嵌规则目录失败: "+err.Error(), 2)
	}
	cfg, raw, err := config.Load(opt.root)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	sel, err := cat.Resolve(cfg.Extends, cfg.Rules)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	expected, _, err := buildExpectedLock(cat, raw, sel)
	if err != nil {
		if !hasImplementedGo(sel) {
			expected, err = buildExpectedLockNoTool(cat, raw)
		}
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
	}
	newBytes, err := expected.Marshal()
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	lockPath := filepath.Join(opt.root, config.LockFileName)
	oldBytes, readErr := os.ReadFile(lockPath)
	var diffs []string
	if readErr != nil {
		if !os.IsNotExist(readErr) {
			return writeCommandError(opt.format, stdout, stderr, "读取现有锁文件失败: "+readErr.Error(), 2)
		}
		diffs = []string{"原锁文件不存在，已生成新锁文件"}
	} else if bytes.Equal(oldBytes, newBytes) {
		if opt.format == "json" {
			obj := struct {
				Schema  int      `json:"schema"`
				Updated bool     `json:"updated"`
				Diff    []string `json:"diff"`
			}{Schema: 1, Updated: false, Diff: []string{}}
			return writeJSON(stdout, stderr, obj)
		}
		fmt.Fprintln(stdout, "锁文件已是最新，无差异")
		return 0
	} else {
		oldLock, oldErr := config.UnmarshalLock(oldBytes)
		if oldErr != nil {
			diffs = []string{"原锁文件无法解析: " + oldErr.Error()}
		} else {
			diffs = config.CompareLock(oldLock, expected)
			if len(diffs) == 0 {
				diffs = []string{"锁文件文本格式或顺序变化"}
			}
		}
	}
	if err := os.WriteFile(lockPath, newBytes, 0o644); err != nil {
		return writeCommandError(opt.format, stdout, stderr, "写入锁文件失败: "+err.Error(), 2)
	}
	if opt.format == "json" {
		obj := struct {
			Schema  int      `json:"schema"`
			Updated bool     `json:"updated"`
			Diff    []string `json:"diff"`
		}{Schema: 1, Updated: true, Diff: diffs}
		return writeJSON(stdout, stderr, obj)
	}
	fmt.Fprintf(stdout, "已更新 %s，差异如下：\n", config.LockFileName)
	for _, d := range diffs {
		fmt.Fprintf(stdout, "  - %s\n", d)
	}
	return 0
}
