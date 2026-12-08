package curds

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestOpenRouterImages(t *testing.T) {
	for _, tc := range []struct{ model, id string }{
		{GPTImage26Model, "openai/gpt-image-2.6-flare"},
		{GPTImage26SunburstModel, "openai/gpt-image-2.6-sunburst"},
		{GPTImage25Model, "openai/gpt-image-2.5-flare"},
		{GPTImage25SunburstModel, "openai/gpt-image-2.5-sunburst"},
		{GPTImage2Model, "openai/gpt-image-2"},
		{FluxImageModel, "black-forest-labs/flux.2-pro"},
		{NanoBananaImageModel, "google/gemini-3.1-flash-image"},
		{Flux3ImageModel, "black-forest-labs/flux-3-image"},
		{NanoBanana21ImageModel, "google/gemini-nano-banana-2.1"},
		{NanoBanana3ImageModel, "google/gemini-nano-banana-3"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			var body map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/images" || r.Header.Get("Authorization") != "Bearer router-key" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString([]byte("png-bytes")), "media_type": "image/png"}}})
			}))
			defer srv.Close()
			c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			r := &Request{Provider: ProviderOpenRouter, Token: "router-key", Model: tc.model, Prompt: "test", InputImages: []string{"https://example.com/ref.png"}, OutputFormat: "png"}
			res, err := c.Generate(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if body["model"] != tc.id {
				t.Fatalf("model = %v, want %s", body["model"], tc.id)
			}
			refs, ok := body["input_references"].([]any)
			if !ok || len(refs) != 1 {
				t.Fatalf("references = %v", body["input_references"])
			}
			if len(res.Images) != 1 || string(res.Images[0].Bytes) != "png-bytes" || res.Images[0].Format != "png" {
				t.Fatal(res)
			}
			if _, ok := body["moderation"]; ok {
				t.Fatal("unsupported moderation field")
			}
		})
	}
}

func TestOpenRouterFluxAndMAIImageBodies(t *testing.T) {
	const ref = "https://example.com/ref.png"
	for _, tc := range []struct {
		name, model string
		request     Request
		fields      map[string]any
	}{
		{"flux3 768", Flux3ImageModel, Request{ImageResolution: "768", Quality: "max", OutputFormat: "png"}, map[string]any{"resolution": "768"}},
		{"flux31 default", Flux31ImageModel, Request{}, map[string]any{"resolution": "1K"}},
		{"flux31 auto", Flux31ImageModel, Request{Quality: "auto", OutputFormat: "png"}, map[string]any{"resolution": "1K", "output_format": "png"}},
		{"flux31 low", Flux31ImageModel, Request{Quality: "low", ImageResolution: "2.5k", OutputFormat: "jpeg", InputImages: []string{ref}}, map[string]any{"quality": "low", "resolution": "2.5K", "output_format": "jpeg"}},
		{"flux31 high", Flux31ImageModel, Request{Quality: "high", ImageResolution: "3.5K", OutputFormat: "png"}, map[string]any{"quality": "high", "resolution": "3.5K", "output_format": "png"}},
		{"flux31 xhigh", Flux31ImageModel, Request{Quality: "xhigh", OutputFormat: "webp"}, map[string]any{"quality": "high", "resolution": "1K"}},
		{"flux31 max", Flux31ImageModel, Request{Quality: "max", ImageResolution: "4K"}, map[string]any{"quality": "high", "resolution": "4K"}},
		{"mai auto", MAIImage27Model, Request{}, nil},
		{"mai transparent", MAIImage27Model, Request{Background: "transparent", OutputFormat: "png", InputImages: []string{ref}}, map[string]any{"background": "transparent"}},
		{"mai flash opaque", MAIImage27FlashModel, Request{Background: "opaque", OutputFormat: "jpeg", InputImages: []string{ref}}, map[string]any{"background": "opaque"}},
		{"mai flash transparent", MAIImage27FlashModel, Request{Background: "transparent", OutputFormat: "webp"}, map[string]any{"background": "transparent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := map[string]any{"model": tc.model, "prompt": "test", "aspect_ratio": "3:2", "n": float64(1)}
			for k, v := range tc.fields {
				want[k] = v
			}
			if len(tc.request.InputImages) > 0 {
				want["input_references"] = []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": ref}}}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/images" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if !reflect.DeepEqual(body, want) {
					t.Errorf("body = %v, want %v", body, want)
				}
				w.Write([]byte(`{"data":[{"b64_json":"cG5n","media_type":"image/png"}]}`))
			}))
			defer srv.Close()
			c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			r := tc.request
			r.Provider, r.Token, r.Model, r.Prompt = ProviderOpenRouter, "key", tc.model, "test"
			r.AspectRatio, r.OutputCompression = "3:2", 90
			res, err := c.Generate(context.Background(), &r)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Images) != 1 || res.Images[0].Format != "png" {
				t.Fatalf("returned image format: %+v", res.Images)
			}
		})
	}
}

