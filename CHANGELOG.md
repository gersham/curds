# Changelog

## 0.20261010.0

- Make `nano-banana-2.1` the default image model. Replicate uses
  `google/nano-banana-2.1` and OpenRouter uses
  `google/gemini-nano-banana-2.1`. `-model gpt-image-2.5` still selects
  Flare, and `-provider openai` without `-model` still uses Flare.
- An existing config file keeps its `default_model`. A new config, or an
  empty `default_model`, uses `nano-banana-2.1`.

## 0.20261008.0

- Switch to Go-compatible calendar versions: `v0.YYYYMMDD.N`, using the UTC
  release date and a zero-based same-day release number.
- Document the release process and retain existing version tags unchanged.
- Keep the existing Go module/import path and `go install` compatibility.

## 0.8.0

- Add OpenRouter image generation, reference edits, video generation, and
  text-to-speech using `OPENROUTER_API_KEY` or `[tokens].openrouter`.
- Route each model through the most specific available key. Prefer
  ElevenLabs v4 over the Replicate v3 fallback, and Gemini 3.8 on OpenRouter
  over Gemini 3.1 on Replicate. Explicit provider and version selections win.
- Keep GPT Image 2.5 Flare as the default on all image providers, with
  Sunburst explicitly selectable. Add both models to the Replicate route.
- Add `nano-banana-2.1`, `flux-3`, `tts-gemini-3.8`,
  `tts-gemini-3.8-lite`, and `tts-gemini-3.1`. Older versioned model names
  retain their existing targets.
- Support GPT Image 2.5 transparent PNG/WebP output in the CLI/TUI guidance
  and validate incompatible formats before sending a request.
- Restore the documented `-size` CLI flag, and honor provider-specific
  resolution/reference limits and actual returned image formats.
- Upgrade known built-in config mappings in memory while preserving custom
  mappings and explicitly configured defaults.
- Document capability tables for key combinations and a 12-image model
  evaluation. Provider contracts and credential isolation are covered by
  local HTTP tests; live image evaluation covers OpenAI and Replicate.
