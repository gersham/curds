package curds

import "strings"

// OpenRouter mappings are deliberately explicit: a similarly named model is
// not necessarily the same model or generation contract. Verified against the
// public image, video and speech catalogs on 2026-10-08, with GPT Image 2.6,
// FLUX 3.1 and MAI-Image-2.7 added on 2026-12-04.
var openRouterModels = []struct{ model, id string }{
	{GPTImage26Model, "openai/gpt-image-2.6-flare"},
	{GPTImage26SunburstModel, "openai/gpt-image-2.6-sunburst"},
	{GPTImage25Model, "openai/gpt-image-2.5-flare"},
	{GPTImage25SunburstModel, "openai/gpt-image-2.5-sunburst"},
	{GPTImage2Model, "openai/gpt-image-2"},
	{FluxImageModel, "black-forest-labs/flux.2-pro"},
	{NanoBananaImageModel, "google/gemini-3.1-flash-image"},
	{NanoBanana21ImageModel, "google/gemini-nano-banana-2.1"},
	{NanoBanana3ImageModel, "google/gemini-nano-banana-3"},
	{Flux3ImageModel, Flux3ImageModel},
	{Flux31ImageModel, Flux31ImageModel},
	{MAIImage27Model, MAIImage27Model},
	{MAIImage27FlashModel, MAIImage27FlashModel},
	{TTSGemini38Model, TTSGemini38Model},
	{TTSGemini38LiteModel, TTSGemini38LiteModel},
	{Seedance25VideoModel, "bytedance/seedance-2.5"},
	{SeedanceVideoModel, "bytedance/seedance-2.0"},
	{SeedanceVideoModel + "-fast", "bytedance/seedance-2.0-fast"},
	{KlingVideoModel, "kwaivgi/kling-v3.0-pro"},
	{KlingVideoModel, "kwaivgi/kling-v3.0-std"},
	{MinimaxVideoModel, "minimax/hailuo-3"},
	{DefaultXaiVideoModel, "x-ai/grok-imagine-video"},
	{GrokImagineVideoModel, "x-ai/grok-imagine-video-1.5"},
	{TTSGeminiModel, "google/gemini-3.1-flash-tts-preview"},
	{TTSSpeechModel, "minimax/speech-2.8-hd"},
	{TTSElevenLabsModel, "elevenlabs/eleven-v3"},
	{DefaultElevenLabsTTSModel, "elevenlabs/eleven-v4"},
	{"eleven_v4_turbo", "elevenlabs/eleven-v4-turbo"},
}

// OpenRouterModel returns the upstream slug for a supported canonical model
// or OpenRouter slug. Unknown and version-pinned models are not guessed.
func OpenRouterModel(model string) (string, bool) {
	m := strings.TrimSpace(strings.ToLower(model))
	// Prefer exact slugs (Kling's standard and pro variants share a wrapper).
	for _, spec := range openRouterModels {
		if m == spec.id {
			return spec.id, true
		}
	}
	for _, spec := range openRouterModels {
		if m == spec.model {
			return spec.id, true
		}
	}
	return "", false
}

// canonicalModel lets shared flag validation recognize the same generation
// model under OpenRouter's different naming, without broad prefix matching.
func canonicalModel(model string) string { return CanonicalModel(model) }

// CanonicalModel resolves a known OpenRouter slug to curds' native model identifier.
func CanonicalModel(model string) string {
	m := strings.TrimSpace(strings.ToLower(model))
	for _, spec := range openRouterModels {
		if m == spec.id {
			return spec.model
		}
	}
	return m
}

func openRouterModelNames() []string {
	names := make([]string, 0, len(openRouterModels))
	for _, spec := range openRouterModels {
		names = append(names, spec.id)
	}
	return names
}

// Preset voice names from OpenRouter's speech catalog; custom account voices
// belong to the direct ElevenLabs route.
var openRouterElevenLabsVoices = map[string]bool{
	"george": true, "sarah": true, "adam": true, "alice": true, "bella": true,
	"bill": true, "brian": true, "callum": true, "charlie": true, "chris": true,
	"daniel": true, "eric": true, "harry": true, "jessica": true, "laura": true,
	"liam": true, "lily": true, "matilda": true, "river": true, "roger": true, "will": true,
}
