package curds

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutoDetectProvider(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"openai preferred over replicate", map[string]string{"OPENAI_API_KEY": "x", "REPLICATE_API_TOKEN": "y"}, ProviderOpenAI},
		{"only replicate", map[string]string{"REPLICATE_API_TOKEN": "y"}, ProviderReplicate},
		{"only openai", map[string]string{"OPENAI_API_KEY": "x"}, ProviderOpenAI},
		{"none", map[string]string{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AutoDetectProvider(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestResolveSize(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want string
	}{
		{"explicit size wins", Request{Size: "1920x1088", AspectRatio: "1:1"}, "1920x1088"},
		{"16:9 maps to ~1080p+", Request{AspectRatio: "16:9"}, "2048x1152"},
		{"9:16 portrait", Request{AspectRatio: "9:16"}, "1152x2048"},
		{"unknown ratio falls back to auto", Request{AspectRatio: "weird"}, "auto"},
		{"4k landscape", Request{AspectRatio: "16:9-4k"}, "3840x2160"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveSize(&tc.req); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestRequestValidate(t *testing.T) {
	base := Request{
		Provider:     ProviderOpenAI,
		Token:        "tok",
		Prompt:       "hi",
		NumImages:    1,
		OutputFormat: "webp",
	}

	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid", func(r *Request) {}, ""},
		{"missing prompt", func(r *Request) { r.Prompt = "" }, "prompt"},
		{"missing token", func(r *Request) { r.Token = "" }, "token"},
		{"bad provider", func(r *Request) { r.Provider = "claude" }, "unsupported provider"},
		{"too many images", func(r *Request) { r.NumImages = 20 }, "num_images"},
		{"too few images", func(r *Request) { r.NumImages = 0 }, "num_images"},
		{"bad output format", func(r *Request) { r.OutputFormat = "tiff" }, "output_format"},
		{"bad compression", func(r *Request) { r.OutputCompression = 200 }, "output_compression"},
		{"too many input images", func(r *Request) {
			r.InputImages = make([]string, MaxInputImages+1)
		}, "input images"},
		{"replicate rejects 16:9", func(r *Request) {
			r.Provider = ProviderReplicate
			r.AspectRatio = "16:9"
		}, "replicate only supports"},
		{"replicate accepts 3:2", func(r *Request) {
			r.Provider = ProviderReplicate
			r.AspectRatio = "3:2"
		}, ""},
		{"grok accepts image-to-video", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "xai/grok-imagine-video-1.5"
			r.AspectRatio = "auto"
			r.OutputFormat = "mp4"
			r.VideoDuration = 1
			r.VideoResolution = "480p"
			r.InputImages = []string{"https://example.com/input.png"}
		}, ""},
		{"grok requires one input image", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "xai/grok-imagine-video-1.5"
			r.AspectRatio = "auto"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "720p"
		}, "requires exactly one -input-image"},
		{"grok rejects seedance duration sentinel", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "xai/grok-imagine-video-1.5"
			r.AspectRatio = "auto"
			r.OutputFormat = "mp4"
			r.VideoDuration = -1
			r.VideoResolution = "720p"
			r.InputImages = []string{"https://example.com/input.png"}
		}, "1-15"},
		{"grok rejects 1080p", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "xai/grok-imagine-video-1.5"
			r.AspectRatio = "auto"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "1080p"
			r.InputImages = []string{"https://example.com/input.png"}
		}, "480p or 720p"},
		{"grok rejects seedance references", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "xai/grok-imagine-video-1.5"
			r.AspectRatio = "auto"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "720p"
			r.InputImages = []string{"https://example.com/input.png"}
			r.ReferenceImages = []string{"https://example.com/ref.png"}
		}, "does not support -reference-image"},
		{"seedance accepts video aspect ratio", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "bytedance/seedance-2.0"
			r.AspectRatio = "16:9"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "720p"
		}, ""},
		{"seedance rejects bad duration", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "bytedance/seedance-2.0"
			r.AspectRatio = "16:9"
			r.OutputFormat = "mp4"
			r.VideoDuration = 3
			r.VideoResolution = "720p"
		}, "video_duration"},
		{"seedance accepts multiple input images as references", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "bytedance/seedance-2.0"
			r.AspectRatio = "16:9"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "720p"
			r.InputImages = []string{"https://example.com/1.png", "https://example.com/2.png"}
		}, ""},
		{"seedance last frame requires exactly one input image", func(r *Request) {
			r.Provider = ProviderReplicate
			r.Model = "bytedance/seedance-2.0"
			r.AspectRatio = "16:9"
			r.OutputFormat = "mp4"
			r.VideoDuration = 5
			r.VideoResolution = "720p"
			r.InputImages = []string{"https://example.com/1.png", "https://example.com/2.png"}
			r.LastFrameImage = "https://example.com/end.png"
		}, "exactly one"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErrSub, err.Error())
			}
		})
	}
}

func TestRequestApplyDefaults(t *testing.T) {
	r := Request{Provider: ProviderOpenAI}
	r.applyDefaults()
	if r.Model != DefaultOpenAIModel {
		t.Errorf("Model default: got %q", r.Model)
	}
	if r.NumImages != 1 {
		t.Errorf("NumImages default: got %d", r.NumImages)
	}
	if r.AspectRatio != "1:1" {
		t.Errorf("AspectRatio default: got %q", r.AspectRatio)
	}
	if r.Quality != "auto" {
		t.Errorf("Quality default: got %q", r.Quality)
	}
	if r.OutputFormat != "webp" {
		t.Errorf("OutputFormat default: got %q", r.OutputFormat)
	}
	if r.PollInterval == 0 {
		t.Errorf("PollInterval default: got 0")
	}
}

func TestExtractOutputURLs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"single string", `"https://x/y.webp"`, []string{"https://x/y.webp"}},
		{"array of strings", `["a","b"]`, []string{"a", "b"}},
		{"mixed any array", `["a", 5, "b"]`, []string{"a", "b"}},
		{"null", `null`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractOutputURLs(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("idx %d: got %q want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestIsTerminalStatus(t *testing.T) {
	for _, tc := range []struct {
		s    string
		term bool
	}{
		{"starting", false},
		{"processing", false},
		{"succeeded", true},
		{"failed", true},
		{"canceled", true},
	} {
		if got := isTerminalStatus(tc.s); got != tc.term {
			t.Errorf("%s: got %v want %v", tc.s, got, tc.term)
		}
	}
}

func TestDetectMime(t *testing.T) {
	if mt := detectMime("/x/y.PNG", nil); mt != "image/png" {
		t.Errorf("png: %q", mt)
	}
	if mt := detectMime("/x/y.jpg", nil); mt != "image/jpeg" {
		t.Errorf("jpg: %q", mt)
	}
	if mt := detectMime("/x/y.webp", nil); mt != "image/webp" {
		t.Errorf("webp: %q", mt)
	}
}

// gpt-image-2.5 is the default OpenAI image model: an omitted -model must
// resolve to its id, and an explicit -model gpt-image-2 must still reach the
// previous generation.
func TestOpenAIGPTImage25Default(t *testing.T) {
	if DefaultOpenAIModel != "gpt-image-2.5-flare" {
		t.Fatalf("DefaultOpenAIModel = %q, want gpt-image-2.5-flare", DefaultOpenAIModel)
	}
	// The config layer maps the "gpt-image-2.5" key onto this id before the
	// request reaches the library, so only resolved ids appear here.
	cases := []struct {
		name  string
		model string
		want  string
	}{
		{"omitted model uses 2.5", "", "gpt-image-2.5-flare"},
		{"explicit 2.5 id", GPTImage25Model, "gpt-image-2.5-flare"},
		{"explicit sunburst id", GPTImage25SunburstModel, GPTImage25SunburstModel},
		{"explicit previous generation", GPTImage2Model, GPTImage2Model},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &captured)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString([]byte("png"))}},
				})
			}))
			defer srv.Close()

			c := &Client{
				HTTPClient: srv.Client(),
				OpenAI:     &OpenAIProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
			}
			if _, err := c.Generate(context.Background(), &Request{
				Provider:     ProviderOpenAI,
				Token:        "test-key",
				Model:        tc.model,
				Prompt:       "a watercolor fox",
				AspectRatio:  "16:9",
				OutputFormat: "webp",
			}); err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if captured["model"] != tc.want {
				t.Errorf("model in body = %v, want %q", captured["model"], tc.want)
			}
			if captured["size"] != "2048x1152" {
				t.Errorf("size in body = %v, want 2048x1152 (2.5 keeps the gpt-image-2 size grid)", captured["size"])
			}
		})
	}
}

// --- OpenAI provider integration test against an httptest stub ---

func TestOpenAIProviderGenerations(t *testing.T) {
	imgBytes := []byte("\x89PNG\r\n\x1a\nfake")
	encoded := base64.StdEncoding.EncodeToString(imgBytes)

	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/generations" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("auth: %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"b64_json": encoded, "revised_prompt": "a tidier version"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		OpenAI:     &OpenAIProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:          ProviderOpenAI,
		Token:             "test-key",
		Prompt:            "a watercolor fox",
		AspectRatio:       "16:9",
		NumImages:         1,
		OutputFormat:      "webp",
		OutputCompression: 90,
		User:              "tester",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("want 1 image, got %d", len(res.Images))
	}
	if string(res.Images[0].Bytes) != string(imgBytes) {
		t.Fatalf("image bytes mismatch")
	}
	if res.Images[0].RevisedPrompt != "a tidier version" {
		t.Errorf("revised_prompt: %q", res.Images[0].RevisedPrompt)
	}

	// Inspect request body
	if captured["model"] != DefaultOpenAIModel {
		t.Errorf("model in body: %v", captured["model"])
	}
	if captured["size"] != "2048x1152" {
		t.Errorf("size in body: %v", captured["size"])
	}
	if captured["output_format"] != "webp" {
		t.Errorf("output_format: %v", captured["output_format"])
	}
	if v, _ := captured["output_compression"].(float64); int(v) != 90 {
		t.Errorf("output_compression: %v", captured["output_compression"])
	}
	if captured["user"] != "tester" {
		t.Errorf("user: %v", captured["user"])
	}
}

func TestOpenAIProviderEditsMultipart(t *testing.T) {
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "ref.png")
	if err := os.WriteFile(imgPath, []byte("fakepng"), 0o644); err != nil {
		t.Fatal(err)
	}
	imgBytes := []byte("output-image-bytes")

	var sawImage bool
	var sawPrompt bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/edits" {
			t.Errorf("path: %s", r.URL.Path)
		}
		ct := r.Header.Get("Content-Type")
		_, params, err := mime.ParseMediaType(ct)
		if err != nil {
			t.Fatalf("ct: %v", err)
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			switch part.FormName() {
			case "image[]":
				sawImage = true
			case "prompt":
				b, _ := io.ReadAll(part)
				if string(b) == "compose them" {
					sawPrompt = true
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"b64_json": base64.StdEncoding.EncodeToString(imgBytes)},
			},
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		OpenAI:     &OpenAIProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:    ProviderOpenAI,
		Token:       "tk",
		Prompt:      "compose them",
		InputImages: []string{imgPath},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !sawImage {
		t.Error("server did not see image[] part")
	}
	if !sawPrompt {
		t.Error("server did not see prompt field")
	}
	if string(res.Images[0].Bytes) != string(imgBytes) {
		t.Fatal("output bytes mismatch")
	}
}

