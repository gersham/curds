package curds

import (
	"fmt"
	"strings"
)

// providerModelSpec is one row of the hand-maintained provider/model table.
// Default is the resolved identifier sent upstream when the caller omits
// -model. Supported is the user-facing list shown in mismatch errors
// (config keys / canonical ids). aliases are extra identifiers that count
// as compatible (resolved names, fast variants) and are not repeated in
// the error list.
type providerModelSpec struct {
	Default   string
	Supported []string
	aliases   []string
}

// providerModels is the single table of per-provider defaults and supported
// models. Keep in sync with config.builtinModels and the PROVIDERS help text.
var providerModels = map[string]providerModelSpec{
	ProviderOpenRouter: {Default: "google/gemini-nano-banana-2.1", Supported: openRouterModelNames()},
	ProviderOpenAI: {
		Default: DefaultOpenAIModel,
		Supported: []string{
			"gpt-image-latest",
			"gpt-image-2.6",
			"gpt-image-2.6-sunburst",
			"gpt-image-2.5",
			"gpt-image-2.5-sunburst",
			GPTImage2Model,
			"tts-openai",
			"tts-1-hd",
		},
		aliases: []string{
			GPTImage26Model,
			GPTImage25Model,
			GPTImage25SunburstModel,
			"sunburst",
			TTSOpenAIModel,
			TTS1HDModel,
		},
	},
	ProviderXai: {
		Default:   DefaultXaiVideoModel,
		Supported: []string{DefaultXaiVideoModel},
	},
	// The direct ElevenLabs route: -model tts-elevenlabs (any eleven_* model
	// id via -tts-model) and -model music (music_v*).
	ProviderElevenLabs: {
		Default:   DefaultElevenLabsTTSModel,
		Supported: []string{"tts-elevenlabs", "music"},
		aliases: []string{
			DefaultElevenLabsMusicModel,
		},
	},
	ProviderReplicate: {
		Default: DefaultReplicateModel,
		Supported: []string{
			"gpt-image-latest", "gpt-image-2.6", "gpt-image-2.6-sunburst", "sunburst",
			"gpt-image-2.5", "gpt-image-2.5-sunburst", "nano-banana-2.1", "nano-banana-3", "flux-3", "tts-gemini-3.1",
			"gpt-image-2",
			"flux-2-pro",
			"nano-banana-2",
			"seedance-2.5",
			"seedance-2",
			"kling-v3",
			"kling-avatar",
			"music",
			"music-vocal",
			"minimax-music",
			"sfx",
			"tts",
			"tts-minimax",
			"tts-elevenlabs",
			"lipsync",
			"grok-imagine-video-1.5",
			"remove-bg",
			"upscale",
			"upscale-esrgan",
			"upscale-pro",
		},
		aliases: []string{
			DefaultReplicateModel,
			ReplicateGPTImage26Model, ReplicateGPTImage26SunburstModel,
			ReplicateGPTImage2Model, ReplicateGPTImage25Model, ReplicateGPTImage25SunburstModel,
			Flux3ImageModel, NanoBanana21ImageModel, NanoBanana3ImageModel,
			FluxImageModel,
			NanoBananaImageModel,
			Seedance25VideoModel,
			SeedanceVideoModel,
			"bytedance/seedance-2.0-fast",
			KlingVideoModel,
			KlingAvatarModel,
			LipsyncModel,
			MusicModel,
			MusicVocalModel,
			TTSGeminiModel,
			TTSSpeechModel,
			TTSElevenLabsModel,
			SFXModel,
			MinimaxVideoModel,
			GrokImagineVideoModel,
			DefaultSegmentationModel,
			DefaultUpscaleModel,
			RealESRGANUpscaleModel,
			TopazUpscaleModel,
		},
	},
}

// DefaultModel returns the provider's default model name.
func DefaultModel(provider string) string {
	if spec, ok := providerModels[provider]; ok {
		return spec.Default
	}
	return ""
}

// SelectDefaultModel returns current when it is already compatible with
// provider, otherwise the provider's default. Used when -provider is set
// and -model is not: keep a compatible video default (replicate + mp4 →
// seedance-2) but replace a global image default the provider cannot run
// (xai + gpt-image-2 → grok-imagine-video).
func SelectDefaultModel(provider, current string) string {
	if strings.TrimSpace(current) != "" && modelCompatible(provider, current) {
		return current
	}
	return DefaultModel(provider)
}

// CheckProviderModel reports whether model can run on provider. An empty
// provider or model is skipped so callers can validate incrementally.
// Incompatible pairs fail locally with the supported list; no network call
// should follow.
func CheckProviderModel(provider, model string) error {
	if provider == "" || strings.TrimSpace(model) == "" {
		return nil
	}
	spec, ok := providerModels[provider]
	if !ok {
		return nil
	}
	if modelCompatible(provider, model) {
		return nil
	}
	return fmt.Errorf("provider %s does not support model %q (supported: %s)",
		provider, model, strings.Join(spec.Supported, ", "))
}

func modelCompatible(provider, model string) bool {
	spec, ok := providerModels[provider]
	if !ok {
		return false
	}
	if provider == ProviderOpenRouter {
		_, ok := OpenRouterModel(model)
		return ok
	}
	m := strings.TrimSpace(strings.ToLower(model))
	if m == "" {
		return false
	}
	for _, name := range spec.matchNames() {
		if modelMatches(name, m) {
			return true
		}
	}
	// Allow owner/name passthrough for unwrapped models. Known OpenRouter-only
	// image IDs use the same spelling but cannot run on Replicate.
	if provider == ProviderReplicate && replicatePassthroughModel(m) {
		return true
	}
	// ElevenLabs accepts any of its own TTS (eleven_*) or music (music_v*)
	// model ids, so a newer one works through -tts-model before curds lists it.
	if provider == ProviderElevenLabs && (IsElevenLabsDirectTTSModel(m) || IsElevenLabsDirectMusicModel(m)) {
		return true
	}
	return false
}

func (s providerModelSpec) matchNames() []string {
	out := make([]string, 0, 1+len(s.Supported)+len(s.aliases))
	if s.Default != "" {
		out = append(out, s.Default)
	}
	out = append(out, s.Supported...)
	out = append(out, s.aliases...)
	return out
}

func modelMatches(name, model string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if model == name {
		return true
	}
	// Version pin of a Replicate-style owner/name identifier.
	if strings.Contains(name, "/") && strings.HasPrefix(model, name+":") && strings.TrimSpace(model[len(name)+1:]) != "" {
		return true
	}
	return false
}

func replicatePassthroughModel(model string) bool {
	base, _, _ := strings.Cut(model, ":")
	if isOpenRouterOnlyImage(base) {
		return false
	}
	owner, name, ok := strings.Cut(base, "/")
	return ok && owner != "" && name != "" && !strings.Contains(name, "/")
}
