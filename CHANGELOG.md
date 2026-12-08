# Changelog

## 0.20261208.2

- Check GitHub for a newer curds release once a day, in the background, and
  print the upgrade command on stderr when one exists. The answer is cached
  under the user cache directory; `CURDS_NO_UPDATE_CHECK=1` turns it off.

## 0.20261208.1

- Make `nano-banana-3` the default image model (Replicate
  `google/nano-banana-3`, then OpenRouter `google/gemini-nano-banana-3`).
  Existing configs keep their `default_model`; `nano-banana-2.1` stays
  selectable.

## 0.20261208.0

- Add `nano-banana-3` (Google Nano Banana 3) on Replicate
  (`google/nano-banana-3`) and OpenRouter (`google/gemini-nano-banana-3`):
  14 references, 1K to 8K output, and `-background transparent` on
  Replicate. `8k` is rejected on older Nano Banana versions, and Nano
  Banana 3 rejects the 1:4, 1:8, 4:1 and 8:1 ratios it dropped. The
  default image model stays `nano-banana-2.1`.

## 0.20261204.2

- Add `flux-3.1` on OpenRouter with fast and high quality modes, six
  resolution tiers from 1K to 4K, and up to ten reference images.
- Add `mai-image-2.7` and `mai-image-2.7-flash` on OpenRouter with up to
  five reference images and support for transparent backgrounds.
- Omit the unsupported output format field for FLUX 3 on OpenRouter.

## 0.20261204.1

- Add `gpt-image-latest`, which always selects the newest GPT Image Flare
  (now `gpt-image-2.6-flare`) on OpenAI, Replicate, and OpenRouter. Like
  `sunburst`, it moves to each new version; a config copy of a shipped
  mapping upgrades, a custom binding stays.

## 0.20261204.0

- Add GPT Image 2.6 Flare (`gpt-image-2.6`) and Sunburst
  (`gpt-image-2.6-sunburst`) on OpenAI, Replicate, and OpenRouter.
  Both use the same image options as 2.5.
- The OpenAI provider defaults to 2.6 Flare. The shipped `sunburst` alias
  selects 2.6 Sunburst, including in older configs. Custom bindings and
  versioned GPT Image keys keep their targets. Nano Banana 2.1 is the overall default.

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
