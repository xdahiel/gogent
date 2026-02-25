package config

import (
	"errors"
	"os"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Config is the runtime configuration.
type Config struct {
	Addr                string         `toml:"addr"`
	SessionDBPath       string         `toml:"session_db_path"`
	DefaultModel        string         `toml:"default_model"`
	ModelContextWindows map[string]int `toml:"model_context_windows"`
	ContextThreshold    float64        `toml:"context_threshold"`
	KeepRecentMessages  int            `toml:"keep_recent_messages"`
	MaxReactRounds      int            `toml:"max_react_rounds"`
	OpenAI              OpenAIConfig   `toml:"openai"`
}

// OpenAIConfig contains OpenAI-compatible API settings.
type OpenAIConfig struct {
	BaseURL        string `toml:"base_url"`
	APIKey         string `toml:"api_key"`
	TimeoutSeconds int    `toml:"timeout_seconds"`
}

// Load reads configuration from a TOML file.
func Load(path string) (Config, error) {
	if path == "" {
		path = "config.toml"
	}

	cfg := defaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if err := cfg.normalize(); err != nil {
		return cfg, err
	}

	// Keep API key outside file when needed.
	if cfg.OpenAI.APIKey == "" {
		if envKey := os.Getenv("OPENAI_API_KEY"); envKey != "" {
			cfg.OpenAI.APIKey = envKey
		}
	}

	return cfg, nil
}

// ResolveContextWindow resolves context window size for model.
func (c Config) ResolveContextWindow(modelName string) int {
	if v, ok := c.ModelContextWindows[modelName]; ok {
		return v
	}
	if v, ok := c.ModelContextWindows[c.DefaultModel]; ok {
		return v
	}
	return 32000
}

// OpenAITimeout converts timeout seconds into time.Duration.
func (c Config) OpenAITimeout() time.Duration {
	seconds := c.OpenAI.TimeoutSeconds
	if seconds <= 0 {
		seconds = 90
	}
	return time.Duration(seconds) * time.Second
}

func defaultConfig() Config {
	return Config{
		Addr:                ":8080",
		SessionDBPath:       "data/gogent.db",
		DefaultModel:        "gpt-4o-mini",
		ContextThreshold:    0.80,
		KeepRecentMessages:  10,
		MaxReactRounds:      6,
		ModelContextWindows: defaultContextWindows(),
		OpenAI: OpenAIConfig{
			BaseURL:        "https://api.openai.com/v1",
			APIKey:         "",
			TimeoutSeconds: 90,
		},
	}
}

func defaultContextWindows() map[string]int {
	return map[string]int{
		"gpt-4o":       128000,
		"gpt-4o-mini":  128000,
		"gpt-4.1":      128000,
		"gpt-4.1-mini": 128000,
		"qwen-plus":    128000,
		"qwen-max":     128000,
	}
}

func (c *Config) normalize() error {
	if c.ModelContextWindows == nil {
		c.ModelContextWindows = defaultContextWindows()
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if c.SessionDBPath == "" {
		c.SessionDBPath = "data/gogent.db"
	}
	if c.DefaultModel == "" {
		c.DefaultModel = "gpt-4o-mini"
	}
	if c.ContextThreshold <= 0 || c.ContextThreshold >= 1 {
		c.ContextThreshold = 0.80
	}
	if c.KeepRecentMessages <= 0 {
		c.KeepRecentMessages = 10
	}
	if c.MaxReactRounds <= 0 {
		c.MaxReactRounds = 6
	}
	if c.OpenAI.BaseURL == "" {
		c.OpenAI.BaseURL = "https://api.openai.com/v1"
	}
	if c.OpenAI.TimeoutSeconds <= 0 {
		c.OpenAI.TimeoutSeconds = 90
	}
	if c.ModelContextWindows[c.DefaultModel] <= 0 {
		return errors.New("default_model must exist in model_context_windows with positive value")
	}
	return nil
}
