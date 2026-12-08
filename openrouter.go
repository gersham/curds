package curds

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OpenRouterProvider implements the dedicated Images, Videos and Speech APIs.
// APIBase exists for local testing; the CLI always uses the public API.
type OpenRouterProvider struct {
	HTTPClient *http.Client
	APIBase    string
}

func (p *OpenRouterProvider) Name() string { return ProviderOpenRouter }
func (p *OpenRouterProvider) base() string {
	if p.APIBase != "" {
		return strings.TrimRight(p.APIBase, "/")
	}
	return "https://openrouter.ai/api/v1"
}

func (p *OpenRouterProvider) Generate(ctx context.Context, req *Request) (*Result, error) {
	model, ok := OpenRouterModel(req.Model)
	if !ok {
		return nil, fmt.Errorf("unsupported OpenRouter model %q", req.Model)
	}
	logInfo(req, "generation.started", "provider", ProviderOpenRouter, "model", model)
	switch {
	case IsVideoModel(req.Model):
		return p.video(ctx, req, model)
	case IsTTSModel(req.Model):
		return p.speech(ctx, req, model)
	default:
		return p.images(ctx, req, model)
	}
}

// Models shared with another provider reuse that provider's validation.
func (r *Request) validateOpenRouterModel() error {
	if isOpenRouterOnlyImage(r.Model) {
		return r.validateOpenRouterOnlyImage()
	}
	c := *r
	c.Model = canonicalModel(r.Model)
	c.Provider = ProviderReplicate
	switch {
	case c.Model == GPTImage2Model || isGPTImageFlareOrSunburst(c.Model):
		c.Provider = ProviderOpenAI
	case IsGemini38TTSModel(c.Model):
		c.Model = TTSGeminiModel // shared conservative text/voice validation; speech builder uses the original 3.8 ID
	case IsXaiVideoModel(c.Model):
		c.Provider = ProviderXai
	case IsElevenLabsDirectTTSModel(c.Model):
		c.Provider = ProviderElevenLabs
	case IsTTSElevenLabsModel(c.Model):
		c.Provider, c.Model = ProviderElevenLabs, "eleven_v3"
	}
	return c.Validate()
}

func (r *Request) validateOpenRouter() error {
	if err := r.validateOpenRouterModel(); err != nil {
		return err
	}
	if r.Mask != "" {
		return errors.New("OpenRouter does not support -mask; use -provider openai")
	}
	if r.ReplicateBYOKey != "" {
		return errors.New("-replicate-openai-key requires -provider replicate")
	}
	if r.Moderation != "" && r.Moderation != "auto" {
		return errors.New("OpenRouter does not expose -moderation; use -provider openai")
	}
	if r.User != "" {
		return errors.New("OpenRouter does not expose the image -user field; use -provider openai")
	}
	if IsVideoModel(r.Model) {
		if len(r.ReferenceVideos) > 0 || len(r.ReferenceAudios) > 0 {
			return errors.New("OpenRouter video route supports image references only; use -provider replicate for -reference-video/-reference-audio")
		}
		if (len(r.InputImages) == 1 || r.LastFrameImage != "") && len(r.ReferenceImages) > 0 {
			return errors.New("OpenRouter cannot combine frame images and reference images; use -provider replicate")
		}
		if IsKlingVideoModel(r.Model) && r.VideoResolution != "720p" {
			return errors.New("OpenRouter Kling 3.0 supports 720p; use -video-resolution 720p or -provider replicate for 1080p/4k")
		}
		if IsMinimaxVideoModel(r.Model) && (r.VideoResolution != "2k" || (r.VideoDuration != 0 && r.VideoDuration < 5)) {
			return errors.New("OpenRouter MiniMax H3 requires 2k and 5-15 seconds; use -provider replicate for 768p/4s")
		}
		if IsSeedanceModel(r.Model) && r.VideoDuration == -1 {
			return errors.New("OpenRouter requires a fixed video duration; omit -video-duration or use 4-30 seconds (4-15 for Seedance 2.0)")
		}
	}
	if IsNanoBananaImageModel(r.Model) {
		if IsNanoBanana3ImageModel(r.Model) && r.Background == "transparent" {
			return errors.New("OpenRouter Nano Banana 3 has no transparent background; use -provider replicate")
		}
		if r.ImageResolution != "" && NanoBananaImageResolution(r.ImageResolution) == "" {
			return fmt.Errorf("Nano Banana -image-resolution must be 1k, 2k, 4k, or 8k (8k on nano-banana-3); got %q", r.ImageResolution)
		}
		if err := checkNanoBananaVersion(r.Model, r.AspectRatio, r.ImageResolution); err != nil {
			return err
		}
	}
	if IsTTSElevenLabsModel(r.Model) || IsElevenLabsDirectTTSModel(r.Model) {
		if !openRouterElevenLabsVoices[strings.ToLower(r.Voice)] {
			return errors.New("OpenRouter ElevenLabs voice must be one of its preset names (for example george, sarah, or lily); use -provider elevenlabs for account voice IDs")
		}
	}
	if IsTTSSpeechModel(r.Model) && (r.Emotion != "" || r.Pitch != 0) {
		return errors.New("OpenRouter MiniMax speech does not expose -emotion/-pitch; use -provider replicate")
	}
	if IsFluxImageModel(r.Model) {
		if r.OutputFormat == "webp" {
			return errors.New("OpenRouter FLUX.2 Pro outputs png or jpeg; use -output-format png")
		}
		if r.ImageResolution != "" {
			return errors.New("OpenRouter FLUX.2 Pro uses -size instead of -image-resolution")
		}
	}
	return nil
}

