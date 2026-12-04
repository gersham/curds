package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gersham/curds"
)

type routingProbe struct {
	name string
	got  **curds.Request
}

func (p routingProbe) Name() string { return p.name }
func (p routingProbe) Generate(_ context.Context, r *curds.Request) (*curds.Result, error) {
	copy := *r
	*p.got = &copy
	switch {
	case curds.IsVideoModel(r.Model):
		return &curds.Result{Videos: []curds.Video{{Bytes: []byte("video"), Format: "mp4"}}}, nil
	case curds.IsAudioModel(r.Model):
		return &curds.Result{Audios: []curds.Audio{{Bytes: []byte("audio"), Format: r.OutputFormat}}}, nil
	default:
		return &curds.Result{Images: []curds.Image{{Bytes: []byte("image"), Format: r.OutputFormat}}}, nil
	}
}

func TestOpenRouterCLISelection(t *testing.T) {
	for _, tc := range []struct{ name, model, tokens, provider, wantProvider, wantModel string }{
		{"default image", "", `openrouter="router"`, "", "openrouter", "google/gemini-nano-banana-2.1"},
		{"openai key does not replace nano banana", "", `openrouter="router"` + "\n" + `openai="openai"`, "", "openrouter", "google/gemini-nano-banana-2.1"},
		{"replicate preferred for nano banana", "", `openrouter="router"` + "\n" + `replicate="replicate"`, "", "replicate", "google/nano-banana-2.1"},
		{"openai only falls back to flare", "", `openai="openai"`, "", "openai", "gpt-image-2.6-flare"},
		{"explicit openai default", "", `openai="openai"`, "openai", "openai", "gpt-image-2.6-flare"},
		{"2.6 flare on router", "gpt-image-2.6", `openrouter="router"`, "", "openrouter", "openai/gpt-image-2.6-flare"},
		{"sunburst alias", "sunburst", `replicate="replicate"`, "", "replicate", "openai/gpt-image-2.6-sunburst"},
		{"latest alias", "gpt-image-latest", `replicate="replicate"`, "", "replicate", "openai/gpt-image-2.6-flare"},
		{"latest alias on router", "gpt-image-latest", `openrouter="router"`, "", "openrouter", "openai/gpt-image-2.6-flare"},
		{"raw flare through replicate", "gpt-image-2.6-flare", `replicate="replicate"`, "", "replicate", "openai/gpt-image-2.6-flare"},
		{"raw 2.6 sunburst through openai", "openai/gpt-image-2.6-sunburst", `openai="openai"`, "", "openai", "gpt-image-2.6-sunburst"},
		{"replicate supports 2.5", "gpt-image-2.5", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "replicate", "openai/gpt-image-2.5-flare"},
		{"direct image", "gpt-image-2.5", "openrouter=\"router\"\nopenai=\"openai\"", "", "openai", "gpt-image-2.5-flare"},
		{"replicate first", "flux-2-pro", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "replicate", "black-forest-labs/flux-2-pro"},
		{"forced router", "flux-2-pro", "openrouter=\"router\"\nreplicate=\"replicate\"", "openrouter", "openrouter", "black-forest-labs/flux.2-pro"},
		{"configured pin", "flux-2-pro", "openrouter=\"router\"\nreplicate=\"replicate\"", "config:openrouter", "openrouter", "black-forest-labs/flux.2-pro"},
		{"gemini speech", "tts", `openrouter="router"`, "", "openrouter", "google/gemini-3.8-flash-tts"},
		{"v4 speech", "tts-elevenlabs", `openrouter="router"`, "", "openrouter", "elevenlabs/eleven-v4"},
		{"v4 direct first", "tts-elevenlabs", "openrouter=\"router\"\nelevenlabs=\"elevenlabs\"", "", "elevenlabs", "eleven_v4"},
		{"v4 before replicate v3", "tts-elevenlabs", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "openrouter", "elevenlabs/eleven-v4"},
		{"v4 direct before both aggregators", "tts-elevenlabs", "openrouter=\"router\"\nreplicate=\"replicate\"\nelevenlabs=\"elevenlabs\"", "", "elevenlabs", "eleven_v4"},
		{"v3 fallback", "tts-elevenlabs", `replicate="replicate"`, "", "replicate", "elevenlabs/v3"},
		{"v3 explicitly requested", "tts-elevenlabs", "openrouter=\"router\"\nreplicate=\"replicate\"", "replicate", "replicate", "elevenlabs/v3"},
		{"v3 config pin", "tts-elevenlabs", "openrouter=\"router\"\nreplicate=\"replicate\"", "config:replicate", "replicate", "elevenlabs/v3"},
		{"raw v4", "elevenlabs/eleven-v4", `openrouter="router"`, "openrouter", "openrouter", "elevenlabs/eleven-v4"},
		{"native v4 through router", "eleven_v4", `openrouter="router"`, "", "openrouter", "elevenlabs/eleven-v4"},
		{"raw v4 through native", "elevenlabs/eleven-v4", "openrouter=\"router\"\nelevenlabs=\"elevenlabs\"", "", "elevenlabs", "eleven_v4"},
		{"raw sunburst", "openai/gpt-image-2.5-sunburst", `openai="openai"`, "", "openai", "gpt-image-2.5-sunburst"},
		{"raw gpt2 remains a Replicate ID", "openai/gpt-image-2", `replicate="replicate"`, "", "replicate", "openai/gpt-image-2"},
		{"seedance", "seedance-2.5", `openrouter="router"`, "", "openrouter", "bytedance/seedance-2.5"},
		{"nano21", "nano-banana-2.1", `replicate="replicate"`, "", "replicate", "google/nano-banana-2.1"},
		{"flux3", "flux-3", `replicate="replicate"`, "", "replicate", "black-forest-labs/flux-3-image"},
		{"flux3 on router", "flux-3", `openrouter="router"`, "", "openrouter", "black-forest-labs/flux-3-image"},
		{"flux3.1", "flux-3.1", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "openrouter", "black-forest-labs/flux-3-1-image"},
		{"mai", "mai-image-2.7", "openrouter=\"router\"\nopenai=\"openai\"", "", "openrouter", "microsoft/mai-image-2.7"},
		{"mai flash", "mai-image-2.7-flash", `openrouter="router"`, "", "openrouter", "microsoft/mai-image-2.7-flash"},
		{"new gemini before old", "tts", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "openrouter", "google/gemini-3.8-flash-tts"},
		{"explicit old gemini", "tts-gemini-3.1", "openrouter=\"router\"\nreplicate=\"replicate\"", "", "replicate", "google/gemini-3.1-flash-tts"},
		{"kling", "kling-v3", `openrouter="router"`, "", "openrouter", "kwaivgi/kling-v3.0-std"},
		{"minimax", "minimax-h3", `openrouter="router"`, "", "openrouter", "minimax/hailuo-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ttsTestEnv(t)
			cfg := "[tokens]\n" + tc.tokens + "\n"
			if strings.HasPrefix(tc.provider, "config:") {
				cfg = "provider=\"" + strings.TrimPrefix(tc.provider, "config:") + "\"\n" + cfg
			}
			if err := os.WriteFile(os.Getenv("CURDS_CONFIG"), []byte(cfg), 0600); err != nil {
				t.Fatal(err)
			}
			var got *curds.Request
			old := newClient
			t.Cleanup(func() { newClient = old })
			newClient = func() *curds.Client {
				return &curds.Client{
					OpenAI: routingProbe{"openai", &got}, OpenRouter: routingProbe{"openrouter", &got}, Replicate: routingProbe{"replicate", &got}, ElevenLabs: routingProbe{"elevenlabs", &got}, Xai: routingProbe{"xai", &got},
				}
			}
			args := []string{"-no-tui", "-prompt", "test", "-output", filepath.Join(t.TempDir(), "out.png")}
			if tc.model != "" {
				args = append(args, "-model", tc.model)
			}
			if tc.provider != "" && !strings.HasPrefix(tc.provider, "config:") {
				args = append(args, "-provider", tc.provider)
			}
			_, _, err := runRealMainLogged(t, args)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || got.Provider != tc.wantProvider || got.Model != tc.wantModel {
				t.Fatalf("got %+v; want %s/%s", got, tc.wantProvider, tc.wantModel)
			}
			if got.Token != map[string]string{"openrouter": "router", "openai": "openai", "replicate": "replicate", "elevenlabs": "elevenlabs"}[tc.wantProvider] {
				t.Fatal("wrong provider token")
			}
		})
	}
}

