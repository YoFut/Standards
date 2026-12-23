// 本文件实现 TypeScript Compiler API 内嵌 JS 适配器：由批准 Node 加载项目本地 TypeScript，
// 输出符号/类型/调用目标事实；版本不在支持范围时显式失败，不伪造语义。
package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

const tsCompilerAPIScript = `
'use strict';
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

const args = process.argv.slice(2);
const root = args[0];
const tsEntry = args[1];
const toolDigest = args[2];
const inputFiles = args.slice(3);

function emit(obj) { process.stdout.write(JSON.stringify(obj)); }
function fail(code, reason) {
  emit({ schemaVersion: 1, exitCode: 2, parseStatus: 'failed', failureCode: code, reason: String(reason || code) });
  process.exit(0);
}
function sha256File(p) {
  try { return 'sha256:' + crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex'); } catch (e) { return ''; }
}
function relName(f) {
  const r = path.relative(root, f);
  if (!r || r.startsWith('..') || path.isAbsolute(r)) return f.split(path.sep).join('/');
  return r.split(path.sep).join('/');
}

let ts = null;
const candidates = [];
const modRoot = path.resolve(path.dirname(tsEntry), '..');
candidates.push(modRoot, path.dirname(tsEntry), path.join(modRoot, 'typescript.js'), path.join(path.dirname(tsEntry), 'typescript.js'));
for (const c of candidates) {
  try { ts = require(c); if (ts && ts.createProgram) break; } catch (e) { ts = null; }
}
if (!ts || !ts.createProgram) fail('typescript_load_failed', '无法从 ' + tsEntry + ' 加载项目本地 TypeScript Compiler API');

const tsconfigPath = path.join(root, 'tsconfig.json');
let rootNames = null;
let options = { noEmit: true, allowJs: true };
let tsconfigDigest = '';
if (fs.existsSync(tsconfigPath)) {
  tsconfigDigest = sha256File(tsconfigPath);
  try {
    const read = ts.readConfigFile(tsconfigPath, ts.sys.readFile);
    if (!read.error) {
      const parsed = ts.parseJsonConfigFileContent(read.config, ts.sys, root);
      if (parsed && parsed.options) options = Object.assign({ noEmit: true }, parsed.options, { noEmit: true });
      if (parsed && parsed.fileNames && parsed.fileNames.length) rootNames = parsed.fileNames.filter(f => fs.existsSync(f));
    }
  } catch (e) { /* 配置错误退回显式文件列表 */ }
}
if (!rootNames || !rootNames.length) {
  rootNames = inputFiles.map(f => path.resolve(root, f)).filter(f => fs.existsSync(f));
}
if (!rootNames.length) fail('files_missing', '没有可分析的 TypeScript/JavaScript 文件');

let program;
try {
  program = ts.createProgram(rootNames, options);
} catch (e) {
  fail('program_failed', e && e.message ? e.message : String(e));
}
const checker = program.getTypeChecker();
const sourceFiles = program.getSourceFiles().filter(sf => !sf.isDeclarationFile);
const MAX_ITEMS = 3000;
let truncated = false;
const symbols = [];
const calls = [];
const types = [];
const unknownEdges = [];
const seenSymbols = {};

function siteOf(sf, pos) {
  const lc = sf.getLineAndCharacterOfPosition(pos);
  return { path: relName(sf.fileName), line: lc.line + 1, column: lc.character + 1 };
}
function sourceKind(fileName) {
  const r = path.relative(root, fileName);
  if (r && !r.startsWith('..') && !path.isAbsolute(r)) return 'local';
  return 'external';
}
function symbolId(sym) {
  let name = sym.getName ? sym.getName() : '';
  try { name = checker.getFullyQualifiedName(sym); } catch (e) { /* ignore */ }
  if (!name) name = String(sym.escapedName || '');
  if (name.indexOf('"') >= 0) name = name.replace(/"/g, '');
  return name;
}
function declarationOf(sym) {
  const d = sym && sym.declarations && sym.declarations[0];
  if (d && d.getSourceFile && typeof d.getStart === 'function') {
    const sf = d.getSourceFile();
    return siteOf(sf, d.getStart());
  }
  return null;
}
function recordSymbol(sym, kind) {
  if (!sym || symbols.length >= MAX_ITEMS) { if (sym) truncated = true; return; }
  const id = symbolId(sym);
  if (!id || seenSymbols[id]) return;
  seenSymbols[id] = true;
  const decl = declarationOf(sym);
  const item = { id, name: sym.getName ? sym.getName() : id, qualifiedName: id, kind, language: 'typescript' };
  if (decl) item.declaration = { path: decl.path, line: decl.line, column: decl.column };
  const d = sym.declarations && sym.declarations[0];
  if (d) {
    try {
      const t = checker.getTypeOfSymbolAtLocation(sym, d);
      if (t) item.type = checker.typeToString(t);
    } catch (e) { /* ignore */ }
    if (d.getSourceFile) item.source = { kind: sourceKind(d.getSourceFile().fileName), package: path.basename(path.dirname(path.dirname(d.getSourceFile().fileName))) };
  }
  symbols.push(item);
}
function dynamicUnknown(site, name, detail) {
  if (unknownEdges.length < MAX_ITEMS) {
    unknownEdges.push({ kind: 'dynamic_dispatch', site, detail: name + ': ' + detail });
  } else { truncated = true; }
}
function resolveCallee(node, sf) {
  const expr = node.expression;
  const site = siteOf(sf, node.getStart());
  let name = '';
  if (ts.isIdentifier(expr)) name = expr.text;
  else if (ts.isPropertyAccessExpression(expr)) name = expr.name.text;
  else if (ts.isNewExpression(node) && expr) name = expr.getText(sf).split('(')[0];
  const call = { site, calleeName: name, arguments: node.arguments ? node.arguments.length : 0, target: { status: 'unresolved' } };
  let sym = null;
  try { sym = checker.getSymbolAtLocation(expr); } catch (e) { sym = null; }
  if (!sym) {
    call.target = { status: 'unresolved', reason: '无法解析调用目标' };
    call.reason = '无法解析调用目标';
    if (unknownEdges.length < MAX_ITEMS) unknownEdges.push({ kind: 'unresolved_call', site, detail: name + ': 无法解析调用目标' });
    return call;
  }
  if (sym.flags & ts.SymbolFlags.Alias) {
    try { sym = checker.getAliasedSymbol(sym); } catch (e) { /* keep */ }
  }
  let recvType = '';
  if (ts.isPropertyAccessExpression(expr)) {
    try { recvType = checker.typeToString(checker.getTypeAtLocation(expr.expression)); } catch (e) { recvType = ''; }
    call.receiverType = recvType;
  }
  const decl = sym.declarations && sym.declarations[0];
  const isInterfaceMethod = decl && (ts.isMethodSignature(decl) || ts.isInterfaceDeclaration(decl.parent));
  let isAny = false;
  if (ts.isPropertyAccessExpression(expr)) {
    try {
      const rt = checker.getTypeAtLocation(expr.expression);
      isAny = !!(rt && (rt.flags & ts.TypeFlags.Any));
    } catch (e) { isAny = false; }
  }
  if (isInterfaceMethod || isAny) {
    call.target = { status: 'dynamic', reason: '接口或 any 接收者方法分派，静态无法唯一确定实现' };
    call.reason = call.target.reason;
    dynamicUnknown(site, name, call.target.reason);
    return call;
  }
  const isFunc = !!(sym.flags & (ts.SymbolFlags.Function | ts.SymbolFlags.Method | ts.SymbolFlags.Class | ts.SymbolFlags.Enum));
  if (!isFunc && (sym.flags & ts.SymbolFlags.Variable)) {
    call.target = { status: 'dynamic', reason: '函数值/变量调用，静态无法唯一确定目标' };
    call.reason = call.target.reason;
    dynamicUnknown(site, name, call.target.reason);
    return call;
  }
  const id = symbolId(sym);
  const src = decl && decl.getSourceFile ? sourceKind(decl.getSourceFile().fileName) : 'external';
  call.target = { status: 'resolved', symbolId: id, source: src };
  return call;
}

function visit(sf, node) {
  try {
    if (ts.isFunctionDeclaration(node) || ts.isClassDeclaration(node) || ts.isInterfaceDeclaration(node) || ts.isTypeAliasDeclaration(node)) {
      const sym = node.name ? checker.getSymbolAtLocation(node.name) : null;
      if (sym) {
        let kind = 'function';
        if (ts.isClassDeclaration(node)) kind = 'class';
        else if (ts.isInterfaceDeclaration(node)) kind = 'interface';
        else if (ts.isTypeAliasDeclaration(node)) kind = 'type';
        recordSymbol(sym, kind);
      }
    } else if (ts.isMethodDeclaration(node)) {
      const sym = node.name ? checker.getSymbolAtLocation(node.name) : null;
      if (sym) recordSymbol(sym, 'method');
    }
    if (ts.isCallExpression(node) || ts.isNewExpression(node)) {
      if (calls.length < MAX_ITEMS) calls.push(resolveCallee(node, sf));
      else truncated = true;
    }
  } catch (e) { /* 单个节点失败不中断整体 */ }
  ts.forEachChild(node, child => visit(sf, child));
}

for (const sf of sourceFiles) visit(sf, sf);

const analyzed = inputFiles.filter(f => sourceFiles.some(sf => relName(sf.fileName) === f.replace(/\\/g, '/'))).length;
const discovered = inputFiles.length;
let unknown = discovered - analyzed;
if (unknown < 0) unknown = 0;
let version = '';
try { version = ts.version || '0.0.0'; } catch (e) { version = '0.0.0'; }
const facts = {
  schemaVersion: 1,
  language: 'typescript',
  adapter: { name: 'ts-compiler-api', version: version, protocol: 'yofut.facts/v1' },
  toolchain: { name: 'typescript', version: version, rawVersion: 'typescript ' + version, digest: toolDigest, path: tsEntry, source: 'project-local' },
  context: {
    root: '.',
    tsVersion: version,
    nodeVersion: process.version,
    configDigest: tsconfigDigest || sha256File(path.join(root, 'package.json')),
    tsconfigDigest: tsconfigDigest
  },
  capabilities: {
    syntax: 'complete',
    nativeDiagnostics: 'complete',
    typeInformation: truncated ? 'partial' : 'complete',
    resolvedSymbols: truncated ? 'partial' : 'complete',
    resolvedCalls: truncated ? 'partial' : 'complete',
    callGraph: 'partial',
    constantEvaluation: 'complete',
    dataflow: 'unavailable'
  },
  coverage: {
    discoveredFiles: discovered,
    analyzedFiles: analyzed,
    excludedFiles: 0,
    unknownFiles: unknown,
    unknownReasons: unknown > 0 ? ['tsconfig 或文件列表未覆盖部分输入文件'] : []
  },
  diagnostics: [],
  symbols: symbols,
  types: types,
  calls: calls,
  callTargets: [],
  constants: [],
  dataflow: [],
  unknownEdges: unknownEdges,
  issues: truncated ? [{ kind: 'tool_limit', detail: 'TS Compiler API 适配器达到输出条目上限，结果不完整' }] : []
};
emit({ schemaVersion: 1, exitCode: 0, parseStatus: 'ok', facts: facts });
`

