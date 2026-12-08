// Package config loads and manages the curds TOML configuration.
//
// Configuration lives at $XDG_CONFIG_HOME/curds/config.toml (or
// ~/.config/curds/config.toml). The file is auto-created with defaults the
// first time curds runs.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// DefaultTOML is the literal content written when no config file exists.
const DefaultTOML = `# Curds image/video-generation config.
#
# Resolution priority:
#   API tokens:   config (this file) > .env in cwd > process env vars
#   Model params: CLI flag > config defaults

# Provider: "openai", "openrouter", "replicate", "xai", "elevenlabs", or "".
# Empty selects the most specific configured key for each model.
provider = ""

# Default model key (looked up in [models.<key>] below).
default_model = "nano-banana-3"

# Video model key used when output is mp4 and -model is omitted. Seedance 2.5
# leads on reference handling (30 images, 10 videos, 10 audios), multi-scene
# continuity, native audio and clips up to 30s; set "seedance-2" instead for
# 1080p. When neither Replicate nor OpenRouter has a token but xAI does,
# curds falls back to native "grok-imagine-video" (provider xai).
default_video_model = "seedance-2.5"

# Output settings.
[output]
# Files land here. Tilde expansion is supported.
directory = "~/Desktop/curds"
# Format used when -output has no extension and the model supports it.
format = "webp"
# Compression for webp/jpeg, 0-100 (OpenAI only).
compression = 90

# API tokens. Leave blank to defer to .env / env vars.
# openrouter fills in supported models when their more specific keys are absent.
# elevenlabs is optional: with it, -model tts-elevenlabs and -model music call
# the ElevenLabs API directly. Speech otherwise prefers OpenRouter v4,
# then Replicate v3; music falls back to Replicate.
[tokens]
openai = ""
replicate = ""
xai = ""
elevenlabs = ""
openrouter = ""

# Default image-gen parameters. Override via CLI flags.
[defaults]
quality = "auto"
aspect_ratio = "1:1"
background = "auto"
moderation = "auto"
number_of_images = 1

# Models. Each entry maps a logical key (used with -model) to the
# provider-specific model identifier. Add more as you go.

# GPT Image 2.6 Flare for fast iteration. This is curds' OpenAI default.
[models."gpt-image-2.6"]
openai_name = "gpt-image-2.6-flare"
replicate_name = "openai/gpt-image-2.6-flare"
openrouter_name = "openai/gpt-image-2.6-flare"

# Always the newest GPT Image Flare (now 2.6). Moves to each new version.
[models."gpt-image-latest"]
openai_name = "gpt-image-2.6-flare"
replicate_name = "openai/gpt-image-2.6-flare"
openrouter_name = "openai/gpt-image-2.6-flare"

# GPT Image 2.6 Sunburst for detailed work. -model sunburst is always the
# newest Sunburst.
[models."gpt-image-2.6-sunburst"]
openai_name = "gpt-image-2.6-sunburst"
replicate_name = "openai/gpt-image-2.6-sunburst"
openrouter_name = "openai/gpt-image-2.6-sunburst"
[models.sunburst]
openai_name = "gpt-image-2.6-sunburst"
replicate_name = "openai/gpt-image-2.6-sunburst"
openrouter_name = "openai/gpt-image-2.6-sunburst"

# Select GPT Image 2.5 explicitly with either versioned key.
[models."gpt-image-2.5"]
openai_name = "gpt-image-2.5-flare"
replicate_name = "openai/gpt-image-2.5-flare"
openrouter_name = "openai/gpt-image-2.5-flare"

[models."gpt-image-2.5-sunburst"]
openai_name = "gpt-image-2.5-sunburst"
replicate_name = "openai/gpt-image-2.5-sunburst"
openrouter_name = "openai/gpt-image-2.5-sunburst"

# Select the original GPT Image 2 with -model gpt-image-2.
[models.gpt-image-2]
openai_name = "gpt-image-2"
replicate_name = "openai/gpt-image-2"
openrouter_name = "openai/gpt-image-2"

# FLUX.2 [pro] via Replicate (-model flux-2-pro). Fast and cheap, with up to
# four reference images via -input-image. Sizes by -image-resolution
# (0.5mp/1mp/2mp/4mp) or -size WxH (256-2048 per edge).
[models.flux-2-pro]
replicate_name = "black-forest-labs/flux-2-pro"
openrouter_name = "black-forest-labs/flux.2-pro"

# Google Nano Banana 2 via Replicate (-model nano-banana-2). Strong character
# consistency and multi-image compositing; -image-resolution 1k/2k/4k.
# Emits png or jpeg only.
[models.nano-banana-2]
replicate_name = "google/nano-banana-2"
openrouter_name = "google/gemini-3.1-flash-image"

# Nano Banana 2.1 stays selectable. The older nano-banana-2 key remains
# pinned to that version.
[models.nano-banana-2.1]
replicate_name = "google/nano-banana-2.1"
openrouter_name = "google/gemini-nano-banana-2.1"

# Nano Banana 3 is the default image model. It adds 8k output and, on Replicate, -background transparent.
[models.nano-banana-3]
replicate_name = "google/nano-banana-3"
openrouter_name = "google/gemini-nano-banana-3"

# FLUX.3 has its own resolution tiers and up to 10 reference images.
[models.flux-3]
replicate_name = "black-forest-labs/flux-3-image"
openrouter_name = "black-forest-labs/flux-3-image"

# FLUX 3.1 improves on FLUX 3 at lower cost. OpenRouter only.
[models."flux-3.1"]
openrouter_name = "black-forest-labs/flux-3-1-image"

# MAI approaches GPT Image 2.6 Flare quality at much lower cost.
# Flash is the fast, low-cost tier. Both require OpenRouter.
[models."mai-image-2.7"]
openrouter_name = "microsoft/mai-image-2.7"
[models."mai-image-2.7-flash"]
openrouter_name = "microsoft/mai-image-2.7-flash"

# MiniMax H3 via Replicate (-model minimax-h3). Multimodal: text-to-video,
# first/last-frame image-to-video, and reference images/videos/audio.
# 4-15s at 768P or 2K.
[models.minimax-h3]
replicate_name = "minimax/h3"
openrouter_name = "minimax/hailuo-3"

# Native xAI Grok Imagine Video (provider xai). Supports text-to-video
# (image optional), reference images, 480p/720p, and durations up to 15s.
[models.grok-imagine-video]
xai_name = "grok-imagine-video"
openrouter_name = "x-ai/grok-imagine-video"

# Grok Imagine Video 1.5 via Replicate (image-to-video only, 480p/720p).
[models.grok-imagine-video-1.5]
replicate_name = "xai/grok-imagine-video-1.5"
openrouter_name = "x-ai/grok-imagine-video-1.5"

# Seedance 2.5 via Replicate (-model seedance-2.5). Default video model:
# text-to-video, first/last frame, up to 30 reference images, 10 reference
# videos, 10 reference audio clips, native synchronized audio, -1 or 4-30s,
# 480p/720p.
[models.seedance-2.5]
replicate_name = "bytedance/seedance-2.5"
openrouter_name = "bytedance/seedance-2.5"

# Seedance 2.0 via Replicate (-model seedance-2). Still selectable: the one
# Seedance with 1080p, and the narrower reference set (9 images, 3 videos,
# 3 audios) at 4-15s.
[models.seedance-2]
replicate_name = "bytedance/seedance-2.0"
openrouter_name = "bytedance/seedance-2.0"

# Kling Video 3.0 via Replicate (-model kling-v3). Text-to-video and
# image-to-video with start/end frames, native audio with lip-synced dialogue.
# -video-resolution maps to its mode: 720p=standard, 1080p=pro, 4k=4k.
[models.kling-v3]
replicate_name = "kwaivgi/kling-v3-video"
openrouter_name = "kwaivgi/kling-v3.0-std"

# Kling Avatar 2.0 via Replicate (-model kling-avatar). Talking head: one
# portrait (-input-image) plus one audio clip (-audio) become a lip-synced
# video. -prompt is optional (actions/emotion/camera); -video-resolution maps
# onto its mode: 720p=std, 1080p=pro (default). Audio is kept.
[models.kling-avatar]
replicate_name = "kwaivgi/kling-avatar-v2"

# Sync Labs lipsync-2-pro via Replicate (-model lipsync). Re-animates the mouth
# in an existing video (-input-video) to match an audio clip (-audio). No
# prompt. Optional -sync-mode, -sync-temperature, -active-speaker. Audio is kept.
[models.lipsync]
replicate_name = "sync/lipsync-2-pro"

# ElevenLabs Music via Replicate (-model music). Default music model: a score
# or loop from -prompt, instrumental by default (-instrumental=false for
# vocals), in mp3 or wav, honoring -duration exactly (5-300s). With an
# elevenlabs token it runs on the ElevenLabs API instead (music_v2_5, 3-600s).
[models.music]
replicate_name = "elevenlabs/music"

# MiniMax Music 2.6 via Replicate (-model music-vocal, alias minimax-music).
# A full song from -prompt and/or -lyrics (TEXT or @file.txt; [Verse]/[Chorus]
# tags welcome). Vocal by default. It ignores the requested length upstream, so
# -duration trims the result locally via ffmpeg when available.
[models.music-vocal]
replicate_name = "minimax/music-2.6"
[models.minimax-music]
replicate_name = "minimax/music-2.6"

# Stable Audio 2.5 via Replicate (-model sfx). Sound effects, ambience, and
# short music cues from -prompt, 1-190s (-duration, default 10), optional
# -seed. Returns its own container; curds reconciles it after download.
[models.sfx]
replicate_name = "stability-ai/stable-audio-2.5"

# Gemini TTS (-model tts): prefer 3.8 on OpenRouter, with 3.1 on
# Replicate as the fallback. The legacy model has: 30 voices, 70+ languages, and a natural-language style prompt
# (-instructions) steering tone, pace, and accent. Returns WAV; an mp3 -output
# is transcoded locally.
[models.tts]
replicate_name = "google/gemini-3.1-flash-tts"
openrouter_name = "google/gemini-3.8-flash-tts"

# Explicit Gemini versions. The general tts key prefers 3.8 on OpenRouter,
# falling back to 3.1 on Replicate when no OpenRouter key is configured.
[models.tts-gemini-3.8]
openrouter_name = "google/gemini-3.8-flash-tts"
[models.tts-gemini-3.8-lite]
openrouter_name = "google/gemini-3.8-flash-lite-tts"
[models.tts-gemini-3.1]
replicate_name = "google/gemini-3.1-flash-tts"
openrouter_name = "google/gemini-3.1-flash-tts-preview"

# MiniMax Speech 2.8 HD via Replicate (-model tts-minimax): natural narration
# from -prompt, with -voice (system or cloned id), -emotion, -speed, and
# -pitch, in mp3 or wav at 44.1 kHz.
[models.tts-minimax]
replicate_name = "minimax/speech-2.8-hd"
openrouter_name = "minimax/speech-2.8-hd"

# ElevenLabs v3 via Replicate (-model tts-elevenlabs). Expressive
# text-to-speech with -stability / -style per voice. The text is read verbatim:
# bracketed markers in it are spoken aloud, not interpreted. Returns mp3; a
# .wav -output is transcoded locally. With an elevenlabs token it runs on the
# ElevenLabs API instead (eleven_v4 by default, any voice id, audio tags
# interpreted); -provider replicate keeps it here.
[models.tts-elevenlabs]
replicate_name = "elevenlabs/v3"
openrouter_name = "elevenlabs/eleven-v4"

# OpenAI speech direct (-model tts-openai), served by the openai provider's
# POST /v1/audio/speech endpoint. gpt-4o-mini-tts accepts -instructions
# ("crisp British RP, dry") as well as -voice and -speed.
[models.tts-openai]
openai_name = "gpt-4o-mini-tts"

# OpenAI's earlier speech model (-model tts-1-hd), same endpoint, no
# -instructions knob.
[models.tts-1-hd]
openai_name = "tts-1-hd"

# Segmentation / background removal. Replicate-only. Returns a transparent
# PNG matching the input image's dimensions. Use with -input-image.
[models.remove-bg]
replicate_name = "bria/remove-background"

# Super-resolution / upscaling. Replicate-only. Returns a single upscaled PNG
# by default. Use with -input-image and -scale 1-8 (default 4). -face-enhance
# is not supported here — use -model upscale-pro or -model upscale-esrgan.
[models.upscale]
replicate_name = "prunaai/p-image-upscale"

# Real-ESRGAN (-model upscale-esrgan): the 2021-era upscaler, still the one
# with GFPGAN -face-enhance. -scale accepts 1-10 (default 4).
[models.upscale-esrgan]
replicate_name = "nightmareai/real-esrgan"

# Topaz Labs upscaler (-model upscale-pro). Modern alternative to Real-ESRGAN;
# -scale accepts 2, 4, or 6 (omit for enhance-only), -face-enhance allowed.
[models.upscale-pro]
replicate_name = "topazlabs/image-upscale"
`