func TestOpenAIProviderEditsConvertsJPEGToPNG(t *testing.T) {
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "photo.jpeg")
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, src, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, jbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	var partName, partType string
	var partBytes []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Fatalf("ct: %v", err)
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if part.FormName() == "image[]" {
				partName = part.FileName()
				partType = part.Header.Get("Content-Type")
				partBytes, _ = io.ReadAll(part)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"b64_json": base64.StdEncoding.EncodeToString([]byte("out"))},
			},
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		OpenAI:     &OpenAIProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	if _, err := c.Generate(context.Background(), &Request{
		Provider:    ProviderOpenAI,
		Token:       "tk",
		Prompt:      "edit it",
		InputImages: []string{imgPath},
	}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if partName != "photo.png" {
		t.Errorf("filename: %q, want photo.png", partName)
	}
	if partType != "image/png" {
		t.Errorf("content-type: %q, want image/png", partType)
	}
	if _, err := png.Decode(bytes.NewReader(partBytes)); err != nil {
		t.Errorf("uploaded bytes are not valid PNG: %v", err)
	}
}

// --- Replicate provider integration test ---

func TestReplicateProviderHappyPath(t *testing.T) {
	imgBody := []byte("rendered-webp-bytes")

	var imgServer *httptest.Server
	imgServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(imgBody)
	}))
	defer imgServer.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/models/"):
			if got := r.Header.Get("Authorization"); got != "Bearer rtok" {
				t.Errorf("auth: %q", got)
			}
			body, _ := io.ReadAll(r.Body)
			var b map[string]any
			_ = json.Unmarshal(body, &b)
			input, _ := b["input"].(map[string]any)
			if input["prompt"] != "a fox" {
				t.Errorf("prompt: %v", input["prompt"])
			}
			if input["aspect_ratio"] != "3:2" {
				t.Errorf("aspect_ratio: %v", input["aspect_ratio"])
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "abc",
				"status": "succeeded",
				"output": []string{imgServer.URL + "/out.webp"},
				"urls":   map[string]string{"get": ""},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:     ProviderReplicate,
		Token:        "rtok",
		Model:        ReplicateGPTImage25Model,
		Prompt:       "a fox",
		AspectRatio:  "3:2",
		NumImages:    1,
		OutputFormat: "webp",
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("want 1 image, got %d", len(res.Images))
	}
	if string(res.Images[0].Bytes) != string(imgBody) {
		t.Fatalf("output bytes mismatch")
	}
}

func TestReplicateProviderPolls(t *testing.T) {
	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("img"))
	}))
	defer imgServer.Close()

	var srv *httptest.Server
	calls := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost:
			// initial create returns processing + a get URL pointing back at us
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "p1",
				"status": "processing",
				"urls":   map[string]string{"get": srv.URL + "/predictions/p1"},
			})
		case r.Method == http.MethodGet:
			calls++
			if calls < 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "processing", "urls": map[string]string{"get": srv.URL + "/predictions/p1"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "succeeded",
				"output": []string{imgServer.URL + "/out"},
			})
		}
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:     ProviderReplicate,
		Token:        "tk",
		Model:        ReplicateGPTImage25Model,
		Prompt:       "x",
		AspectRatio:  "1:1",
		NumImages:    1,
		OutputFormat: "webp",
		PollInterval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Images[0].Bytes) != "img" {
		t.Fatal("bytes")
	}
}

func TestReplicateProviderSeedanceVideoHappyPath(t *testing.T) {
	videoBody := []byte("rendered-mp4-bytes")

	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(videoBody)
	}))
	defer videoServer.Close()

	audio := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/models/bytedance/seedance-2.0/predictions") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		input, _ := b["input"].(map[string]any)
		if input["prompt"] != "a glass sculpture forming" {
			t.Errorf("prompt: %v", input["prompt"])
		}
		if input["duration"] != float64(5) {
			t.Errorf("duration: %v", input["duration"])
		}
		if input["resolution"] != "720p" {
			t.Errorf("resolution: %v", input["resolution"])
		}
		if input["aspect_ratio"] != "16:9" {
			t.Errorf("aspect_ratio: %v", input["aspect_ratio"])
		}
		if input["generate_audio"] != false {
			t.Errorf("generate_audio: %v", input["generate_audio"])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "vid1",
			"status": "succeeded",
			"output": videoServer.URL + "/out.mp4",
			"urls":   map[string]string{"get": ""},
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           "bytedance/seedance-2.0",
		Prompt:          "a glass sculpture forming",
		AspectRatio:     "16:9",
		OutputFormat:    "mp4",
		VideoDuration:   5,
		VideoResolution: "720p",
		GenerateAudio:   &audio,
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(res.Videos))
	}
	if string(res.Videos[0].Bytes) != string(videoBody) {
		t.Fatalf("video bytes mismatch")
	}
}

func TestReplicateProviderGrokImagineVideoHappyPath(t *testing.T) {
	videoBody := []byte("rendered-grok-mp4-bytes")

	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(videoBody)
	}))
	defer videoServer.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/models/xai/grok-imagine-video-1.5/predictions") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		input, _ := b["input"].(map[string]any)
		if input["prompt"] != "animate the product photo" {
			t.Errorf("prompt: %v", input["prompt"])
		}
		if input["image"] != "https://example.com/product.png" {
			t.Errorf("image: %v", input["image"])
		}
		if input["duration"] != float64(5) {
			t.Errorf("duration: %v", input["duration"])
		}
		if input["resolution"] != "720p" {
			t.Errorf("resolution: %v", input["resolution"])
		}
		if input["aspect_ratio"] != "auto" {
			t.Errorf("aspect_ratio: %v", input["aspect_ratio"])
		}
		if _, ok := input["generate_audio"]; ok {
			t.Errorf("generate_audio should not be sent to Grok Imagine Video")
		}
		if _, ok := input["reference_images"]; ok {
			t.Errorf("reference_images should not be sent to Grok Imagine Video")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "grok-vid1",
			"status": "succeeded",
			"output": videoServer.URL + "/out.mp4",
			"urls":   map[string]string{"get": ""},
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           "xai/grok-imagine-video-1.5",
		Prompt:          "animate the product photo",
		AspectRatio:     "auto",
		OutputFormat:    "mp4",
		VideoDuration:   5,
		VideoResolution: "720p",
		InputImages:     []string{"https://example.com/product.png"},
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(res.Videos))
	}
	if string(res.Videos[0].Bytes) != string(videoBody) {
		t.Fatalf("video bytes mismatch")
	}
}

func TestReplicateProviderSeedanceInputImages(t *testing.T) {
	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("video"))
	}))
	defer videoServer.Close()

	cases := []struct {
		name             string
		inputImages      []string
		wantImage        string
		wantReferenceLen int
	}{
		{
			name:        "single input image is first frame",
			inputImages: []string{"https://example.com/first.png"},
			wantImage:   "https://example.com/first.png",
		},
		{
			name:             "multiple input images are references",
			inputImages:      []string{"https://example.com/one.png", "https://example.com/two.png"},
			wantReferenceLen: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var b map[string]any
				_ = json.Unmarshal(body, &b)
				input, _ := b["input"].(map[string]any)
				if got, _ := input["image"].(string); got != tc.wantImage {
					t.Errorf("image: %q", got)
				}
				refs, _ := input["reference_images"].([]any)
				if len(refs) != tc.wantReferenceLen {
					t.Errorf("reference_images len: %d", len(refs))
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":     "vid-input",
					"status": "succeeded",
					"output": videoServer.URL + "/out.mp4",
				})
			}))
			defer srv.Close()

			c := &Client{
				HTTPClient: srv.Client(),
				Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
			}
			_, err := c.Generate(context.Background(), &Request{
				Provider:        ProviderReplicate,
				Token:           "rtok",
				Model:           "bytedance/seedance-2.0",
				Prompt:          "animate the image",
				AspectRatio:     "16:9",
				OutputFormat:    "mp4",
				VideoDuration:   5,
				VideoResolution: "720p",
				InputImages:     tc.inputImages,
				PollInterval:    10 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
		})
	}
}

