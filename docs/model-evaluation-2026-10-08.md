# Curds model evaluation — 2026-10-08

## Release decision after evaluation

The operator chose to keep **Flare as the default**, with Sunburst as an
explicit option. Version 0.8.0 implements Nano Banana 2.1, FLUX.3, Gemini 3.8
TTS, Replicate GPT Image 2.5 support, transparent PNG/WebP guidance and
validation, and the missing size flag. Legacy version-specific keys remain
available. The tables below record the pre-upgrade audit and live experiment.
The generic Gemini `tts` key now prefers 3.8 via OpenRouter with 3.1 as the
Replicate fallback. No new video, SFX, or lip-sync provider was added.

## Original evaluation

For the requested **maximum-quality** priority, the current lineup is not
consistently the best starting point. Use **GPT Image 2.5 Sunburst** for
general final images and precise reference edits, introduce **Nano Banana
2.1** for Google's image/editing lane, and add **Gemini 3.8 Flash TTS** as the
quality-focused Gemini speech lane. Keep **ElevenLabs v4** for expressive
speech and account voices. Keep the specialized video and media-processing
models until a replacement is evaluated for the same job.

This is a source/capability audit plus a **12-image live spot check**, not a
statistically significant ranking. Video, speech, music, lip-sync, upscaling,
and segmentation recommendations below are based on current provider
documentation and catalog checks, not newly generated quality comparisons.
No model default or version alias was changed by this evaluation.

## Recommended model by job