// builtinModels are the model keys curds ships with. They are merged into a
// parsed config for any key the file does not define, keeping older config
// files working as new models land. Keep in sync with DefaultTOML.
var builtinModels = map[string]ModelConfig{
	"nano-banana-2.1":        {ReplicateName: "google/nano-banana-2.1", OpenRouterName: "google/gemini-nano-banana-2.1"},
	"nano-banana-3":          {ReplicateName: "google/nano-banana-3", OpenRouterName: "google/gemini-nano-banana-3"},
	"flux-3":                 {ReplicateName: "black-forest-labs/flux-3-image", OpenRouterName: "black-forest-labs/flux-3-image"},
	"flux-3.1":               {OpenRouterName: "black-forest-labs/flux-3-1-image"},
	"mai-image-2.7":          {OpenRouterName: "microsoft/mai-image-2.7"},
	"mai-image-2.7-flash":    {OpenRouterName: "microsoft/mai-image-2.7-flash"},
	"tts-gemini-3.8":         {OpenRouterName: "google/gemini-3.8-flash-tts"},
	"tts-gemini-3.8-lite":    {OpenRouterName: "google/gemini-3.8-flash-lite-tts"},
	"tts-gemini-3.1":         {ReplicateName: "google/gemini-3.1-flash-tts", OpenRouterName: "google/gemini-3.1-flash-tts-preview"},
	"gpt-image-2.6":          {OpenAIName: "gpt-image-2.6-flare", ReplicateName: "openai/gpt-image-2.6-flare", OpenRouterName: "openai/gpt-image-2.6-flare"},
	"gpt-image-2.6-sunburst": {OpenAIName: "gpt-image-2.6-sunburst", ReplicateName: "openai/gpt-image-2.6-sunburst", OpenRouterName: "openai/gpt-image-2.6-sunburst"},
	"gpt-image-2.5":          {OpenAIName: "gpt-image-2.5-flare", ReplicateName: "openai/gpt-image-2.5-flare", OpenRouterName: "openai/gpt-image-2.5-flare"},
	"gpt-image-2.5-sunburst": {OpenAIName: "gpt-image-2.5-sunburst", ReplicateName: "openai/gpt-image-2.5-sunburst", OpenRouterName: "openai/gpt-image-2.5-sunburst"},
	"gpt-image-latest":       {OpenAIName: "gpt-image-2.6-flare", ReplicateName: "openai/gpt-image-2.6-flare", OpenRouterName: "openai/gpt-image-2.6-flare"},
	"sunburst":               {OpenAIName: "gpt-image-2.6-sunburst", ReplicateName: "openai/gpt-image-2.6-sunburst", OpenRouterName: "openai/gpt-image-2.6-sunburst"},
	"gpt-image-2":            {OpenAIName: "gpt-image-2", ReplicateName: "openai/gpt-image-2", OpenRouterName: "openai/gpt-image-2"},
	"flux-2-pro":             {ReplicateName: "black-forest-labs/flux-2-pro", OpenRouterName: "black-forest-labs/flux.2-pro"},
	"nano-banana-2":          {ReplicateName: "google/nano-banana-2", OpenRouterName: "google/gemini-3.1-flash-image"},
	"minimax-h3":             {ReplicateName: "minimax/h3", OpenRouterName: "minimax/hailuo-3"},
	"kling-avatar":           {ReplicateName: "kwaivgi/kling-avatar-v2"},
	"lipsync":                {ReplicateName: "sync/lipsync-2-pro"},
	"kling-v3":               {ReplicateName: "kwaivgi/kling-v3-video", OpenRouterName: "kwaivgi/kling-v3.0-std"},
	"upscale-pro":            {ReplicateName: "topazlabs/image-upscale"},
	"grok-imagine-video":     {XaiName: "grok-imagine-video", OpenRouterName: "x-ai/grok-imagine-video"},
	"grok-imagine-video-1.5": {ReplicateName: "xai/grok-imagine-video-1.5", OpenRouterName: "x-ai/grok-imagine-video-1.5"},
	"seedance-2.5":           {ReplicateName: "bytedance/seedance-2.5", OpenRouterName: "bytedance/seedance-2.5"},
	"seedance-2":             {ReplicateName: "bytedance/seedance-2.0", OpenRouterName: "bytedance/seedance-2.0"},
	"remove-bg":              {ReplicateName: "bria/remove-background"},
	"music":                  {ReplicateName: "elevenlabs/music"},
	"music-vocal":            {ReplicateName: "minimax/music-2.6"},
	"minimax-music":          {ReplicateName: "minimax/music-2.6"},
	"sfx":                    {ReplicateName: "stability-ai/stable-audio-2.5"},
	"tts":                    {ReplicateName: "google/gemini-3.1-flash-tts", OpenRouterName: "google/gemini-3.8-flash-tts"},
	"tts-minimax":            {ReplicateName: "minimax/speech-2.8-hd", OpenRouterName: "minimax/speech-2.8-hd"},
	"tts-elevenlabs":         {ReplicateName: "elevenlabs/v3", OpenRouterName: "elevenlabs/eleven-v4"},
	"tts-openai":             {OpenAIName: "gpt-4o-mini-tts"},
	"tts-1-hd":               {OpenAIName: "tts-1-hd"},
	"upscale":                {ReplicateName: "prunaai/p-image-upscale"},
	"upscale-esrgan":         {ReplicateName: "nightmareai/real-esrgan"},
}

