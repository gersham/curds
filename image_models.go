package curds

import (
	"errors"
	"fmt"
	"strings"
)

const (
	ReplicateGPTImage2Model          = "openai/gpt-image-2"
	ReplicateGPTImage25Model         = "openai/gpt-image-2.5-flare"
	ReplicateGPTImage25SunburstModel = "openai/gpt-image-2.5-sunburst"
	ReplicateGPTImage26Model         = "openai/gpt-image-2.6-flare"
	ReplicateGPTImage26SunburstModel = "openai/gpt-image-2.6-sunburst"
	NanoBanana21ImageModel           = "google/nano-banana-2.1"
	Flux3ImageModel                  = "black-forest-labs/flux-3-image"
	TTSGemini38Model                 = "google/gemini-3.8-flash-tts"
	TTSGemini38LiteModel             = "google/gemini-3.8-flash-lite-tts"
)

func IsGPTImage25Model(model string) bool {
	m := canonicalModel(model)
	return m == GPTImage25Model || m == GPTImage25SunburstModel ||
		matchesReplicateModel(model, ReplicateGPTImage25Model) ||
		matchesReplicateModel(model, ReplicateGPTImage25SunburstModel)
}

func IsGPTImage26Model(model string) bool {
	m := canonicalModel(model)
	return m == GPTImage26Model || m == GPTImage26SunburstModel ||
		matchesReplicateModel(model, ReplicateGPTImage26Model) ||
		matchesReplicateModel(model, ReplicateGPTImage26SunburstModel)
}

func isGPTImageFlareOrSunburst(model string) bool {
	return IsGPTImage25Model(model) || IsGPTImage26Model(model)
}

func IsFlux3ImageModel(model string) bool { return matchesReplicateModel(model, Flux3ImageModel) }
func IsGemini38TTSModel(model string) bool {
	return matchesReplicateModel(model, TTSGemini38Model) || matchesReplicateModel(model, TTSGemini38LiteModel)
}

var Flux3AspectRatios = map[string]bool{
	"auto": true, "21:9": true, "2:1": true, "16:9": true, "3:2": true,
	"7:5": true, "4:3": true, "5:4": true, "1:1": true, "4:5": true,
	"3:4": true, "5:7": true, "2:3": true, "9:16": true, "1:2": true, "9:21": true,
}

// Flux3Resolution converts CLI tiers to the Replicate vocabulary. The
// OpenRouter builder maps 768sq to its normalized 768 tier separately.
func Flux3Resolution(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "1k"
	case "768", "768sq":
		return "768sq"
	case "1k":
		return "1k"
	case "1.5k":
		return "1.5k"
	case "2k":
		return "2k"
	case "4k":
		return "4k"
	default:
		return ""
	}
}

func (r *Request) validateFlux3Image() error {
	if r.Provider != ProviderReplicate && r.Provider != ProviderOpenRouter {
		return errors.New("FLUX.3 requires replicate or openrouter")
	}
	if r.NumImages != 1 {
		return errors.New("FLUX.3 produces one image per request")
	}
	if r.OutputFormat != "png" && r.OutputFormat != "jpeg" && r.OutputFormat != "webp" {
		return errors.New("FLUX.3 output_format must be png, jpeg, or webp")
	}
	if r.Size != "" {
		return errors.New("FLUX.3 uses -image-resolution 768sq|1k|1.5k|2k|4k, not -size")
	}
	if Flux3Resolution(r.ImageResolution) == "" {
		return errors.New("FLUX.3 -image-resolution must be 768sq, 1k, 1.5k, 2k, or 4k")
	}
	if !Flux3AspectRatios[r.AspectRatio] {
		return fmt.Errorf("unsupported FLUX.3 aspect ratio %q", r.AspectRatio)
	}
	if r.Mask != "" || r.Seed != 0 {
		return errors.New("FLUX.3 does not accept -mask or -seed")
	}
	if len(r.ReferenceImages)+len(r.ReferenceVideos)+len(r.ReferenceAudios) > 0 {
		return errors.New("FLUX.3 takes references through -input-image")
	}
	return nil
}

// ReplicateGPT25Sizes lists the named ratios and pixel sizes accepted by
// Replicate's GPT Image 2.5 and 2.6 wrappers.
var ReplicateGPT25Sizes = map[string]bool{
	"1:1": true, "3:2": true, "2:3": true, "4:3": true, "3:4": true, "16:9": true, "9:16": true, "auto": true,
	"1024x1024": true, "1536x1024": true, "1024x1536": true, "1536x1152": true, "1152x1536": true,
	"2048x2048": true, "2048x1152": true, "1152x2048": true, "3840x2160": true, "2160x3840": true,
}

func (r *Request) replicateGPT25Size() string {
	if r.Size != "" {
		return ResolveSize(r)
	}
	if ReplicateGPT25Sizes[r.AspectRatio] {
		return r.AspectRatio
	}
	if _, known := AspectRatioSizes[r.AspectRatio]; !known {
		return r.AspectRatio
	}
	return ResolveSize(r)
}

func (r *Request) validateGPT25Replicate() error {
	if !ReplicateGPT25Sizes[r.replicateGPT25Size()] {
		return fmt.Errorf("Replicate model %s does not support this size/aspect ratio; use 1:1, 3:2, 2:3, 4:3, 3:4, 16:9, 9:16, or -provider openai for custom sizes", r.Model)
	}
	if r.Mask != "" {
		return fmt.Errorf("Replicate model %s does not support -mask; use -provider openai", r.Model)
	}
	return nil
}

func (r *Request) validateImageBackground() error {
	return CheckImageBackground(r.Model, r.Background, r.OutputFormat)
}

// CheckImageBackground validates alpha support before any provider request.
func CheckImageBackground(model, background, format string) error {
	if background != "transparent" {
		return nil
	}
	if !isGPTImageFlareOrSunburst(model) {
		return errors.New("-background transparent requires GPT Image 2.5 or 2.6 Flare or Sunburst")
	}
	if format != "png" && format != "webp" {
		return errors.New("transparent backgrounds require png or webp output")
	}
	return nil
}