func TestRequestValidateMinimaxVideo(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:        ProviderReplicate,
			Token:           "rtok",
			Model:           "minimax/h3",
			Prompt:          "a slow pan over a glacier",
			NumImages:       1,
			OutputFormat:    "mp4",
			AspectRatio:     "16:9",
			VideoResolution: "768p",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"text-to-video", func(r *Request) {}, ""},
		{"2k resolution", func(r *Request) { r.VideoResolution = "2k" }, ""},
		{"uppercase resolution", func(r *Request) { r.VideoResolution = "768P" }, ""},
		{"rejects 720p", func(r *Request) { r.VideoResolution = "720p" }, "768p or 2k"},
		{"rejects 1080p", func(r *Request) { r.VideoResolution = "1080p" }, "768p or 2k"},
		{"adaptive ratio", func(r *Request) { r.AspectRatio = "adaptive" }, ""},
		{"rejects auto ratio", func(r *Request) { r.AspectRatio = "auto" }, "aspect_ratio must be"},
		{"rejects 9:21 ratio", func(r *Request) { r.AspectRatio = "9:21" }, "aspect_ratio must be"},
		{"duration in range", func(r *Request) { r.VideoDuration = 15 }, ""},
		{"rejects short duration", func(r *Request) { r.VideoDuration = 3 }, "4-15"},
		{"rejects seedance duration sentinel", func(r *Request) { r.VideoDuration = -1 }, "4-15"},
		{"one first frame", func(r *Request) {
			r.InputImages = []string{"https://example.com/first.png"}
		}, ""},
		{"rejects two input images", func(r *Request) {
			r.InputImages = []string{"https://example.com/1.png", "https://example.com/2.png"}
		}, "at most one -input-image"},
		{"last frame needs first frame", func(r *Request) {
			r.LastFrameImage = "https://example.com/last.png"
		}, "-last-frame-image requires"},
		{"first and last frame", func(r *Request) {
			r.InputImages = []string{"https://example.com/first.png"}
			r.LastFrameImage = "https://example.com/last.png"
		}, ""},
		{"nine reference images", func(r *Request) {
			r.ReferenceImages = make([]string, 9)
		}, ""},
		{"rejects ten reference images", func(r *Request) {
			r.ReferenceImages = make([]string, 10)
		}, "at most 9 reference images"},
		{"rejects four reference videos", func(r *Request) {
			r.ReferenceVideos = make([]string, 4)
		}, "at most 3 reference videos"},
		{"rejects four reference audios", func(r *Request) {
			r.ReferenceAudios = make([]string, 4)
		}, "at most 3 reference audio"},
		{"rejects seed", func(r *Request) { r.Seed = 7 }, "does not support -seed"},
		{"rejects no-audio", func(r *Request) {
			off := false
			r.GenerateAudio = &off
		}, "does not support -no-audio"},
		{"rejects openai provider", func(r *Request) { r.Provider = ProviderOpenAI }, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestMinimaxVideoDefaults(t *testing.T) {
	r := Request{Provider: ProviderReplicate, Token: "rtok", Prompt: "hi", Model: "minimax/h3"}
	r.applyDefaults()
	if r.OutputFormat != "mp4" {
		t.Errorf("OutputFormat: %q", r.OutputFormat)
	}
	if r.VideoResolution != "768p" {
		t.Errorf("VideoResolution: %q", r.VideoResolution)
	}
	if r.AspectRatio != "16:9" {
		t.Errorf("AspectRatio: %q", r.AspectRatio)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
}

func TestReplicateProviderMinimaxVideoHappyPath(t *testing.T) {
	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("h3-video-bytes"))
	}))
	defer videoServer.Close()

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		input, _ := b["input"].(map[string]any)
		if got, _ := input["resolution"].(string); got != "2K" {
			t.Errorf("resolution: %q want 2K", got)
		}
		if got, _ := input["ratio"].(string); got != "16:9" {
			t.Errorf("ratio: %q", got)
		}
		if got, _ := input["duration"].(float64); got != 10 {
			t.Errorf("duration: %v", got)
		}
		if got, _ := input["first_frame_image"].(string); got != "https://example.com/first.png" {
			t.Errorf("first_frame_image: %q", got)
		}
		if got, _ := input["last_frame_image"].(string); got != "https://example.com/last.png" {
			t.Errorf("last_frame_image: %q", got)
		}
		refs, _ := input["reference_image_urls"].([]any)
		if len(refs) != 1 {
			t.Errorf("reference_image_urls len: %d", len(refs))
		}
		if _, ok := input["aspect_ratio"]; ok {
			t.Error("aspect_ratio must not be sent to minimax/h3")
		}
		if _, ok := input["generate_audio"]; ok {
			t.Error("generate_audio must not be sent to minimax/h3")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "h3-1",
			"status": "succeeded",
			"output": videoServer.URL + "/out.mp4",
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           "minimax/h3",
		Prompt:          "animate the still",
		AspectRatio:     "16:9",
		OutputFormat:    "mp4",
		VideoDuration:   10,
		VideoResolution: "2k",
		InputImages:     []string{"https://example.com/first.png"},
		LastFrameImage:  "https://example.com/last.png",
		ReferenceImages: []string{"https://example.com/ref.png"},
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gotPath != "/models/minimax/h3/predictions" {
		t.Errorf("path: %q", gotPath)
	}
	if len(res.Videos) != 1 || string(res.Videos[0].Bytes) != "h3-video-bytes" {
		t.Fatalf("videos: %+v", res.Videos)
	}
}

func TestRequestValidateKlingVideo(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:        ProviderReplicate,
			Token:           "rtok",
			Model:           "kwaivgi/kling-v3-video",
			Prompt:          "the character turns to camera",
			NumImages:       1,
			OutputFormat:    "mp4",
			AspectRatio:     "16:9",
			VideoResolution: "1080p",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"text-to-video", func(r *Request) {}, ""},
		{"720p standard", func(r *Request) { r.VideoResolution = "720p" }, ""},
		{"4k mode", func(r *Request) { r.VideoResolution = "4k" }, ""},
		{"rejects 480p", func(r *Request) { r.VideoResolution = "480p" }, "720p, 1080p, or 4k"},
		{"rejects 4:3", func(r *Request) { r.AspectRatio = "4:3" }, "aspect_ratio must be"},
		{"rejects auto", func(r *Request) { r.AspectRatio = "auto" }, "aspect_ratio must be"},
		{"duration 3 ok", func(r *Request) { r.VideoDuration = 3 }, ""},
		{"rejects duration 2", func(r *Request) { r.VideoDuration = 2 }, "3-15"},
		{"rejects duration 16", func(r *Request) { r.VideoDuration = 16 }, "3-15"},
		{"start frame", func(r *Request) {
			r.InputImages = []string{"https://example.com/start.png"}
		}, ""},
		{"start and end frame", func(r *Request) {
			r.InputImages = []string{"https://example.com/start.png"}
			r.LastFrameImage = "https://example.com/end.png"
		}, ""},
		{"end frame alone", func(r *Request) {
			r.LastFrameImage = "https://example.com/end.png"
		}, "-last-frame-image requires"},
		{"rejects two input images", func(r *Request) {
			r.InputImages = []string{"https://example.com/1.png", "https://example.com/2.png"}
		}, "at most one -input-image"},
		{"rejects reference images", func(r *Request) {
			r.ReferenceImages = []string{"https://example.com/ref.png"}
		}, "does not support -reference-image"},
		{"rejects seed", func(r *Request) { r.Seed = 3 }, "does not support -seed"},
		{"rejects xai provider", func(r *Request) { r.Provider = ProviderXai }, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestKlingModeMapping(t *testing.T) {
	cases := map[string]string{
		"720p": "standard", "1080p": "pro", "4k": "4k", "4K": "4k",
		" 1080p ": "pro", "480p": "", "": "",
	}
	for in, want := range cases {
		if got := KlingMode(in); got != want {
			t.Errorf("KlingMode(%q) = %q want %q", in, got, want)
		}
	}
}

func TestReplicateProviderKlingVideoHappyPath(t *testing.T) {
	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("kling-bytes"))
	}))
	defer videoServer.Close()

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		input, _ := b["input"].(map[string]any)
		if got, _ := input["mode"].(string); got != "pro" {
			t.Errorf("mode: %q want pro", got)
		}
		if got, _ := input["aspect_ratio"].(string); got != "16:9" {
			t.Errorf("aspect_ratio: %q", got)
		}
		if got, _ := input["duration"].(float64); got != 10 {
			t.Errorf("duration: %v", got)
		}
		if got, _ := input["start_image"].(string); got != "https://example.com/start.png" {
			t.Errorf("start_image: %q", got)
		}
		if got, _ := input["end_image"].(string); got != "https://example.com/end.png" {
			t.Errorf("end_image: %q", got)
		}
		if got, _ := input["generate_audio"].(bool); !got {
			t.Error("generate_audio should default to true")
		}
		if _, ok := input["resolution"]; ok {
			t.Error("resolution must not be sent to kling (it uses mode)")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "kling-1",
			"status": "succeeded",
			"output": videoServer.URL + "/out.mp4",
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           "kwaivgi/kling-v3-video",
		Prompt:          "the character turns to camera",
		AspectRatio:     "16:9",
		OutputFormat:    "mp4",
		VideoDuration:   10,
		VideoResolution: "1080p",
		InputImages:     []string{"https://example.com/start.png"},
		LastFrameImage:  "https://example.com/end.png",
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gotPath != "/models/kwaivgi/kling-v3-video/predictions" {
		t.Errorf("path: %q", gotPath)
	}
	if len(res.Videos) != 1 || string(res.Videos[0].Bytes) != "kling-bytes" {
		t.Fatalf("videos: %+v", res.Videos)
	}
}

func TestRequestValidateFluxImage(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:     ProviderReplicate,
			Token:        "rtok",
			Model:        "black-forest-labs/flux-2-pro",
			Prompt:       "a watercolor fox",
			NumImages:    1,
			OutputFormat: "webp",
			AspectRatio:  "1:1",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid", func(r *Request) {}, ""},
		{"flux ratio outside gpt-image-2 list", func(r *Request) { r.AspectRatio = "4:5" }, ""},
		{"match_input_image", func(r *Request) { r.AspectRatio = "match_input_image" }, ""},
		{"rejects 21:9", func(r *Request) { r.AspectRatio = "21:9" }, "aspect_ratio must be one of"},
		{"custom size", func(r *Request) { r.Size = "1024x768" }, ""},
		{"rejects oversized size", func(r *Request) { r.Size = "4096x4096" }, "256-2048"},
		{"resolution 4mp", func(r *Request) { r.ImageResolution = "4mp" }, ""},
		{"rejects 1k resolution", func(r *Request) { r.ImageResolution = "1k" }, "must be 0.5mp"},
		{"rejects multiple images", func(r *Request) { r.NumImages = 2 }, "one image per request"},
		{"rejects mask", func(r *Request) { r.Mask = "mask.png" }, "does not accept -mask"},
		{"rejects reference-image flag", func(r *Request) {
			r.ReferenceImages = []string{"ref.png"}
		}, "via -input-image"},
		{"input images ok", func(r *Request) {
			r.InputImages = []string{"https://example.com/a.png", "https://example.com/b.png"}
		}, ""},
		{"seed ok", func(r *Request) { r.Seed = 42 }, ""},
		{"rejects openai provider", func(r *Request) { r.Provider = ProviderOpenAI }, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestRequestValidateNanoBananaImage(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:     ProviderReplicate,
			Token:        "rtok",
			Model:        "google/nano-banana-2",
			Prompt:       "a hero shot",
			NumImages:    1,
			OutputFormat: "png",
			AspectRatio:  "1:1",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid", func(r *Request) {}, ""},
		{"21:9 allowed", func(r *Request) { r.AspectRatio = "21:9" }, ""},
		{"8:1 allowed", func(r *Request) { r.AspectRatio = "8:1" }, ""},
		{"rejects webp", func(r *Request) { r.OutputFormat = "webp" }, "png or jpeg (no webp)"},
		{"jpeg ok", func(r *Request) { r.OutputFormat = "jpeg" }, ""},
		{"resolution 4k", func(r *Request) { r.ImageResolution = "4k" }, ""},
		{"rejects 2mp resolution", func(r *Request) { r.ImageResolution = "2mp" }, "must be 1k, 2k, or 4k"},
		{"rejects size", func(r *Request) { r.Size = "1024x1024" }, "no pixel-size input"},
		{"rejects seed", func(r *Request) { r.Seed = 1 }, "does not support -seed"},
		{"rejects mask", func(r *Request) { r.Mask = "m.png" }, "does not accept -mask"},
		{"rejects multiple images", func(r *Request) { r.NumImages = 3 }, "one image per request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

// The alt image models each have their own input field names; a mismatch is a
// silent 422 from Replicate, so pin the exact wire shape.
func TestReplicateAltImageModelInputs(t *testing.T) {
	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png-bytes"))
	}))
	defer imgServer.Close()

	cases := []struct {
		name   string
		req    Request
		verify func(t *testing.T, input map[string]any)
	}{
		{
			name: "flux megapixel resolution",
			req: Request{
				Model:           "black-forest-labs/flux-2-pro",
				AspectRatio:     "16:9",
				ImageResolution: "2mp",
				OutputFormat:    "jpeg",
				Seed:            7,
				InputImages:     []string{"https://example.com/ref.png"},
			},
			verify: func(t *testing.T, input map[string]any) {
				if got, _ := input["resolution"].(string); got != "2 MP" {
					t.Errorf("resolution: %q want '2 MP'", got)
				}
				if got, _ := input["aspect_ratio"].(string); got != "16:9" {
					t.Errorf("aspect_ratio: %q", got)
				}
				if got, _ := input["output_format"].(string); got != "jpg" {
					t.Errorf("output_format: %q want jpg", got)
				}
				if got, _ := input["seed"].(float64); got != 7 {
					t.Errorf("seed: %v", got)
				}
				if refs, _ := input["input_images"].([]any); len(refs) != 1 {
					t.Errorf("input_images len: %d", len(refs))
				}
			},
		},
		{
			name: "flux custom size",
			req: Request{
				Model:        "black-forest-labs/flux-2-pro",
				AspectRatio:  "1:1",
				Size:         "1024x768",
				OutputFormat: "png",
			},
			verify: func(t *testing.T, input map[string]any) {
				if got, _ := input["aspect_ratio"].(string); got != "custom" {
					t.Errorf("aspect_ratio: %q want custom", got)
				}
				if got, _ := input["width"].(float64); got != 1024 {
					t.Errorf("width: %v", got)
				}
				if got, _ := input["height"].(float64); got != 768 {
					t.Errorf("height: %v", got)
				}
			},
		},
		{
			name: "nano banana image_input",
			req: Request{
				Model:           "google/nano-banana-2",
				AspectRatio:     "16:9",
				ImageResolution: "4k",
				OutputFormat:    "png",
				InputImages:     []string{"https://example.com/a.png", "https://example.com/b.png"},
			},
			verify: func(t *testing.T, input map[string]any) {
				if got, _ := input["resolution"].(string); got != "4K" {
					t.Errorf("resolution: %q want 4K", got)
				}
				refs, _ := input["image_input"].([]any)
				if len(refs) != 2 {
					t.Errorf("image_input len: %d", len(refs))
				}
				if _, ok := input["input_images"]; ok {
					t.Error("nano-banana takes image_input, not input_images")
				}
				if _, ok := input["quality"]; ok {
					t.Error("gpt-image-2 fields must not leak into nano-banana input")
				}
			},
		},
		{
			name: "topaz upscale factor",
			req: Request{
				Model:        "topazlabs/image-upscale",
				OutputFormat: "png",
				Scale:        4,
				FaceEnhance:  true,
				InputImages:  []string{"https://example.com/small.png"},
			},
			verify: func(t *testing.T, input map[string]any) {
				if got, _ := input["upscale_factor"].(string); got != "4x" {
					t.Errorf("upscale_factor: %q want 4x", got)
				}
				if got, _ := input["face_enhancement"].(bool); !got {
					t.Error("face_enhancement should be true")
				}
				if _, ok := input["scale"]; ok {
					t.Error("real-esrgan's numeric scale must not be sent to topaz")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var b map[string]any
				if err := json.Unmarshal(body, &b); err != nil {
					t.Fatalf("unmarshal body: %v", err)
				}
				input, _ := b["input"].(map[string]any)
				tc.verify(t, input)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":     "alt-1",
					"status": "succeeded",
					"output": imgServer.URL + "/out.png",
				})
			}))
			defer srv.Close()

			c := &Client{
				HTTPClient: srv.Client(),
				Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
			}
			req := tc.req
			req.Provider = ProviderReplicate
			req.Token = "rtok"
			if req.Prompt == "" {
				req.Prompt = "a watercolor fox"
			}
			req.PollInterval = 10 * time.Millisecond
			if _, err := c.Generate(context.Background(), &req); err != nil {
				t.Fatalf("Generate: %v", err)
			}
		})
	}
}

