// 本文件验证全部已实现/部分实现公共规则的正反合成夹具。
package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
)

// fixtureSetup 决定夹具运行使用的预设与包含模式。
func fixtureSetup(ruleID string) (preset string, include []string) {
	switch {
	case strings.HasPrefix(ruleID, "YF-BASE-"):
		if ruleID == "YF-BASE-003" {
			return "base", []string{"**/*.go"}
		}
		return "base", []string{"**/*"}
	case strings.HasPrefix(ruleID, "YF-GO-"), strings.HasPrefix(ruleID, "YF-DB-"):
		return "backend-go", []string{"**/*.go"}
	case strings.HasPrefix(ruleID, "YF-VUE-"):
		return "frontend-vue", []string{"**/*"}
	case strings.HasPrefix(ruleID, "YF-NODE-"):
		return "node", []string{"**/*"}
	case strings.HasPrefix(ruleID, "YF-TS-"), strings.HasPrefix(ruleID, "YF-JS-"), strings.HasPrefix(ruleID, "YF-WEB-"), strings.HasPrefix(ruleID, "YF-REACT-"):
		return "frontend-react", []string{"**/*"}
	case strings.HasPrefix(ruleID, "YF-C-"), strings.HasPrefix(ruleID, "YF-CPP-"):
		return "cpp", []string{"**/*"}
	case strings.HasPrefix(ruleID, "YF-RS-"):
		return "rust", []string{"**/*"}
	default:
		return "base", []string{"**/*"}
	}
}

// gormStubSource 返回合成本地 GORM 模块的根包桩代码，用于类型解析测试。
const gormStubSource = `package gorm

import "errors"

var ErrRecordNotFound = errors.New("record not found")

type DB struct {
	Error        error
	RowsAffected int64
}

func (db *DB) Raw(query interface{}, args ...interface{}) *DB    { return db }
func (db *DB) Exec(query interface{}, args ...interface{}) *DB   { return db }
func (db *DB) Where(query interface{}, args ...interface{}) *DB  { return db }
func (db *DB) Or(query interface{}, args ...interface{}) *DB     { return db }
func (db *DB) Not(query interface{}, args ...interface{}) *DB    { return db }
func (db *DB) Order(value interface{}) *DB                       { return db }
func (db *DB) Select(query interface{}, args ...interface{}) *DB { return db }
func (db *DB) Joins(query string, args ...interface{}) *DB       { return db }
func (db *DB) Table(name string, args ...interface{}) *DB        { return db }
func (db *DB) Expr(expr string, args ...interface{}) *DB         { return db }
func (db *DB) Model(value interface{}) *DB                       { return db }
func (db *DB) Limit(limit int) *DB                               { return db }
func (db *DB) Offset(offset int) *DB                             { return db }
func (db *DB) First(dest interface{}, conds ...interface{}) *DB  { return db }
func (db *DB) Take(dest interface{}, conds ...interface{}) *DB   { return db }
func (db *DB) Find(dest interface{}, conds ...interface{}) *DB   { return db }
func (db *DB) Save(value interface{}) *DB                        { return db }
func (db *DB) Create(value interface{}) *DB                      { return db }
func (db *DB) Update(column string, value interface{}) *DB       { return db }
func (db *DB) Updates(values interface{}) *DB                    { return db }
func (db *DB) Delete(value interface{}, conds ...interface{}) *DB { return db }
func (db *DB) Unscoped() *DB                                     { return db }
func (db *DB) SkipHooks(columns ...string) *DB                   { return db }
func (db *DB) AllowGlobalUpdate() *DB                            { return db }
func (db *DB) AutoMigrate(dst ...interface{}) error              { return nil }
func (db *DB) Transaction(fc func(tx *DB) error, opts ...interface{}) error {
	return fc(db)
}
`

// prepareFixtureProject 在临时目录创建合成项目、桩与规则配置。
func prepareFixtureProject(t *testing.T, ruleID, kind string, projectRoot string) {
	t.Helper()
	src := filepath.Join(repoRoot(t), "fixtures", ruleID, kind)
	preset, include := fixtureSetup(ruleID)
	switch {
	case strings.HasPrefix(ruleID, "YF-RS-"):
		writeFile(t, projectRoot, "Cargo.toml", "[package]\nname = \"fixture\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
		copyTree(t, src, projectRoot)
	case strings.HasPrefix(ruleID, "YF-DB-"):
		writeFile(t, projectRoot, "go.mod", "module gorm.io/gorm\n\ngo "+currentGoSeries()+"\n")
		writeFile(t, projectRoot, "gorm.go", gormStubSource)
		copyTreeStripIgnore(t, src, filepath.Join(projectRoot, "service"))
	default:
		writeFile(t, projectRoot, "go.mod", "module example.com/demo\n\ngo "+currentGoSeries()+"\n")
		copyTreeStripIgnore(t, src, projectRoot)
	}
	incJSON, _ := json.Marshal(include)
	writeFile(t, projectRoot, ".yofut.toml", "schema = 1\nextends = [\""+preset+"\"]\n\n[project]\nname = \"fixture\"\ninclude = "+string(incJSON)+"\nexclude = []\n")
}

// TestAllRuleFixtures 验证全部公共规则的正反夹具在真实二进制下命中与通过。
func TestAllRuleFixtures(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	for _, ruleID := range cat.RuleOrder {
		r := cat.Rules[ruleID]
		if r.Status != "implemented" && r.Status != "partial" {
			t.Fatalf("公共规则 %s 仍处于 %s 状态", ruleID, r.Status)
		}
		t.Run(ruleID, func(t *testing.T) {
			for _, kind := range []string{"hit", "pass"} {
				kind := kind
				t.Run(kind, func(t *testing.T) {
					dir := t.TempDir()
					prepareFixtureProject(t, ruleID, kind, dir)
					res := runYofut(t, dir, nil, "lock", "--update", "--root", dir)
					if res.Exit != 0 {
						t.Fatalf("夹具 %s/%s lock --update 失败: exit=%d stdout=%s stderr=%s", ruleID, kind, res.Exit, res.Stdout, res.Stderr)
					}
					res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
					rep := decodeReport(t, res.Stdout)
					count := 0
					for _, d := range rep.Diagnostics {
						if d.ID == ruleID {
							count++
						}
					}
					if kind == "hit" && count == 0 {
						t.Fatalf("命中夹具 %s 未产生诊断: exit=%d report=%s", ruleID, res.Exit, res.Stdout)
					}
					if kind == "pass" && count != 0 {
						t.Fatalf("通过夹具 %s 仍产生 %d 条诊断: %+v", ruleID, count, rep.Diagnostics)
					}
					if kind == "pass" && res.Exit != 0 {
						t.Fatalf("通过夹具 %s 检查未通过: exit=%d failures=%s diagnostics=%+v", ruleID, res.Exit, failureText(rep), rep.Diagnostics)
					}
				})
			}
		})
	}
}

// copyTreeStripIgnore 复制夹具并移除仅用于公共仓库跳过编译的 ignore 构建标签。
func copyTreeStripIgnore(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		content := strings.TrimPrefix(string(data), "//go:build ignore\n\n")
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, []byte(content), 0o644)
	})
	if err != nil {
		t.Fatalf("复制夹具失败: %v", err)
	}
}
