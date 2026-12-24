// 本文件实现 M2–M5 验收 A09–A15、A17：基线例外、数据库、合成服务、前端、C/C++、Rust 与契约。
package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runGoTest 在临时模块内执行 go test，验证合成业务行为证据。
func runGoTest(t *testing.T, dir string) runResult {
	t.Helper()
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = setEnv(os.Environ(), "GOTOOLCHAIN", "local")
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("执行 go test 失败: %v", err)
		}
	}
	return runResult{Stdout: string(out), Stderr: "", Exit: code}
}

// baselineFileView 用于测试读取基线 JSON。
type baselineFileView struct {
	Schema  int `json:"schema"`
	Entries []struct {
		Rule        string `json:"rule"`
		File        string `json:"file"`
		Symbol      string `json:"symbol"`
		Fingerprint string `json:"fingerprint"`
		Count       int    `json:"count"`
	} `json:"entries"`
}

// readBaselineFile 读取基线 JSON。
func readBaselineFile(t *testing.T, dir string) baselineFileView {
	t.Helper()
	var bf baselineFileView
	data := mustRead(t, filepath.Join(dir, ".yofut.baseline.json"))
	if err := json.Unmarshal([]byte(data), &bf); err != nil {
		t.Fatalf("基线 JSON 解析失败: %v", err)
	}
	return bf
}

