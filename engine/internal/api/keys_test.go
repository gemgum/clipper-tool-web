package api

import (
	"strings"
	"testing"
)

// Daftar kunci: status & 4 huruf terakhir saja, kunci pendek tanpa potongan,
// Gemini juga untuk transkripsi, dan isi kunci tidak pernah ikut.
func TestAPIKeysNeverLeakTheKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-secret-value-wxyz")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("SERPER_API_KEY", "serper-key-0123456789")
	t.Setenv("LLM_API_KEY", "")
	by := map[string]keyInfo{}
	for _, k := range apiKeys() {
		by[k.ID] = k
		if k.Tail != "" && strings.Contains("sk-ant-secret-value-wxyz", k.Tail) && len(k.Tail) != 4 {
			t.Fatalf("tail too long: %+v", k)
		}
	}
	if c := by["claude"]; !c.Set || c.Tail != "wxyz" || c.Env != "ANTHROPIC_API_KEY" {
		t.Fatalf("claude %+v", c)
	}
	if g := by["gemini"]; g.Set || len(g.Use) != 2 || g.Use[1] != "transcribe" {
		t.Fatalf("gemini %+v", g)
	}
	t.Setenv("CUSTOM_API_KEY", "short")
	if c := apiKeysByID()["custom"]; !c.Set || c.Tail != "" {
		t.Fatalf("short key must have no tail: %+v", c)
	}
	if _, ok := by["ollama"]; ok {
		t.Fatal("local engine without a key must not be listed")
	}
	for _, other := range []string{"serper", "sociavault", "cobalt"} {
		if _, ok := by[other]; ok {
			t.Fatalf("%s is not an AI engine key", other)
		}
	}
}

func apiKeysByID() map[string]keyInfo {
	by := map[string]keyInfo{}
	for _, k := range apiKeys() {
		by[k.ID] = k
	}
	return by
}
