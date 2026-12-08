package curds

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReplicateNewImageContracts(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		request     Request
		fields      map[string]any
		absent      []string
	}{
		{"nano21", NanoBanana21ImageModel, Request{ImageResolution: "2k", InputImages: []string{"https://example.com/ref.png"}}, map[string]any{"resolution": "2K", "output_format": "png"}, []string{"images", "input_images"}},
		{"nano3", NanoBanana3ImageModel, Request{ImageResolution: "8k", Background: "transparent", AspectRatio: "16:9"}, map[string]any{"resolution": "8K", "output_format": "png", "transparent_background": true}, []string{"images", "input_images"}},
		{"nano3 opaque", NanoBanana3ImageModel, Request{ImageResolution: "4k"}, map[string]any{"resolution": "4K"}, []string{"transparent_background"}},
		{"flux3", Flux3ImageModel, Request{ImageResolution: "1.5k", InputImages: []string{"https://example.com/ref.png"}}, map[string]any{"resolution": "1.5k", "output_format": "png"}, []string{"input_images", "image_input", "width", "height"}},
		{"flare", ReplicateGPTImage25Model, Request{Size: "2048x1152", Background: "transparent", OutputCompression: 81, User: "user-123"}, map[string]any{"aspect_ratio": "2048x1152", "background": "transparent", "output_compression": float64(81), "user_id": "user-123"}, nil},
		{"sunburst", ReplicateGPTImage25SunburstModel, Request{AspectRatio: "16:9", Quality: "max"}, map[string]any{"aspect_ratio": "16:9", "quality": "max"}, nil},
		{"2.6 flare", ReplicateGPTImage26Model, Request{Size: "2048x1152", Background: "transparent", OutputCompression: 81, User: "user-123"}, map[string]any{"aspect_ratio": "2048x1152", "background": "transparent", "output_compression": float64(81), "user_id": "user-123"}, nil},
		{"2.6 sunburst", ReplicateGPTImage26SunburstModel, Request{AspectRatio: "16:9", Quality: "max", InputImages: []string{"https://example.com/ref.png"}}, map[string]any{"aspect_ratio": "16:9", "quality": "max"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input map[string]any
			assets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("png")) }))
			defer assets.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/models/"+tc.model+"/predictions" {
					t.Errorf("path %s", r.URL.Path)
				}
				var body struct {
					Input map[string]any `json:"input"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				input = body.Input
				json.NewEncoder(w).Encode(map[string]any{"id": "test", "status": "succeeded", "output": assets.URL + "/image.png"})
			}))
			defer srv.Close()
			r := tc.request
			r.Provider = ProviderReplicate
			r.Token = "token"
			r.Model = tc.model
			r.Prompt = "test"
			r.OutputFormat = "png"
			client := &Client{Replicate: &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
			res, err := client.Generate(context.Background(), &r)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Images) != 1 {
				t.Fatal(res)
			}
			for field, want := range tc.fields {
				if input[field] != want {
					t.Errorf("%s=%v want %v", field, input[field], want)
				}
			}
			for _, field := range tc.absent {
				if _, ok := input[field]; ok {
					t.Errorf("unexpected %s", field)
				}
			}
			if tc.name == "nano21" {
				if refs, ok := input["image_input"].([]any); !ok || len(refs) != 1 {
					t.Fatal(input)
				}
			}
			if tc.name == "flux3" {
				if refs, ok := input["images"].([]any); !ok || len(refs) != 1 {
					t.Fatal(input)
				}
			}
			if tc.model == ReplicateGPTImage26SunburstModel {
				if refs, ok := input["input_images"].([]any); !ok || len(refs) != 1 || refs[0] != "https://example.com/ref.png" {
					t.Fatalf("input_images = %v", input["input_images"])
				}
			}
		})
	}
}

func TestNewModelValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    Request
		want string
	}{
		{"nano21 refs", Request{Model: NanoBanana21ImageModel, InputImages: make([]string, 15)}, "at most 14"},
		{"nano3 refs", Request{Model: NanoBanana3ImageModel, InputImages: make([]string, 15)}, "at most 14"},
		{"nano3 alpha jpeg", Request{Model: NanoBanana3ImageModel, Background: "transparent", OutputFormat: "jpeg"}, "require png"},
		{"nano3 extreme ratio", Request{Model: NanoBanana3ImageModel, AspectRatio: "8:1"}, "Nano Banana 3 aspect_ratio"},
		{"nano21 8k", Request{Model: NanoBanana21ImageModel, ImageResolution: "8k"}, "requires -model nano-banana-3"},
		{"nano21 alpha", Request{Model: NanoBanana21ImageModel, Background: "transparent"}, "requires GPT Image 2.5"},
		{"flux3 refs", Request{Model: Flux3ImageModel, InputImages: make([]string, 11)}, "at most 10"},
		{"flux3 pixels", Request{Model: Flux3ImageModel, Size: "1024x1024"}, "not -size"},
		{"flux3 resolution", Request{Model: Flux3ImageModel, ImageResolution: "3mp"}, "-image-resolution"},
		{"alpha jpeg", Request{Model: ReplicateGPTImage25Model, Background: "transparent", OutputFormat: "jpeg"}, "png or webp"},
		{"legacy alpha", Request{Model: ReplicateGPTImage2Model, Background: "transparent"}, "requires GPT Image 2.5"},
		{"replicate custom size", Request{Model: ReplicateGPTImage25Model, Size: "1920x1080"}, "does not support this size"},
		{"replicate unknown ratio", Request{Model: ReplicateGPTImage25Model, AspectRatio: "bogus"}, "does not support this size"},
		{"2.6 custom size", Request{Model: ReplicateGPTImage26Model, Size: "1920x1080"}, "does not support this size"},
		{"2.6 pinned sunburst mask", Request{Model: ReplicateGPTImage26SunburstModel + ":abc", Mask: "mask.png"}, "does not support -mask"},
		{"2.6 alpha jpeg", Request{Model: ReplicateGPTImage26SunburstModel, Background: "transparent", OutputFormat: "jpeg"}, "png or webp"},
		{"2.6 refs", Request{Model: ReplicateGPTImage26Model, InputImages: make([]string, 17)}, "at most 16"},
		{"new tts on replicate", Request{Model: TTSGemini38Model, OutputFormat: "mp3"}, "requires -provider openrouter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.r
			r.Provider = ProviderReplicate
			r.Token = "key"
			r.Prompt = "test"
			r.applyDefaults()
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v want %s", err, tc.want)
			}
		})
	}
}

func TestImageDefaults(t *testing.T) {
	if DefaultOpenAIModel != GPTImage26Model {
		t.Fatalf("OpenAI default = %q, want GPT Image 2.6 Flare", DefaultOpenAIModel)
	}
	if DefaultReplicateModel != NanoBanana21ImageModel {
		t.Fatalf("Replicate default = %q, want nano-banana-2.1", DefaultReplicateModel)
	}
	if DefaultModel(ProviderOpenRouter) != "google/gemini-nano-banana-2.1" {
		t.Fatalf("OpenRouter default = %q, want nano-banana-2.1", DefaultModel(ProviderOpenRouter))
	}
}

func TestOpenRouterNanoBanana3RejectsAlpha(t *testing.T) {
	r := Request{Provider: ProviderOpenRouter, Token: "key", Prompt: "test", Model: "google/gemini-nano-banana-3", Background: "transparent", OutputFormat: "png"}
	r.applyDefaults()
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "use -provider replicate") {
		t.Fatalf("got %v", err)
	}
}
