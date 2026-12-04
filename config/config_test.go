package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestLoadOrCreateAtCreatesDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.toml")

	cfg, created, err := LoadOrCreateAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected created=true on first run")
	}
	if cfg.DefaultModel != "nano-banana-2.1" {
		t.Errorf("DefaultModel: %q", cfg.DefaultModel)
	}
	if cfg.DefaultVideoModel != "seedance-2.5" {
		t.Errorf("DefaultVideoModel: %q", cfg.DefaultVideoModel)
	}
	if cfg.Output.Directory == "" {
		t.Errorf("Output.Directory empty")
	}
	if cfg.Output.Compression != 90 {
		t.Errorf("Output.Compression: %d", cfg.Output.Compression)
	}
	if _, ok := cfg.Models["gpt-image-2.5"]; !ok {
		t.Errorf("default model missing from Models map")
	}
	if cfg.Models["gpt-image-2.5"].OpenAIName != "gpt-image-2.5-flare" {
		t.Errorf("openai name: %q", cfg.Models["gpt-image-2.5"].OpenAIName)
	}
	if cfg.Models["gpt-image-2.5-sunburst"].OpenAIName != "gpt-image-2.5-sunburst" {
		t.Errorf("sunburst openai name: %q", cfg.Models["gpt-image-2.5-sunburst"].OpenAIName)
	}
	if cfg.Models["gpt-image-2"].ReplicateName != "openai/gpt-image-2" {
		t.Errorf("replicate name: %q", cfg.Models["gpt-image-2"].ReplicateName)
	}
	if cfg.Models["grok-imagine-video-1.5"].ReplicateName != "xai/grok-imagine-video-1.5" {
		t.Errorf("grok video replicate name: %q", cfg.Models["grok-imagine-video-1.5"].ReplicateName)
	}
	if cfg.Models["seedance-2.5"].ReplicateName != "bytedance/seedance-2.5" {
		t.Errorf("seedance-2.5 replicate name: %q", cfg.Models["seedance-2.5"].ReplicateName)
	}
	if cfg.Models["seedance-2"].ReplicateName != "bytedance/seedance-2.0" {
		t.Errorf("seedance replicate name: %q", cfg.Models["seedance-2"].ReplicateName)
	}
	if cfg.Models["remove-bg"].ReplicateName != "bria/remove-background" {
		t.Errorf("remove-bg replicate name: %q", cfg.Models["remove-bg"].ReplicateName)
	}
	if cfg.Models["tts"].ReplicateName != "google/gemini-3.1-flash-tts" {
		t.Errorf("tts replicate name: %q", cfg.Models["tts"].ReplicateName)
	}
	if cfg.Models["tts-minimax"].ReplicateName != "minimax/speech-2.8-hd" {
		t.Errorf("tts-minimax replicate name: %q", cfg.Models["tts-minimax"].ReplicateName)
	}
	if cfg.Models["upscale"].ReplicateName != "prunaai/p-image-upscale" {
		t.Errorf("upscale replicate name: %q", cfg.Models["upscale"].ReplicateName)
	}
	if cfg.Models["upscale-esrgan"].ReplicateName != "nightmareai/real-esrgan" {
		t.Errorf("upscale-esrgan replicate name: %q", cfg.Models["upscale-esrgan"].ReplicateName)
	}

	// Second call should NOT recreate.
	_, created2, err := LoadOrCreateAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if created2 {
		t.Fatal("expected created=false on second run")
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := `
# comment
OPENAI_API_KEY=sk-abc
export REPLICATE_API_TOKEN="r8_xyz"
QUOTED='single quoted'
EMPTY=
WITH_COMMENT=value # not stripped
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := LoadDotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if env["OPENAI_API_KEY"] != "sk-abc" {
		t.Errorf("OPENAI_API_KEY: %q", env["OPENAI_API_KEY"])
	}
	if env["REPLICATE_API_TOKEN"] != "r8_xyz" {
		t.Errorf("REPLICATE_API_TOKEN: %q", env["REPLICATE_API_TOKEN"])
	}
	if env["QUOTED"] != "single quoted" {
		t.Errorf("QUOTED: %q", env["QUOTED"])
	}
	if env["EMPTY"] != "" {
		t.Errorf("EMPTY: %q", env["EMPTY"])
	}
}

func TestLoadDotEnvMissing(t *testing.T) {
	env, err := LoadDotEnv(filepath.Join(t.TempDir(), "no-such"))
	if err != nil {
		t.Fatal(err)
	}
	if env != nil {
		t.Fatal("expected nil for missing file")
	}
}

func TestResolveTokenPriority(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{OpenAI: "from-config"}}
	dotenv := map[string]string{"OPENAI_API_KEY": "from-env-file"}
	getenv := func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "from-process-env"
		}
		return ""
	}

	// config wins
	if got := ResolveToken("openai", cfg, dotenv, getenv); got != "from-config" {
		t.Errorf("expected config, got %q", got)
	}
	// .env beats process env
	cfg.Tokens.OpenAI = ""
	if got := ResolveToken("openai", cfg, dotenv, getenv); got != "from-env-file" {
		t.Errorf("expected dotenv, got %q", got)
	}
	// process env as last resort
	delete(dotenv, "OPENAI_API_KEY")
	if got := ResolveToken("openai", cfg, dotenv, getenv); got != "from-process-env" {
		t.Errorf("expected process env, got %q", got)
	}
	// empty everywhere
	if got := ResolveToken("openai", cfg, nil, func(string) string { return "" }); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestResolveTokenXai(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{Xai: "from-config"}}
	if got := ResolveToken("xai", cfg, nil, func(string) string { return "" }); got != "from-config" {
		t.Errorf("xai config token: %q", got)
	}
	cfg.Tokens.Xai = ""
	getenv := func(k string) string {
		if k == "XAI_API_KEY" {
			return "from-env"
		}
		return ""
	}
	if got := ResolveToken("xai", cfg, nil, getenv); got != "from-env" {
		t.Errorf("xai env token: %q", got)
	}
}

func TestDetectProviderXaiFallback(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{Xai: "x"}}
	if got := DetectProvider(cfg, nil, func(string) string { return "" }); got != "xai" {
		t.Errorf("expected xai, got %q", got)
	}
}

func TestResolveModelXai(t *testing.T) {
	cfg := &Config{
		Models: map[string]ModelConfig{
			"grok-imagine-video": {XaiName: "grok-imagine-video"},
		},
	}
	if got := ResolveModel(cfg, "grok-imagine-video", "xai"); got != "grok-imagine-video" {
		t.Errorf("xai model: %q", got)
	}
}

func TestDetectProviderPrefersConfig(t *testing.T) {
	cfg := &Config{Provider: "replicate", Tokens: TokensConfig{OpenAI: "x"}}
	if got := DetectProvider(cfg, nil, func(string) string { return "" }); got != "replicate" {
		t.Errorf("config provider should win, got %q", got)
	}
}

func TestDetectProviderPrefersOpenAI(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{OpenAI: "x", Replicate: "y"}}
	if got := DetectProvider(cfg, nil, func(string) string { return "" }); got != "openai" {
		t.Errorf("expected openai, got %q", got)
	}
}

func TestExpandTilde(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := map[string]string{
		"~/Desktop/curds": filepath.Join(home, "Desktop", "curds"),
		"~":               home,
		"/tmp/x":          "/tmp/x",
		"./relative":      "./relative",
	}
	for in, want := range cases {
		if got := ExpandTilde(in); got != want {
			t.Errorf("ExpandTilde(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveModel(t *testing.T) {
	cfg := &Config{
		DefaultModel:      "gpt-image-2.5",
		DefaultVideoModel: "grok-imagine-video-1.5",
		Models: map[string]ModelConfig{
			"gpt-image-2.5":          {OpenAIName: "gpt-image-2.5-flare"},
			"gpt-image-2":            {OpenAIName: "gpt-image-2", ReplicateName: "openai/gpt-image-2"},
			"grok-imagine-video-1.5": {ReplicateName: "xai/grok-imagine-video-1.5"},
			"seedance-2":             {ReplicateName: "bytedance/seedance-2.0"},
		},
	}
	if got := ResolveModel(cfg, "", "openai"); got != "gpt-image-2.5-flare" {
		t.Errorf("openai default: %q", got)
	}
	if got := ResolveModel(cfg, "gpt-image-2", "openai"); got != "gpt-image-2" {
		t.Errorf("openai previous generation: %q", got)
	}
	// gpt-image-2.5 has no replicate mapping: the key passes through and the
	// CLI swaps it for the replicate default (curds.SelectDefaultModel), so a
	// replicate-only install does not send an OpenAI model id upstream.
	if got := ResolveModel(cfg, "", "replicate"); got != "gpt-image-2.5" {
		t.Errorf("replicate default: %q", got)
	}
	// Unknown key: passes through.
	if got := ResolveModel(cfg, "owner/custom-model:abc", "replicate"); got != "owner/custom-model:abc" {
		t.Errorf("passthrough: %q", got)
	}
	if got := ResolveModel(cfg, "seedance-2", "replicate"); got != "bytedance/seedance-2.0" {
		t.Errorf("seedance: %q", got)
	}
	if got := ResolveModel(cfg, cfg.DefaultVideoModel, "replicate"); got != "xai/grok-imagine-video-1.5" {
		t.Errorf("default video: %q", got)
	}
}

func TestGPTImageModelMappings(t *testing.T) {
	// Check the shipped TOML directly so backfill cannot hide a misspelled key.
	var shipped Config
	if _, err := toml.Decode(DefaultTOML, &shipped); err != nil {
		t.Fatal(err)
	}
	var backfilled Config
	backfilled.applyZeroDefaults()
	for _, tc := range []struct{ key, id string }{
		{"gpt-image-2.6", "gpt-image-2.6-flare"},
		{"gpt-image-2.6-sunburst", "gpt-image-2.6-sunburst"},
		{"sunburst", "gpt-image-2.6-sunburst"},
		{"gpt-image-latest", "gpt-image-2.6-flare"},
		{"gpt-image-2.5", "gpt-image-2.5-flare"},
		{"gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst"},
		{"gpt-image-2", "gpt-image-2"},
	} {
		for name, cfg := range map[string]*Config{"shipped": &shipped, "backfilled": &backfilled} {
			want := ModelConfig{OpenAIName: tc.id, ReplicateName: "openai/" + tc.id, OpenRouterName: "openai/" + tc.id}
			if got := cfg.Models[tc.key]; got != want {
				t.Errorf("%s model %q = %+v, want %+v", name, tc.key, got, want)
			}
		}
	}
}

func TestOpenRouterImageModelMappings(t *testing.T) {
	var shipped Config
	if _, err := toml.Decode(DefaultTOML, &shipped); err != nil {
		t.Fatal(err)
	}
	var backfilled Config
	backfilled.applyZeroDefaults()
	for key, want := range map[string]ModelConfig{
		"flux-3":              {ReplicateName: "black-forest-labs/flux-3-image", OpenRouterName: "black-forest-labs/flux-3-image"},
		"flux-3.1":            {OpenRouterName: "black-forest-labs/flux-3-1-image"},
		"mai-image-2.7":       {OpenRouterName: "microsoft/mai-image-2.7"},
		"mai-image-2.7-flash": {OpenRouterName: "microsoft/mai-image-2.7-flash"},
	} {
		for name, cfg := range map[string]*Config{"shipped": &shipped, "backfilled": &backfilled} {
			if got := cfg.Models[key]; got != want {
				t.Errorf("%s model %q = %+v, want %+v", name, key, got, want)
			}
		}
	}
}

func TestSunburstConfigUpgrade(t *testing.T) {
	old := builtinModels["gpt-image-2.5-sunburst"]
	current := builtinModels["gpt-image-2.6-sunburst"]
	custom := old
	custom.OpenRouterName = "custom/sunburst"
	for _, tc := range []struct {
		name        string
		input, want ModelConfig
	}{
		{"shipped three-provider alias", old, current},
		{"shipped OpenAI-only alias", ModelConfig{OpenAIName: old.OpenAIName}, current},
		{"custom provider binding", custom, custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{DefaultModel: "gpt-image-2.5", Models: map[string]ModelConfig{"sunburst": tc.input}}
			cfg.applyZeroDefaults()
			if got := cfg.Models["sunburst"]; got != tc.want {
				t.Errorf("sunburst = %+v, want %+v", got, tc.want)
			}
			if got := ResolveModel(&cfg, "", "openai"); got != "gpt-image-2.5-flare" {
				t.Errorf("configured default = %q, want gpt-image-2.5-flare", got)
			}
		})
	}
}

// gpt-image-latest tracks the newest Flare: a copy of any shipped versioned
// GPT Image binding moves to the current target; a custom binding stays.
func TestGPTImageLatestConfigUpgrade(t *testing.T) {
	current := builtinModels["gpt-image-2.6"]
	custom := ModelConfig{OpenAIName: "my-image-model"}
	for _, tc := range []struct {
		name        string
		input, want ModelConfig
	}{
		{"older shipped 2.5 binding", builtinModels["gpt-image-2.5"], current},
		{"current binding", current, current},
		{"custom binding", custom, custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Models: map[string]ModelConfig{"gpt-image-latest": tc.input}}
			cfg.applyZeroDefaults()
			if got := cfg.Models["gpt-image-latest"]; got != tc.want {
				t.Errorf("gpt-image-latest = %+v, want %+v", got, tc.want)
			}
		})
	}
	cfg := Config{DefaultModel: "gpt-image-latest"}
	cfg.applyZeroDefaults()
	for provider, want := range map[string]string{"openai": "gpt-image-2.6-flare", "replicate": "openai/gpt-image-2.6-flare", "openrouter": "openai/gpt-image-2.6-flare"} {
		if got := ResolveModel(&cfg, "", provider); got != want {
			t.Errorf("default gpt-image-latest on %s = %q, want %q", provider, got, want)
		}
	}
}

// A config file written before minimax-h3 existed must still resolve the key,
// otherwise -model minimax-h3 reaches Replicate as a raw name.
func TestApplyZeroDefaultsBackfillsBuiltinModels(t *testing.T) {
	cfg := &Config{
		Models: map[string]ModelConfig{
			"gpt-image-2": {OpenAIName: "custom-user-value"},
		},
	}
	cfg.applyZeroDefaults()
	if got := ResolveModel(cfg, "gpt-image-2.5", "openai"); got != "gpt-image-2.5-flare" {
		t.Errorf("backfilled gpt-image-2.5: %q", got)
	}
	if got := ResolveModel(cfg, "gpt-image-2.5-sunburst", "openai"); got != "gpt-image-2.5-sunburst" {
		t.Errorf("backfilled gpt-image-2.5-sunburst: %q", got)
	}
	if got := ResolveModel(cfg, "sunburst", "openai"); got != "gpt-image-2.6-sunburst" {
		t.Errorf("backfilled sunburst: %q", got)
	}
	if got := ResolveModel(cfg, "minimax-h3", "replicate"); got != "minimax/h3" {
		t.Errorf("backfilled minimax-h3: %q", got)
	}
	if got := ResolveModel(cfg, "kling-v3", "replicate"); got != "kwaivgi/kling-v3-video" {
		t.Errorf("backfilled kling-v3: %q", got)
	}
	if got := ResolveModel(cfg, "kling-avatar", "replicate"); got != "kwaivgi/kling-avatar-v2" {
		t.Errorf("backfilled kling-avatar: %q", got)
	}
	if got := ResolveModel(cfg, "lipsync", "replicate"); got != "sync/lipsync-2-pro" {
		t.Errorf("backfilled lipsync: %q", got)
	}
	if got := ResolveModel(cfg, "flux-2-pro", "replicate"); got != "black-forest-labs/flux-2-pro" {
		t.Errorf("backfilled flux-2-pro: %q", got)
	}
	if got := ResolveModel(cfg, "nano-banana-2", "replicate"); got != "google/nano-banana-2" {
		t.Errorf("backfilled nano-banana-2: %q", got)
	}
	if got := ResolveModel(cfg, "upscale-pro", "replicate"); got != "topazlabs/image-upscale" {
		t.Errorf("backfilled upscale-pro: %q", got)
	}
	if got := ResolveModel(cfg, cfg.DefaultVideoModel, "replicate"); got != "bytedance/seedance-2.5" {
		t.Errorf("backfilled default video: %q", got)
	}
	if got := ResolveModel(cfg, "upscale", "replicate"); got != "prunaai/p-image-upscale" {
		t.Errorf("backfilled upscale: %q", got)
	}
	if got := ResolveModel(cfg, "music", "replicate"); got != "elevenlabs/music" {
		t.Errorf("backfilled music: %q", got)
	}
	for _, key := range []string{"music-vocal", "minimax-music"} {
		if got := ResolveModel(cfg, key, "replicate"); got != "minimax/music-2.6" {
			t.Errorf("backfilled %s: %q", key, got)
		}
	}
	if got := ResolveModel(cfg, "sfx", "replicate"); got != "stability-ai/stable-audio-2.5" {
		t.Errorf("backfilled sfx: %q", got)
	}
	if got := ResolveModel(cfg, "tts", "replicate"); got != "google/gemini-3.1-flash-tts" {
		t.Errorf("backfilled tts: %q", got)
	}
	if got := ResolveModel(cfg, "tts-minimax", "replicate"); got != "minimax/speech-2.8-hd" {
		t.Errorf("backfilled tts-minimax: %q", got)
	}
	if got := ResolveModel(cfg, "upscale-esrgan", "replicate"); got != "nightmareai/real-esrgan" {
		t.Errorf("backfilled upscale-esrgan: %q", got)
	}
	if got := ResolveModel(cfg, "seedance-2.5", "replicate"); got != "bytedance/seedance-2.5" {
		t.Errorf("backfilled seedance-2.5: %q", got)
	}
	// User entries win over the builtin table.
	if got := ResolveModel(cfg, "gpt-image-2", "openai"); got != "custom-user-value" {
		t.Errorf("user override lost: %q", got)
	}
}

func TestDefaultTOMLParses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(DefaultTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadOrCreateAt(path)
	if err != nil {
		t.Fatal(err)
	}
	// Sanity-check that the embedded TOML survives a round-trip.
	if !strings.Contains(DefaultTOML, "[models.gpt-image-2]") {
		t.Errorf("default TOML missing models section")
	}
	if !strings.Contains(DefaultTOML, "[models.grok-imagine-video-1.5]") {
		t.Errorf("default TOML missing grok video model")
	}
	if !strings.Contains(DefaultTOML, "[models.grok-imagine-video]") {
		t.Errorf("default TOML missing native xai grok video model")
	}
	if m, ok := cfg.Models["grok-imagine-video"]; !ok || m.XaiName != "grok-imagine-video" {
		t.Errorf("native xai model not parsed: %+v", cfg.Models["grok-imagine-video"])
	}
	if !strings.Contains(DefaultTOML, "xai = \"\"") {
		t.Errorf("default TOML missing xai token field")
	}
	if !strings.Contains(DefaultTOML, "[models.seedance-2.5]") {
		t.Errorf("default TOML missing seedance 2.5 model")
	}
	if !strings.Contains(DefaultTOML, "[models.seedance-2]") {
		t.Errorf("default TOML missing seedance model")
	}
	if !strings.Contains(DefaultTOML, "[models.upscale]") {
		t.Errorf("default TOML missing upscale model")
	}
	if !strings.Contains(DefaultTOML, "[models.upscale-esrgan]") {
		t.Errorf("default TOML missing upscale-esrgan model")
	}
	if cfg.Models["upscale"].ReplicateName != "prunaai/p-image-upscale" {
		t.Errorf("upscale model not parsed: %+v", cfg.Models["upscale"])
	}
	if cfg.Models["upscale-esrgan"].ReplicateName != "nightmareai/real-esrgan" {
		t.Errorf("upscale-esrgan model not parsed: %+v", cfg.Models["upscale-esrgan"])
	}
	for _, section := range []string{"[models.music]", "[models.music-vocal]", "[models.sfx]",
		"[models.tts]", "[models.tts-minimax]"} {
		if !strings.Contains(DefaultTOML, section) {
			t.Errorf("default TOML missing %s", section)
		}
	}
	if cfg.Models["tts"].ReplicateName != "google/gemini-3.1-flash-tts" {
		t.Errorf("default tts model not parsed: %+v", cfg.Models["tts"])
	}
	if cfg.Models["tts-minimax"].ReplicateName != "minimax/speech-2.8-hd" {
		t.Errorf("tts-minimax not parsed: %+v", cfg.Models["tts-minimax"])
	}
	if cfg.Models["music"].ReplicateName != "elevenlabs/music" {
		t.Errorf("music model not parsed: %+v", cfg.Models["music"])
	}
	if cfg.Models["minimax-music"].ReplicateName != "minimax/music-2.6" {
		t.Errorf("minimax-music alias not parsed: %+v", cfg.Models["minimax-music"])
	}
	if cfg.Output.Directory == "" {
		t.Errorf("output directory missing after parse")
	}
}

// The elevenlabs token follows the same config > .env > env chain as the
// others, under ELEVENLABS_API_KEY.
func TestResolveTokenElevenLabs(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{ElevenLabs: "from-config"}}
	dotenv := map[string]string{"ELEVENLABS_API_KEY": "from-env-file"}
	getenv := func(k string) string {
		if k == "ELEVENLABS_API_KEY" {
			return "from-process-env"
		}
		return ""
	}
	if got := ResolveToken("elevenlabs", cfg, dotenv, getenv); got != "from-config" {
		t.Errorf("config should win, got %q", got)
	}
	cfg.Tokens.ElevenLabs = ""
	if got := ResolveToken("elevenlabs", cfg, dotenv, getenv); got != "from-env-file" {
		t.Errorf(".env should beat the process env, got %q", got)
	}
	if got := ResolveToken("elevenlabs", cfg, nil, getenv); got != "from-process-env" {
		t.Errorf("process env as last resort, got %q", got)
	}
	if got := ResolveToken("elevenlabs", cfg, nil, func(string) string { return "" }); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

// An elevenlabs token alone never makes ElevenLabs the general provider: it
// serves two models, picked per model by the CLI.
func TestDetectProviderIgnoresElevenLabs(t *testing.T) {
	cfg := &Config{Tokens: TokensConfig{ElevenLabs: "k"}}
	if got := DetectProvider(cfg, nil, func(string) string { return "" }); got != "" {
		t.Errorf("elevenlabs must not be auto-detected, got %q", got)
	}
}

// The default config ships an empty [tokens] elevenlabs entry, and a file
// that sets it parses into Tokens.ElevenLabs.
func TestElevenLabsTokenInConfigFile(t *testing.T) {
	if !strings.Contains(DefaultTOML, "elevenlabs = \"\"") {
		t.Error("DefaultTOML is missing the [tokens] elevenlabs entry")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[tokens]\nelevenlabs = \"sk_test\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadOrCreateAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tokens.ElevenLabs != "sk_test" {
		t.Errorf("Tokens.ElevenLabs: %q", cfg.Tokens.ElevenLabs)
	}
}