// Config is the parsed config file.
type Config struct {
	Provider          string                 `toml:"provider"`
	DefaultModel      string                 `toml:"default_model"`
	DefaultVideoModel string                 `toml:"default_video_model"`
	Output            OutputConfig           `toml:"output"`
	Tokens            TokensConfig           `toml:"tokens"`
	Defaults          DefaultsConfig         `toml:"defaults"`
	Models            map[string]ModelConfig `toml:"models"`

	// Path is the file the config was read from (for diagnostics).
	Path string `toml:"-"`
}

type OutputConfig struct {
	Directory   string `toml:"directory"`
	Format      string `toml:"format"`
	Compression int    `toml:"compression"`
}

type TokensConfig struct {
	OpenAI     string `toml:"openai"`
	Replicate  string `toml:"replicate"`
	Xai        string `toml:"xai"`
	ElevenLabs string `toml:"elevenlabs"`
	OpenRouter string `toml:"openrouter"`
}

type DefaultsConfig struct {
	Quality        string `toml:"quality"`
	AspectRatio    string `toml:"aspect_ratio"`
	Background     string `toml:"background"`
	Moderation     string `toml:"moderation"`
	NumberOfImages int    `toml:"number_of_images"`
}

type ModelConfig struct {
	OpenAIName     string `toml:"openai_name"`
	ReplicateName  string `toml:"replicate_name"`
	XaiName        string `toml:"xai_name"`
	OpenRouterName string `toml:"openrouter_name"`
}