func TestOpenRouterMissingCoverageFailsBeforeNetwork(t *testing.T) {
	ttsTestEnv(t)
	writeConfigTokens(t, `openrouter="router"`)
	old := newClient
	t.Cleanup(func() { newClient = old })
	newClient = func() *curds.Client { t.Fatal("network client must not be built"); return nil }
	_, _, err := runRealMainLogged(t, []string{"-no-tui", "-provider", "openrouter", "-model", "music", "-prompt", "test", "-output", filepath.Join(t.TempDir(), "out.mp3")})
	var usage *usageError
	if !errors.As(err, &usage) || !strings.Contains(err.Error(), "does not support") {
		t.Fatal(err)
	}
}

func TestOpenRouterOnlyImagesRejectMissingKeyOrWrongProvider(t *testing.T) {
	old := newClient
	t.Cleanup(func() { newClient = old })
	newClient = func() *curds.Client { t.Fatal("unexpected client dispatch"); return nil }
	for _, tc := range []struct{ model, tokens, pin, want string }{
		{"flux-3.1", `replicate="replicate"`, "", "OPENROUTER_API_KEY"},
		{"mai-image-2.7", `openai="openai"`, "", "OPENROUTER_API_KEY"},
		{"mai-image-2.7-flash", `replicate="replicate"`, "", "OPENROUTER_API_KEY"},
		{"flux-3.1", `replicate="replicate"`, "replicate", "does not support"},
		{"microsoft/mai-image-2.7", `replicate="replicate"`, "replicate", "does not support"},
		{"microsoft/mai-image-2.7-flash", `openai="openai"`, "openai", "does not support"},
	} {
		t.Run(tc.model+"/"+tc.pin, func(t *testing.T) {
			ttsTestEnv(t)
			writeConfigTokens(t, tc.tokens)
			args := []string{"-no-tui", "-model", tc.model, "-prompt", "test", "-output", filepath.Join(t.TempDir(), "out.png")}
			if tc.pin != "" {
				args = append(args, "-provider", tc.pin)
			}
			_, _, err := runRealMainLogged(t, args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOpenRouterImageCLIValidation(t *testing.T) {
	ttsTestEnv(t)
	writeConfigTokens(t, `openrouter="router"`)
	withClient(t, &curds.Client{})
	for _, tc := range []struct{ model, flag, value, want string }{
		{"flux-3.1", "-quality", "medium", "auto, low, high, xhigh, or max"},
		{"flux-3.1", "-image-resolution", "768", "-image-resolution"},
		{"mai-image-2.7", "-quality", "high", "-quality"},
		{"mai-image-2.7", "-size", "1024x1024", "-size"},
		{"mai-image-2.7-flash", "-number-of-images", "0", "-number-of-images"},
		{"mai-image-2.7-flash", "-number-of-images", "2", "one image"},
	} {
		t.Run(tc.model+"/"+tc.flag+"/"+tc.value, func(t *testing.T) {
			args := []string{"-no-tui", "-model", tc.model, tc.flag, tc.value, "-prompt", "test", "-output", filepath.Join(t.TempDir(), "out.png")}
			_, _, err := runRealMainLogged(t, args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSaveImagesUsesReturnedFormat(t *testing.T) {
	opts := &cliOptions{outputPath: filepath.Join(t.TempDir(), "image.webp"), outputFormat: "webp"}
	var paths []string
	var err error
	captureStdout(t, func() { paths, err = saveImages(opts, []curds.Image{{Bytes: []byte("png"), Format: "png"}}) })
	if err != nil || len(paths) != 1 || filepath.Ext(paths[0]) != ".png" {
		t.Fatal(paths, err)
	}
}

func TestHelpExplainsKeyCapabilitiesAndV4Priority(t *testing.T) {
	for _, want := range []string{
		"CAPABILITIES BY CONFIGURED KEYS",
		"OR only   Rep only  OR + Rep  OR + Rep + EL",
		"ElevenLabs v4 -> OpenRouter v4 -> Replicate v3",
		"ElevenLabs speech            OR v4     Rep v3    OR v4     EL v4",
		"GPT Image 2.6 / 2.5          OR        Rep       Rep       Rep",
		"OPENROUTER_API_KEY + REPLICATE_API_TOKEN",
	} {
		if !strings.Contains(strings.Join(strings.Fields(helpText()), " "), strings.Join(strings.Fields(want), " ")) {
			t.Errorf("help is missing %q", want)
		}
	}
}

func TestExplicitImageSizeReachesProvider(t *testing.T) {
	ttsTestEnv(t)
	writeConfigTokens(t, `openai="openai"`)
	var got *curds.Request
	old := newClient
	t.Cleanup(func() { newClient = old })
	newClient = func() *curds.Client { return &curds.Client{OpenAI: routingProbe{"openai", &got}} }
	_, _, err := runRealMainLogged(t, []string{
		"-no-tui", "-provider", "openai", "-size", "2048x1152", "-prompt", "test",
		"-output", filepath.Join(t.TempDir(), "sized.png"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Size != "2048x1152" {
		t.Fatalf("size flag did not reach the provider: %+v", got)
	}
}