| Job | Quality-first choice | Current curds state | Decision and evidence |
| --- | --- | --- | --- |
| General finished images | GPT Image 2.5 Sunburst | Flare is the default; Sunburst is selectable | Prefer Sunburst for a quality profile. OpenAI identifies it as its most capable image model and emphasizes precise editing; the reference-edit sample also preserved the requested scene best. Keep Flare as the faster choice. [OpenAI](https://developers.openai.com/api/docs/models/gpt-image-2.5-sunburst) |
| Product/character reference edits | Sunburst first; Nano Banana 2.1 as an alternative | Nano Banana 2 is the only wrapped Google image version | Add 2.1 explicitly. Google reports improved editing, character consistency, text rendering, and panoramic output; the older Gemini 3.1 Flash Image is deprecated, with no shutdown date announced. Our single 2.1 sample also added unrequested food, so migration is not proof of perfect constraint adherence. [Google release notes](https://ai.google.dev/gemini-api/docs/changelog), [model](https://ai.google.dev/gemini-api/docs/models/gemini-nano-banana-2.1) |
| Alternative image/design generation | FLUX.3 Image as an additional option | Only FLUX.2 Pro is wrapped | Add a distinct model, not an alias retarget. It accepts up to ten reference images and different resolution tiers. Its typography sample was strong; its edit duplicated a glass. Retain FLUX.2 for existing workflows. [Replicate](https://replicate.com/black-forest-labs/flux-3-image) |
| Long/multireference video | Seedance 2.5 | Current default | Retain for 30-second clips and rich reference input. Its 720p ceiling matters: it is not the highest-resolution choice for every final video. [Replicate](https://replicate.com/bytedance/seedance-2.5) |
| Higher-resolution video | Kling 3.0 on Replicate; FLUX.3 Video as a future comparison candidate | Kling is wrapped; FLUX.3 is not | Use the existing high-resolution Kling route when resolution is required. FLUX.3 has promising provider-published video comparisons, but those compare against Seedance 2.0, not 2.5, and are explicitly preliminary. Do not declare it a measured replacement. [BFL](https://bfl.ai/blog/flux-3) |
| Expressive speech/custom voices | ElevenLabs v4 | Already preferred over v3 where accessible | Keep. The direct route supports account voices; the OpenRouter route uses presets. Keep Turbo as an explicit latency-oriented option rather than the maximum-quality default. [ElevenLabs](https://elevenlabs.io/blog/eleven-v4) |
| Gemini narration | Gemini 3.8 Flash TTS | `tts` still resolves to Gemini 3.1 | Add a new quality lane. Google distinguishes 3.8 Flash's fidelity/acting focus from Flash-Lite's throughput focus. OpenRouter lists both; the corresponding Replicate model IDs checked were unavailable. The input metadata/output contract also changed, so do not just rename the old Replicate model. [Google](https://ai.google.dev/gemini-api/docs/models/gemini-3.8-flash-tts), [OpenRouter](https://openrouter.ai/google/gemini-3.8-flash-tts) |
| Music/score | ElevenLabs Music v2.5 | Direct route already uses `music_v2_5` | Keep. It is the current quality-oriented model in the provider's documentation. [ElevenLabs](https://elevenlabs.io/blog/music-v2-5-model) |
| Songs with explicit lyrics | MiniMax Music 2.6 | Already wrapped | Keep as a separate workflow. It supports instrumental output, lyrics, prompt-based musical control, and longer songs. [Replicate](https://replicate.com/minimax/music-2.6) |
| SFX | Stable Audio 2.5 for the existing Replicate route; evaluate Stable Audio 3 separately | 2.5 is wrapped | Stable Audio 3 exists, but the official Replicate owner listing and checked model ID did not expose it. It requires another integration/deployment path; its release alone does not upgrade this route. [Stability](https://stability.ai/news-updates/meet-stable-audio-3-the-model-family-built-for-artistic-experimentation-with-open-weight-models), [Replicate listing](https://replicate.com/stability-ai) |
| Lip-sync | Existing lipsync-2-pro until a sync-3 route is added and tested | 2-pro is wrapped | sync-3 is a newer native 4K model on Sync's API. The official Replicate owner listing still exposes lipsync-2 and 2-pro, not sync-3. Another provider/key and acceptance tests are needed. [Sync](https://sync.so/docs/models/sync-3), [Replicate listing](https://replicate.com/sync) |
| Final-image upscaling | Evaluate/use the existing Topaz `upscale-pro` path for final delivery | Pruna is the default; Topaz is selectable | Pruna is explicitly speed-oriented. Topaz exposes high-fidelity and text-focused variants worth testing for final assets. No fresh upscaler quality comparison was run, so this is a workflow recommendation, not a measured superiority claim. [Pruna](https://replicate.com/prunaai/p-image-upscale), [Topaz](https://replicate.com/topazlabs/image-upscale) |
| Background removal | Keep BRIA RMBG 2.0 | Already wrapped | No verified drop-in successor was established. Its nonbinary alpha masks are appropriate for cutouts. [Replicate](https://replicate.com/bria/remove-background) |
| Talking-head generation | Keep Kling Avatar for the current contract | Already wrapped | No controlled comparison against a replacement was run. A newer general video model is not automatically an equivalent portrait-plus-audio model. |

## Live image experiment

Six models, two cases each, one output per case:

1. **Typography:** a 16:9 café advertisement containing five exact text
   strings, two croissants, and one coffee cup.
2. **Reference edit:** place a synthetic green oat-milk carton in a morning
   countertop scene, preserve its four label strings/visual identity, add one
   glass latte and the requested headline, and avoid extra products.

The reference was rendered from a deterministic SVG. Prompts were identical
across models. OpenAI runs used `quality=max` and `2048x1152`; FLUX.2 used the
same pixel dimensions. Nano Banana and FLUX.3 used their `2K` tiers, which
returned approximately 4.2 megapixels rather than 2.36 megapixels. Therefore,
the table is **not a normalized speed or cost benchmark**. Grounding/search
was disabled for the synthetic FLUX.3 task; Google search was left disabled.

OpenAI was called directly; the other models were called through Replicate.
There was no OpenRouter key configured, so its serving path was not live
tested. No real customer data was submitted.

| Model | Typography elapsed | Reference-edit elapsed | Returned size | Manually inspected observations |
| --- | ---: | ---: | --- | --- |
| GPT Image 2.5 Flare | 33.83 s | 35.82 s | 2048×1152 | Good typography and product label; added a period to the offer. The edit added a bowl of oats and altered some carton proportions. |
| GPT Image 2.5 Sunburst | 72.40 s | 76.38 s | 2048×1152 | Clean, detailed scenes and strongest reference-preserving result in this pair of tests. Typography added periods to two strings. The edit preserved the label and the single-carton/single-glass arrangement. |
| Nano Banana 2 | 15.13 s | 16.27 s | 2752×1536 | Readable advertisement but introduced a display bezel. The reference edit preserved the label and requested object count well. |
| Nano Banana 2.1 | 21.76 s | 30.84 s | 2752×1536 | Clean advertisement without the bezel; richer lighting and materials in the edit. Added unrequested background food. |
| FLUX.2 Pro | 12.73 s | 14.47 s | 2048×1152 | Readable typography with stray decorative marks. The edit duplicated the `500 mL` label text outside the label. |
| FLUX.3 Image | 39.31 s | 53.15 s | 2736×1536 | Clean typography; reference-edit label was readable but the output contained two glasses instead of one. |

Observations were made with model identities visible. They are qualitative,
not blind human preference scores. OCR was also recorded, but it missed
some plainly visible text and is not used as the authoritative score. With
only two cases per model, differences may be prompt-specific; no confidence
intervals or general win rates can be inferred.

### Reproduction and artifacts

- [Interactive full-resolution comparison](/tmp/curds-model-eval/comparison.html)
- [Machine-readable observations and hashes](model-evaluation-2026-10-08.json)
- Raw images, prompts, successful invocation metadata, and logs are in
  `/tmp/curds-model-eval/`. These local images are not checked into Git.
- Six initial CLI invocations were rejected locally because the documented
  `-size` flag was not registered. Two new-model edit invocations were
  rejected by Replicate for a string where the schema required an array.
  These setup failures were corrected; their times are excluded above.
  No quality-driven rerolls were made.
- Prices were inspected separately, not inferred from elapsed time. For
  example, FLUX.3's listed 2K endpoint price is $0.10/image; its launch
  discount expired on October 8 at 15:00 UTC. Actual billed totals were not
  collected. [BFL pricing](https://bfl.ai/pricing)

## Integration gaps revealed by the audit

1. **Replicate already serves GPT Image 2.5 Flare and Sunburst.** Curds does
   not map either, so a Replicate-only setup unnecessarily falls back to GPT
   Image 2. Their authenticated schemas were fetched successfully. The 2.5
   wrapper accepts more aspect ratios, compression, and quality levels than
   the older wrapper; add it with model-aware validation/building rather than
   treating every Replicate GPT model as the old contract.
   [Sunburst on Replicate](https://replicate.com/openai/gpt-image-2.5-sunburst)
2. **Nano Banana 2.1 is available through both configured-provider families.**
   Its Replicate schema uses `image_input` arrays and `1K`/`2K`/`4K`, like the
   existing family. Add a distinct `nano-banana-2.1` key and retain the explicit
   `nano-banana-2` version for compatibility.
   [Replicate](https://replicate.com/google/nano-banana-2.1),
   [OpenRouter](https://openrouter.ai/google/gemini-nano-banana-2.1)
3. **FLUX.3 is a separate contract.** Replicate uses `images` rather than
   FLUX.2's reference field, and tiered `resolution` instead of megapixels.
   Add a new builder; do not redirect `flux-2-pro` to it.
4. **Gemini 3.8 speech is missing.** Add the explicit 3.8 model through
   OpenRouter and preserve the old 3.1 route where requested. Native Google
   3.8 uses structured speech metadata; OpenRouter maps its standard
   `instructions` field to it. It was not live-tested without an OpenRouter
   key. [OpenRouter speech contract](https://openrouter.ai/docs/guides/overview/multimodal/tts)
5. **Transparency guidance is stale.** Current official OpenAI documentation
   permits transparent PNG/WebP output on GPT Image 2.5, while curds documentation and its TUI omitted it. The raw string
   flag was already forwarded; the gap was guidance and format validation,
   not an unconditional API-layer rejection. That is a capability gap separate from model selection and
   needs implementation/tests plus documentation updates.
   [OpenAI Images API](https://developers.openai.com/api/reference/resources/images/methods/generate)

The evaluation fixed only the missing `-size` CLI registration and added a
regression test that checks it reaches the provider. Model mappings, defaults,
and user configuration are unchanged. The items above are concrete follow-up
work, not claims that those integrations have already shipped.

## Immediate quality-first usage

Already supported:

```bash
curds -no-tui -model gpt-image-2.5-sunburst -quality max \
  -size 2048x1152 -prompt "Your final image prompt" -output final.png

curds -no-tui -model tts-elevenlabs \
  -prompt "[warmly] Your spoken text." -output narration.mp3
```

Version 0.8.0 adds a first-class Nano Banana 2.1 wrapper. The raw surface
used during the experiment also remains available:

```bash
curds run -output image.png google/nano-banana-2.1 \
  prompt="Your image prompt" aspect_ratio=16:9 resolution=2K output_format=png
```

For an optional persistent quality profile, select
`default_model = "gpt-image-2.5-sunburst"`; the shipped default remains Flare. The evaluation did not rewrite
the user's config or silently change a version-specific model name.