// LoadOrCreate finds the config file, creating it with defaults if missing,
// then parses it.
func LoadOrCreate() (*Config, bool, error) {
	path, err := DefaultPath()
	if err != nil {
		return nil, false, err
	}
	return LoadOrCreateAt(path)
}

// LoadOrCreateAt is the same as LoadOrCreate but takes an explicit path.
// Returns the config, whether the file was created on this call, and any
// error.
func LoadOrCreateAt(path string) (*Config, bool, error) {
	created := false
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, false, fmt.Errorf("create config dir: %w", err)
		}
		if err := os.WriteFile(path, []byte(DefaultTOML), 0o600); err != nil {
			return nil, false, fmt.Errorf("write default config: %w", err)
		}
		created = true
	} else if err != nil {
		return nil, false, fmt.Errorf("stat config: %w", err)
	}

	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.Path = path
	cfg.applyZeroDefaults()
	return &cfg, created, nil
}

// isShippedGPTImageBinding reports whether b equals a built-in versioned GPT
// Image mapping, including the OpenAI-only sunburst binding shipped before
// v0.8.0.
func isShippedGPTImageBinding(b ModelConfig) bool {
	for _, key := range []string{"gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-sunburst", "gpt-image-2.6", "gpt-image-2.6-sunburst"} {
		m := builtinModels[key]
		if b == m || b == (ModelConfig{OpenAIName: m.OpenAIName}) {
			return true
		}
	}
	return false
}

