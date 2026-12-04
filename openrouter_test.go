package curds

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