func TestTopazUpscaleFactor(t *testing.T) {
	cases := map[float64]string{0: "None", 2: "2x", 4: "4x", 6: "6x", 3: "", 8: "", 1: ""}
	for in, want := range cases {
		if got := TopazUpscaleFactor(in); got != want {
			t.Errorf("TopazUpscaleFactor(%g) = %q want %q", in, got, want)
		}
	}
}

func TestIsVideoModel(t *testing.T) {
	cases := map[string]bool{
		"xai/grok-imagine-video-1.5":          true,
		"XAI/Grok-Imagine-Video-1.5":          true,
		"xai/grok-imagine-video-1.5:abc123":   true,
		"bytedance/seedance-2.0":              true,
		"bytedance/seedance-2.0-fast":         true,
		"bytedance/seedance-2.0:abc123":       true,
		"openai/gpt-image-2":                  false,
		"xai/grok-imagine-video-1.5-evil/foo": false,
		"grok-imagine-video":                  true,
		"Grok-Imagine-Video":                  true,
		"minimax/h3":                          true,
		"kwaivgi/kling-v3-video":              true,
		"kwaivgi/kling-v3-video:v1":           true,
		"kwaivgi/kling-avatar-v2":             true,
		"kwaivgi/kling-avatar-v2:v1":          true,
		"kwaivgi/kling-avatar-v2-evil/x":      false,
		"sync/lipsync-2-pro":                  true,
		"sync/lipsync-2-pro:v1":               true,
		"sync/lipsync-2-pro-evil/x":           false,
		"kwaivgi/kling-v3-video-evil/x":       false,
		"MiniMax/H3":                          true,
		"minimax/h3:abc123":                   true,
		"minimax/h3-evil/foo":                 false,
		"":                                    false,
	}
	for in, want := range cases {
		if got := IsVideoModel(in); got != want {
			t.Errorf("IsVideoModel(%q) = %v want %v", in, got, want)
		}
	}
}

func TestIsXaiVideoModel(t *testing.T) {
	cases := map[string]bool{
		"grok-imagine-video":         true,
		"Grok-Imagine-Video":         true,
		"  grok-imagine-video  ":     true,
		"xai/grok-imagine-video-1.5": false,
		"grok-imagine-video-1.5":     false,
		"":                           false,
	}
	for in, want := range cases {
		if got := IsXaiVideoModel(in); got != want {
			t.Errorf("IsXaiVideoModel(%q) = %v want %v", in, got, want)
		}
	}
}

func TestRequestValidateXaiVideo(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:        ProviderXai,
			Token:           "xk",
			Model:           "grok-imagine-video",
			Prompt:          "a serene time-lapse",
			NumImages:       1,
			OutputFormat:    "mp4",
			AspectRatio:     "auto",
			VideoResolution: "720p",
		}
	}

	t.Run("text-to-video ok (no image)", func(t *testing.T) {
		r := base()
		if err := r.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("image-to-video ok", func(t *testing.T) {
		r := base()
		r.InputImages = []string{"https://example.com/a.png"}
		if err := r.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("reference image ok", func(t *testing.T) {
		r := base()
		r.InputImages = []string{"https://example.com/a.png"}
		r.ReferenceImages = []string{"https://example.com/ref1.png", "https://example.com/ref2.png"}
		if err := r.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("480p ok", func(t *testing.T) {
		r := base()
		r.VideoResolution = "480p"
		if err := r.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("wrong provider rejected", func(t *testing.T) {
		r := base()
		r.Provider = ProviderReplicate
		if err := r.Validate(); err == nil {
			t.Fatal("expected provider error")
		}
	})
	t.Run("too many input images rejected", func(t *testing.T) {
		r := base()
		r.InputImages = []string{"a.png", "b.png"}
		if err := r.Validate(); err == nil {
			t.Fatal("expected input-image count error")
		}
	})
	t.Run("bad duration rejected", func(t *testing.T) {
		r := base()
		r.VideoDuration = 20
		if err := r.Validate(); err == nil {
			t.Fatal("expected duration error")
		}
	})
	t.Run("no-audio rejected", func(t *testing.T) {
		r := base()
		no := false
		r.GenerateAudio = &no
		if err := r.Validate(); err == nil {
			t.Fatal("expected no-audio error")
		}
	})
	t.Run("seed rejected", func(t *testing.T) {
		r := base()
		r.Seed = 7
		if err := r.Validate(); err == nil {
			t.Fatal("expected seed error")
		}
	})
}

func TestXaiProviderHappyPath(t *testing.T) {
	videoBody := []byte("rendered-xai-mp4-bytes")

	videoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(videoBody)
	}))
	defer videoServer.Close()

	var srv *httptest.Server
	polls := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/videos/generations":
			body, _ := io.ReadAll(r.Body)
			var b map[string]any
			_ = json.Unmarshal(body, &b)
			if b["model"] != "grok-imagine-video" {
				t.Errorf("model: %v", b["model"])
			}
			if b["prompt"] != "animate the product photo" {
				t.Errorf("prompt: %v", b["prompt"])
			}
			if b["duration"] != float64(10) {
				t.Errorf("duration: %v", b["duration"])
			}
			if b["resolution"] != "720p" {
				t.Errorf("resolution: %v", b["resolution"])
			}
			// aspect_ratio "auto" must be omitted.
			if _, ok := b["aspect_ratio"]; ok {
				t.Errorf("aspect_ratio should be omitted for auto, got %v", b["aspect_ratio"])
			}
			img, ok := b["image"].(map[string]any)
			if !ok || img["url"] != "https://example.com/product.png" {
				t.Errorf("image: %v", b["image"])
			}
			refs, ok := b["reference_images"].([]any)
			if !ok || len(refs) != 1 {
				t.Errorf("reference_images: %v", b["reference_images"])
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"request_id": "req-123"})
		case r.Method == http.MethodGet && r.URL.Path == "/videos/req-123":
			polls++
			w.Header().Set("Content-Type", "application/json")
			if polls < 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending", "progress": 40})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":   "done",
				"progress": 100,
				"video":    map[string]any{"url": videoServer.URL + "/out.mp4", "duration": 10},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Xai:        &XaiProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderXai,
		Token:           "xk",
		Model:           "grok-imagine-video",
		Prompt:          "animate the product photo",
		AspectRatio:     "auto",
		OutputFormat:    "mp4",
		VideoDuration:   10,
		VideoResolution: "720p",
		InputImages:     []string{"https://example.com/product.png"},
		ReferenceImages: []string{"https://example.com/ref.png"},
		PollInterval:    5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(res.Videos))
	}
	if string(res.Videos[0].Bytes) != string(videoBody) {
		t.Fatalf("video bytes mismatch")
	}
	if polls < 2 {
		t.Fatalf("expected polling, got %d polls", polls)
	}
}

func TestXaiProviderFailedStatus(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(map[string]any{"request_id": "req-x"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "failed",
			"error":  map[string]any{"code": "invalid_argument", "message": "bad prompt"},
		})
	}))
	defer srv.Close()

	c := &Client{Xai: &XaiProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
	_, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderXai,
		Token:           "xk",
		Model:           "grok-imagine-video",
		Prompt:          "x",
		OutputFormat:    "mp4",
		AspectRatio:     "auto",
		VideoResolution: "720p",
		PollInterval:    5 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected failure error")
	}
	if !strings.Contains(err.Error(), "bad prompt") {
		t.Fatalf("error should surface upstream message, got: %v", err)
	}
}

func TestIsXaiHost(t *testing.T) {
	cases := map[string]bool{
		"https://vidgen.x.ai/bucket/v.mp4": true,
		"https://x.ai/v.mp4":               true,
		"https://api.x.ai/v1/videos/1":     true,
		"https://evil.example/?x.ai":       false,
		"https://notx.ai.evil.com/v.mp4":   false,
		"://bad":                           false,
	}
	for in, want := range cases {
		if got := isXaiHost(in); got != want {
			t.Errorf("isXaiHost(%q) = %v want %v", in, got, want)
		}
	}
}

