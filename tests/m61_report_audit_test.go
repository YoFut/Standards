// 本文件实现 M6.1 X10–X11：报告分层计数、去重与六类规则误报审计。
package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePlannedLocalRule(t *testing.T, root string) {
	t.Helper()
	writeFile(t, root, ".yofut/rules/audit/EX-PLAN-001.toml", `schema = 1
id = "EX-PLAN-001"
title = "合成计划中规则"
languages = ["go"]
severity = "warn"
status = "planned"
scope = "production"
engine = "base.policy"
check = "local.planned.audit"
reason = "合成 planned 规则用于报告分层"
remedy = "等待计划实现"
boundary = "合成边界"
positive = "fixtures/EX-PLAN-001/hit"
negative = "fixtures/EX-PLAN-001/pass"
missing_evidence = ["合成缺失证据"]
`)
	writeFile(t, root, ".yofut/profiles/demo/planned.toml", `schema = 1
name = "demo/planned"
extends = ["starter-go"]
rules = ["EX-PLAN-001"]
release = false
`)
}

// TestX10ReportLayersAndDedupe 验证 planned/partial/未执行/执行失败/违规独立计数、一致性与去重。
func TestX10ReportLayersAndDedupe(t *testing.T) {
	_, env := nodeEnv(t)
	root := t.TempDir()
	writePlannedLocalRule(t, root)
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "layers"
extends = ["base"]

[policy]
directories = [".yofut"]

[[projects]]
name = "goapp"
root = "goapp"
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "plannedapp"
root = "plannedapp"
kind = "go-module"
extends = ["demo/planned"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "tsok"
root = "tsok"
kind = "typescript"
extends = ["typescript"]
include = ["**/*.ts"]
exclude = []

[[projects]]
name = "tsfail"
root = "tsfail"
kind = "typescript"
extends = ["typescript"]
include = ["**/*.ts"]
exclude = []

[[projects]]
name = "empty"
root = "empty"
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []
`)
	// goapp：违规（warn）。
	writeFile(t, root, "goapp/go.mod", "module example.com/goapp\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, root, "goapp/app.go", "package app\nimport \"fmt\"\nfunc Run(){ fmt.Println(\"x\") }\n")
	// plannedapp：计划中规则。
	writeFile(t, root, "plannedapp/go.mod", "module example.com/planned\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, root, "plannedapp/app.go", "package app\nfunc Run() error { return nil }\n")
	// tsok：类型检查通过（含 partial 规则）。
	writeFile(t, root, "tsok/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, root, "tsok/package.json", `{"name":"tsok","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, root, "tsok/package-lock.json", `{"name":"tsok","lockfileVersion":3,"packages":{}}`)
	writeFile(t, root, "tsok/app.ts", "export const n: number = 1;\n")
	entryOK := writeTSPackageLocal(t, filepath.Join(root, "tsok"), "7.0.2", `
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
process.exit(0);
`)
	// tsfail：执行失败（损坏输出）。
	writeFile(t, root, "tsfail/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, root, "tsfail/package.json", `{"name":"tsfail","devDependencies":{"typescript":"7.0.2"}}`)
	writeFile(t, root, "tsfail/package-lock.json", `{"name":"tsfail","lockfileVersion":3,"packages":{}}`)
	writeFile(t, root, "tsfail/app.ts", "export const n: number = 1;\n")
	entryBad := writeTSPackageLocal(t, filepath.Join(root, "tsfail"), "7.0.2", `
if (process.argv.includes('--version')) { console.log('Version 7.0.2'); process.exit(0); }
console.log('unexpected garbage');
process.exit(2);
`)
	approveTool(t, root, "typescript", entryOK)
	approveTool(t, root, "typescript", entryBad)
	// empty：无匹配源码 -> 未执行。
	writeFile(t, root, "empty/go.mod", "module example.com/empty\n\ngo 1.22\n")

	res := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	if res.Exit != 2 {
		t.Fatalf("存在执行失败与必需缺口应返回 2: %d %s", res.Exit, res.Stdout)
	}
	cats := map[string]int{}
	for _, c := range rep.Coverage {
		cats[c.Category]++
	}
	for _, want := range []string{"planned", "partial", "not_executed", "execution_failed", "violation"} {
		if cats[want] == 0 {
			t.Fatalf("覆盖分类缺少 %s: %+v", want, cats)
		}
	}
	if rep.Summary.Planned == 0 || rep.Summary.Partial == 0 || rep.Summary.NotRun == 0 || rep.Summary.ExecutionFailed == 0 || rep.Summary.Violations == 0 {
		t.Fatalf("分层计数应独立非零: %+v", rep.Summary)
	}
	candidates := 0
	for _, d := range rep.Diagnostics {
		if d.Verdict == "candidate" {
			candidates++
		}
	}
	if rep.Summary.Violations+candidates != len(rep.Diagnostics) {
		t.Fatalf("违规/候选计数应与诊断数一致: violations=%d candidates=%d diags=%d %+v", rep.Summary.Violations, candidates, len(rep.Diagnostics), rep.Diagnostics)
	}
	// 详细文本（--verbose）与 JSON 计数一致。
	text := runYofutEnv(t, root, env, "check", "--mode", "native", "--format", "text", "--progress", "none", "--verbose", "--width", "400", "--root", root)
	if text.Exit != 2 {
		t.Fatalf("文本模式退出码应一致: %d", text.Exit)
	}
	wantLine := fmt.Sprintf("违规 %d · planned %d · partial %d · 未执行 %d · 执行失败 %d",
		rep.Summary.Violations, rep.Summary.Planned, rep.Summary.Partial, rep.Summary.NotRun, rep.Summary.ExecutionFailed)
	plain := stripANSI(text.Stdout)
	if !strings.Contains(plain, wantLine) {
		t.Fatalf("文本摘要计数应与 JSON 一致，期望 %q:\n%s", wantLine, plain)
	}
	if !strings.Contains(plain, "app.go") {
		t.Fatalf("详细文本应保留诊断位置:\n%s", plain)
	}

	// 折叠、展开命令、去重提示与能力提示只出现一次。
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/dedupe\n\ngo 1.22\n")
	writeFile(t, dir, "service.go", "package service\nfunc A(){ panic(\"a\") }\nfunc B(){ panic(\"b\") }\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"dedupe\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	jres := runYofutEnv(t, dir, nil, "check", "--mode", "native", "--format", "json", "--root", dir)
	jrep := parseM61(t, jres.Stdout)
	jCount := 0
	for _, d := range jrep.Diagnostics {
		if d.ID == "YF-GO-001" {
			jCount++
		}
	}
	if jCount != 2 {
		t.Fatalf("JSON 应保留全部 2 个位置: %+v", jrep.Diagnostics)
	}
	tres := runYofutEnv(t, dir, nil, "check", "--mode", "native", "--format", "text", "--progress", "none", "--width", "240", "--root", dir)
	tplain := stripANSI(tres.Stdout)
	if strings.Count(tplain, "请求或领域函数直接") != 1 {
		t.Fatalf("默认按规则折叠应仅显示一次规则标题:\n%s", tplain)
	}
	if !strings.Contains(tplain, "展开: --verbose") || !strings.Contains(tplain, "× 2") {
		t.Fatalf("折叠应提示展开命令与数量:\n%s", tplain)
	}
	// auto 缺工具的能力提示去重（只一条）。
	autoRes := runYofutEnv(t, dir, goCheckEnv(t.TempDir(), ""), "check", "--mode", "auto", "--format", "text", "--progress", "none", "--width", "400", "--root", dir)
	aplain := stripANSI(autoRes.Stdout)
	if strings.Count(aplain, "能力提示") > 1 {
		t.Fatalf("能力提示标题不应重复:\n%s", aplain)
	}
	if n := strings.Count(aplain, "未找到满足 go 策略"); n > 1 {
		t.Fatalf("同一工具能力提示应聚合为一条，实际 %d:\n%s", n, aplain)
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			for i += 2; i < len(s) && !(s[i] >= '@' && s[i] <= '~'); i++ {
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// X11 样本：每类规则至少两正两反，验证误报/漏报回归。
func TestX11SixRuleFalsePositiveAudit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go.mod", `module example.com/audit

go 1.22

require gorm.io/gorm v0.0.0

replace gorm.io/gorm => ./stub
`)
	// 本地 gorm 类型桩：包路径为 gorm.io/gorm，便于 go/types 真实解析。
	writeFile(t, root, "stub/go.mod", "module gorm.io/gorm\n\ngo 1.22\n")
	writeFile(t, root, "stub/gorm.go", `package gorm
type DB struct{}
func (d *DB) Unscoped() *DB { return d }
func (d *DB) SkipHooks() *DB { return d }
func (d *DB) AllowGlobalUpdate() *DB { return d }
func (d *DB) Where(q string, args ...any) *DB { return d }
func (d *DB) Delete(v any) *DB { return d }
func (d *DB) AutoMigrate(v ...any) error { return nil }
`)
	writeFile(t, root, ".yofut.toml", `schema = 1
extends = ["base", "go", "db"]

[project]
name = "audit"
include = ["**/*.go"]
exclude = ["stub/**"]
`)
	// YF-GO-003：上下文来源/释放。
	writeFile(t, root, "ctx_pos1.go", `package audit
import "context"
func CtxPos1(ctx context.Context) { _ = context.Background() }
`)
	writeFile(t, root, "ctx_pos2.go", `package audit
import "context"
func CtxPos2(ctx context.Context) { c, cancel := context.WithCancel(ctx); _ = c; _ = cancel; _ = context.TODO() }
`)
	writeFile(t, root, "ctx_neg1.go", `package audit
import "context"
func CtxNeg1(ctx context.Context) { c, cancel := context.WithCancel(ctx); defer cancel(); _ = c }
`)
	writeFile(t, root, "ctx_neg2.go", `package audit
import "context"
func CtxNeg2() { _ = context.Background() }
`)
	// YF-GO-007：领域实体类型与断言。
	writeFile(t, root, "dom_pos1.go", `package audit
type AuditEntity struct { Meta map[string]any }
`)
	writeFile(t, root, "dom_pos2.go", `package audit
func DomPos2(v any) string { return v.(string) }
`)
	writeFile(t, root, "dom_neg1.go", `package audit
type AuditDTO struct { Meta map[string]any }
`)
	writeFile(t, root, "dom_neg2.go", `package audit
func DomNeg2(v any) string { s, ok := v.(string); if !ok { return "" }; return s }
`)
	// YF-GO-001：终止/崩溃调用。
	writeFile(t, root, "fatal_pos1.go", `package audit
func FatalPos1() { panic("boom") }
`)
	writeFile(t, root, "fatal_pos2.go", `package audit
import "os"
func FatalPos2() { os.Exit(1) }
`)
	writeFile(t, root, "cmd/audit/main.go", `package main
func main() { panic("startup allowed") }
`)
	writeFile(t, root, "fatal_test.go", `package audit
func fatalTestHelper() { panic("test allowed") }
`)
	// YF-GO-002：错误丢弃。
	writeFile(t, root, "err_pos1.go", `package audit
import "errors"
func ErrPos1() { _ = writeAudit() }
func writeAudit() error { return errors.New("x") }
`)
	writeFile(t, root, "err_pos2.go", `package audit
func ErrPos2() { writeAudit() }
`)
	writeFile(t, root, "err_neg1.go", `package audit
func ErrNeg1() error { if err := writeAudit(); err != nil { return err }; return nil }
`)
	writeFile(t, root, "err_neg2.go", `package audit
func ErrNeg2() error { return writeAudit() }
`)
	// YF-BASE-005：敏感值实际流向。
	writeFile(t, root, "sens_pos1.go", `package audit
import "log"
func SensPos1(token string) { log.Println(token) }
`)
	writeFile(t, root, "sens_pos2.go", `package audit
import "log"
func SensPos2(password string) { log.Printf("pwd=%s", password) }
`)
	writeFile(t, root, "sens_neg1.go", `package audit
import "log"
func SensNeg1(userID string) { log.Println(userID) }
`)
	writeFile(t, root, "sens_neg2.go", `package audit
import "log"
func SensNeg2(count int) { log.Printf("count=%d", count) }
`)
	// YF-DB-002：全局 GORM 选项与迁移入口。
	writeFile(t, root, "db_pos1.go", `package audit
import "gorm.io/gorm"
func DB1(db *gorm.DB) { _ = db.Unscoped().Delete(nil) }
`)
	writeFile(t, root, "db_pos2.go", `package audit
import "gorm.io/gorm"
func DB2(db *gorm.DB) { _ = db.AutoMigrate() }
`)
	writeFile(t, root, "db_neg1.go", `package audit
import "gorm.io/gorm"
func DBNeg1(db *gorm.DB) { _ = db.Where("id = ?", 1).Delete(nil) }
`)
	writeFile(t, root, "db_neg2.go", `package audit
import "gorm.io/gorm"
func DBNeg2(db *gorm.DB) { _ = db.Delete(nil) }
`)
	writeFile(t, root, "migrations/migrate.go", `package migrations
import "gorm.io/gorm"
func Migrate(db *gorm.DB) { _ = db.AutoMigrate() }
`)
	res := runYofut(t, root, nil, "check", "--mode", "native", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	// 构建按文件统计的诊断集合。
	byFile := map[string]map[string]int{}
	for _, d := range rep.Diagnostics {
		if byFile[d.Path] == nil {
			byFile[d.Path] = map[string]int{}
		}
		byFile[d.Path][d.ID]++
	}
	type sample struct {
		rule string
		file string
		hit  bool
	}
	samples := []sample{
		{"YF-GO-003", "ctx_pos1.go", true}, {"YF-GO-003", "ctx_pos2.go", true},
		{"YF-GO-003", "ctx_neg1.go", false}, {"YF-GO-003", "ctx_neg2.go", false},
		{"YF-GO-007", "dom_pos1.go", true}, {"YF-GO-007", "dom_pos2.go", true},
		{"YF-GO-007", "dom_neg1.go", false}, {"YF-GO-007", "dom_neg2.go", false},
		{"YF-GO-001", "fatal_pos1.go", true}, {"YF-GO-001", "fatal_pos2.go", true},
		{"YF-GO-001", "cmd/audit/main.go", false}, {"YF-GO-001", "fatal_test.go", false},
		{"YF-GO-002", "err_pos1.go", true}, {"YF-GO-002", "err_pos2.go", true},
		{"YF-GO-002", "err_neg1.go", false}, {"YF-GO-002", "err_neg2.go", false},
		{"YF-BASE-005", "sens_pos1.go", true}, {"YF-BASE-005", "sens_pos2.go", true},
		{"YF-BASE-005", "sens_neg1.go", false}, {"YF-BASE-005", "sens_neg2.go", false},
		{"YF-DB-002", "db_pos1.go", true}, {"YF-DB-002", "db_pos2.go", true},
		{"YF-DB-002", "db_neg1.go", false}, {"YF-DB-002", "db_neg2.go", false},
		{"YF-DB-002", "migrations/migrate.go", false},
	}
	perRule := map[string]map[string]int{}
	for _, s := range samples {
		if perRule[s.rule] == nil {
			perRule[s.rule] = map[string]int{}
		}
		got := byFile[filepath.ToSlash(s.file)][s.rule] > 0
		if s.hit {
			perRule[s.rule]["positive"]++
			if got {
				perRule[s.rule]["tp"]++
			} else {
				perRule[s.rule]["fn"]++
				t.Fatalf("%s 正例 %s 漏报（FN）", s.rule, s.file)
			}
		} else {
			perRule[s.rule]["negative"]++
			if got {
				perRule[s.rule]["fp"]++
				t.Fatalf("%s 反例 %s 误报（FP）", s.rule, s.file)
			} else {
				perRule[s.rule]["tn"]++
			}
		}
	}
	// 输出审计分母：样本量、TP/FP/FN/未知；合成样本不足 10 全部纳入。
	auditLines := []string{}
	for _, rule := range []string{"YF-GO-003", "YF-GO-007", "YF-GO-001", "YF-GO-002", "YF-BASE-005", "YF-DB-002"} {
		st := perRule[rule]
		if st["positive"] < 2 || st["negative"] < 2 || st["fp"] != 0 || st["fn"] != 0 {
			t.Fatalf("%s 审计样本不足或存在误报/漏报: %+v", rule, st)
		}
		auditLines = append(auditLines, fmt.Sprintf("%s samples=%d positive=%d negative=%d tp=%d tn=%d fp=%d fn=%d unknown=0 real_sample_denominator=unknown(未授权真实样本)",
			rule, st["positive"]+st["negative"], st["positive"], st["negative"], st["tp"], st["tn"], st["fp"], st["fn"]))
	}
	for _, line := range auditLines {
		t.Log("X11-AUDIT " + line)
	}
	// 审计证据落盘到测试临时目录，避免污染公共仓库。
	out := filepath.Join(t.TempDir(), "x11-audit.json")
	data, _ := json.MarshalIndent(map[string]any{"samples": samples, "summary": auditLines, "unknownRealDenominator": true}, "", "  ")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
