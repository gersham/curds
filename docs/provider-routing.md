# Provider routing

Curds chooses the provider **per model**. Leave `provider = ""` (the default)
to use the most specific configured credential:

1. A native OpenAI, ElevenLabs, or xAI key for that model.
2. A Replicate key, where curds has a Replicate mapping.
3. An OpenRouter key, where curds has a verified OpenRouter mapping.

For `tts`, Gemini 3.8 on OpenRouter takes priority over Gemini 3.1 on
Replicate. For `tts-elevenlabs`, model generation takes priority over aggregator
preference: **ElevenLabs v4 → OpenRouter v4 → Replicate v3**. V3 is used only
when neither v4 route has a key, or when the user explicitly selects it.

`-provider` overrides this selection. A nonempty `provider` in the config also
pins the provider; a CLI flag overrides the config. Curds does not retry a
failed paid request through another credential. The existing Replicate
Seedance face-rejection fallback remains specific to that provider.

Within the selected provider, the credential order is `-token`, `[tokens]`,
the current directory's `.env`, then the process environment. A config key for
OpenRouter does not outrank a native key from the environment.

## Coverage and model mapping

The OpenRouter column was checked against its public image, video, and speech
catalogs on 2026-10-08. GPT Image 2.6, FLUX 3.1, and MAI-Image-2.7/Flash
mappings were verified on 2026-12-04.
A dash means curds does not route that model through
OpenRouter. New catalog models are not automatically substituted for existing
models.

| Generation | Curds model | Preferred routes, in order | OpenRouter model ID |
| --- | --- | --- | --- |
| Image generation / reference edits | `gpt-image-2.6` (OpenAI default) | OpenAI → Replicate → OpenRouter | `openai/gpt-image-2.6-flare` |
| Image generation / reference edits | `gpt-image-2.6-sunburst`, `sunburst` | OpenAI → Replicate → OpenRouter | `openai/gpt-image-2.6-sunburst` |
| Image generation / reference edits | `gpt-image-2.5` | OpenAI → Replicate → OpenRouter | `openai/gpt-image-2.5-flare` |
| Image generation / reference edits | `gpt-image-2.5-sunburst` | OpenAI → Replicate → OpenRouter | `openai/gpt-image-2.5-sunburst` |
| Image generation / reference edits | `gpt-image-2` | OpenAI → Replicate → OpenRouter | `openai/gpt-image-2` |
| Image generation / reference edits | `flux-2-pro` | Replicate → OpenRouter | `black-forest-labs/flux.2-pro` |
| Image generation / reference edits | `nano-banana-2` | Replicate → OpenRouter | `google/gemini-3.1-flash-image` |
| Image generation / reference edits | `nano-banana-2.1` (default image) | Replicate → OpenRouter | `google/gemini-nano-banana-2.1` |
| Image generation / reference edits | `nano-banana-3` | Replicate → OpenRouter | `google/gemini-nano-banana-3` |
| Image generation / reference edits | `flux-3` | Replicate → OpenRouter | `black-forest-labs/flux-3-image` |
| Image generation / reference edits | `flux-3.1` | OpenRouter | `black-forest-labs/flux-3-1-image` |
| Image generation / reference edits | `mai-image-2.7` | OpenRouter | `microsoft/mai-image-2.7` |
| Image generation / reference edits | `mai-image-2.7-flash` | OpenRouter | `microsoft/mai-image-2.7-flash` |
| Video | `seedance-2.5` | Replicate → OpenRouter | `bytedance/seedance-2.5` |
| Video | `seedance-2` | Replicate → OpenRouter | `bytedance/seedance-2.0` |
| Video | `kling-v3` | Replicate → OpenRouter | `kwaivgi/kling-v3.0-std` (720p); explicit `kwaivgi/kling-v3.0-pro` also supported |
| Video | `minimax-h3` | Replicate → OpenRouter | `minimax/hailuo-3` |
| Video | `grok-imagine-video` | xAI → OpenRouter | `x-ai/grok-imagine-video` |
| Video | `grok-imagine-video-1.5` | Replicate → OpenRouter | `x-ai/grok-imagine-video-1.5` |
| Speech | `tts` | OpenRouter 3.8 → Replicate 3.1 | `google/gemini-3.8-flash-tts` |
| Speech | `tts-gemini-3.8`, `tts-gemini-3.8-lite` | OpenRouter | `google/gemini-3.8-flash-tts`, `google/gemini-3.8-flash-lite-tts` |
| Speech | `tts-gemini-3.1` | Replicate → OpenRouter | `google/gemini-3.1-flash-tts-preview` |
| Speech | `tts-minimax` | Replicate → OpenRouter | `minimax/speech-2.8-hd` |
| Speech | `tts-elevenlabs` | ElevenLabs v4 → OpenRouter v4 → Replicate v3 | `elevenlabs/eleven-v4` |
| Speech | `tts-openai`, `tts-1-hd` | OpenAI | — |
| Music | `music` | ElevenLabs → Replicate | — |
| Songs with lyrics | `music-vocal`, `minimax-music` | Replicate | — |
| Sound effects / ambience | `sfx` | Replicate | — |
| Talking heads | `kling-avatar` | Replicate | — |
| Lip-sync | `lipsync` | Replicate | — |
| Background removal | `remove-bg` | Replicate | — |
| Upscaling | `upscale`, `upscale-esrgan`, `upscale-pro` | Replicate | — |
| Raw model inputs | `curds run OWNER/MODEL` | Replicate | — |