func TestIsSegmentationModel(t *testing.T) {
	cases := map[string]bool{
		"bria/remove-background":          true,
		"BRIA/Remove-Background":          true,
		"bria/remove-background:abc123":   true,
		"openai/gpt-image-2":              false,
		"bytedance/seedance-2.0":          false,
		"":                                false,
		"bria/remove-background-evil/foo": false,
	}
	for in, want := range cases {
		if got := IsSegmentationModel(in); got != want {
			t.Errorf("IsSegmentationModel(%q) = %v want %v", in, got, want)
		}
	}
}

func TestRequestValidateSegmentation(t *testing.T) {
	base := Request{
		Provider:     ProviderReplicate,
		Token:        "tk",
		Model:        "bria/remove-background",
		NumImages:    1,
		OutputFormat: "png",
		InputImages:  []string{"https://example.com/cat.jpg"},
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid no prompt", func(r *Request) {}, ""},
		{"prompt allowed but ignored", func(r *Request) { r.Prompt = "anything" }, ""},
		{"requires input image", func(r *Request) { r.InputImages = nil }, "requires exactly one"},
		{"rejects multiple input images", func(r *Request) {
			r.InputImages = []string{"a", "b"}
		}, "requires exactly one"},
		{"rejects mask", func(r *Request) { r.Mask = "m.png" }, "does not accept -mask"},
		{"rejects size", func(r *Request) { r.Size = "1024x1024" }, "preserves the input"},
		{"rejects non-png output", func(r *Request) { r.OutputFormat = "webp" }, "must be png"},
		{"rejects num_images > 1", func(r *Request) { r.NumImages = 3 }, "produces exactly one"},
		{"rejects openai provider", func(r *Request) {
			r.Provider = ProviderOpenAI
		}, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("want error containing %q, got %v", tc.wantErrSub, err)
			}
		})
	}
}

func TestReplicateProviderSegmentation(t *testing.T) {
	pngBody := []byte("\x89PNGfake-cutout-bytes")

	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBody)
	}))
	defer imgServer.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost ||
			!strings.HasPrefix(r.URL.Path, "/models/bria/remove-background/predictions") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		input, _ := b["input"].(map[string]any)
		if _, ok := input["prompt"]; ok {
			t.Errorf("segmentation must NOT send a prompt field, body was: %v", input)
		}
		if got, _ := input["image"].(string); got != "https://example.com/cat.jpg" {
			t.Errorf("image: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "seg1",
			"status": "succeeded",
			"output": imgServer.URL + "/cutout.png",
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:     ProviderReplicate,
		Token:        "rtok",
		Model:        "bria/remove-background",
		InputImages:  []string{"https://example.com/cat.jpg"},
		OutputFormat: "png",
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("want 1 image, got %d", len(res.Images))
	}
	if string(res.Images[0].Bytes) != string(pngBody) {
		t.Fatalf("output bytes mismatch: %q", res.Images[0].Bytes)
	}
	if res.Images[0].Format != "png" {
		t.Errorf("format: %q", res.Images[0].Format)
	}
}

func TestIsUpscaleModel(t *testing.T) {
	cases := map[string]bool{
		"nightmareai/real-esrgan":        true,
		"NightmareAI/Real-ESRGAN":        true,
		"nightmareai/real-esrgan:abc123": true,
		"openai/gpt-image-2":             false,
		"bria/remove-background":         false,
		"":                               false,
		"nightmareai/real-esrgan-evil/x": false,
	}
	for in, want := range cases {
		if got := IsUpscaleModel(in); got != want {
			t.Errorf("IsUpscaleModel(%q) = %v want %v", in, got, want)
		}
	}
}

func TestRequestValidateUpscale(t *testing.T) {
	base := Request{
		Provider:     ProviderReplicate,
		Token:        "tk",
		Model:        "nightmareai/real-esrgan",
		NumImages:    1,
		OutputFormat: "png",
		InputImages:  []string{"https://example.com/cat.jpg"},
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid no prompt", func(r *Request) {}, ""},
		{"prompt allowed but ignored", func(r *Request) { r.Prompt = "anything" }, ""},
		{"valid scale", func(r *Request) { r.Scale = 4 }, ""},
		{"requires input image", func(r *Request) { r.InputImages = nil }, "requires exactly one"},
		{"rejects multiple input images", func(r *Request) {
			r.InputImages = []string{"a", "b"}
		}, "requires exactly one"},
		{"rejects mask", func(r *Request) { r.Mask = "m.png" }, "does not accept -mask"},
		{"rejects size", func(r *Request) { r.Size = "1024x1024" }, "-size is not supported"},
		{"rejects non-png output", func(r *Request) { r.OutputFormat = "webp" }, "must be png"},
		{"rejects num_images > 1", func(r *Request) { r.NumImages = 3 }, "produces exactly one"},
		{"rejects scale too low", func(r *Request) { r.Scale = 0.5 }, "scale must be between"},
		{"rejects scale too high", func(r *Request) { r.Scale = 20 }, "scale must be between"},
		{"rejects openai provider", func(r *Request) {
			r.Provider = ProviderOpenAI
		}, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("want error containing %q, got %v", tc.wantErrSub, err)
			}
		})
	}
}

func TestReplicateProviderUpscale(t *testing.T) {
	pngBody := []byte("\x89PNGfake-upscaled-bytes")

	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBody)
	}))
	defer imgServer.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost ||
			!strings.HasPrefix(r.URL.Path, "/models/nightmareai/real-esrgan/predictions") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		input, _ := b["input"].(map[string]any)
		if _, ok := input["prompt"]; ok {
			t.Errorf("upscale must NOT send a prompt field, body was: %v", input)
		}
		if got, _ := input["image"].(string); got != "https://example.com/cat.jpg" {
			t.Errorf("image: %q", got)
		}
		if got, _ := input["scale"].(float64); got != 2 {
			t.Errorf("scale: %v want 2", input["scale"])
		}
		if got, _ := input["face_enhance"].(bool); !got {
			t.Errorf("face_enhance: %v want true", input["face_enhance"])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "ups1",
			"status": "succeeded",
			"output": imgServer.URL + "/upscaled.png",
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:     ProviderReplicate,
		Token:        "rtok",
		Model:        "nightmareai/real-esrgan",
		InputImages:  []string{"https://example.com/cat.jpg"},
		OutputFormat: "png",
		Scale:        2,
		FaceEnhance:  true,
		PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("want 1 image, got %d", len(res.Images))
	}
	if string(res.Images[0].Bytes) != string(pngBody) {
		t.Fatalf("output bytes mismatch: %q", res.Images[0].Bytes)
	}
	if res.Images[0].Format != "png" {
		t.Errorf("format: %q", res.Images[0].Format)
	}
}

func TestReplicateUpscaleDefaultScale(t *testing.T) {
	req := &Request{
		Provider:     ProviderReplicate,
		Token:        "tk",
		Model:        "nightmareai/real-esrgan",
		InputImages:  []string{"https://example.com/cat.jpg"},
		OutputFormat: "png",
	}
	input, err := buildReplicateInput(req)
	if err != nil {
		t.Fatalf("buildReplicateInput: %v", err)
	}
	if got := input["scale"]; got != float64(DefaultUpscaleScale) {
		t.Errorf("default scale = %v want %v", got, DefaultUpscaleScale)
	}
	if _, ok := input["face_enhance"]; ok {
		t.Errorf("face_enhance should be omitted when false, got %v", input["face_enhance"])
	}
}

func TestReplicateProviderFailedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "failed",
			"error":  "rate limited",
		})
	}))
	defer srv.Close()

	c := &Client{
		Replicate: &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	_, err := c.Generate(context.Background(), &Request{
		Provider:     ProviderReplicate,
		Token:        "tk",
		Model:        ReplicateGPTImage25Model,
		Prompt:       "x",
		AspectRatio:  "1:1",
		NumImages:    1,
		OutputFormat: "webp",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("error %q does not contain 'rate limited'", err.Error())
	}
}

func TestIsReplicateHost(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://api.replicate.com/v1/predictions/abc", true},
		{"https://pbxt.replicate.delivery/abc.webp", true},
		{"https://replicate.delivery/abc", true},
		{"https://replicate.com/x", true},
		// Token-leak guards: substring match must NOT trigger.
		{"https://evil.example/?x=replicate.delivery", false},
		{"https://api.replicate.com.evil.example/", false},
		{"https://example.com/replicate.com", false},
		{"not a url at all", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			if got := isReplicateHost(tc.url); got != tc.want {
				t.Fatalf("isReplicateHost(%q) = %v want %v", tc.url, got, tc.want)
			}
		})
	}
}

func TestRedactRequestBody(t *testing.T) {
	body := map[string]any{
		"input": map[string]any{
			"prompt":         "hi",
			"openai_api_key": "sk-secret-do-not-leak",
		},
	}
	out := redactRequestBody(body)
	if strings.Contains(out, "sk-secret-do-not-leak") {
		t.Fatalf("openai_api_key leaked in log: %s", out)
	}
	if !strings.Contains(out, "REDACTED") {
		t.Fatalf("expected REDACTED placeholder, got: %s", out)
	}
	if !strings.Contains(out, `"prompt":"hi"`) {
		t.Fatalf("expected non-secret fields preserved, got: %s", out)
	}
	// The original body must not be mutated.
	input := body["input"].(map[string]any)
	if input["openai_api_key"] != "sk-secret-do-not-leak" {
		t.Fatalf("redact mutated source map")
	}
}

func TestValidateUnknownAspectRatio(t *testing.T) {
	r := Request{
		Provider:     ProviderOpenAI,
		Token:        "x",
		Prompt:       "x",
		NumImages:    1,
		OutputFormat: "webp",
		AspectRatio:  "weird",
	}
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "unknown aspect ratio") {
		t.Fatalf("expected unknown aspect ratio error, got %v", err)
	}
	// Explicit -size should override and let it pass.
	r.Size = "2048x1152"
	if err := r.Validate(); err != nil {
		t.Fatalf("explicit Size should bypass aspect ratio check: %v", err)
	}
}

func TestValidateEmptyVersion(t *testing.T) {
	r := Request{
		Provider:     ProviderReplicate,
		Token:        "x",
		Model:        "owner/name:",
		Prompt:       "x",
		AspectRatio:  "1:1",
		NumImages:    1,
		OutputFormat: "webp",
	}
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "empty version") {
		t.Fatalf("expected empty version error, got %v", err)
	}
}

func TestParseSize(t *testing.T) {
	cases := []struct {
		in   string
		w, h int
		ok   bool
	}{
		{"1024x1024", 1024, 1024, true},
		{"1920x1080", 1920, 1080, true},
		{"  2048 x 1152 ", 2048, 1152, true},
		{"1024X1024", 1024, 1024, true},
		{"abc", 0, 0, false},
		{"1024", 0, 0, false},
		{"-1x1024", 0, 0, false},
		{"0x100", 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			w, h, ok := ParseSize(tc.in)
			if ok != tc.ok || w != tc.w || h != tc.h {
				t.Fatalf("ParseSize(%q) = %d,%d,%v want %d,%d,%v", tc.in, w, h, ok, tc.w, tc.h, tc.ok)
			}
		})
	}
}

