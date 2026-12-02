package llm

import (
	"fmt"

	"smartcampaign/internal/config"
)

// New builds the Service for a configuration: the demo model in mock mode
// (no key, no network), the Anthropic transport otherwise. A recorder is
// required: an unaudited model call is not allowed.
func New(cfg config.LLM, rec Recorder) (*Service, error) {
	if rec == nil {
		return nil, fmt.Errorf("%w: a recorder is required", ErrConfig)
	}
	switch cfg.Mode {
	case "mock":
		return NewService(NewDemoModel(), rec, Config{Model: "demo"}), nil
	case "anthropic":
		m, err := NewAnthropicModel(cfg.APIKey, AnthropicOptions{
			Model:      cfg.Model,
			MaxTokens:  cfg.MaxTokens,
			Effort:     cfg.Effort,
			ToolChoice: cfg.ToolChoice,
			Timeout:    cfg.Timeout,
		})
		if err != nil {
			return nil, err
		}
		return NewService(m, rec, Config{Model: cfg.Model}), nil
	default:
		return nil, fmt.Errorf("%w: unknown LLM mode %q", ErrConfig, cfg.Mode)
	}
}
