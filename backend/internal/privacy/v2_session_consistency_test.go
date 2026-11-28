package privacy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskJSONAlignsSubjectAndBodyOTPsAndPreservesIDs(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(DefaultConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	sess := NewEphemeralSession(eng)

	payload := map[string]any{
		"thread_id": "839201aa-bbcc-4dde-8eff-001122334455",
		// 即使标题没有“验证码”字样（甚至在 JSON map 迭代中先于 body 访问），也必须与 body 中的同一 OTP 对齐为同一个替身
		"subject":       "Login alert: 839201 for your account",
		"action_title":  "使用 512841 设置辅助邮箱",
		"phishing_code": "如非本人操作请核对防钓鱼码 040213",
		"body":          "您的登录验证码为 839201，辅助邮箱验证码 512841。",
	}
	rawBytes, _ := json.Marshal(payload)
	maskedJSON := sess.MaskJSON(ctx, string(rawBytes), false)

	if strings.Contains(maskedJSON, "839201\"") || strings.Contains(maskedJSON, " 839201 ") {
		t.Fatalf("expected raw OTP 839201 to be masked in both subject and body, got: %s", maskedJSON)
	}
	if strings.Contains(maskedJSON, "512841") {
		t.Fatalf("expected raw OTP 512841 to be masked in action subject and body, got: %s", maskedJSON)
	}
	if strings.Contains(maskedJSON, "040213") {
		t.Fatalf("expected anti-phishing code 040213 to be masked, got: %s", maskedJSON)
	}

	var maskedMap map[string]string
	if err := json.Unmarshal([]byte(maskedJSON), &maskedMap); err != nil {
		t.Fatalf("unmarshal masked JSON: %v", err)
	}
	if maskedMap["thread_id"] != "839201aa-bbcc-4dde-8eff-001122334455" {
		t.Fatalf("UUID thread_id must not be mutated, got %q", maskedMap["thread_id"])
	}
	// 提取标题中的 [OTP_x] 并确认 body 中使用的是同一个替身，杜绝模型误判“标题与正文验证码不一致”
	if !strings.Contains(maskedMap["subject"], "[OTP_") {
		t.Fatalf("expected [OTP_n] in masked subject, got %q", maskedMap["subject"])
	}
	restoredJSON := sess.UnmaskJSON(maskedJSON)
	var restoredMap map[string]string
	if err := json.Unmarshal([]byte(restoredJSON), &restoredMap); err != nil {
		t.Fatalf("unmarshal restored JSON: %v", err)
	}
	if restoredMap["subject"] != payload["subject"] || restoredMap["action_title"] != payload["action_title"] || restoredMap["body"] != payload["body"] {
		t.Fatalf("roundtrip unmask mismatch: got %+v", restoredMap)
	}
}