// TestA09BaselineAndExceptions 验证行号移动、复制新增、换新问题、例外与到期边界。
func TestA09BaselineAndExceptions(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", "package service\n\nfunc A() {\n\tpanic(\"old\")\n}\n")
	initStarter(t, dir)

	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("初始 panic 应返回 1，实际 %d", res.Exit)
	}
	res = runYofut(t, dir, nil, "baseline", "create", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("baseline create 失败: %d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	bf := readBaselineFile(t, dir)
	if len(bf.Entries) != 1 || bf.Entries[0].Rule != "YF-GO-001" || bf.Entries[0].Count != 1 {
		t.Fatalf("基线内容不符: %+v", bf)
	}
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("基线命中应放行 error，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	if rep.Baseline.Hits != 1 || len(rep.Diagnostics) != 0 {
		t.Fatalf("基线应命中 1 次且无诊断: %+v", rep)
	}

	// 同一问题移动行号：指纹不含行号，仍匹配。
	writeFile(t, dir, "service.go", "package service\n\n// moved\nfunc A() {\n\tpanic(\"old\")\n}\n")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 || decodeReport(t, res.Stdout).Baseline.Hits != 1 {
		t.Fatalf("移动行号后应保持基线匹配，实际 %d\n%s", res.Exit, res.Stdout)
	}

	// 复制一次同一问题：基线计数 1 只能放行一条，新增仍阻断。
	writeFile(t, dir, "service.go", "package service\n\nfunc A() {\n\tpanic(\"old\")\n\tpanic(\"old\")\n}\n")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("复制旧问题应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	if rep.Baseline.Hits != 1 || len(rep.Diagnostics) != 1 {
		t.Fatalf("复制后应保留 1 条新增诊断: hits=%d diags=%+v", rep.Baseline.Hits, rep.Diagnostics)
	}

	// 旧问题换新问题：新指纹不被旧基线放行，旧基线残留也需 prune。
	writeFile(t, dir, "service.go", "package service\n\nfunc A() {\n\tpanic(\"new\")\n}\n")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("旧问题换新问题应返回 2（含基线未匹配故障），实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	if len(rep.Diagnostics) == 0 || rep.Diagnostics[0].ID != "YF-GO-001" {
		t.Fatalf("新问题诊断必须保留: %+v", rep.Diagnostics)
	}
	mustContains(t, "基线未匹配故障", failureText(rep), "基线记录未匹配")
	res = runYofut(t, dir, nil, "baseline", "prune", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("baseline prune 失败: %d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	if bf2 := readBaselineFile(t, dir); len(bf2.Entries) != 0 {
		t.Fatalf("prune 应移除消失记录: %+v", bf2)
	}
	res = runYofut(t, dir, nil, "baseline", "create", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("重新生成基线失败: %d", res.Exit)
	}
	bf = readBaselineFile(t, dir)
	fp := bf.Entries[0].Fingerprint
	if err := os.Remove(filepath.Join(dir, ".yofut.baseline.json")); err != nil {
		t.Fatal(err)
	}

	// 有效精确例外：规则+文件+符号+指纹+审批+未到期，放行 error。
	exception := func(expires string) string {
		return `schema = 1

[[exceptions]]
rule = "YF-GO-001"
file = "service.go"
symbol = "A"
fingerprint = "` + fp + `"
owner = "alice"
reason = "迁移期临时放行"
approval = "PR-42"
expires = "` + expires + `"
`
	}
	writeFile(t, dir, ".yofut.exceptions.toml", exception("2099-01-01"))
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("有效例外应放行，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	if rep.Exceptions.Hits != 1 || len(rep.Diagnostics) != 0 {
		t.Fatalf("例外命中计数不符: %+v", rep)
	}

	// 到期例外：拒绝放行且不能静默忽略。
	writeFile(t, dir, ".yofut.exceptions.toml", exception("2020-01-01"))
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("到期例外应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	mustContains(t, "过期错误", failureText(rep), "过期")
	foundDiag := false
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-GO-001" {
			foundDiag = true
		}
	}
	if !foundDiag {
		t.Fatal("到期例外不得压制诊断")
	}

	// forbid 规则不可豁免：使用公共 base 预设的 forbid 规则。
	fdir := newGoModule(t)
	writeFile(t, fdir, "package.json", "{\n  \"name\": \"demo\",\n  \"dependencies\": {\"x\": \"latest\"}\n}\n")
	writeFile(t, fdir, "main.go", "package main\n\nfunc main() {}\n")
	writeFile(t, fdir, ".yofut.toml", `schema = 1
extends = ["base"]

[project]
name = "forbid-demo"
include = ["**/*"]
exclude = []
`)
	updateLockOK(t, fdir)
	writeFile(t, fdir, ".yofut.exceptions.toml", `schema = 1

[[exceptions]]
rule = "YF-BASE-001"
file = "package.json"
symbol = ""
fingerprint = "`+strings.Repeat("0", 64)+`"
owner = "alice"
reason = "尝试豁免 forbid"
approval = "PR-1"
expires = "2099-01-01"
`)
	res = runYofut(t, fdir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", fdir)
	if res.Exit != 2 {
		t.Fatalf("forbid 例外应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	mustContains(t, "forbid 豁免错误", failureText(rep), "forbid 规则不可例外放行")
}

// TestA10Transactions 验证事务外部 DB 写入、合法别名、条件更新结果检查与回滚行为。
func TestA10Transactions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module gorm.io/gorm\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, dir, "gorm.go", gormStubSource)
	writeFile(t, dir, "service/service.go", `package service

import "gorm.io/gorm"

type Row struct{ ID int }

func WrongTx(db *gorm.DB, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		_ = db.Create(row)
		return nil
	})
}

func GoodTxAlias(db *gorm.DB, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		alias := tx
		_ = alias.Create(row)
		return nil
	})
}

func BadUpdate(db *gorm.DB, id, version int) {
	db.Model(&Row{}).Where("id = ? AND version = ?", id, version).Update("x", 1)
}

func GoodUpdate(db *gorm.DB, id, version int) error {
	res := db.Model(&Row{}).Where("id = ? AND version = ?", id, version).Update("x", 1)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
`)
	writeFile(t, dir, "service/rollback_test.go", `package service

import (
	"errors"
	"testing"
)

type memStore struct{ items []string }

func (m *memStore) tx(fn func() error) error {
	snapshot := append([]string{}, m.items...)
	if err := fn(); err != nil {
		m.items = snapshot
		return err
	}
	return nil
}

func TestRollback(t *testing.T) {
	m := &memStore{}
	err := m.tx(func() error {
		m.items = append(m.items, "x")
		return errors.New("fail")
	})
	if err == nil || len(m.items) != 0 {
		t.Fatalf("事务失败后存在残留写入: %v %v", err, m.items)
	}
}
`)
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["backend-go"]

[project]
name = "tx-demo"
include = ["**/*.go"]
exclude = []
`)
	res := runYofut(t, dir, nil, "lock", "--update", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("lock --update 失败: %d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("expect error 规则命中应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	db3, db5 := map[string]int{}, map[string]int{}
	for _, d := range rep.Diagnostics {
		switch d.ID {
		case "YF-DB-003":
			db3[d.Symbol]++
		case "YF-DB-005":
			db5[d.Symbol]++
		}
	}
	if db3["WrongTx"] != 1 || db3["GoodTxAlias"] != 0 {
		t.Fatalf("事务外部写入判定不符: %+v", db3)
	}
	if db5["BadUpdate"] != 1 || db5["GoodUpdate"] != 0 {
		t.Fatalf("条件更新结果检查判定不符: %+v", db5)
	}
	if out := runGoTest(t, dir); out.Exit != 0 {
		t.Fatalf("合成事务回滚行为测试失败: %s", out.Stdout)
	}
}

// TestA11TenantIsolation 验证合成服务未授权路径无副作用（业务证据由合成项目提供）。
func TestA11TenantIsolation(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", `package service

import "errors"

var ErrForbidden = errors.New("forbidden")

type Store struct{ items []string }

func (s *Store) Write(actorTenant, targetTenant, item string) error {
	if actorTenant == "" || actorTenant != targetTenant {
		return ErrForbidden
	}
	s.items = append(s.items, item)
	return nil
}
`)
	writeFile(t, dir, "service_test.go", `package service

import "testing"

func TestCrossTenantDenied(t *testing.T) {
	s := &Store{}
	if err := s.Write("tenant-a", "tenant-b", "x"); err == nil {
		t.Fatal("跨租户写入应被拒绝")
	}
	if len(s.items) != 0 {
		t.Fatal("未授权路径不得产生副作用")
	}
	if err := s.Write("tenant-a", "tenant-a", "ok"); err != nil {
		t.Fatalf("合法租户写入失败: %v", err)
	}
	if len(s.items) != 1 {
		t.Fatalf("合法写入应生效: %v", s.items)
	}
}
`)
	initStarter(t, dir)
	if out := runGoTest(t, dir); out.Exit != 0 {
		t.Fatalf("合成租户隔离行为测试失败: %s", out.Stdout)
	}
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("合成服务应通过 starter 检查，实际 %d\n%s", res.Exit, res.Stdout)
	}
}

// TestA12SyntheticFrontends 验证 React、Vue 与 Node 合成夹具的受限页面调用与合法路径。
func TestA12SyntheticFrontends(t *testing.T) {
	t.Run("React", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "page.jsx", `export function Page(props) {
  function fetchLocal() { return 1; }
  fetchLocal();
  return <div dangerouslySetInnerHTML={{ __html: props.html }} />;
}
`)
		writeFile(t, dir, "client.jsx", `export async function load() { return fetch('/api/data'); }
export function Safe(props) { return <div>{props.text}</div>; }
`)
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"frontend-react\"]\n\n[project]\nname = \"react-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
		updateLockOK(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		rep := decodeReport(t, res.Stdout)
		hits := 0
		for _, d := range rep.Diagnostics {
			if d.Path == "page.jsx" && d.ID == "YF-REACT-002" {
				hits++
			}
			if d.Path == "client.jsx" {
				t.Fatalf("合法客户端路径不应产生诊断: %+v", d)
			}
		}
		if hits == 0 {
			t.Fatalf("React 未批准原始 HTML 应命中 YF-REACT-002: %+v", rep.Diagnostics)
		}
	})
	t.Run("Vue", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "bad.vue", "<template>\n  <div v-html=\"raw\"></div>\n</template>\n<script setup>\nconst raw = 'x';\n</script>\n")
		writeFile(t, dir, "good.vue", "<template>\n  <div>{{ raw }}</div>\n</template>\n<script setup>\nconst raw = 'x';\n</script>\n")
		writeFile(t, dir, "tsconfig.json", TSCONFIG)
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"frontend-vue\"]\n\n[project]\nname = \"vue-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
		updateLockOK(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		rep := decodeReport(t, res.Stdout)
		badHit, goodHit := 0, 0
		for _, d := range rep.Diagnostics {
			if d.ID == "YF-VUE-001" && d.Path == "bad.vue" {
				badHit++
			}
			if d.ID == "YF-VUE-001" && d.Path == "good.vue" {
				goodHit++
			}
		}
		if badHit == 0 || goodHit != 0 {
			t.Fatalf("Vue 模板安全判定不符: bad=%d good=%d %+v", badHit, goodHit, rep.Diagnostics)
		}
	})
	t.Run("Node", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "bad.mjs", "import { exec } from 'child_process';\nexport function run(x){ exec(x); }\n")
		writeFile(t, dir, "good.mjs", "import { execFile } from 'node:child_process';\nexport function run(){ execFile('ls',['-l'],()=>{}); }\n")
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"node\"]\n\n[project]\nname = \"node-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
		updateLockOK(t, dir)
		res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
		rep := decodeReport(t, res.Stdout)
		badHit, goodHit := 0, 0
		for _, d := range rep.Diagnostics {
			if d.ID == "YF-NODE-001" && d.Path == "bad.mjs" {
				badHit++
			}
			if d.ID == "YF-NODE-001" && d.Path == "good.mjs" {
				goodHit++
			}
		}
		if badHit == 0 || goodHit != 0 {
			t.Fatalf("Node shell 判定不符: bad=%d good=%d %+v", badHit, goodHit, rep.Diagnostics)
		}
	})
}

// TestA13MjsAndTsCoverage 验证同一禁用调用在 .mjs 与 .ts 均被覆盖，且正式/迁移诊断分离。
func TestA13MjsAndTsCoverage(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "app.mjs", "export function f() { eval('1'); }\n")
	writeFile(t, dir, "app.ts", "export function g(): void { eval('1'); }\n")
	writeFile(t, dir, "tsconfig.json", TSCONFIG)
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"frontend-react\"]\n\n[project]\nname = \"web-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	rep := decodeReport(t, res.Stdout)
	found := map[string]int{}
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-JS-001" {
			found[d.Path]++
		}
	}
	if found["app.mjs"] == 0 || found["app.ts"] == 0 {
		t.Fatalf("mjs 与 ts 均应有 YF-JS-001 诊断: %+v", found)
	}
	partialSeen := false
	for _, c := range rep.Coverage {
		if c.ID == "YF-TS-003" && strings.Contains(c.Reason, "部分实现") {
			partialSeen = true
		}
	}
	if !partialSeen {
		t.Fatalf("部分实现的迁移/正式 tsc 分离应显式记录: %+v", rep.Coverage)
	}
}

// TestA14CppRules 验证危险复制、同名方法、注释、原地构造与堆分配。
func TestA14CppRules(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "service.cpp", `#include <string.h>
#include <new>

struct Packet {
  Packet() {}
  int x;
  void memcpy(const void *src, unsigned long n) { (void)src; (void)n; }
};

struct Plain { int x; };

void DangerousCopy(const void *src) {
  Packet p;
  memcpy(&p, src, sizeof p);
}

void SameNameMethod(Packet p, const void *src) {
  p.memcpy(src, sizeof(Packet));
}

void PlacementNew(void *buf) {
  Packet *p = new (buf) Packet();
  (void)p;
}

void HeapAlloc() {
  Packet *p = new Packet();
  delete p;
}

void NoteOnly() {
  // memcpy(&p, src, sizeof p);
  const char *s = "memcpy";
  (void)s;
}
`)
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"cpp\"]\n\n[project]\nname = \"cpp-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	rep := decodeReport(t, res.Stdout)
	var cpp3, cpp2 []int
	for _, d := range rep.Diagnostics {
		switch d.ID {
		case "YF-CPP-003":
			cpp3 = append(cpp3, d.Line)
		case "YF-CPP-002":
			cpp2 = append(cpp2, d.Line)
		}
	}
	if len(cpp3) != 1 {
		t.Fatalf("仅 DangerousCopy 应命中 YF-CPP-003，实际行 %v diagnostics=%+v", cpp3, rep.Diagnostics)
	}
	// CPP002 应命中 HeapAlloc 的 new，不命中 PlacementNew 与注释/字符串。
	if len(cpp2) == 0 {
		t.Fatalf("堆分配 new 应命中 YF-CPP-002: %+v", rep.Diagnostics)
	}
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-CPP-002" && (d.Line >= 18 && d.Line <= 22 || d.Line >= 28) {
			t.Fatalf("placement new/注释/字符串不应命中: %+v", d)
		}
	}
}

// TestA15RustScopes 验证测试范围排除、生产违规阻断、FFI 注释与 W 级别独立映射及 ABI 边界。
func TestA15RustScopes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "Cargo.toml", "[package]\nname = \"rustdemo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
	writeFile(t, dir, "src/lib.rs", `pub mod ffi;

pub fn prod(x: Option<i32>) -> i32 {
    x.unwrap()
}

pub fn idx(v: &[i32], i: usize) -> i32 {
    v[i]
}

#[cfg(test)]
mod tests {
    #[test]
    fn t() {
        let x: Option<i32> = Some(1);
        let _ = x.unwrap();
    }
}
`)
	writeFile(t, dir, "src/ffi.rs", `pub fn raw(p: *const u8) -> u8 {
    // SAFETY: 调用方保证指针有效。
    unsafe { *p }
}
`)
	writeFile(t, dir, "tests/smoke.rs", `#[test]
fn t() {
    let x: Option<i32> = Some(1);
    let _ = x.unwrap();
}
`)
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"rust\"]\n\n[project]\nname = \"rust-demo\"\ninclude = [\"**/*\"]\nexclude = []\n")
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	rep := decodeReport(t, res.Stdout)
	var unwrapLines []int
	idxWarn := false
	for _, d := range rep.Diagnostics {
		switch d.ID {
		case "YF-RS-001":
			unwrapLines = append(unwrapLines, d.Line)
		case "YF-RS-006":
			idxWarn = true
			if d.Severity != "warn" {
				t.Fatalf("YF-RS-006 应保持 warn 级别: %+v", d)
			}
		case "YF-RS-003":
			t.Fatalf("FFI 模块与测试中的 unsafe 不应命中纯业务模块规则: %+v", d)
		}
	}
	if len(unwrapLines) != 1 || unwrapLines[0] != 4 {
		t.Fatalf("仅生产 unwrap 应命中 YF-RS-001，实际 %v diagnostics=%+v", unwrapLines, rep.Diagnostics)
	}
	if !idxWarn {
		t.Fatalf("生产索引应命中 YF-RS-006: %+v", rep.Diagnostics)
	}
	if res.Exit != 1 {
		t.Fatalf("生产 error 违规应返回 1，实际 %d", res.Exit)
	}

	// 仅 W 级告警应返回 0，且不被意外升级。
	wdir := t.TempDir()
	writeFile(t, wdir, "Cargo.toml", "[package]\nname = \"warnonly\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
	writeFile(t, wdir, "src/lib.rs", "pub fn idx(v: &[i32], i: usize) -> i32 { v[i] }\n")
	writeFile(t, wdir, ".yofut.toml", "schema = 1\nextends = [\"rust\"]\n\n[project]\nname = \"rust-warn\"\ninclude = [\"**/*\"]\nexclude = []\n")
	updateLockOK(t, wdir)
	res = runYofut(t, wdir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", wdir)
	if res.Exit != 0 {
		t.Fatalf("仅 W 级告警应返回 0，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	if rep.Summary.Warn == 0 || rep.Summary.Error != 0 {
		t.Fatalf("W 级别映射不符: %+v", rep.Summary)
	}

	// 实际 ABI 边界回归（合成 Rust crate 的容量/空指针/越界测试）。
	adir := t.TempDir()
	writeFile(t, adir, "Cargo.toml", "[package]\nname = \"abi_demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
	writeFile(t, adir, "src/lib.rs", `#[no_mangle]
pub extern "C" fn fill(buf: *mut u8, cap: usize, len: usize) -> i32 {
    if buf.is_null() || len > cap {
        return -1;
    }
    let slice = unsafe {
        // SAFETY: 调用方保证 buf 指向 cap 字节可写内存，且 len <= cap。
        std::slice::from_raw_parts_mut(buf, len)
    };
    for b in slice {
        *b = 1;
    }
    0
}
`)
	writeFile(t, adir, "tests/abi.rs", `use abi_demo::fill;

#[test]
fn boundary() {
    let mut buf = [0u8; 4];
    unsafe {
        assert_eq!(fill(buf.as_mut_ptr(), 4, 4), 0);
        assert_eq!(fill(buf.as_mut_ptr(), 4, 5), -1);
        assert_eq!(fill(std::ptr::null_mut(), 4, 1), -1);
    }
    assert_eq!(buf, [1, 1, 1, 1]);
}
`)
	cmd := exec.Command("cargo", "test", "--offline")
	cmd.Dir = adir
	cmd.Env = setEnv(os.Environ(), "CARGO_TARGET_DIR", filepath.Join(adir, "target-test"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("合成 ABI 容量边界测试失败: %v\n%s", err, out)
	}
}

// TestA17ContractVectors 验证通用契约与黄金向量只读校验、单字节变更与版本/缺证据拒绝。
func TestA17ContractVectors(t *testing.T) {
	dir := t.TempDir()
	vector := []byte{1, 2, 3, 4}
	sum := sha256.Sum256(vector)
	digest := hex.EncodeToString(sum[:])
	writeFile(t, dir, "vectors/v.bin", string(vector))
	manifest := func(version int, digest string) string {
		return "schema = 1\nname = \"demo-wire\"\nversion = " + itoaTest(version) + "\n\n[[vectors]]\nname = \"valid\"\npath = \"vectors/v.bin\"\nsha256 = \"" + digest + "\"\nsize = 4\n"
	}
	writeFile(t, dir, "contract.toml", manifest(1, digest))
	res := runYofut(t, dir, nil, "contract", "verify", "--root", dir, "--manifest", "contract.toml", "--expect-version", "1")
	if res.Exit != 0 {
		t.Fatalf("合法契约应通过: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	// 单字节变更必须失败，且不自动更新预期文件或向量。
	writeFile(t, dir, "vectors/v.bin", string([]byte{1, 2, 3, 5}))
	beforeManifest := mustRead(t, filepath.Join(dir, "contract.toml"))
	res = runYofut(t, dir, nil, "contract", "verify", "--root", dir, "--manifest", "contract.toml", "--format", "json")
	if res.Exit != 2 {
		t.Fatalf("单字节变更应返回 2，实际 %d", res.Exit)
	}
	var obj struct {
		OK       bool     `json:"ok"`
		Problems []string `json:"problems"`
		ExitCode int      `json:"exitCode"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &obj); err != nil {
		t.Fatalf("契约 JSON 输出无效: %v %s", err, res.Stdout)
	}
	if obj.OK || obj.ExitCode != 2 || len(obj.Problems) == 0 {
		t.Fatalf("契约失败 JSON 不符: %+v", obj)
	}
	if after := mustRead(t, filepath.Join(dir, "contract.toml")); after != beforeManifest {
		t.Fatal("契约校验不得自动改写预期清单")
	}
	// 版本不符。
	writeFile(t, dir, "vectors/v.bin", string(vector))
	res = runYofut(t, dir, nil, "contract", "verify", "--root", dir, "--manifest", "contract.toml", "--expect-version", "2")
	if res.Exit != 2 {
		t.Fatalf("版本不符应返回 2，实际 %d", res.Exit)
	}
	// 缺少向量文件。
	if err := os.Remove(filepath.Join(dir, "vectors/v.bin")); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "contract", "verify", "--root", dir, "--manifest", "contract.toml")
	if res.Exit != 2 {
		t.Fatalf("缺少向量文件应返回 2，实际 %d", res.Exit)
	}
	// 未知字段拒绝。
	writeFile(t, dir, "contract.toml", manifest(1, digest)+"unknown_field = true\n")
	res = runYofut(t, dir, nil, "contract", "verify", "--root", dir, "--manifest", "contract.toml")
	if res.Exit != 2 {
		t.Fatalf("未知字段应返回 2，实际 %d", res.Exit)
	}
}

// itoaTest 将小整数转为十进制字符串（测试辅助）。
func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