// applyZeroDefaults fills in sensible values when a field is zero so the
// rest of the program can rely on them.
func (c *Config) applyZeroDefaults() {
	if c.DefaultModel == "" {
		c.DefaultModel = "nano-banana-3"
	}
	if c.DefaultVideoModel == "" {
		c.DefaultVideoModel = "seedance-2.5"
	}
	if c.Output.Directory == "" {
		c.Output.Directory = "~/Desktop/curds"
	}
	if c.Output.Format == "" {
		c.Output.Format = "webp"
	}
	if c.Output.Compression == 0 {
		c.Output.Compression = 90
	}
	if c.Defaults.Quality == "" {
		c.Defaults.Quality = "auto"
	}
	if c.Defaults.AspectRatio == "" {
		c.Defaults.AspectRatio = "1:1"
	}
	if c.Defaults.Background == "" {
		c.Defaults.Background = "auto"
	}
	if c.Defaults.Moderation == "" {
		c.Defaults.Moderation = "auto"
	}
	if c.Defaults.NumberOfImages == 0 {
		c.Defaults.NumberOfImages = 1
	}
	if c.Models == nil {
		c.Models = map[string]ModelConfig{}
	}
	// Backfill model keys added after the user's config file was written, so a
	// new default (or a newly documented -model key) resolves instead of being
	// passed through to the provider as a raw model name. User entries win.
	// Scalar defaults are deliberately NOT rewritten: an explicit or
	// auto-written default_video_model keeps whatever it says, so upgrading
	// curds never silently changes which model a config asks for.
	for key, m := range builtinModels {
		existing, ok := c.Models[key]
		if !ok {
			c.Models[key] = m
			continue
		}
		// Upgrade only known built-in mappings. Preserve custom model bindings.
		// Tracking aliases follow the newest model. A binding that equals any
		// shipped versioned GPT Image mapping is an old copy of the alias.
		if key == "sunburst" || key == "gpt-image-latest" {
			if isShippedGPTImageBinding(existing) {
				c.Models[key] = m
				continue
			}
		}
		if key == "tts" && existing.OpenRouterName == "google/gemini-3.1-flash-tts-preview" &&
			existing.ReplicateName == m.ReplicateName && existing.OpenAIName == "" && existing.XaiName == "" {
			existing.OpenRouterName = m.OpenRouterName
		}
		if (existing.OpenAIName == "" || existing.OpenAIName == m.OpenAIName) &&
			(existing.ReplicateName == "" || existing.ReplicateName == m.ReplicateName) &&
			(existing.XaiName == "" || existing.XaiName == m.XaiName) &&
			(existing.OpenRouterName == "" || existing.OpenRouterName == m.OpenRouterName) {
			if existing.OpenAIName == "" {
				existing.OpenAIName = m.OpenAIName
			}
			if existing.ReplicateName == "" {
				existing.ReplicateName = m.ReplicateName
			}
			if existing.XaiName == "" {
				existing.XaiName = m.XaiName
			}
			if existing.OpenRouterName == "" {
				existing.OpenRouterName = m.OpenRouterName
			}
		}
		c.Models[key] = existing
	}
}