func TestRoundSize(t *testing.T) {
	cases := []struct {
		name         string
		inW, inH     int
		wantW, wantH int
		wantChanged  bool
	}{
		{"1080p+ already aligned", 2048, 1152, 2048, 1152, false},
		{"true 1080p rounds up to 1088", 1920, 1080, 1920, 1088, true},
		{"odd values nearest multiple", 1500, 1000, 1504, 1008, true},
		// 5000→3840 (max-edge), then 3840/1008 > 3:1 forces W down to 3024.
		{"clamp max edge then ratio", 5000, 1000, 3024, 1008, true},
		// 3008/496 > 3:1 forces W down to 1488.
		{"clamp 3:1 ratio", 3000, 500, 1488, 496, true},
		{"floor at edge multiple", 0, 0, 16, 16, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h, changed := RoundSize(tc.inW, tc.inH)
			if w != tc.wantW || h != tc.wantH || changed != tc.wantChanged {
				t.Fatalf("RoundSize(%d,%d) = %d,%d,%v; want %d,%d,%v",
					tc.inW, tc.inH, w, h, changed, tc.wantW, tc.wantH, tc.wantChanged)
			}
			if w%EdgeMultiple != 0 || h%EdgeMultiple != 0 {
				t.Fatalf("dims must be multiples of %d, got %dx%d", EdgeMultiple, w, h)
			}
		})
	}
}

func TestResolveSizeRoundsCustomSize(t *testing.T) {
	if got := ResolveSize(&Request{Size: "1920x1080"}); got != "1920x1088" {
		t.Fatalf("expected 1920x1088, got %q", got)
	}
	if got := ResolveSize(&Request{Size: "AUTO"}); got != "auto" {
		t.Fatalf("auto should pass through, got %q", got)
	}
	if got := ResolveSize(&Request{AspectRatio: "16:9"}); got != "2048x1152" {
		t.Fatalf("expected 2048x1152, got %q", got)
	}
}

func TestEncodeInlineImage(t *testing.T) {
	data := []byte("\x89PNGfake")
	out := EncodeInlineImage(data, InlineImageOpts{
		Name:           "x.png",
		WidthCells:     40,
		HeightCells:    20,
		PreserveAspect: true,
	})
	if !strings.HasPrefix(out, "\x1b]1337;File=") {
		t.Fatalf("missing OSC 1337 prefix: %q", out[:30])
	}
	if !strings.Contains(out, "inline=1") {
		t.Errorf("expected inline=1: %q", out)
	}
	if !strings.Contains(out, "width=40") || !strings.Contains(out, "height=20") {
		t.Errorf("expected width/height: %q", out)
	}
	if !strings.Contains(out, "preserveAspectRatio=1") {
		t.Errorf("expected preserveAspectRatio: %q", out)
	}
	if !strings.HasSuffix(out, "\x07") {
		t.Errorf("expected BEL terminator: %q", out[len(out)-2:])
	}
	// Encoded body should be present (base64 of "\x89PNGfake")
	expected := base64.StdEncoding.EncodeToString(data)
	if !strings.Contains(out, expected) {
		t.Errorf("missing base64 body %q in: %q", expected, out)
	}
}

func TestEncodeInlineImageTmuxWrap(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-1000/default,1234,0")
	out := EncodeInlineImage([]byte("data"), InlineImageOpts{Name: "a.png"})
	if !strings.HasPrefix(out, "\x1bPtmux;") {
		t.Fatalf("expected tmux passthrough prefix: %q", out[:20])
	}
	if !strings.HasSuffix(out, "\x1b\\") {
		t.Fatalf("expected ST terminator: %q", out[len(out)-4:])
	}
	// ESCs inside the body must be doubled.
	if strings.Count(out, "\x1b\x1b") < 1 {
		t.Errorf("expected doubled ESC inside tmux envelope: %q", out)
	}
}

func TestSupportsInlineImages(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM_PROGRAM": "iTerm.app"}, true},
		{map[string]string{"TERM_PROGRAM": "WezTerm"}, true},
		{map[string]string{"TERM_PROGRAM": "vscode"}, true},
		{map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, false},
		{map[string]string{"TERM_PROGRAM": "tmux"}, false},
		{map[string]string{"WEZTERM_EXECUTABLE": "/usr/bin/wezterm"}, true},
		{map[string]string{"KONSOLE_VERSION": "240800"}, true},
		{map[string]string{}, false},
	}
	for i, tc := range cases {
		// Each subtest gets a fresh isolated env so cases don't leak.
		t.Run(fmt.Sprintf("case_%d", i), func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", "")
			t.Setenv("WEZTERM_EXECUTABLE", "")
			t.Setenv("KONSOLE_VERSION", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := SupportsInlineImages(); got != tc.want {
				t.Fatalf("env=%v: got %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

func TestEncodeMediaAsDataURLs(t *testing.T) {
	tmp := t.TempDir()
	p := filepath.Join(tmp, "x.png")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := encodeMediaAsDataURLs([]string{
		p,
		"https://example.com/y.jpg",
		"data:image/png;base64,xxx",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out[0], "data:image/png;base64,") {
		t.Errorf("file not encoded: %s", out[0])
	}
	if out[1] != "https://example.com/y.jpg" {
		t.Errorf("url passthrough broken: %s", out[1])
	}
	if out[2] != "data:image/png;base64,xxx" {
		t.Errorf("data url passthrough broken")
	}
}

// UAT2-F003 captured an HTTP 400: "1080p video resolution is not available
// for this model." Reject before any paid generation or input-media fetch.
func TestXai1080pRejectedBeforeNetwork(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid-argument","error":"1080p video resolution is not available for this model."}`))
	}))
	defer srv.Close()
	c := &Client{Xai: &XaiProvider{HTTPClient: srv.Client(), APIBase: srv.URL}}
	for _, images := range [][]string{nil, {srv.URL + "/source.png"}} {
		req := &Request{Provider: ProviderXai, Token: "test", Model: "grok-imagine-video", Prompt: "animate", OutputFormat: "mp4", VideoResolution: "1080p", InputImages: images}
		_, err := c.Generate(context.Background(), req)
		if err == nil || !strings.Contains(err.Error(), "choose -video-resolution 720p explicitly") || !strings.Contains(err.Error(), "-model seedance-2") {
			t.Fatalf("expected actionable local error, got %v", err)
		}
		if req.VideoResolution != "1080p" || req.Model != "grok-imagine-video" {
			t.Fatal("request silently downgraded")
		}
	}
	if calls != 0 {
		t.Fatalf("unsupported request made %d network calls", calls)
	}
}

func TestIsPromptlessModel(t *testing.T) {
	cases := map[string]bool{
		"bria/remove-background":    true,
		"nightmareai/real-esrgan":   true,
		"sync/lipsync-2-pro":        true,
		"kwaivgi/kling-avatar-v2":   true,
		"kwaivgi/kling-v3-video":    false,
		"bytedance/seedance-2.0":    false,
		"openai/gpt-image-2":        false,
		"sync/lipsync-2-pro-evil/x": false,
		"":                          false,
	}
	for in, want := range cases {
		if got := IsPromptlessModel(in); got != want {
			t.Errorf("IsPromptlessModel(%q) = %v want %v", in, got, want)
		}
	}
}

func TestRequestValidateKlingAvatar(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:        ProviderReplicate,
			Token:           "rtok",
			Model:           KlingAvatarModel,
			NumImages:       1,
			OutputFormat:    "mp4",
			VideoResolution: "1080p",
			InputImages:     []string{"https://example.com/portrait.png"},
			Audio:           "https://example.com/voice.mp3",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"portrait plus audio, no prompt", func(r *Request) {}, ""},
		{"optional prompt", func(r *Request) { r.Prompt = "she smiles at the camera" }, ""},
		{"720p is std", func(r *Request) { r.VideoResolution = "720p" }, ""},
		{"rejects empty resolution", func(r *Request) { r.VideoResolution = "" }, "720p or 1080p"},
		{"rejects 4k", func(r *Request) { r.VideoResolution = "4k" }, "720p or 1080p"},
		{"rejects 480p", func(r *Request) { r.VideoResolution = "480p" }, "720p or 1080p"},
		{"requires exactly one portrait", func(r *Request) { r.InputImages = nil }, "exactly one -input-image"},
		{"rejects two portraits", func(r *Request) {
			r.InputImages = []string{"https://example.com/a.png", "https://example.com/b.png"}
		}, "exactly one -input-image"},
		{"requires audio", func(r *Request) { r.Audio = "" }, "requires -audio"},
		{"rejects input video", func(r *Request) { r.InputVideo = "https://example.com/clip.mp4" }, "does not take -input-video"},
		{"rejects end frame", func(r *Request) { r.LastFrameImage = "https://example.com/end.png" }, "does not support -last-frame-image"},
		{"rejects references", func(r *Request) { r.ReferenceImages = []string{"https://example.com/ref.png"} }, "does not support"},
		{"rejects seed", func(r *Request) { r.Seed = 2 }, "does not support -seed"},
		{"rejects xai provider", func(r *Request) { r.Provider = ProviderXai }, "does not support model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestKlingAvatarModeMapping(t *testing.T) {
	cases := map[string]string{
		"720p": "std", "1080p": "pro", " 1080P ": "pro",
		"480p": "", "4k": "", "": "",
	}
	for in, want := range cases {
		if got := KlingAvatarMode(in); got != want {
			t.Errorf("KlingAvatarMode(%q) = %q want %q", in, got, want)
		}
	}
}

func TestRequestValidateLipsync(t *testing.T) {
	base := func() Request {
		return Request{
			Provider:     ProviderReplicate,
			Token:        "rtok",
			Model:        LipsyncModel,
			NumImages:    1,
			OutputFormat: "mp4",
			InputVideo:   "https://example.com/clip.mp4",
			Audio:        "https://example.com/voice.wav",
		}
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"video plus audio, no prompt", func(r *Request) {}, ""},
		{"sync mode and temperature", func(r *Request) {
			r.SyncMode = "bounce"
			r.SyncTemperature = 0.7
			r.ActiveSpeaker = true
		}, ""},
		{"unset temperature is fine", func(r *Request) { r.SyncTemperature = -1 }, ""},
		{"requires input video", func(r *Request) { r.InputVideo = "" }, "requires -input-video"},
		{"requires audio", func(r *Request) { r.Audio = "" }, "requires -audio"},
		{"rejects prompt", func(r *Request) { r.Prompt = "say hi" }, "does not take a prompt"},
		{"rejects unknown sync mode", func(r *Request) { r.SyncMode = "shuffle" }, "sync_mode must be loop"},
		{"rejects temperature above 1", func(r *Request) { r.SyncTemperature = 1.5 }, "sync_temperature must be 0-1"},
		{"rejects input image", func(r *Request) { r.InputImages = []string{"https://example.com/a.png"} }, "does not support -input-image"},
		{"rejects seed", func(r *Request) { r.Seed = 7 }, "does not support -seed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("got %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

// Kling Avatar 2.0 names its inputs `image` and `audio`, expresses resolution
// as its mode enum, and must not receive the Seedance/Kling video fields.
func TestReplicateProviderKlingAvatarHappyPath(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		input, _ := b["input"].(map[string]any)
		bodies = append(bodies, input)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "av-1", "status": "succeeded", "output": assetServer(t).URL + "/out.mp4",
		})
	}))
	defer srv.Close()

	p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}
	req := &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           KlingAvatarModel,
		Prompt:          "she smiles and waves",
		OutputFormat:    "mp4",
		NumImages:       1,
		VideoResolution: "720p",
		InputImages:     []string{"https://example.com/portrait.png"},
		Audio:           "https://example.com/voice.mp3",
	}
	res, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("videos: %#v", res.Videos)
	}
	got := bodies[0]
	if got["image"] != "https://example.com/portrait.png" {
		t.Errorf("image: %#v", got["image"])
	}
	if got["audio"] != "https://example.com/voice.mp3" {
		t.Errorf("audio: %#v", got["audio"])
	}
	if got["mode"] != "std" {
		t.Errorf("720p must map to std: %#v", got["mode"])
	}
	if got["prompt"] != "she smiles and waves" {
		t.Errorf("prompt: %#v", got["prompt"])
	}
	for _, forbidden := range []string{"generate_audio", "duration", "aspect_ratio", "start_image"} {
		if _, ok := got[forbidden]; ok {
			t.Errorf("kling-avatar must not send %q: %#v", forbidden, got)
		}
	}
}

