package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// LLM is the model layer's configuration. There is no temperature: the API no
// longer accepts sampling parameters (ADR-0005).
type LLM struct {
	// Mode is "mock" (default, built-in demo model, no key, no network) or "anthropic".
	Mode string
	// APIKey comes only from ANTHROPIC_API_KEY. It is redacted by String and LogValue.
	APIKey     string
	Model      string
	MaxTokens  int
	Effort     string
	ToolChoice string
	Timeout    time.Duration
}

// EffectiveModel is the model that actually answers: the built-in demo model in
// mock mode (LLM_MODEL names nothing then), LLM_MODEL otherwise.
func (c LLM) EffectiveModel() string {
	if c.Mode == "mock" {
		return "demo"
	}
	return c.Model
}

// String redacts the key so a configuration can be logged or printed.
func (c LLM) String() string {
	key := "unset"
	if c.APIKey != "" {
		key = "set"
	}
	return fmt.Sprintf("LLM{mode=%s model=%s max_tokens=%d effort=%s tool_choice=%s timeout=%s api_key=%s}",
		c.Mode, c.Model, c.MaxTokens, c.Effort, c.ToolChoice, c.Timeout, key)
}

// GoString keeps %#v from printing the key.
func (c LLM) GoString() string { return c.String() }

// LogValue keeps structured logging from printing the key.
func (c LLM) LogValue() slog.Value { return slog.StringValue(c.String()) }

const maxLLMTimeoutSeconds = 600

// LoadLLM reads the LLM_* variables and ANTHROPIC_API_KEY. Empty variables use
// the defaults: mock mode, claude-sonnet-5-5, 8192 max tokens, effort medium,
// tool choice auto, 60 s timeout. Every error names the variable.
func LoadLLM() (LLM, error) {
	c := LLM{
		Mode:       "mock",
		APIKey:     os.Getenv("ANTHROPIC_API_KEY"),
		Model:      "claude-sonnet-5-5",
		MaxTokens:  8192,
		Effort:     "medium",
		ToolChoice: "auto",
		Timeout:    60 * time.Second,
	}
	if v := os.Getenv("LLM_MODE"); v != "" {
		c.Mode = v
	}
	if c.Mode != "mock" && c.Mode != "anthropic" {
		return LLM{}, fmt.Errorf("config: LLM_MODE must be mock or anthropic, got %q", c.Mode)
	}
	if v := os.Getenv("LLM_MODEL"); v != "" {
		c.Model = v
	}
	if v := os.Getenv("LLM_EFFORT"); v != "" {
		c.Effort = v
	}
	switch c.Effort {
	case "low", "medium", "high", "xhigh", "max":
	default:
		return LLM{}, fmt.Errorf("config: LLM_EFFORT must be low, medium, high, xhigh or max, got %q", c.Effort)
	}
	if v := os.Getenv("LLM_TOOL_CHOICE"); v != "" {
		c.ToolChoice = v
	}
	if c.ToolChoice != "auto" && c.ToolChoice != "forced" {
		return LLM{}, fmt.Errorf("config: LLM_TOOL_CHOICE must be auto or forced, got %q", c.ToolChoice)
	}
	if v := os.Getenv("LLM_MAX_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return LLM{}, fmt.Errorf("config: LLM_MAX_TOKENS must be a positive integer, got %q", v)
		}
		c.MaxTokens = n
	}
	if v := os.Getenv("LLM_TIMEOUT_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxLLMTimeoutSeconds {
			return LLM{}, fmt.Errorf("config: LLM_TIMEOUT_SECONDS must be an integer from 1 to %d, got %q", maxLLMTimeoutSeconds, v)
		}
		c.Timeout = time.Duration(n) * time.Second
	}
	if c.Mode == "anthropic" && strings.TrimSpace(c.APIKey) == "" {
		return LLM{}, fmt.Errorf("config: ANTHROPIC_API_KEY is required when LLM_MODE=anthropic")
	}
	return c, nil
}
