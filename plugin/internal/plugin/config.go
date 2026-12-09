package plugin

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultProxyURL            = "http://127.0.0.1:17890"
	DefaultUpstreamBaseURL     = "https://chatgpt.com/backend-api/codex"
	DefaultClientVersion       = "0.999.0"
	DefaultOriginator          = "codex-tui"
	DefaultUserAgent           = "codex-tui/0.166.0 (Mac OS 26.5.2; arm64) iTerm.app/3.6.11 (codex-tui; 0.166.0)"
	DefaultInstructions        = "You are a helpful assistant."
	DefaultConcurrency         = 4
	DefaultTimeoutSeconds      = 180
	DefaultStateFile           = "plugins/cpa-codex-probe-state.json"
	MaxConcurrency             = 16
	MinTimeoutSeconds          = 10
	MaxTimeoutSeconds          = 600
	MaxHistoryRuns             = 20
	MaxPresets                 = 30
)

var ValidReasoningEfforts = []string{
	"",
	"none",
	"minimal",
	"low",
	"medium",
	"high",
	"xhigh",
	"max",
	"ultra",
}

var FallbackCodexModels = []string{
	"gpt-6.2-astra",
	"gpt-6.2-sol",
	"gpt-6-astra",
	"gpt-6-sol",
	"gpt-6.1-sol",
	"gpt-6.1-terra",
	"gpt-6-luna",
	"gpt-6-chat-thinking",
	"gpt-5.6-sol",
	"gpt-5.6-terra",
	"gpt-5.6-luna",
	"gpt-reserve",
	"codex-auto-review",
}

type Config struct {
	Enabled             bool   `yaml:"enabled" json:"enabled"`
	Debug               bool   `yaml:"debug" json:"debug"`
	ProxyURL            string `yaml:"proxy_url" json:"proxy_url"`
	UpstreamBaseURL     string `yaml:"upstream_base_url" json:"upstream_base_url"`
	ClientVersion       string `yaml:"client_version" json:"client_version"`
	Originator          string `yaml:"originator" json:"originator"`
	UserAgent           string `yaml:"user_agent" json:"user_agent"`
	DefaultInstructions string `yaml:"default_instructions" json:"default_instructions"`
	Concurrency         int    `yaml:"concurrency" json:"concurrency"`
	TimeoutSeconds      int    `yaml:"timeout_seconds" json:"timeout_seconds"`
	StateFile           string `yaml:"state_file" json:"state_file"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:             false,
		Debug:               false,
		ProxyURL:            DefaultProxyURL,
		UpstreamBaseURL:     DefaultUpstreamBaseURL,
		ClientVersion:       DefaultClientVersion,
		Originator:          DefaultOriginator,
		UserAgent:           DefaultUserAgent,
		DefaultInstructions: DefaultInstructions,
		Concurrency:         DefaultConcurrency,
		TimeoutSeconds:      DefaultTimeoutSeconds,
		StateFile:           DefaultStateFile,
	}
}

func DecodeConfig(raw []byte) (Config, error) {
	cfg := DefaultConfig()
	if len(bytes.TrimSpace(raw)) > 0 {
		doc := struct {
			Config   `yaml:",inline"`
			Priority int       `yaml:"priority"`
			Store    yaml.Node `yaml:"store"`
		}{Config: cfg}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		if err := dec.Decode(&doc); err != nil {
			return Config{}, fmt.Errorf("parse plugin config: %w", err)
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return Config{}, fmt.Errorf("plugin config must be a single YAML document")
		}
		cfg = doc.Config
	}
	return cfg.Normalized(), nil
}

func (c Config) Normalized() Config {
	c.ProxyURL = strings.TrimSpace(c.ProxyURL)
	c.UpstreamBaseURL = strings.TrimRight(strings.TrimSpace(c.UpstreamBaseURL), "/")
	if c.UpstreamBaseURL == "" {
		c.UpstreamBaseURL = DefaultUpstreamBaseURL
	}
	c.ClientVersion = strings.TrimSpace(c.ClientVersion)
	if c.ClientVersion == "" {
		c.ClientVersion = DefaultClientVersion
	}
	c.Originator = strings.TrimSpace(c.Originator)
	if c.Originator == "" {
		c.Originator = DefaultOriginator
	}
	c.UserAgent = strings.TrimSpace(c.UserAgent)
	if c.UserAgent == "" {
		c.UserAgent = DefaultUserAgent
	}
	c.DefaultInstructions = strings.TrimSpace(c.DefaultInstructions)
	if c.DefaultInstructions == "" {
		c.DefaultInstructions = DefaultInstructions
	}
	c.StateFile = strings.TrimSpace(c.StateFile)
	if c.StateFile == "" {
		c.StateFile = DefaultStateFile
	}
	c.Concurrency = ClampConcurrency(c.Concurrency)
	c.TimeoutSeconds = ClampTimeout(c.TimeoutSeconds)
	return c
}

func ClampConcurrency(v int) int {
	if v < 1 {
		return DefaultConcurrency
	}
	if v > MaxConcurrency {
		return MaxConcurrency
	}
	return v
}

func ClampTimeout(v int) int {
	if v < MinTimeoutSeconds {
		return DefaultTimeoutSeconds
	}
	if v > MaxTimeoutSeconds {
		return MaxTimeoutSeconds
	}
	return v
}

func NormalizeReasoningEffort(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "default" {
		v = ""
	}
	for _, allowed := range ValidReasoningEfforts {
		if v == allowed {
			return v, true
		}
	}
	return "", false
}