// An empty prompt is omitted rather than sent as "".
func TestReplicateProviderKlingAvatarOmitsEmptyPrompt(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		got, _ = b["input"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "av-2", "status": "succeeded", "output": assetServer(t).URL + "/out.mp4"})
	}))
	defer srv.Close()

	p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}
	if _, err := p.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           KlingAvatarModel,
		OutputFormat:    "mp4",
		NumImages:       1,
		VideoResolution: "1080p",
		InputImages:     []string{"https://example.com/portrait.png"},
		Audio:           "https://example.com/voice.mp3",
	}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, ok := got["prompt"]; ok {
		t.Errorf("empty prompt must be omitted: %#v", got)
	}
	if got["mode"] != "pro" {
		t.Errorf("1080p must map to pro: %#v", got["mode"])
	}
}

func TestReplicateProviderLipsyncHappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models/sync/lipsync-2-pro/predictions" {
			t.Errorf("path: %q", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		input, _ := b["input"].(map[string]any)
		if input["video"] != "https://example.com/clip.mp4" {
			t.Errorf("video: %#v", input["video"])
		}
		if input["audio"] != "https://example.com/voice.wav" {
			t.Errorf("audio: %#v", input["audio"])
		}
		if input["sync_mode"] != "bounce" {
			t.Errorf("sync_mode: %#v", input["sync_mode"])
		}
		if input["temperature"] != 0.7 {
			t.Errorf("temperature: %#v", input["temperature"])
		}
		if input["active_speaker"] != true {
			t.Errorf("active_speaker: %#v", input["active_speaker"])
		}
		if _, ok := input["prompt"]; ok {
			t.Errorf("lipsync must not send a prompt: %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "ls-1", "status": "succeeded", "output": assetServer(t).URL + "/out.mp4"})
	}))
	defer srv.Close()

	p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}
	res, err := p.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           LipsyncModel,
		OutputFormat:    "mp4",
		NumImages:       1,
		InputVideo:      "https://example.com/clip.mp4",
		Audio:           "https://example.com/voice.wav",
		SyncMode:        "bounce",
		SyncTemperature: 0.7,
		ActiveSpeaker:   true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("videos: %#v", res.Videos)
	}
}

// assetServer returns a throwaway server that serves one mp4 render, for the
// duration of the test.
func assetServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("rendered-mp4"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Seedance rejects realistic human faces ("flagged as sensitive (E005)").
// curds must retry once on Kling 3.0 with mapped inputs.
func TestSeedanceFaceRejectionFallsBackToKling(t *testing.T) {
	video := assetServer(t)

	type attempt struct {
		path  string
		input map[string]any
	}
	newServer := func(failFirst func() map[string]any) (*httptest.Server, *[]attempt) {
		attempts := &[]attempt{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var b map[string]any
			if err := json.Unmarshal(body, &b); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			input, _ := b["input"].(map[string]any)
			*attempts = append(*attempts, attempt{path: r.URL.Path, input: input})
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models/bytedance/seedance-2.0/predictions" {
				_ = json.NewEncoder(w).Encode(failFirst())
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "kling-1", "status": "succeeded", "output": video.URL + "/out.mp4",
			})
		}))
		t.Cleanup(srv.Close)
		return srv, attempts
	}

	seedanceReject := func() map[string]any {
		return map[string]any{
			"id": "seed-1", "status": "failed",
			"error": "The provided input was flagged as sensitive (E005)",
		}
	}
	baseReq := func() *Request {
		return &Request{
			Provider:        ProviderReplicate,
			Token:           "rtok",
			Model:           SeedanceVideoModel,
			Prompt:          "she turns to camera and speaks",
			OutputFormat:    "mp4",
			NumImages:       1,
			VideoResolution: "480p",
			AspectRatio:     "adaptive",
			VideoDuration:   -1,
			InputImages:     []string{"https://example.com/start.png"},
			LastFrameImage:  "https://example.com/end.png",
		}
	}

	t.Run("falls back once with mapped inputs", func(t *testing.T) {
		srv, attempts := newServer(seedanceReject)
		var logs bytes.Buffer
		req := baseReq()
		req.Logger = &logs
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		res, err := p.Generate(context.Background(), req)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(res.Videos) != 1 || string(res.Videos[0].Bytes) != "rendered-mp4" {
			t.Fatalf("videos: %#v", res.Videos)
		}
		if len(*attempts) != 2 {
			t.Fatalf("expected seedance then kling, got %#v", *attempts)
		}
		if (*attempts)[1].path != "/models/kwaivgi/kling-v3-video/predictions" {
			t.Errorf("fallback path: %q", (*attempts)[1].path)
		}
		got := (*attempts)[1].input
		if got["start_image"] != "https://example.com/start.png" {
			t.Errorf("start_image: %#v", got["start_image"])
		}
		if got["end_image"] != "https://example.com/end.png" {
			t.Errorf("end_image: %#v", got["end_image"])
		}
		if got["prompt"] != req.Prompt {
			t.Errorf("prompt: %#v", got["prompt"])
		}
		if got["mode"] != "standard" { // 480p → 720p standard
			t.Errorf("mode: %#v", got["mode"])
		}
		if got["aspect_ratio"] != "16:9" { // adaptive is not a Kling ratio
			t.Errorf("aspect_ratio: %#v", got["aspect_ratio"])
		}
		if got["duration"] != float64(5) { // -1 clamped into 3-15
			t.Errorf("duration: %#v", got["duration"])
		}
		if _, ok := got["reference_images"]; ok {
			t.Errorf("kling has no reference_images: %#v", got)
		}
		for _, want := range []string{"event=model.fallback", "reason=seedance_rejected_face"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("logs missing %q:\n%s", want, logs.String())
			}
		}
	})

	t.Run("only the first image becomes the start frame", func(t *testing.T) {
		srv, attempts := newServer(seedanceReject)
		req := baseReq()
		req.InputImages = []string{"https://example.com/a.png", "https://example.com/b.png"}
		req.LastFrameImage = ""
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		if _, err := p.Generate(context.Background(), req); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(*attempts) != 2 {
			t.Fatalf("expected a retry, got %#v", *attempts)
		}
		got := (*attempts)[1].input
		if got["start_image"] != "https://example.com/a.png" {
			t.Errorf("start_image: %#v", got["start_image"])
		}
		if _, ok := got["reference_images"]; ok {
			t.Errorf("references must not be forwarded to kling: %#v", got)
		}
	})

	t.Run("no-fallback returns the original error with a hint", func(t *testing.T) {
		srv, attempts := newServer(seedanceReject)
		var logs bytes.Buffer
		req := baseReq()
		req.NoFallback = true
		req.Logger = &logs
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		_, err := p.Generate(context.Background(), req)
		if err == nil || !strings.Contains(err.Error(), "E005") {
			t.Fatalf("want the original seedance error, got %v", err)
		}
		if len(*attempts) != 1 {
			t.Fatalf("no retry expected, got %#v", *attempts)
		}
		for _, want := range []string{"event=model.fallback_disabled", "retry with -model kling-v3"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("logs missing %q:\n%s", want, logs.String())
			}
		}
	})

	t.Run("non-face failure is not retried", func(t *testing.T) {
		srv, attempts := newServer(func() map[string]any {
			return map[string]any{"id": "seed-2", "status": "failed", "error": "CUDA out of memory"}
		})
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		_, err := p.Generate(context.Background(), baseReq())
		if err == nil || !strings.Contains(err.Error(), "CUDA") {
			t.Fatalf("want the original failure, got %v", err)
		}
		if len(*attempts) != 1 {
			t.Fatalf("no retry expected, got %#v", *attempts)
		}
	})

	t.Run("text-to-video is not retried", func(t *testing.T) {
		srv, attempts := newServer(seedanceReject)
		req := baseReq()
		req.InputImages = nil
		req.LastFrameImage = ""
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		_, err := p.Generate(context.Background(), req)
		if err == nil {
			t.Fatal("want the original failure")
		}
		if len(*attempts) != 1 {
			t.Fatalf("a request with no image input must not fall back, got %#v", *attempts)
		}
	})

	t.Run("failing fallback keeps the original error", func(t *testing.T) {
		attempts := &[]attempt{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*attempts = append(*attempts, attempt{path: r.URL.Path})
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models/bytedance/seedance-2.0/predictions" {
				_ = json.NewEncoder(w).Encode(seedanceReject())
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "k", "status": "failed", "error": "kling is down"})
		}))
		defer srv.Close()
		var logs bytes.Buffer
		req := baseReq()
		req.Logger = &logs
		p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}

		_, err := p.Generate(context.Background(), req)
		if err == nil || !strings.Contains(err.Error(), "E005") {
			t.Fatalf("the original seedance error should survive: %v", err)
		}
		if !strings.Contains(logs.String(), "event=model.fallback_failed") {
			t.Errorf("expected a fallback_failed event:\n%s", logs.String())
		}
	})
}

// --- September 2026 frontier defaults: Seedance 2.5 and p-image-upscale ----