// request keeps credentials on the API origin, including across redirects.
// Job-provided polling/download URLs never control an authenticated request.
func (p *OpenRouterProvider) request(ctx context.Context, req *Request, method, path string, body any) ([]byte, string, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, "", err
		}
		payload = bytes.NewReader(b)
		// Log only field names and model: payloads may contain private media.
		logDebug(req, "openrouter.request", "method", method, "path", path, "model", req.Model)
	}
	hreq, err := http.NewRequestWithContext(ctx, method, p.base()+path, payload)
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("Authorization", "Bearer "+req.Token)
	if body != nil {
		hreq.Header.Set("Content-Type", "application/json")
	}
	client := *httpClientOrDefault(p.HTTPClient)
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		origin := via[0].URL
		if next.URL.Scheme != origin.Scheme || next.URL.Host != origin.Host {
			next.Header.Del("Authorization")
			if next.URL.Scheme != "https" {
				return errors.New("OpenRouter redirect must use HTTPS")
			}
		}
		if previousRedirect != nil {
			return previousRedirect(next, via)
		}
		return nil
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read OpenRouter response: %w", err)
	}
	logInfo(req, "openrouter.response", "status_code", resp.StatusCode, "bytes", len(b))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("openrouter API %d: %s", resp.StatusCode, strings.ReplaceAll(openRouterError(b), req.Token, "[REDACTED]"))
	}
	return b, resp.Header.Get("Content-Type"), nil
}

func openRouterError(b []byte) string {
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &envelope) == nil && len(envelope.Error) > 0 {
		var structured struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(envelope.Error, &structured) == nil && structured.Message != "" {
			return structured.Message
		}
		var message string
		if json.Unmarshal(envelope.Error, &message) == nil {
			return message
		}
	}
	return "request failed" // Never echo arbitrary response bodies or credentials.
}

func openRouterReferences(paths []string, kind string) ([]map[string]any, error) {
	urls, err := encodeMediaAsDataURLs(paths)
	if err != nil {
		return nil, err
	}
	refs := make([]map[string]any, 0, len(urls))
	for _, u := range urls {
		refs = append(refs, map[string]any{"type": kind, kind: map[string]string{"url": u}})
	}
	return refs, nil
}

