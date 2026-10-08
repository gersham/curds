package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRouterTokenAndBackfill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[models.gpt-image-2.5]\nopenai_name = \"gpt-image-2.5-flare\"\n[models.flux-2-pro]\nreplicate_name = \"custom/model\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadOrCreateAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := ResolveModel(cfg, "gpt-image-2.5", "openrouter"); got != "openai/gpt-image-2.5-flare" {
		t.Fatal(got)
	}
	if cfg.Models["flux-2-pro"].OpenRouterName != "" {
		t.Fatal("custom model was overwritten")
	}
	env := func(string) string { return "environment" }
	dotenv := map[string]string{"OPENROUTER_API_KEY": "dotenv"}
	if got := ResolveToken("openrouter", cfg, dotenv, env); got != "dotenv" {
		t.Fatal(got)
	}
	cfg.Tokens.OpenRouter = "config"
	if got := ResolveToken("openrouter", cfg, dotenv, env); got != "config" {
		t.Fatal(got)
	}
	cfg.Tokens.OpenRouter = ""
	if got := ResolveToken("openrouter", cfg, nil, env); got != "environment" {
		t.Fatal(got)
	}
}

func TestBuiltinModelUpgradePreservesExplicitVersionsAndOverrides(t *testing.T) {
	cfg := &Config{DefaultModel: "custom-image", Models: map[string]ModelConfig{
		"gpt-image-2.5": {OpenAIName: "gpt-image-2.5-flare", OpenRouterName: "openai/gpt-image-2.5-flare"},
		"tts":           {ReplicateName: "google/gemini-3.1-flash-tts", OpenRouterName: "google/gemini-3.1-flash-tts-preview"},
		"nano-banana-2": {ReplicateName: "google/nano-banana-2", OpenRouterName: "google/gemini-3.1-flash-image"},
		"flux-2-pro":    {ReplicateName: "custom/pinned-model"},
	}}
	cfg.applyZeroDefaults()
	if cfg.DefaultModel != "custom-image" {
		t.Fatal("overwrote explicit default")
	}
	if got := ResolveModel(cfg, "gpt-image-2.5", "replicate"); got != "openai/gpt-image-2.5-flare" {
		t.Fatal(got)
	}
	if got := ResolveModel(cfg, "tts", "openrouter"); got != "google/gemini-3.8-flash-tts" {
		t.Fatal(got)
	}
	if got := ResolveModel(cfg, "nano-banana-2", "replicate"); got != "google/nano-banana-2" {
		t.Fatal("changed a version-pinned model", got)
	}
	if got := ResolveModel(cfg, "flux-2-pro", "replicate"); got != "custom/pinned-model" {
		t.Fatal("changed a custom override", got)
	}
	if cfg.Models["flux-2-pro"].OpenRouterName != "" {
		t.Fatal("introduced an unrelated fallback for a custom model")
	}
}

func TestPreferredProviderByModel(t *testing.T) {
	for _, tc := range []struct{ model, keys, want string }{
		{"gpt-image-2.5", "openrouter", "openrouter"},
		{"gpt-image-2.5", "replicate openrouter", "replicate"},
		{"gpt-image-2.5", "openai replicate openrouter", "openai"},
		{"gpt-image-2", "replicate openrouter", "replicate"},
		{"gpt-image-2", "openai replicate openrouter", "openai"},
		{"flux-2-pro", "openai openrouter", "openrouter"},
		{"flux-2-pro", "replicate openrouter", "replicate"},
		{"nano-banana-2", "openrouter", "openrouter"},
		{"seedance-2.5", "xai openrouter", "openrouter"},
		{"grok-imagine-video", "xai openrouter", "xai"},
		{"grok-imagine-video", "replicate openrouter", "openrouter"},
		{"tts", "elevenlabs openrouter", "openrouter"},
		{"tts", "replicate openrouter", "openrouter"},
		{"tts-gemini-3.1", "replicate openrouter", "replicate"},
		{"google/gemini-3.8-flash-tts", "replicate openrouter", "openrouter"},
		{"tts-minimax", "replicate openrouter", "replicate"},
		{"tts-elevenlabs", "replicate openrouter elevenlabs", "elevenlabs"},
		{"tts-elevenlabs", "replicate openrouter", "openrouter"},
		{"tts-elevenlabs", "openrouter", "openrouter"},
		{"tts-elevenlabs", "replicate", "replicate"},
		{"elevenlabs/v3", "replicate openrouter", "replicate"},
		{"music", "replicate openrouter elevenlabs", "elevenlabs"},
		{"music", "replicate openrouter", "replicate"},
		{"music-vocal", "openrouter", "replicate"},
		{"remove-bg", "openrouter", "replicate"},
		{"upscale", "openrouter", "replicate"},
		{"tts-openai", "openrouter", "openai"},
	} {
		t.Run(tc.model+"/"+tc.keys, func(t *testing.T) {
			cfg := &Config{}
			cfg.applyZeroDefaults()
			for _, key := range strings.Fields(tc.keys) {
				switch key {
				case "openai":
					cfg.Tokens.OpenAI = "key"
				case "openrouter":
					cfg.Tokens.OpenRouter = "key"
				case "replicate":
					cfg.Tokens.Replicate = "key"
				case "xai":
					cfg.Tokens.Xai = "key"
				case "elevenlabs":
					cfg.Tokens.ElevenLabs = "key"
				}
			}
			if got := PreferredProvider(cfg, tc.model, nil, nil); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
