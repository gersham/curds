---
name: curds
description: Use for `$curds`, explicit curds CLI requests, or when the user wants the local `curds` CLI to generate images, edit/reference images, create videos, generate music, sound effects, or spoken audio (text to speech), remove image backgrounds, or upscale images through OpenAI, OpenRouter, Replicate, or ElevenLabs.
model: haiku
---

# Curds CLI

`curds` is a local media-generation CLI. This skill is mechanical: assemble the
right flags, run one command, verify the artifact, report. The caller supplies
the generation prompt — do not rewrite it, expand scope, or launch extra jobs.

## Rules

- Readiness: `command -v curds`. If missing, stop and report; do not install.
- Always pass `-no-tui` and an explicit `-output` path. Use `-open` only when
  asked.
- One image per request unless variants are asked for. Never start video,
  music, or sound-effect jobs, variant batches, or high-quality batches unless
  requested or clearly appropriate.
- Never print, paste, commit, or summarize API tokens. Auth resolves from
  `~/.config/curds/config.toml` (or `$CURDS_CONFIG`), `.env`, or
  `OPENAI_API_KEY`/`OPENROUTER_API_KEY`/`REPLICATE_API_TOKEN`/`ELEVENLABS_API_KEY`; only pass `-token` when the user
  explicitly provides or authorizes one, and don't inspect config/`.env` files
  without a clear auth-debugging need.
- Provider: omit `-provider` normally: curds picks a native key first,
  then Replicate, then OpenRouter for the requested model. For
  `tts-elevenlabs`, prefer direct v4, then OpenRouter v4, then Replicate v3.
  `tts` prefers Gemini 3.8 on OpenRouter, then 3.1 on Replicate. An explicit
  provider (or config `provider`) pins the route. The default image model is
  `nano-banana-2.1` (Replicate `google/nano-banana-2.1`, then OpenRouter
  `google/gemini-nano-banana-2.1`). Use `-model gpt-image-2.6` for fast iteration
  or `-model gpt-image-2.6-sunburst` (alias `sunburst`) for detailed visual work.
  `-model gpt-image-latest` always selects the newest Flare.
  `-model nano-banana-3` adds 8k output and, on Replicate, `-background
  transparent` for cutouts and layers.
  Use `-provider openai` for masked edits. Its default is `gpt-image-2.6-flare`.
  For older versions, select `gpt-image-2.5`, `gpt-image-2.5-sunburst`, or `gpt-image-2`.
  `-provider xai` without `-model` selects native `grok-imagine-video`. For ordinary `.mp4`
  video omit `-provider`/`-model`; curds defaults to
  `bytedance/seedance-2.5` through Replicate, then OpenRouter (480p/720p, up to 30s, up to 30 reference images).
  Use `-model` for the other image and video choices —
  `flux-3` (older `flux-2-pro` / `nano-banana-2` remain selectable), `seedance-2` (1080p), `kling-v3` /
  `minimax-h3` (video), `remove-bg`, `upscale`, `upscale-esrgan`,
  `upscale-pro`, plus the talking-head pair
  `kling-avatar` (one portrait + `-audio`) and `lipsync` (`-input-video` +
  `-audio`) — when the user asks for them or OpenAI access is missing. Do not
  pair `-provider` with a model that provider does not run; curds rejects the
  pair locally.
- Audio: `-model music` (ElevenLabs Music, instrumental score by default,
  exact `-duration`), `-model music-vocal` (MiniMax Music 2.6, songs; add
  `-lyrics`), `-model sfx` (Stable Audio 2.5, sound effects and ambience).
  Audio output is `mp3`, or `wav` when `-output` ends in `.wav`; an audio
  format without an audio model is rejected. Music uses ElevenLabs direct
  when configured, otherwise Replicate; music-vocal and sfx require Replicate.
  These models need a prompt (`music-vocal` also accepts lyrics alone).
