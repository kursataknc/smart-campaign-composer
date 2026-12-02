package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func clearLLMEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"LLM_MODE", "ANTHROPIC_API_KEY", "LLM_MODEL", "LLM_MAX_TOKENS", "LLM_EFFORT", "LLM_TOOL_CHOICE", "LLM_TIMEOUT_SECONDS"} {
		t.Setenv(k, "")
	}
}

func TestLoadLLM_DefaultsToMock(t *testing.T) {
	clearLLMEnv(t)
	c, err := LoadLLM()
	if err != nil {
		t.Fatal(err)
	}
	want := LLM{Mode: "mock", Model: "claude-sonnet-5-5", MaxTokens: 8192, Effort: "medium", ToolChoice: "auto", Timeout: 60 * time.Second}
	if c != want {
		t.Fatalf("defaults = %+v, want %+v", c, want)
	}
}

func TestLoadLLM_ReadsEverything(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("LLM_MODE", "anthropic")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-x")
	t.Setenv("LLM_MODEL", "claude-haiku-5-5")
	t.Setenv("LLM_MAX_TOKENS", "2048")
	t.Setenv("LLM_EFFORT", "low")
	t.Setenv("LLM_TOOL_CHOICE", "forced")
	t.Setenv("LLM_TIMEOUT_SECONDS", "15")
	c, err := LoadLLM()
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != "anthropic" || c.APIKey != "sk-ant-x" || c.Model != "claude-haiku-5-5" || c.MaxTokens != 2048 || c.Effort != "low" || c.ToolChoice != "forced" || c.Timeout != 15*time.Second {
		t.Fatalf("cfg = %+v", c)
	}
}

func TestLoadLLM_AnthropicNeedsKey(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("LLM_MODE", "anthropic")
	_, err := LoadLLM()
	if err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "   ")
	if _, err := LoadLLM(); err == nil {
		t.Fatalf("a blank key is no key")
	}
}

func TestLoadLLM_MockIgnoresMissingKey(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("LLM_MODE", "mock")
	if _, err := LoadLLM(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadLLM_RejectsBadValues(t *testing.T) {
	for _, tc := range []struct{ name, key, val string }{
		{"mode", "LLM_MODE", "gpt"},
		{"effort", "LLM_EFFORT", "extreme"},
		{"tool choice", "LLM_TOOL_CHOICE", "any"},
		{"max tokens text", "LLM_MAX_TOKENS", "lots"},
		{"max tokens zero", "LLM_MAX_TOKENS", "0"},
		{"max tokens negative", "LLM_MAX_TOKENS", "-5"},
		{"timeout text", "LLM_TIMEOUT_SECONDS", "soon"},
		{"timeout zero", "LLM_TIMEOUT_SECONDS", "0"},
		{"timeout huge", "LLM_TIMEOUT_SECONDS", "999999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearLLMEnv(t)
			t.Setenv(tc.key, tc.val)
			_, err := LoadLLM()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("err = %v, want one naming %s", err, tc.key)
			}
		})
	}
}

func TestLLMConfig_NeverPrintsKey(t *testing.T) {
	c := LLM{Mode: "anthropic", APIKey: "sk-ant-very-secret", Model: "m"}
	for _, out := range []string{fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%s", c), fmt.Sprintf("%#v", c), fmt.Sprint(&c)} {
		if strings.Contains(out, "very-secret") {
			t.Fatalf("key leaked: %s", out)
		}
	}
}