// DefaultPath returns the canonical config path.
func DefaultPath() (string, error) {
	if env := os.Getenv("CURDS_CONFIG"); env != "" {
		return env, nil
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "curds", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "curds", "config.toml"), nil
}

// Save writes the entire config back to disk. Used by the interactive
// settings form and by the one-shot token capture flow. The file is
// truncated and re-marshalled via the toml encoder.
func (c *Config) Save() error {
	if c.Path == "" {
		return errors.New("config has no source path")
	}
	f, err := os.OpenFile(c.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := toml.NewEncoder(f)
	return enc.Encode(c)
}

// SaveTokens is a deprecated alias kept for backwards compatibility.
// New code should call Save directly.
func (c *Config) SaveTokens() error { return c.Save() }

// LoadDotEnv reads a KEY=value file and returns a map of the assignments.
// Lines starting with # and blank lines are ignored. A leading "export "
// is stripped. Surrounding single or double quotes around the value are
// stripped. Missing files return (nil, nil).
func LoadDotEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') ||
				(val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		out[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveToken applies the config > .env > env-var precedence.
func ResolveToken(provider string, cfg *Config, dotenv map[string]string, getenv func(string) string) string {
	var fromCfg, envName string
	switch provider {
	case "openrouter":
		fromCfg = cfg.Tokens.OpenRouter
		envName = "OPENROUTER_API_KEY"
	case "openai":
		fromCfg = cfg.Tokens.OpenAI
		envName = "OPENAI_API_KEY"
	case "replicate":
		fromCfg = cfg.Tokens.Replicate
		envName = "REPLICATE_API_TOKEN"
	case "xai":
		fromCfg = cfg.Tokens.Xai
		envName = "XAI_API_KEY"
	case "elevenlabs":
		fromCfg = cfg.Tokens.ElevenLabs
		envName = "ELEVENLABS_API_KEY"
	default:
		return ""
	}
	if strings.TrimSpace(fromCfg) != "" {
		return fromCfg
	}
	if v, ok := dotenv[envName]; ok && strings.TrimSpace(v) != "" {
		return v
	}
	if getenv != nil {
		return getenv(envName)
	}
	return ""
}

// DetectProvider returns the first provider with a non-empty token. The
// configured provider wins outright; otherwise OpenAI is preferred over
// Replicate and OpenRouter. Per-model selection uses PreferredProvider.
// ElevenLabs is never auto-detected: it serves only two models, so
// the CLI routes to it per model (-model tts-elevenlabs / -model music) when
// its token resolves.
func DetectProvider(cfg *Config, dotenv map[string]string, getenv func(string) string) string {
	if cfg.Provider != "" {
		return cfg.Provider
	}
	if ResolveToken("openai", cfg, dotenv, getenv) != "" {
		return "openai"
	}
	if ResolveToken("replicate", cfg, dotenv, getenv) != "" {
		return "replicate"
	}
	if ResolveToken("xai", cfg, dotenv, getenv) != "" {
		return "xai"
	}
	if ResolveToken("openrouter", cfg, dotenv, getenv) != "" {
		return "openrouter"
	}
	return ""
}

// ExpandTilde replaces a leading "~/" with the user's home directory.
func ExpandTilde(p string) string {
	if !strings.HasPrefix(p, "~/") && p != "~" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

// ResolveModel returns the provider-specific model identifier for a logical
// model key.
func ResolveModel(cfg *Config, key, provider string) string {
	if key == "" {
		key = cfg.DefaultModel
	}
	m, ok := cfg.Models[key]
	if !ok {
		return resolveRawModel(key, provider)
	}
	switch provider {
	case "openrouter":
		if m.OpenRouterName != "" {
			return m.OpenRouterName
		}
		return key
	case "openai":
		if m.OpenAIName != "" {
			return m.OpenAIName
		}
		return key
	case "replicate":
		if m.ReplicateName != "" {
			return m.ReplicateName
		}
		return key
	case "xai":
		if m.XaiName != "" {
			return m.XaiName
		}
		return key
	}
	return key
}
