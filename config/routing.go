package config

import "github.com/gersham/curds"

// PreferredProvider chooses a route for this model, not the first global key.
// Provider pins are handled by the caller. Native credentials precede
// Replicate credentials, which precede OpenRouter credentials, except that
// the ElevenLabs speech alias prefers v4 on OpenRouter over v3 on Replicate.
func PreferredProvider(cfg *Config, key string, dotenv map[string]string, getenv func(string) string) string {
	m, ok := cfg.Models[key]
	preferNewerModel := ok && ((curds.IsTTSElevenLabsModel(m.ReplicateName) &&
		curds.CanonicalModel(m.OpenRouterName) == curds.DefaultElevenLabsTTSModel) ||
		(curds.IsTTSGeminiModel(m.ReplicateName) && curds.IsGemini38TTSModel(m.OpenRouterName)))
	// Explicit native/OpenRouter ElevenLabs IDs must retain their version;
	// mapping v4 through the generic tts-elevenlabs key would choose v3 on Replicate.
	if curds.IsElevenLabsDirectTTSModel(key) {
		m, ok = ModelConfig{}, true
		m.OpenRouterName, _ = curds.OpenRouterModel(key)
	}
	if !ok {
		for _, entry := range cfg.Models {
			if key == entry.OpenAIName || key == entry.ReplicateName || key == entry.XaiName || key == entry.OpenRouterName {
				m, ok = entry, true
				// A raw OpenRouter ID pins that generation. A logical alias may
				// have an older Replicate fallback, but a raw 3.8 ID must not.
				if key == entry.OpenRouterName && entry.ReplicateName != "" &&
					curds.CanonicalModel(key) != curds.CanonicalModel(entry.ReplicateName) {
					m.ReplicateName = ""
				}
				break
			}
		}
	}
	var providers []string
	if curds.IsElevenLabsDirectTTSModel(key) || curds.IsElevenLabsDirectMusicModel(key) ||
		curds.IsTTSElevenLabsModel(m.ReplicateName) || curds.IsMusicModel(m.ReplicateName) {
		providers = append(providers, "elevenlabs")
	}
	if m.OpenAIName != "" {
		providers = append(providers, "openai")
	}
	if m.XaiName != "" {
		providers = append(providers, "xai")
	}
	if preferNewerModel {
		providers = append(providers, "openrouter")
	}
	if m.ReplicateName != "" {
		providers = append(providers, "replicate")
	}
	if m.OpenRouterName != "" && !preferNewerModel {
		providers = append(providers, "openrouter")
	}
	if !ok && len(providers) == 0 {
		if _, supported := curds.OpenRouterModel(key); supported {
			// Known raw names retain their native route when its key exists.
			for _, p := range []string{"openai", "xai", "replicate"} {
				if curds.CheckProviderModel(p, key) == nil {
					providers = append(providers, p)
				}
			}
			providers = append(providers, "openrouter")
		} else if curds.CheckProviderModel("replicate", key) == nil {
			providers = append(providers, "replicate")
		}
	}
	for _, provider := range providers {
		if ResolveToken(provider, cfg, dotenv, getenv) != "" {
			return provider
		}
	}
	if m.ReplicateName != "" {
		return "replicate"
	}
	if len(providers) > 0 {
		// Keep the model's route even without credentials so the CLI names
		// the missing key (e.g. OPENROUTER_API_KEY for FLUX 3.1 and MAI).
		return providers[0]
	}
	return DetectProvider(cfg, dotenv, getenv)
}

// resolveRawModel translates only verified equivalent model identifiers.
func resolveRawModel(key, provider string) string {
	if provider == curds.ProviderOpenRouter {
		if slug, ok := curds.OpenRouterModel(key); ok {
			return slug
		}
		return key
	}
	canonical := curds.CanonicalModel(key)
	if provider == curds.ProviderReplicate {
		switch canonical {
		case curds.GPTImage2Model:
			return curds.ReplicateGPTImage2Model
		case curds.GPTImage25Model:
			return curds.ReplicateGPTImage25Model
		case curds.GPTImage25SunburstModel:
			return curds.ReplicateGPTImage25SunburstModel
		case curds.GPTImage26Model:
			return curds.ReplicateGPTImage26Model
		case curds.GPTImage26SunburstModel:
			return curds.ReplicateGPTImage26SunburstModel
		}
	}
	if provider == curds.ProviderElevenLabs && curds.IsElevenLabsDirectTTSModel(canonical) {
		return canonical
	}
	if canonical != key && curds.CheckProviderModel(provider, canonical) == nil {
		return canonical
	}
	return key
}
