package config

import (
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	MusicRoot    string       `toml:"music_root"`
	DBPath       string       `toml:"db_path"`
	MetaflacPath string       `toml:"metaflac_path"`
	Ollama       OllamaConfig `toml:"ollama"`
	Search       SearchConfig `toml:"search"`
	Tags         TagsConfig   `toml:"tags"`
}

type OllamaConfig struct {
	BaseURL        string `toml:"base_url"`
	APIKey         string `toml:"api_key"`
	Model          string `toml:"model"`
	TimeoutSeconds int    `toml:"timeout_seconds"`
}

type SearchConfig struct {
	Enabled         bool   `toml:"enabled"`
	MaxResults      int    `toml:"max_results"`
	MaxPagesToFetch int    `toml:"max_pages_to_fetch"`
	PageMaxChars    int    `toml:"page_max_chars"`
	TimeoutSeconds  int    `toml:"timeout_seconds"`
	UserAgent       string `toml:"user_agent"`
}

type TagsConfig struct {
	HoldTagKey   string `toml:"hold_tag_key"`
	HoldTagValue string `toml:"hold_tag_value"`
}

func Default() Config {
	return Config{
		MusicRoot:    `M:\Music\album`,
		DBPath:       "flac_tagger.db",
		MetaflacPath: "metaflac",
		Ollama: OllamaConfig{
			BaseURL:        "http://llama-server:11434",
			Model:          "auto",
			TimeoutSeconds: 180,
		},
		Search: SearchConfig{
			Enabled:         true,
			MaxResults:      5,
			MaxPagesToFetch: 3,
			PageMaxChars:    6000,
			TimeoutSeconds:  15,
			UserAgent:       "flac-tagger/0.1 (+https://github.com/letwir/flac_tagger)",
		},
		Tags: TagsConfig{
			HoldTagKey:   "TAGGER_STATUS",
			HoldTagValue: "HOLD",
		},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			if _, err := toml.DecodeFile(path, &cfg); err != nil {
				return cfg, err
			}
		} else if !os.IsNotExist(err) {
			return cfg, err
		}
	}

	if v := strings.TrimSpace(os.Getenv("FLAC_TAGGER_MUSIC_ROOT")); v != "" {
		cfg.MusicRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAC_TAGGER_DB_PATH")); v != "" {
		cfg.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAC_TAGGER_OLLAMA_URL")); v != "" {
		cfg.Ollama.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAC_TAGGER_OLLAMA_MODEL")); v != "" {
		cfg.Ollama.Model = v
	}
	if v := strings.TrimSpace(os.Getenv("FLAC_TAGGER_API_KEY")); v != "" {
		cfg.Ollama.APIKey = v
	} else if cfg.Ollama.APIKey == "" {
		if v := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); v != "" {
			cfg.Ollama.APIKey = v
		}
	}
	return cfg, nil
}