- Text to speech: `-model tts` (Gemini 3.8 on OpenRouter, 3.1 on Replicate; enum
  `-voice`, default Kore, plus `-instructions` for the style prompt),
  `-model tts-minimax` (MiniMax Speech 2.8 HD; free-form `-voice`, plus
  `-emotion` / `-speed` / `-pitch`), `-model tts-elevenlabs`
  (v4 via direct ElevenLabs, then OpenRouter; v3 via Replicate only as a
  fallback or when explicitly selected). Only the Replicate
  route reads bracketed markers aloud; direct/OpenRouter interpret audio tags.
  `-model tts-openai` /
  `-model tts-1-hd` (OpenAI speech; enum `-voice`, and `-instructions` on
  `tts-openai` only). Read the text from `-prompt` or stdin. Gemini and
  ElevenLabs return wav/mp3 respectively and curds transcodes to the
  requested container.
- ElevenLabs direct: when an ElevenLabs key is configured, `-model
  tts-elevenlabs` and `-model music` call the ElevenLabs API instead of
  Replicate (the log says `event=elevenlabs.route route=direct`). There
  `-voice` is any voice id or an account voice name (default George;
  Replicate's `Rachel` is not available), audio tags like `[whispers]` ARE
  interpreted, `-tts-model` picks the model (default `eleven_v4`, which takes
  only `-stability` / `-similarity`; `eleven_multilingual_v2` also takes
  `-style` / `-speed` / `-speaker-boost`), and music takes `-duration` 3–600.
  Find a voice with `curds voices`. `-provider replicate` forces the
  Replicate route.

- OpenRouter: configure `OPENROUTER_API_KEY` or `[tokens] openrouter`.
  GPT Image 2.6/2.5/2, FLUX.2/3, Nano Banana 2/2.1, Seedance 2.5/2, Kling 3.0,
  MiniMax H3, Grok video, Gemini/MiniMax TTS, and ElevenLabs v4 are mapped.
  Three image models require OpenRouter. `flux-3.1` improves on FLUX 3 at lower
  cost. `mai-image-2.7` approaches GPT Image 2.6 Flare quality at much lower cost.
  `mai-image-2.7-flash` is the fast, low-cost tier.
  OpenRouter alone does not cover music, sfx, avatars/lip-sync, background
  removal, or upscaling; those need Replicate (music also uses direct
  ElevenLabs). OpenRouter + Replicate covers every generation type; adding
  ElevenLabs provides account voices and direct music/v4. OpenAI speech and
  masked edits still need OpenAI. See reference.md for route limits.

## Commands

```bash
# Image (default model nano-banana-2.1; PNG or JPEG, optional -image-resolution 1k/2k/4k)
curds -no-tui -aspect-ratio 16:9 -prompt "$PROMPT" -output "$OUT"

# GPT Image 2.6 Flare
curds -no-tui -model gpt-image-2.6 -aspect-ratio 16:9 -quality high -prompt "$PROMPT" -output "$OUT"

# Edit / compose with reference images (up to 14 on nano-banana-2.1, 16 on GPT Image 2.5 or 2.6)
curds -no-tui -input-image ref1.png,ref2.png -prompt "$PROMPT" -output "$OUT"

# Video (default model Seedance 2.5; seed from a still with -input-image)
curds -no-tui -input-image still.webp -prompt "$PROMPT" -aspect-ratio 16:9 -video-duration 5 -video-resolution 720p -output "$OUT.mp4"

# FLUX.3 or Nano Banana 2.1; old version keys remain available
curds -no-tui -model flux-3 -aspect-ratio 16:9 -image-resolution 2k -prompt "$PROMPT" -output "$OUT.png"
curds -no-tui -model nano-banana-2.1 -image-resolution 4k -input-image a.png,b.png -prompt "$PROMPT" -output "$OUT.png"

# FLUX 3.1 fast mode (up to 10 references)
curds -no-tui -model flux-3.1 -quality low -image-resolution 2.5k -prompt "$PROMPT" -output "$OUT.jpg"

# MAI with transparency (up to 5 references). Use mai-image-2.7-flash for the fast tier.
curds -no-tui -model mai-image-2.7 -aspect-ratio 4:3 -background transparent -prompt "$PROMPT" -output "$OUT.png"

# Music / sound effects (mp3 by default; .wav when -output ends .wav)
curds -no-tui -model music -duration 45 -prompt "$PROMPT" -output "$OUT.mp3"
curds -no-tui -model music-vocal -lyrics @song.txt -prompt "$PROMPT" -output "$OUT.mp3"
curds -no-tui -model sfx -duration 8 -prompt "$PROMPT" -output "$OUT.wav"

# Text to speech (only when asked; delivery goes in the flags)
curds -no-tui -model tts -voice Kore -instructions "warm and slow, British accent" -prompt "$PROMPT" -output "$OUT.wav"
curds -no-tui -model tts-minimax -voice English_Wiselady -emotion calm -prompt "$PROMPT" -output "$OUT.mp3"
curds -no-tui -provider replicate -model tts-elevenlabs -voice Rachel -style 0.8 -prompt "$PROMPT" -output "$OUT.mp3"
curds -no-tui -model tts-openai -voice sage -instructions "crisp British RP, dry" -prompt "$PROMPT" -output "$OUT.wav"
cat script.txt | curds -no-tui -model tts-minimax -output "$OUT.wav"

# ElevenLabs direct (needs an ElevenLabs key): find a voice, then speak with it
curds voices -search narrator -accent british -gender female
curds -no-tui -model tts-elevenlabs -voice VOICE_ID -stability 0.4 -prompt "$PROMPT" -output "$OUT.mp3"

# Background removal (transparent PNG cutout)
curds -no-tui -provider replicate -model remove-bg -input-image photo.jpg -output cutout.png

# Upscale / super-resolution (PNG; -scale 1-8, default 4; no face enhancement)
curds -no-tui -provider replicate -model upscale -input-image small.jpg -scale 4 -output big.png

# Face enhancement needs Real-ESRGAN (-scale 1-10) or Topaz (-scale 2, 4, or 6)
curds -no-tui -provider replicate -model upscale-esrgan -face-enhance -input-image headshot.jpg -output headshot-4x.png
curds -no-tui -model upscale-pro -input-image small.jpg -scale 4 -output big.png

# Talking head / lip-sync (only when asked; audio is kept, never stripped)
curds -no-tui -model kling-avatar -input-image portrait.png -audio voice.mp3 -output "$OUT.mp4"
curds -no-tui -model lipsync -input-video clip.mp4 -audio voice.wav -sync-mode loop -output "$OUT.mp4"

# Any other Replicate model, raw inputs (see `curds run -h`; -schema lists inputs)
curds run -schema OWNER/MODEL
curds run -output "$OUT" OWNER/MODEL prompt="text" duration=5 ref=@a.png
```

## Verify and report

```bash
test -s "$OUT" && file "$OUT" && ls -lh "$OUT"
```

Plus `sips -g pixelWidth -g pixelHeight "$OUT"` for images, `ffprobe "$OUT"`
for videos and audio, when available. Report the provider, model, sanitized
command shape, absolute output path, and verification result — never tokens.
Exit code `2` = bad flags or missing input; `1` = upstream/generation failure or
cancellation. Report the exact blocker instead of retrying interactively.

## Non-default parameters

Only when the request needs something beyond the commands above — custom
`-size`, 4K aspect ratios, masks/inpainting, output formats and compression,
Grok/Seedance duration-resolution-aspect matrices, Seedance-only flags,
`-instrumental` / `-lyrics` / audio containers, the music-vocal local trim,
`-voice` / `-emotion` / `-speed` / `-pitch` / `-instructions` / `-stability` /
`-style`, the ElevenLabs direct route (`-tts-model` / `-similarity` /
`-speaker-boost`, `curds voices`) — read `reference.md` in this skill
directory.
