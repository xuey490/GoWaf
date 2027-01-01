package guard

import (
	"encoding/base64"
	"testing"
)

func encEnv(t *testing.T, m map[string]any) string {
	t.Helper()
	b, err := jsonMarshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func jsonMarshal(v any) ([]byte, error) {
	// 避免引入额外依赖：用 encoding/json 的薄封装
	return jsonMarshalImpl(v)
}

// TestCheckBehaviorSignal 验证行为信号判定：真人有交互/无交互但耗时正常通过；
// 缺失字段、伪造轨迹（有移动无距离）、瞬时无交互解 PoW 被拒。
func TestCheckBehaviorSignal(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]any
		want bool
	}{
		{"真人有鼠标移动", map[string]any{"bm": 12, "bd": 240.5, "bk": 0, "bc": 1, "bs": 0, "pt": 900}, true},
		{"仅键盘输入", map[string]any{"bm": 0, "bd": 0, "bk": 8, "bc": 0, "bs": 0, "pt": 700}, true},
		{"无交互但耗时正常", map[string]any{"bm": 0, "bd": 0, "bk": 0, "bc": 0, "bs": 0, "pt": 2000}, true},
		{"无交互且瞬时完成（脚本）", map[string]any{"bm": 0, "bd": 0, "bk": 0, "bc": 0, "bs": 0, "pt": 300}, false},
		{"有移动但距离为 0（伪造）", map[string]any{"bm": 5, "bd": 0, "bk": 0, "bc": 0, "bs": 0, "pt": 2000}, false},
		{"缺字段（旧页面）", map[string]any{"pt": 2000}, false},
		{"负值", map[string]any{"bm": -1, "bd": 0, "bk": 0, "bc": 0, "bs": 0, "pt": 2000}, false},
		{"荒谬距离", map[string]any{"bm": 1, "bd": 2e9, "bk": 0, "bc": 0, "bs": 0, "pt": 2000}, false},
	}
	for _, c := range cases {
		if got := CheckBehaviorSignal(encEnv(t, c.m)); got != c.want {
			t.Errorf("%s: 期望 %v 实际 %v", c.name, c.want, got)
		}
	}
	if CheckBehaviorSignal("") {
		t.Error("空串应不通过")
	}
	if CheckBehaviorSignal("not-base64!!") {
		t.Error("非法 base64 应不通过")
	}
}

// TestVerifyCaptchaToken 验证第三方验证码复用的 IP 绑定令牌校验。
func TestVerifyCaptchaToken(t *testing.T) {
	c := NewChallenger([]byte("secret-key-for-test-0123456789abcd"), 30*timeMinute())
	now := timeNow()
	tok, _ := c.CaptchaToken("203.0.113.9", now)
	if !c.VerifyCaptchaToken(tok, "203.0.113.9", now) {
		t.Fatal("合法令牌校验失败")
	}
	if c.VerifyCaptchaToken(tok, "203.0.113.10", now) {
		t.Fatal("换 IP 不应通过")
	}
	if c.VerifyCaptchaToken(tok, "203.0.113.9", now.Add(10*timeMinute())) {
		t.Fatal("过期令牌不应通过")
	}
	if c.VerifyCaptchaToken("bad.token", "203.0.113.9", now) {
		t.Fatal("非法令牌不应通过")
	}
}