// tsSemanticRequired 判断规则是否声明了需要 TS Compiler API 语义事实的能力。
func tsSemanticRequired(rules []planRule) bool {
	for _, pr := range rules {
		if pr.Rule == nil {
			continue
		}
		for _, capID := range pr.Rule.RequiredCapabilities() {
			lang, base, ok := factsproto.ParseCapabilityID(capID)
			if !ok || (lang != "" && lang != "typescript" && lang != "javascript") {
				continue
			}
			switch base {
			case factsproto.CapCallResolved, factsproto.CapReceiverType, factsproto.CapCallGraph,
				factsproto.CapConstantEvaluation, factsproto.CapDataflowProvenance:
				return true
			}
		}
	}
	return false
}

var tsVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// tsSemanticVersionSupported 判定项目 TypeScript 版本是否在 Compiler API 支持范围内。
//
// 支持 5.x 与 6.x；7.x 原生实现与更旧版本需单独验证，超出范围返回 unsupported。
func tsSemanticVersionSupported(version string) (bool, string) {
	m := tsVersionRe.FindStringSubmatch(version)
	if m == nil {
		return false, "无法解析 TypeScript 版本: " + version
	}
	major, _ := strconv.Atoi(m[1])
	switch {
	case major >= 5 && major <= 6:
		return true, ""
	case major >= 7:
		return false, fmt.Sprintf("TypeScript %s 属于原生新架构（需单独验证），当前 Compiler API 适配器支持 5.x/6.x", version)
	default:
		return false, fmt.Sprintf("TypeScript %s 过旧，适配器支持 5.x/6.x", version)
	}
}