func (p *OpenRouterProvider) images(ctx context.Context, req *Request, model string) (*Result, error) {
	body := map[string]any{"model": model, "prompt": req.Prompt, "n": req.NumImages}
	switch {
	case model == Flux31ImageModel:
		body["aspect_ratio"] = req.AspectRatio
		body["resolution"] = flux31Resolution(req.ImageResolution)
		quality, err := flux31Quality(req.Quality)
		if err != nil {
			return nil, err
		}
		if quality != "" {
			body["quality"] = quality
		}
		if req.OutputFormat == "png" || req.OutputFormat == "jpeg" {
			body["output_format"] = req.OutputFormat
		}
	case isMAIImageModel(model):
		body["aspect_ratio"] = req.AspectRatio
		if req.Background == "opaque" || req.Background == "transparent" {
			body["background"] = req.Background
		}
	case IsFlux3ImageModel(req.Model):
		body["aspect_ratio"] = req.AspectRatio
		tier := Flux3Resolution(req.ImageResolution)
		if tier == "768sq" {
			tier = "768"
		}
		body["resolution"] = strings.ToUpper(tier)
	case IsNanoBananaImageModel(req.Model):
		body["output_format"] = req.OutputFormat
		body["aspect_ratio"] = req.AspectRatio
		if r := NanoBananaImageResolution(req.ImageResolution); r != "" {
			body["resolution"] = r
		}
	case IsFluxImageModel(req.Model):
		body["output_format"] = req.OutputFormat
		if req.Size != "" {
			body["size"] = req.Size
		} else {
			body["aspect_ratio"] = req.AspectRatio
		}
		if req.Seed != 0 {
			body["seed"] = req.Seed
		}
	default:
		body["output_format"] = req.OutputFormat
		body["size"] = ResolveSize(req)
		body["quality"] = req.Quality
		body["background"] = req.Background
		if req.OutputFormat == "jpeg" || req.OutputFormat == "webp" {
			body["output_compression"] = req.OutputCompression
		}
	}
	if len(req.InputImages) > 0 {
		refs, err := openRouterReferences(req.InputImages, "image_url")
		if err != nil {
			return nil, fmt.Errorf("prepare OpenRouter image references: %w", err)
		}
		body["input_references"] = refs
	}
	b, _, err := p.request(ctx, req, http.MethodPost, "/images", body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []struct {
			B64       string `json:"b64_json"`
			MediaType string `json:"media_type"`
		} `json:"data"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("decode OpenRouter images: %w", err)
	}
	if len(out.Error) > 0 && string(out.Error) != "null" {
		return nil, errors.New(strings.ReplaceAll(openRouterError(b), req.Token, "[REDACTED]"))
	}
	if len(out.Data) == 0 {
		return nil, errors.New("OpenRouter returned no images")
	}
	res := &Result{}
	for _, item := range out.Data {
		data, err := base64.StdEncoding.DecodeString(item.B64)
		if err != nil || len(data) == 0 {
			return nil, errors.New("OpenRouter returned invalid or empty image data")
		}
		format := req.OutputFormat
		mediaType, _, _ := mime.ParseMediaType(item.MediaType)
		switch mediaType {
		case "image/png":
			format = "png"
		case "image/jpeg":
			format = "jpeg"
		case "image/webp":
			format = "webp"
		case "":
		default:
			return nil, fmt.Errorf("unsupported OpenRouter image media type %q", mediaType)
		}
		res.Images = append(res.Images, Image{Bytes: data, Format: format})
	}
	return res, nil
}

func (p *OpenRouterProvider) speech(ctx context.Context, req *Request, model string) (*Result, error) {
	// OpenRouter supports mp3 or raw PCM; request mp3 so the existing audio
	// saver can transcode WAV without guessing a PCM sample rate.
	voice := req.Voice
	if IsTTSElevenLabsModel(req.Model) || IsElevenLabsDirectTTSModel(req.Model) {
		voice = strings.ToLower(voice)
	}
	body := map[string]any{"model": model, "input": req.Prompt, "voice": voice, "response_format": "mp3"}
	if req.Instructions != "" {
		body["instructions"] = req.Instructions
	}
	if req.Speed != 0 {
		body["speed"] = req.Speed
	}
	settings := map[string]any{}
	if req.Stability != nil {
		settings["stability"] = *req.Stability
	}
	if req.SimilarityBoost != nil {
		settings["similarity_boost"] = *req.SimilarityBoost
	}
	if req.Style != nil {
		settings["style"] = *req.Style
	}
	if req.SpeakerBoost != nil {
		settings["use_speaker_boost"] = *req.SpeakerBoost
	}
	if len(settings) > 0 {
		body["provider"] = map[string]any{"options": map[string]any{"elevenlabs": map[string]any{"voice_settings": settings}}}
	}

	b, contentType, err := p.request(ctx, req, http.MethodPost, "/audio/speech", body)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New("OpenRouter returned no audio")
	}
	if strings.Contains(contentType, "json") {
		return nil, errors.New(strings.ReplaceAll(openRouterError(b), req.Token, "[REDACTED]"))
	}
	return &Result{Audios: []Audio{{Bytes: b, Format: "mp3"}}}, nil
}

func (p *OpenRouterProvider) video(ctx context.Context, req *Request, model string) (*Result, error) {
	body := map[string]any{"model": model, "prompt": req.Prompt, "resolution": req.VideoResolution}
	if IsMinimaxVideoModel(req.Model) {
		body["resolution"] = "2K"
	}
	if req.AspectRatio != "" && req.AspectRatio != "auto" && req.AspectRatio != "adaptive" {
		body["aspect_ratio"] = req.AspectRatio
	}
	if req.VideoDuration > 0 {
		body["duration"] = req.VideoDuration
	}
	if req.GenerateAudio != nil {
		body["generate_audio"] = *req.GenerateAudio
	}
	if req.Seed != 0 {
		body["seed"] = req.Seed
	}
	inputs := req.InputImages
	refs := append([]string(nil), req.ReferenceImages...)
	if IsSeedanceModel(req.Model) || IsMinimaxVideoModel(req.Model) {
		if len(inputs) > 1 {
			refs = append(inputs, refs...)
			inputs = nil
		}
	}
	frames, err := openRouterReferences(inputs, "image_url")
	if err != nil {
		return nil, err
	}
	for _, frame := range frames {
		frame["frame_type"] = "first_frame"
	}
	if req.LastFrameImage != "" {
		last, err := openRouterReferences([]string{req.LastFrameImage}, "image_url")
		if err != nil {
			return nil, err
		}
		last[0]["frame_type"] = "last_frame"
		frames = append(frames, last[0])
	}
	if len(frames) > 0 {
		body["frame_images"] = frames
	}
	if len(refs) > 0 {
		references, err := openRouterReferences(refs, "image_url")
		if err != nil {
			return nil, err
		}
		body["input_references"] = references
	}
	b, _, err := p.request(ctx, req, http.MethodPost, "/videos", body)
	if err != nil {
		return nil, err
	}
	var job struct {
		ID     string          `json:"id"`
		Status string          `json:"status"`
		URLs   []string        `json:"unsigned_urls"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(b, &job); err != nil {
		return nil, fmt.Errorf("decode OpenRouter job: %w", err)
	}
	if job.ID == "" || strings.ContainsAny(job.ID, "/\\?#.% \t\r\n") {
		return nil, errors.New("OpenRouter returned an invalid video job ID")
	}
	path := "/videos/" + url.PathEscape(job.ID)
	interval := req.PollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}
	for {
		switch job.Status {
		case "completed":
			count := len(job.URLs)
			if count == 0 {
				return nil, errors.New("OpenRouter completed video job has no outputs")
			}
			res := &Result{}
			for i := 0; i < count; i++ {
				data, _, err := p.request(ctx, req, http.MethodGet, fmt.Sprintf("%s/content?index=%d", path, i), nil)
				if err != nil {
					return nil, err
				}
				if len(data) == 0 {
					return nil, errors.New("OpenRouter returned an empty video")
				}
				res.Videos = append(res.Videos, Video{Bytes: data, Format: "mp4"})
			}
			return res, nil
		case "failed", "cancelled", "canceled":
			return nil, fmt.Errorf("OpenRouter video %s: %s", job.Status, strings.ReplaceAll(openRouterError(b), req.Token, "[REDACTED]"))
		case "pending", "in_progress":
		default:
			return nil, fmt.Errorf("unknown OpenRouter video status %q", job.Status)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		b, _, err = p.request(ctx, req, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		job.Status, job.URLs, job.Error = "", nil, nil
		if err := json.Unmarshal(b, &job); err != nil {
			return nil, fmt.Errorf("decode OpenRouter video status: %w", err)
		}
	}
}