func TestOpenRouterImageLimits(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		request     Request
		wantErr     string
	}{
		{"flux31 ten refs", Flux31ImageModel, Request{InputImages: make([]string, 10), AspectRatio: "7:5"}, ""},
		{"flux31 eleven refs", Flux31ImageModel, Request{InputImages: make([]string, 11)}, "at most 10"},
		{"flux31 ratio", Flux31ImageModel, Request{AspectRatio: "4:1"}, "aspect ratio"},
		{"flux31 old tier", Flux31ImageModel, Request{ImageResolution: "768"}, "-image-resolution"},
		{"flux31 old tier alias", Flux31ImageModel, Request{ImageResolution: "768sq"}, "-image-resolution"},
		{"flux3 new tier", Flux3ImageModel, Request{ImageResolution: "2.5k"}, "-image-resolution"},
		{"flux31 medium", Flux31ImageModel, Request{Quality: "medium"}, "auto, low, high, xhigh, or max"},
		{"flux31 multiple", Flux31ImageModel, Request{NumImages: 2}, "one image"},
		{"flux31 seed", Flux31ImageModel, Request{Seed: 1}, "-seed"},
		{"flux31 size", Flux31ImageModel, Request{Size: "1024x1024"}, "-size"},
		{"mai five refs", MAIImage27Model, Request{InputImages: make([]string, 5), AspectRatio: "auto"}, ""},
		{"mai six refs", MAIImage27Model, Request{InputImages: make([]string, 6)}, "at most 5"},
		{"mai flash six refs", MAIImage27FlashModel, Request{InputImages: make([]string, 6)}, "at most 5"},
		{"mai ratio", MAIImage27Model, Request{AspectRatio: "7:5"}, "aspect ratio"},
		{"mai flash ratio", MAIImage27FlashModel, Request{AspectRatio: "21:9"}, "aspect ratio"},
		{"mai size", MAIImage27Model, Request{Size: "1024x1024"}, "-size"},
		{"mai resolution", MAIImage27Model, Request{ImageResolution: "2k"}, "-image-resolution"},
		{"mai quality", MAIImage27Model, Request{Quality: "high"}, "-quality"},
		{"mai multiple", MAIImage27FlashModel, Request{NumImages: 2}, "one image"},
		{"mai seed", MAIImage27FlashModel, Request{Seed: 1}, "-seed"},
		{"mai background", MAIImage27Model, Request{Background: "white"}, "-background"},
		{"mai jpeg alpha", MAIImage27FlashModel, Request{Background: "transparent", OutputFormat: "jpeg"}, "png or webp"},
		{"mai router moderation", MAIImage27Model, Request{Moderation: "low"}, "-moderation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.request
			r.Provider, r.Token, r.Model, r.Prompt = ProviderOpenRouter, "key", tc.model, "test"
			r.applyDefaults()
			err := r.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestOpenRouterSpeech(t *testing.T) {
	for _, model := range []string{"google/gemini-3.1-flash-tts-preview", TTSGemini38Model, TTSGemini38LiteModel, "minimax/speech-2.8-hd", "elevenlabs/eleven-v3", "elevenlabs/eleven-v4", "elevenlabs/eleven-v4-turbo"} {
		t.Run(model, func(t *testing.T) {
			var body map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/audio/speech" || r.Header.Get("Authorization") != "Bearer key" {
					t.Error("unexpected speech request")
				}
				json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Write([]byte("mp3"))
			}))
			defer srv.Close()
			r := &Request{Provider: ProviderOpenRouter, Token: "key", Model: model, Prompt: "[warmly] Welcome.", OutputFormat: "wav"}
			c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			res, err := c.Generate(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if body["model"] != model || body["response_format"] != "mp3" {
				t.Fatal(body)
			}
			if len(res.Audios) != 1 || res.Audios[0].Format != "mp3" {
				t.Fatal(res)
			}
			if strings.HasPrefix(model, "elevenlabs/") && body["voice"] != "george" {
				t.Fatal(body["voice"])
			}
		})
	}
}