When MP4 output has no explicit model, curds keeps `default_video_model`
(`seedance-2.5`) if Replicate or OpenRouter can run it. It chooses native Grok
only when neither of those keys is available and an xAI key is available.

## Minimal configuration

OpenRouter alone covers the mapped image, video, and speech models:

```toml
provider = ""
[tokens]
openrouter = "YOUR_OPENROUTER_KEY"
```

Recommended baseline: **OpenRouter + Replicate**. This covers every generation
type, including ElevenLabs v4 through OpenRouter. Optionally add ElevenLabs for
account/custom voices, voice listing, and direct speech/music:

```toml
provider = ""
[tokens]
openrouter = "YOUR_OPENROUTER_KEY"
replicate = "YOUR_REPLICATE_KEY"
# Optional:
# elevenlabs = "YOUR_ELEVENLABS_KEY"
```

Equivalent environment variables are `OPENROUTER_API_KEY`,
`REPLICATE_API_TOKEN`, and `ELEVENLABS_API_KEY`. OpenAI and xAI keys are
optional additions, named `OPENAI_API_KEY` and `XAI_API_KEY`.

With the two baseline keys, Gemini 3.8 and ElevenLabs v4 speech use
OpenRouter. GPT Image 2.6 and most other wrapped models use Replicate. Adding an ElevenLabs key
moves its speech/music to the direct route.
OpenAI speech and masked image edits still require an OpenAI key.

```bash
# Automatically use the best configured key for this model.
curds -no-tui -model gpt-image-2.6 -prompt "A red panda astronaut" -output panda.png

# Force the OpenRouter route even if Replicate is configured.
curds -no-tui -provider openrouter -model nano-banana-2 -prompt "A red panda astronaut" -output panda.png

# V4 speech: direct ElevenLabs, then OpenRouter; Replicate v3 is last resort.
curds -no-tui -model tts-elevenlabs -prompt "[warmly] Welcome." -output welcome.mp3

# Require V4 through OpenRouter, using one of its preset voices.
curds -no-tui -provider openrouter -model elevenlabs/eleven-v4 -voice george -prompt "[warmly] Welcome." -output welcome.mp3
```

## OpenRouter route limits

- Images use `/api/v1/images`, including reference edits through
  `input_references`. Masked edits, the OpenAI `user` field, and a non-default
  moderation setting are unavailable on this route. Use direct OpenAI for them.
- FLUX.2 Pro outputs PNG or JPEG through OpenRouter; use `-size` instead of its
  Replicate-only `-image-resolution` option. Curds defaults this route to PNG.
- Video uses `/api/v1/videos`, polls the job, and downloads authenticated
  content. Curds currently maps first/last frames and image references. Video
  and audio references require Replicate. Frames and references cannot be
  combined on the OpenRouter route.
- Kling defaults to Standard 720p on OpenRouter. Its explicit Pro slug also
  uses 720p according to the catalog; 1080p/4k require Replicate. MiniMax H3
  defaults to 2K and accepts 5–15 seconds on OpenRouter; Replicate also offers
  768p and 4 seconds.
- Gemini 3.8 uses the standard OpenRouter `instructions` mapping and
  retains the conservative 4000-byte text/instructions limits.
- FLUX.3 uses tiered resolution (`768sq`, `1k`, `1.5k`, `2k`, `4k`) and ten
  references. Nano Banana 2.1 supports fourteen references and `1k/2k/4k`.
- FLUX 3.1 accepts `1k/1.5k/2k/2.5k/3.5k/4k` and up to ten references.
  Low quality enables fast mode. High, xhigh and max select high quality.
  Auto leaves the model at its default high quality. Only PNG and JPEG
  set the output format. Curds uses the returned media type for the saved file.
- MAI-Image-2.7 and Flash accept five references and one output. Both support
  aspect ratio and opaque or transparent backgrounds. Auto omits the background.
  Explicit size, image resolution, seed, and non-auto quality fail locally.
- Speech uses `/api/v1/audio/speech`. Curds requests MP3; WAV output is
  transcoded by the existing ffmpeg path. Without ffmpeg, it retains an `.mp3`
  extension. MiniMax emotion/pitch controls require Replicate.
- ElevenLabs v4 and v3 through OpenRouter interpret audio tags. They use
  OpenRouter's preset voice names (default `george`), not account voice lookup.
  Direct ElevenLabs supports account voice IDs/names and `curds voices`.
  `-tts-model` remains a direct ElevenLabs option; choose an explicit
  `elevenlabs/eleven-v4`, `elevenlabs/eleven-v4-turbo`, or
  `elevenlabs/eleven-v3` model on OpenRouter.

Sources: [image API](https://openrouter.ai/docs/guides/overview/multimodal/image-generation),
[video API](https://openrouter.ai/docs/guides/overview/multimodal/video-generation),
[speech API](https://openrouter.ai/docs/guides/overview/multimodal/tts),
[image catalog](https://openrouter.ai/api/v1/images/models),
[video catalog](https://openrouter.ai/api/v1/videos/models),
[speech catalog](https://openrouter.ai/api/v1/models?output_modalities=speech).