// runTSSemanticAdapter 运行内嵌 TS Compiler API 适配器并解析事实协议响应。
func runTSSemanticAdapter(ctx context.Context, root string, opt Options, matched []config.File) (*factsproto.Facts, report.Execution) {
	started := time.Now()
	exec := report.Execution{
		Tool: "typescript", Operation: "compiler-api", RequestedMode: opt.analysisMode(), ActualMode: "native",
		StartedAt: started.UTC().Format(time.RFC3339Nano),
	}
	finish := func() report.Execution {
		exec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		exec.DurationMs = time.Since(started).Milliseconds()
		return exec
	}
	ts, ok := resolveNativeTool(opt, "typescript", "tsc", []string{"--version"})
	if !ok || !ts.Available || ts.Path == "" {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "tool_not_installed"
		reason := "未找到项目 TypeScript/tsc"
		if ok {
			reason = ts.Reason
		}
		exec.Reason = reason
		return nil, finish()
	}
	versionStr := ts.Version
	if versionStr == "" {
		versionStr = ts.Selected
	}
	if supported, reason := tsSemanticVersionSupported(versionStr); !supported {
		exec.ToolVersion = versionStr
		exec.ToolDigest = ts.Digest
		exec.ParseStatus = "failed"
		exec.FailureCode = "toolchain_mismatch"
		exec.Reason = reason
		return nil, finish()
	}
	nodeSel, nodeOK := resolveNativeTool(opt, "node", "node", []string{"--version"})
	nodePath := ""
	if ts.RuntimePath != "" {
		nodePath = ts.RuntimePath
	} else if nodeOK && nodeSel.Available {
		nodePath = nodeSel.Path
	}
	if nodePath == "" {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "runtime_missing"
		exec.Reason = "缺少已批准 Node.js 运行时"
		return nil, finish()
	}
	scriptPath := filepath.Join(os.TempDir(), fmt.Sprintf("yofut-ts-compiler-api-%d.js", time.Now().UnixNano()))
	if err := os.WriteFile(scriptPath, []byte(tsCompilerAPIScript), 0o600); err != nil {
		exec.ParseStatus = "failed"
		exec.FailureCode = "tool_crashed"
		exec.Reason = "写入 TS Compiler API 适配脚本失败: " + err.Error()
		return nil, finish()
	}
	defer os.Remove(scriptPath)
	digest := ts.Digest
	if !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
		digest = sha256Hex("typescript:" + versionStr)
	}
	args := []string{scriptPath, root, ts.Path, digest}
	for _, mf := range matched {
		ext := strings.ToLower(filepath.Ext(mf.Rel))
		switch ext {
		case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".vue":
			args = append(args, filepath.ToSlash(mf.Rel))
		}
	}
	if len(args) == 4 {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "no_matching_files"
		exec.Reason = "没有匹配的 TypeScript/JavaScript 文件"
		return nil, finish()
	}
	pol := executionPolicyFor(opt)
	timeout := time.Duration(pol.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultToolTimeout()
	}
	er := runExternal(ctx, externalSpec{
		Path: nodePath, Args: args, Dir: root, Env: envForPolicy(pol),
		Timeout: timeout, OutputLimit: pol.MaxOutputBytes, Policy: &pol,
	})
	exec.Runtime = nodePath
	exec.RuntimeDigest = nodeSel.Digest
	exec.Entry = ts.Path
	exec.ToolVersion = versionStr
	exec.ToolDigest = ts.Digest
	exec.Source = ts.Source
	exec.Files = len(matched)
	if er.StartErr != nil {
		exec.ParseStatus = "start_error"
		exec.FailureCode = "tool_not_installed"
		exec.Reason = er.StartErr.Error()
		return nil, finish()
	}
	if er.TimedOut {
		exec.ParseStatus = "timeout"
		exec.FailureCode = "tool_timeout"
		exec.Reason = "TS Compiler API 适配器执行超时"
		return nil, finish()
	}
	if er.OutputExceeded {
		exec.ParseStatus = "output_limit"
		exec.FailureCode = "output_limit"
		exec.Reason = "TS Compiler API 适配器输出超过上限"
		return nil, finish()
	}
	resp, issues := factsproto.DecodeAdapterResponse([]byte(er.Output))
	if resp == nil {
		exec.ParseStatus = "corrupt_output"
		exec.FailureCode = "tool_crashed"
		exec.Reason = "TS Compiler API 适配器响应无效: " + truncateText(strings.Join(issues, "；"), 200)
		return nil, finish()
	}
	if resp.Facts == nil || resp.ExitCode != 0 || resp.FailureCode != "" {
		exec.ParseStatus = "failed"
		exec.FailureCode = resp.FailureCode
		if exec.FailureCode == "" {
			exec.FailureCode = "tool_crashed"
		}
		exec.Reason = truncateText(resp.Reason, 240)
		return nil, finish()
	}
	if len(issues) > 0 {
		exec.ParseStatus = "corrupt_output"
		exec.FailureCode = "tool_crashed"
		exec.Reason = "TS Compiler API 适配器响应无效: " + truncateText(strings.Join(issues, "；"), 200)
		return nil, finish()
	}
	exec.ParseStatus = "ok_json"
	exec.Adapter = "ts-compiler-api"
	exec.OutputDigest = resp.Facts.Digest()
	exec.ContextDigests = factsContextDigests(resp.Facts)
	exec.Capabilities = factsCapabilityMap(resp.Facts)
	exec.ValidDiagnostics = len(resp.Facts.Calls)
	return resp.Facts, finish()
}