func TestOpenRouterVideoLifecycle(t *testing.T) {
	for _, model := range []string{Seedance25VideoModel, SeedanceVideoModel, KlingVideoModel, MinimaxVideoModel, DefaultXaiVideoModel, GrokImagineVideoModel} {
		t.Run(model, func(t *testing.T) {
			var body map[string]any
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.Header.Get("Authorization") != "Bearer key" {
					t.Error("missing token")
				}
				switch r.URL.Path {
				case "/videos":
					json.NewDecoder(r.Body).Decode(&body)
					w.WriteHeader(202)
					w.Write([]byte(`{"id":"job-1","status":"pending","polling_url":"https://attacker.invalid/steal"}`))
				case "/videos/job-1":
					w.Write([]byte(`{"id":"job-1","status":"completed","unsigned_urls":["https://attacker.invalid/steal"]}`))
				case "/videos/job-1/content":
					w.Write([]byte("mp4"))
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer srv.Close()
			c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			r := &Request{Provider: ProviderOpenRouter, Token: "key", Model: model, Prompt: "test", PollInterval: time.Millisecond, InputImages: []string{"https://example.com/frame.png"}}
			res, err := c.Generate(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if len(paths) != 3 || len(res.Videos) != 1 || string(res.Videos[0].Bytes) != "mp4" {
				t.Fatal(paths, res)
			}
			frames := body["frame_images"].([]any)
			if frames[0].(map[string]any)["frame_type"] != "first_frame" {
				t.Fatal(frames)
			}
			if model == KlingVideoModel && body["model"] != "kwaivgi/kling-v3.0-pro" {
				t.Fatal(body)
			}
		})
	}
}

func TestOpenRouterErrorsAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       string
	}{
		{"api", `{"error":{"message":"insufficient credits"}}`, 402, "insufficient credits"},
		{"empty", `{"data":[]}`, 200, "no images"},
		{"invalid", `{"data":[{"b64_json":"!"}]}`, 200, "invalid or empty"},
		{"truncated", `{`, 200, "decode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }))
			defer srv.Close()
			c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			_, err := c.Generate(context.Background(), &Request{Provider: ProviderOpenRouter, Token: "key", Prompt: "test"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":"job","status":"pending"}`)) }))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	c := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
	_, err := c.Generate(ctx, &Request{Provider: ProviderOpenRouter, Token: "key", Model: Seedance25VideoModel, Prompt: "test", PollInterval: time.Hour})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestOpenRouterRedirectDoesNotLeakKey(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("credential forwarded to another origin")
		}
		w.Write([]byte(`{"data":[{"b64_json":"cG5n","media_type":"image/png"}]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-key" {
			t.Error("missing origin credential")
		}
		http.Redirect(w, r, target.URL, http.StatusSeeOther)
	}))
	defer origin.Close()
	client := &Client{OpenRouter: &OpenRouterProvider{HTTPClient: target.Client(), APIBase: origin.URL}}
	if _, err := client.Generate(context.Background(), &Request{Provider: ProviderOpenRouter, Token: "private-key", Prompt: "test"}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRouterRejectsUnsupportedControls(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request Request
		want    string
	}{
		{"mask", Request{Model: GPTImage25Model, Mask: "mask.png", InputImages: []string{"image.png"}}, "-mask"},
		{"2.6 mask", Request{Model: "openai/gpt-image-2.6-sunburst", Mask: "mask.png", InputImages: []string{"image.png"}}, "OpenRouter does not support -mask"},
		{"music", Request{Model: MusicModel}, "does not support"},
		{"references", Request{Model: Seedance25VideoModel, ReferenceVideos: []string{"clip.mp4"}}, "image references only"},
		{"resolution", Request{Model: KlingVideoModel, VideoResolution: "1080p"}, "supports 720p"},
		{"speech controls", Request{Model: TTSSpeechModel, Emotion: "calm"}, "-emotion/-pitch"},
		{"v4 style", Request{Model: "elevenlabs/eleven-v4", Style: floatPointer(0.5)}, "style"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.request
			r.Provider = ProviderOpenRouter
			r.Token = "key"
			r.Prompt = "test"
			r.applyDefaults()
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func floatPointer(v float64) *float64 { return &v }