// Seedance 2.5 raised every reference ceiling, dropped 1080p, and doubles the
// duration cap. Validation must be model-aware, and the 1080p rejection has to
// name the models that still offer it.
func TestRequestValidateSeedance25(t *testing.T) {
	base := func(model string) Request {
		r := Request{
			Provider:        ProviderReplicate,
			Token:           "tk",
			Model:           model,
			Prompt:          "a glass sculpture forming",
			NumImages:       1,
			OutputFormat:    "mp4",
			AspectRatio:     "16:9",
			VideoResolution: "720p",
		}
		r.applyDefaults()
		return r
	}
	cases := []struct {
		name       string
		model      string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"2.5 duration 30 is the cap", Seedance25VideoModel, func(r *Request) { r.VideoDuration = 30 }, ""},
		{"2.5 duration 31 is rejected", Seedance25VideoModel, func(r *Request) { r.VideoDuration = 31 }, "4-30 seconds for Seedance 2.5"},
		{"2.5 duration 3 is rejected", Seedance25VideoModel, func(r *Request) { r.VideoDuration = 3 }, "4-30 seconds"},
		{"2.5 duration -1 is intelligent", Seedance25VideoModel, func(r *Request) { r.VideoDuration = -1 }, ""},
		{"2.5 rejects 1080p with a way out", Seedance25VideoModel, func(r *Request) { r.VideoResolution = "1080p" }, "-model seedance-2"},
		{"2.5 rejects 4k with a way out", Seedance25VideoModel, func(r *Request) { r.VideoResolution = "4k" }, "-model kling-v3"},
		{"2.5 rejects an unknown resolution", Seedance25VideoModel, func(r *Request) { r.VideoResolution = "1440p" }, "480p or 720p for Seedance 2.5"},
		{"2.5 accepts 30 reference images", Seedance25VideoModel, func(r *Request) {
			r.ReferenceImages = make([]string, 30)
		}, ""},
		{"2.5 rejects 31 reference images", Seedance25VideoModel, func(r *Request) {
			r.ReferenceImages = make([]string, 31)
		}, "at most 30 reference images"},
		{"2.5 accepts 10 reference videos", Seedance25VideoModel, func(r *Request) {
			r.ReferenceVideos = make([]string, 10)
		}, ""},
		{"2.5 rejects 11 reference videos", Seedance25VideoModel, func(r *Request) {
			r.ReferenceVideos = make([]string, 11)
		}, "at most 10 reference videos"},
		{"2.5 accepts 10 reference audios", Seedance25VideoModel, func(r *Request) {
			r.ReferenceImages = []string{"https://example.com/a.png"}
			r.ReferenceAudios = make([]string, 10)
		}, ""},
		{"2.5 rejects 11 reference audios", Seedance25VideoModel, func(r *Request) {
			r.ReferenceImages = []string{"https://example.com/a.png"}
			r.ReferenceAudios = make([]string, 11)
		}, "at most 10 reference audios"},
		{"2.5 dropped 9:21", Seedance25VideoModel, func(r *Request) { r.AspectRatio = "9:21" }, "aspect_ratio must be one of"},
		{"2.5 keeps adaptive", Seedance25VideoModel, func(r *Request) { r.AspectRatio = "adaptive" }, ""},

		{"2.0 duration 15 is the cap", SeedanceVideoModel, func(r *Request) { r.VideoDuration = 15 }, ""},
		{"2.0 duration 16 is rejected", SeedanceVideoModel, func(r *Request) { r.VideoDuration = 16 }, "4-15 seconds for Seedance 2.0"},
		{"2.0 keeps 1080p", SeedanceVideoModel, func(r *Request) { r.VideoResolution = "1080p" }, ""},
		{"2.0 keeps 9:21", SeedanceVideoModel, func(r *Request) { r.AspectRatio = "9:21" }, ""},
		{"2.0 rejects 10 reference images", SeedanceVideoModel, func(r *Request) {
			r.ReferenceImages = make([]string, 10)
		}, "at most 9 reference images"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base(tc.model)
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("want error containing %q, got %v", tc.wantErrSub, err)
			}
		})
	}
}

// The -input-image cap rises for Seedance (one first frame plus the
// model-aware reference set) and stays put for every other model.
func TestMaxInputImagesForSeedance(t *testing.T) {
	cases := map[string]int{
		Seedance25VideoModel: 31,
		SeedanceVideoModel:   10,
		"openai/gpt-image-2": MaxInputImages,
		"":                   MaxInputImages,
	}
	for model, want := range cases {
		if got := MaxInputImagesFor(model); got != want {
			t.Errorf("MaxInputImagesFor(%q) = %d want %d", model, got, want)
		}
	}
}

func TestReplicateProviderSeedance25VideoHappyPath(t *testing.T) {
	video := assetServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/models/bytedance/seedance-2.5/predictions") {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		input, _ := b["input"].(map[string]any)
		if input["duration"] != float64(30) {
			t.Errorf("duration: %v", input["duration"])
		}
		if input["resolution"] != "720p" || input["aspect_ratio"] != "16:9" {
			t.Errorf("resolution/ratio: %v", input)
		}
		refs, _ := input["reference_images"].([]any)
		if len(refs) != 2 {
			t.Errorf("reference_images: %v", input["reference_images"])
		}
		if _, ok := input["watermark"]; ok {
			t.Errorf("watermark must not be sent (upstream default applies): %v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "vid25", "status": "succeeded", "output": video.URL + "/out.mp4",
		})
	}))
	defer srv.Close()

	c := &Client{
		HTTPClient: srv.Client(),
		Replicate:  &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL},
	}
	res, err := c.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           Seedance25VideoModel,
		Prompt:          "a 30 second tracking shot",
		AspectRatio:     "16:9",
		OutputFormat:    "mp4",
		VideoDuration:   30,
		VideoResolution: "720p",
		ReferenceImages: []string{"https://example.com/a.png", "https://example.com/b.png"},
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("want 1 video, got %d", len(res.Videos))
	}
}

// The E005 face fallback is a Seedance-wide behavior, not a 2.0 one.
func TestSeedance25FaceRejectionFallsBackToKling(t *testing.T) {
	video := assetServer(t)
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/models/bytedance/seedance-2.5") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "seed-25", "status": "failed",
				"error": "The provided input was flagged as sensitive (E005)",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "kling-1", "status": "succeeded", "output": video.URL + "/out.mp4",
		})
	}))
	defer srv.Close()

	p := &ReplicateProvider{HTTPClient: srv.Client(), APIBase: srv.URL}
	res, err := p.Generate(context.Background(), &Request{
		Provider:        ProviderReplicate,
		Token:           "rtok",
		Model:           Seedance25VideoModel,
		Prompt:          "she turns to camera",
		OutputFormat:    "mp4",
		NumImages:       1,
		VideoResolution: "720p",
		AspectRatio:     "16:9",
		VideoDuration:   30,
		InputImages:     []string{"https://example.com/start.png"},
		PollInterval:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("videos: %#v", res.Videos)
	}
	if len(paths) != 2 || !strings.HasPrefix(paths[0], "/models/bytedance/seedance-2.5") ||
		!strings.HasPrefix(paths[1], "/models/kwaivgi/kling-v3-video") {
		t.Fatalf("expected 2.5 then Kling, got %v", paths)
	}
}

// -model upscale is prunaai/p-image-upscale: factor mode, its own container
// enum, and no face enhancement.
func TestRequestValidateUpscalePruna(t *testing.T) {
	base := func() Request {
		r := Request{
			Provider:     ProviderReplicate,
			Token:        "tk",
			Model:        DefaultUpscaleModel,
			NumImages:    1,
			OutputFormat: "png",
			InputImages:  []string{"https://example.com/cat.jpg"},
		}
		r.applyDefaults()
		return r
	}
	cases := []struct {
		name       string
		mut        func(r *Request)
		wantErrSub string
	}{
		{"valid default", func(r *Request) {}, ""},
		{"accepts scale 8", func(r *Request) { r.Scale = 8 }, ""},
		{"accepts scale 1", func(r *Request) { r.Scale = 1 }, ""},
		{"rejects scale 9", func(r *Request) { r.Scale = 9 }, "between 1 and 8"},
		{"accepts webp", func(r *Request) { r.OutputFormat = "webp" }, ""},
		{"accepts jpeg", func(r *Request) { r.OutputFormat = "jpeg" }, ""},
		{"rejects mp4", func(r *Request) { r.OutputFormat = "mp4" }, "must be png, jpeg, or webp"},
		{"rejects face-enhance", func(r *Request) { r.FaceEnhance = true }, "-face-enhance is not supported by prunaai/p-image-upscale"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mut(&r)
			err := r.Validate()
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("want error containing %q, got %v", tc.wantErrSub, err)
			}
		})
	}
}

func TestReplicatePrunaUpscaleInput(t *testing.T) {
	cases := []struct {
		name       string
		format     string
		scale      float64
		wantFactor float64
		wantFormat string
	}{
		{"default factor and png", "png", 0, DefaultUpscaleScale, "png"},
		{"explicit factor", "png", 2, 2, "png"},
		{"jpeg maps to jpg", "jpeg", 4, 4, "jpg"},
		{"webp passes through", "webp", 4, 4, "webp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &Request{
				Provider:     ProviderReplicate,
				Token:        "tk",
				Model:        DefaultUpscaleModel,
				InputImages:  []string{"https://example.com/cat.jpg"},
				OutputFormat: tc.format,
				Scale:        tc.scale,
			}
			input, err := buildReplicateInput(req)
			if err != nil {
				t.Fatalf("buildReplicateInput: %v", err)
			}
			if input["upscale_mode"] != "factor" {
				t.Errorf("upscale_mode: %v", input["upscale_mode"])
			}
			if got := input["factor"]; got != tc.wantFactor {
				t.Errorf("factor: %v want %v", got, tc.wantFactor)
			}
			if got := input["output_format"]; got != tc.wantFormat {
				t.Errorf("output_format: %v want %v", got, tc.wantFormat)
			}
			if _, ok := input["scale"]; ok {
				t.Errorf("pruna takes no numeric scale: %v", input)
			}
			if _, ok := input["prompt"]; ok {
				t.Errorf("upscale must not send a prompt: %v", input)
			}
		})
	}
}

// The default upscaler changed; the old one must remain selectable with its
// own contract intact.
func TestUpscaleModelsAreDistinct(t *testing.T) {
	cases := map[string]struct {
		pruna, esrgan, topaz bool
	}{
		"prunaai/p-image-upscale":     {pruna: true},
		"prunaai/p-image-upscale:v1":  {pruna: true},
		"nightmareai/real-esrgan":     {esrgan: true},
		"nightmareai/real-esrgan:v2":  {esrgan: true},
		"topazlabs/image-upscale":     {topaz: true},
		"nightmareai/real-esrgan-x/y": {},
		"":                            {},
	}
	for model, want := range cases {
		if got := IsPrunaUpscaleModel(model); got != want.pruna {
			t.Errorf("IsPrunaUpscaleModel(%q) = %v", model, got)
		}
		if got := IsRealESRGANUpscaleModel(model); got != want.esrgan {
			t.Errorf("IsRealESRGANUpscaleModel(%q) = %v", model, got)
		}
		if got := IsTopazUpscaleModel(model); got != want.topaz {
			t.Errorf("IsTopazUpscaleModel(%q) = %v", model, got)
		}
	}
}