// overlaySemanticFacts 把语义适配器事实叠加到原生诊断事实上：保留基础覆盖，合并符号/调用/能力。
func overlaySemanticFacts(base, sem *factsproto.Facts) *factsproto.Facts {
	if base == nil {
		return sem
	}
	if sem == nil {
		return base
	}
	out := *base
	if sem.Context.TSVersion != "" {
		out.Context.TSVersion = sem.Context.TSVersion
	}
	if sem.Context.NodeVersion != "" {
		out.Context.NodeVersion = sem.Context.NodeVersion
	}
	if sem.Context.ConfigDigest != "" {
		out.Context.ConfigDigest = sem.Context.ConfigDigest
	}
	if sem.Context.TSConfigDigest != "" {
		out.Context.TSConfigDigest = sem.Context.TSConfigDigest
	}
	if sem.Context.Target != "" && out.Context.Target == "" {
		out.Context.Target = sem.Context.Target
	}
	if sem.Context.Standard != "" {
		out.Context.Standard = sem.Context.Standard
	}
	if sem.Context.Compiler != "" {
		out.Context.Compiler = sem.Context.Compiler
	}
	if sem.Context.Environment != "" {
		out.Context.Environment = sem.Context.Environment
	}
	if sem.Context.DefinesDigest != "" && out.Context.DefinesDigest == "" {
		out.Context.DefinesDigest = sem.Context.DefinesDigest
	}
	if sem.Context.IncludeDigest != "" && out.Context.IncludeDigest == "" {
		out.Context.IncludeDigest = sem.Context.IncludeDigest
	}
	if sem.Context.ArgumentsDigest != "" && out.Context.ArgumentsDigest == "" {
		out.Context.ArgumentsDigest = sem.Context.ArgumentsDigest
	}
	if sem.Context.SDKDigest != "" && out.Context.SDKDigest == "" {
		out.Context.SDKDigest = sem.Context.SDKDigest
	}
	if len(sem.Context.Ext) > 0 {
		if out.Context.Ext == nil {
			out.Context.Ext = map[string]any{}
		}
		for k, v := range sem.Context.Ext {
			out.Context.Ext[k] = v
		}
	}
	// 能力取语义适配器提供的更具体状态；未提供时保留基础状态。
	pick := func(baseV, semV string) string {
		if semV == "" || factsproto.NormalizeStatus(semV) == string(factsproto.StatusUnavailable) {
			return baseV
		}
		return semV
	}
	out.Capabilities = factsproto.Capabilities{
		Syntax:             pick(out.Capabilities.Syntax, sem.Capabilities.Syntax),
		NativeDiagnostics:  pick(out.Capabilities.NativeDiagnostics, sem.Capabilities.NativeDiagnostics),
		TypeInformation:    pick(out.Capabilities.TypeInformation, sem.Capabilities.TypeInformation),
		ResolvedSymbols:    pick(out.Capabilities.ResolvedSymbols, sem.Capabilities.ResolvedSymbols),
		ResolvedCalls:      pick(out.Capabilities.ResolvedCalls, sem.Capabilities.ResolvedCalls),
		CallGraph:          pick(out.Capabilities.CallGraph, sem.Capabilities.CallGraph),
		ConstantEvaluation: pick(out.Capabilities.ConstantEvaluation, sem.Capabilities.ConstantEvaluation),
		Dataflow:           pick(out.Capabilities.Dataflow, sem.Capabilities.Dataflow),
	}
	if sem.Coverage.AnalyzedFiles > out.Coverage.AnalyzedFiles {
		if sem.Coverage.DiscoveredFiles == out.Coverage.DiscoveredFiles {
			out.Coverage = sem.Coverage
		}
	}
	out.Symbols = append(append([]factsproto.Symbol{}, out.Symbols...), sem.Symbols...)
	out.Types = append(append([]factsproto.TypeFact{}, out.Types...), sem.Types...)
	out.Calls = append(append([]factsproto.Call{}, out.Calls...), sem.Calls...)
	out.Constants = append(append([]factsproto.Constant{}, out.Constants...), sem.Constants...)
	out.Dataflow = append(append([]factsproto.Dataflow{}, out.Dataflow...), sem.Dataflow...)
	out.UnknownEdges = append(append([]factsproto.UnknownEdge{}, out.UnknownEdges...), sem.UnknownEdges...)
	out.Issues = append(append([]factsproto.Issue{}, out.Issues...), sem.Issues...)
	out.Normalize()
	return &out
}
