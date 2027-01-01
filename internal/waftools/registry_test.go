package waftools

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRegistryLookupAndList(t *testing.T) {
	Register(Def{Name: "test_probe", Description: "测试", InputSchema: `{}`, Risk: RiskLow,
		Handler: func(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		}})
	defer func() {
		mu.Lock()
		delete(registry, "test_probe")
		for i, n := range order {
			if n == "test_probe" {
				order = append(order[:i], order[i+1:]...)
				break
			}
		}
		mu.Unlock()
	}()
	d, ok := Lookup("test_probe")
	if !ok || d.Risk != RiskLow {
		t.Fatal("lookup 失败")
	}
	out, err := d.Handler(context.Background(), &Env{}, nil)
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("handler: %v %s", err, out)
	}
	found := false
	for _, d := range List() {
		if d.Name == "waf_events" {
			found = true
		}
	}
	if !found {
		t.Fatal("内置工具未注册")
	}
}
