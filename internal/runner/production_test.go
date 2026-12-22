package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
)

func exerciseRule(t *testing.T, engine, check string, params map[string]any, sources map[string]string) Result {
	t.Helper()
	root := t.TempDir()
	for name, src := range sources {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := &catalog.Rule{ID: "EX-API-001", Scope: "production", Engine: engine, Check: check, Status: "implemented", Params: params}
	return Run(context.Background(), Options{Mode: "check", Root: root, Config: &config.Config{Project: config.Project{Include: []string{"**/*"}}}, Selection: &catalog.Selection{Rules: []catalog.SelectedRule{{Rule: r, Severity: "error"}}}})
}

func TestLocalDirectJSCalls(t *testing.T) {
	src := map[string]string{"view.ts": "function read(){}; api.read(); read(); other.read(); // read()", "other.mjs": "console.log('read()');", "helper.spec.ts": "read();"}
	params := map[string]any{"symbols": []string{"api.read", "read"}}
	res := exerciseRule(t, "js.ast", "local.js.deny-call", params, src)
	if len(res.Failures) != 0 || len(res.Diagnostics) != 2 {
		t.Fatalf("%+v", res)
	}
	for _, d := range res.Diagnostics {
		if d.Path != "view.ts" {
			t.Fatal(d)
		}
	}
	for _, bad := range []map[string]any{nil, {"symbols": []string{"*"}}, {"symbols": []string{"read"}, "unknown": true}} {
		if len(exerciseRule(t, "js.ast", "local.js.deny-call", bad, src).Failures) == 0 {
			t.Fatal("错误参数未拒绝")
		}
	}
	if len(exerciseRule(t, "js.ast", "local.go.deny-call", params, src).Failures) == 0 {
		t.Fatal("引擎错配未拒绝")
	}
}

func TestProductionLogScope(t *testing.T) {
	src := map[string]string{"handler.go": "package p\nfunc show(token string){log.Println(token); _=fmt.Sprintf(\"%s\",token)}", "handler_test.go": "package p\nfunc test(token string){log.Println(token)}"}
	res := exerciseRule(t, "base.policy", "base.sensitive-output", nil, src)
	if len(res.Failures) > 0 || len(res.Diagnostics) != 1 || res.Diagnostics[0].Path != "handler.go" {
		t.Fatalf("%+v", res)
	}
}

func TestRustExternalTestModule(t *testing.T) {
	for _, tc := range []struct {
		parent string
		want   int
	}{{"#[cfg(test)]\nmod tests;", 0}, {"mod tests;", 1}} {
		res := exerciseRule(t, "rust.diag", "rust.unsafe-module", nil, map[string]string{"lib.rs": tc.parent, "tests.rs": "unsafe fn demo() {}"})
		if len(res.Failures) > 0 || len(res.Diagnostics) != tc.want {
			t.Fatalf("%+v", res)
		}
	}
}
