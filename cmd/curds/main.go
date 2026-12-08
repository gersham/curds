// Command curds generates images via OpenAI or Replicate.
//
// Build:
//
//	go build -o curds .
//
// On first run, curds writes a default config at ~/.config/curds/config.toml.
// Token resolution priority: config file > .env in cwd > process env vars.
// When the prompt or required token is missing, curds drops into a small
// interactive TUI driven by charmbracelet/huh.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/gersham/curds"
	"github.com/gersham/curds/config"
	"github.com/gersham/curds/tui"
)

// newClient builds the curds client the generation path talks to. It is a var
// so tests can point it at httptest servers — the same reason Client keeps its
// providers pluggable (and `curds run` has newRunProvider).
var newClient = curds.New

// version is Go-compatible CalVer: 0.YYYYMMDD.N (UTC release date and
// zero-based same-day release number). Keep the v0 prefix for this module path.
const version = "0.20261208.2"

// imageList accepts both repeated flags and comma-separated values.
type imageList []string

func (s *imageList) String() string { return strings.Join(*s, ",") }
func (s *imageList) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

type cliOptions struct {
	provider          string
	tokenFlag         string
	modelKey          string // user-facing -model arg (a config key OR raw model name)
	prompt            string
	outputPath        string
	aspectRatio       string
	size              string
	quality           string
	numImages         int
	outputFormat      string
	outputCompression int
	background        string
	moderation        string
	user              string
	replicateBYOKey   string
	inputImages       imageList
	mask              string
	lastFrameImage    string
	referenceImages   imageList
	referenceVideos   imageList
	referenceAudios   imageList
	imageResolution   string
	videoDuration     int
	videoResolution   string
	audio             string
	inputVideo        string
	syncMode          string
	syncTemperature   float64
	activeSpeaker     bool
	cropCaptions      bool
	noFallback        bool
	noAudio           bool
	stripAudio        bool
	seed              int
	scale             float64
	faceEnhance       bool
	duration          float64
	instrumental      bool
	lyrics            string
	voice             string
	emotion           string
	speed             float64
	pitch             int
	instructions      string
	stability         float64 // TTS: -1 = model default
	style             float64 // TTS: -1 = model default
	similarity        float64 // direct ElevenLabs TTS similarity_boost
	similaritySet     bool    // -similarity was passed
	speakerBoost      bool
	speakerBoostSet   bool   // -speaker-boost was passed (either value)
	ttsModel          string // direct ElevenLabs TTS model_id (-tts-model)
	directModel       string // model id the direct ElevenLabs route sends; "" = not on it
	pollInterval      time.Duration
	timeout           time.Duration
	verbose           bool
	noTUI             bool
	open              bool
	inline            string // "auto" | "on" | "off"
	showVersion       bool
}

func main() {
	logger := newLogger(os.Stderr)
	start := time.Now()
	updated := checkForUpdate(logger, start)

	err := realMain(logger, start)
	// A daily update lookup still running gets up to 2 s more, so short runs
	// (-h, -version, a usage error) can record it too.
	select {
	case <-updated:
	case <-time.After(2 * time.Second):
	}
	if err != nil {
		logger.error("curds.failed", "err", err.Error(), "duration_ms", time.Since(start).Milliseconds())
		fmt.Fprintln(os.Stderr, "error:", err)
		// Usage problems exit 2, per the EXIT CODES section of the help.
		var ue *usageError
		if errors.As(err, &ue) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func realMain(logger *logfmtLogger, start time.Time) error {
	logger.info("curds.start", "version", version)

	// `curds run` is a separate surface: a raw Replicate passthrough that owns
	// its own flags and never touches the generation pipeline below.
	if len(os.Args) > 1 && os.Args[1] == "run" {
		return realMainRun(logger, start, os.Args[2:])
	}
	// `curds voices` lists ElevenLabs voices; it generates nothing.
	if len(os.Args) > 1 && os.Args[1] == "voices" {
		return realMainVoices(logger, start, os.Args[2:])
	}

	opts, err := parseFlags()
	if err != nil {
		// An explicit -help/-h is not a failure: print the help, exit 0.
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(os.Stderr, helpText())
			return nil
		}
		// Anything else is a usage error. Do not dump the full help over it —
		// a 40-line usage wall buries the one line that says what is wrong.
		return err
	}

	if opts.showVersion {
		fmt.Println("curds " + version)
		return nil
	}

	cfg, created, err := config.LoadOrCreate()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if created {
		logger.info("config.created", "path", cfg.Path)
		fmt.Fprintf(os.Stderr, "wrote default config to %s\n", cfg.Path)
	}
	logger.info("config.loaded", "path", cfg.Path)

	dotenv, err := config.LoadDotEnv(".env")
	if err != nil {
		logger.error("dotenv.read_failed", "err", err.Error())
	} else if dotenv != nil {
		logger.info("dotenv.loaded", "keys", len(dotenv))
	}

	applyConfigDefaults(opts, cfg)

	// For mp4 output with no explicit -model, the configured video model
	// (Replicate-hosted Seedance 2.5 by default) wins. Fall back to xAI's
	// native grok-imagine-video only when that model needs a replicate token we
	// don't have and an xai token is available.
	if !flagWasSet("model") && opts.outputFormat == "mp4" && !flagWasSet("provider") && cfg.Provider == "" {
		needsReplicate := true
		if m, ok := cfg.Models[opts.modelKey]; ok && m.ReplicateName == "" {
			needsReplicate = false
		}
		if needsReplicate && config.ResolveToken("replicate", cfg, dotenv, os.Getenv) == "" &&
			config.ResolveToken("openrouter", cfg, dotenv, os.Getenv) == "" &&
			config.ResolveToken("xai", cfg, dotenv, os.Getenv) != "" {
			logger.info("video.model_fallback", "from", opts.modelKey, "to", curds.DefaultXaiVideoModel, "reason", "no replicate token")
			opts.modelKey = curds.DefaultXaiVideoModel
		}
	}

	// An explicit flag or configured provider pins the route. Otherwise
	// choose per model: native key, then Replicate, then OpenRouter.
	if opts.provider == "" {
		opts.provider = config.PreferredProvider(cfg, opts.modelKey, dotenv, os.Getenv)
		if !flagWasSet("model") && opts.tokenFlag == "" &&
			config.ResolveToken(opts.provider, cfg, dotenv, os.Getenv) == "" {
			if detected := config.DetectProvider(cfg, dotenv, os.Getenv); detected != "" {
				opts.provider = detected
			}
		}
	}

	// When -model is omitted, the configured default must still be runnable on
	// the resolved provider. config.default_model is an image key, so an
	// auto-detected replicate or xai provider would otherwise be handed
	// an image model unsupported by the selected provider and fail the pair check. Swap in that
	// provider's table default instead; a compatible current value is kept so
	// replicate + mp4 still uses the video default.
	if !flagWasSet("model") && opts.provider != "" {
		resolved := config.ResolveModel(cfg, opts.modelKey, opts.provider)
		if picked := curds.SelectDefaultModel(opts.provider, resolved); picked != resolved {
			logger.info("model.fallback", "from", opts.modelKey, "to", picked,
				"reason", "unsupported on provider "+opts.provider)
			opts.modelKey = picked
		}
	}

	// -model tts-elevenlabs and -model music run on the ElevenLabs API itself
	// when an elevenlabs token resolves, and on Replicate otherwise.
	if err := selectElevenLabsRoute(opts, cfg, dotenv, logger); err != nil {
		return err
	}

	// Resolve token if user didn't pass -token. CLI flag overrides everything.
	token := opts.tokenFlag
	if token == "" && opts.provider != "" {
		token = config.ResolveToken(opts.provider, cfg, dotenv, os.Getenv)
	}

	// Resolve the model now (before the TUI gate) so model-aware defaults
	// like png-output for segmentation are applied to opts.outputFormat
	// before we compute the default output path.
	resolvedModel := config.ResolveModel(cfg, opts.modelKey, opts.provider)
	if opts.directModel != "" {
		resolvedModel = opts.directModel
	}

	if err := curds.CheckProviderModel(opts.provider, resolvedModel); err != nil {
		return &usageError{err: err}
	}
	// -lyrics @file.txt and the audio flags are validated before any network
	// call or TUI prompt: a bad duration or a lyrics flag on the wrong model is
	// a usage error (exit 2).
	if err := resolveLyrics(opts); err != nil {
		return &usageError{err: err}
	}
	if err := validateAudioFlags(resolvedModel, opts); err != nil {
		return &usageError{err: err}
	}
	// Same idea for the video and upscale contracts: a resolution or a
	// -face-enhance the chosen model cannot honor is a flag mistake, so it
	// exits 2 here rather than as an upstream 400.
	if err := validateVideoFlags(resolvedModel, opts); err != nil {
		return &usageError{err: err}
	}
	if err := validateUpscaleFlags(resolvedModel, opts); err != nil {
		return &usageError{err: err}
	}
	applyModelOutputDefaults(opts, cfg, resolvedModel, logger)
	if err := curds.CheckImageBackground(resolvedModel, opts.background, opts.outputFormat); err != nil {
		return &usageError{err: err}
	}

	// Compute default output path if -output was not given.
	if opts.outputPath == "" {
		opts.outputPath, err = ensureDefaultOutputPath(cfg, opts.outputFormat)
		if err != nil {
			return fmt.Errorf("default output path: %w", err)
		}
	}

	// Read prompt from stdin if available.
	if opts.prompt == "" {
		if stat, sErr := os.Stdin.Stat(); sErr == nil && stat != nil && (stat.Mode()&os.ModeCharDevice) == 0 {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return fmt.Errorf("read stdin: %w", err)
			}
			opts.prompt = strings.TrimSpace(string(b))
		}
	}

	// Models driven by input media (segmentation, upscaling, lipsync, Kling
	// Avatar) fail fast on a missing file — exit 2 — instead of dropping into
	// a TUI that cannot ask for it.
	if err := validateMediaInputs(resolvedModel, opts); err != nil {
		return &usageError{err: err}
	}

	// The media-driven models need no prompt, so don't drop into the
	// prompt-asking TUI for them. MiniMax Music 2.6 is the one audio model that
	// also runs on -lyrics alone.
	needsPrompt := !curds.IsPromptlessModel(resolvedModel)
	promptMissing := needsPrompt && strings.TrimSpace(opts.prompt) == ""
	if curds.IsMusicVocalModel(resolvedModel) && strings.TrimSpace(opts.lyrics) != "" {
		promptMissing = false
	}
	needTUI := !opts.noTUI && (token == "" || opts.provider == "" || promptMissing)
	if needTUI {
		return runInteractive(start, logger, opts, cfg, token)
	}

	// Missing required input outranks a missing token: both are usage errors
	// (exit 2) and naming the flag is what gets the user unstuck.
	if promptMissing {
		return &usageError{err: errors.New("prompt is required: use -prompt, pipe to stdin, or omit -no-tui")}
	}
	if !needsPrompt && len(opts.inputImages) == 0 && opts.inputVideo == "" {
		return &usageError{err: errors.New("this model requires -input-image PATH")}
	}
	if token == "" {
		return fmt.Errorf("no %s token available; set it in %s, .env, or %s", opts.provider, cfg.Path, envVarFor(opts.provider))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if opts.timeout > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, opts.timeout)
		defer stop()
	}

	req := buildLibRequest(opts, token, resolvedModel, os.Stderr)
	logger.info("generation.dispatch",
		"model", req.Model,
		"aspect_ratio", req.AspectRatio,
		"output", opts.outputPath,
	)

	res, err := newClient().Generate(ctx, req)
	if err != nil {
		return err
	}
	if res == nil || (len(res.Images) == 0 && len(res.Videos) == 0 && len(res.Audios) == 0) {
		return errors.New("no assets returned")
	}

	paths, err := saveResult(opts, res)
	if err != nil {
		return fmt.Errorf("save: %w", err)
	}

	maybeCropCaptions(opts, len(res.Videos), paths, os.Stderr)
	maybeStripAudio(opts, len(res.Videos), paths, os.Stderr)
	maybeTrimAudio(resolvedModel, opts.duration, len(res.Audios), paths, os.Stderr)

	logger.info("curds.completed",
		"images", len(res.Images),
		"videos", len(res.Videos),
		"audios", len(res.Audios),
		"total_bytes", totalResultBytes(res),
		"duration_ms", time.Since(start).Milliseconds(),
		"paths", strings.Join(paths, ","),
	)

	if shouldShowInline(opts.inline, false) && curds.SupportsInlineImages() {
		showInline(paths, logger)
	}

	if opts.open {
		if err := openInViewer(paths); err != nil {
			logger.error("open.failed", "err", err.Error())
		} else {
			logger.info("open.launched", "viewer", viewerName(), "count", len(paths))
		}
	}
	return nil
}

// shouldShowInline encodes the -inline flag's tristate. tui=true means we're
// running in TUI mode (auto -> on); tui=false means non-TUI (auto -> off).
func shouldShowInline(setting string, tui bool) bool {
	switch strings.ToLower(strings.TrimSpace(setting)) {
	case "on", "true", "yes", "1":
		return true
	case "off", "false", "no", "0":
		return false
	}
	return tui
}

// showInline emits OSC 1337 sequences for each rendered file to stdout.
// Used in non-TUI mode; the TUI handles preview rendering itself.
func showInline(paths []string, logger *logfmtLogger) {
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			logger.error("inline.read_failed", "path", p, "err", err.Error())
			continue
		}
		seq := curds.EncodeInlineImage(data, curds.InlineImageOpts{
			Name:           filepath.Base(p),
			PreserveAspect: true,
		})
		fmt.Print(seq)
		fmt.Println()
	}
}

// runInteractive owns the full TUI flow: clear screen → optional token
// capture → bubbletea main loop with banner / prompt / spinner+logs /
// result / "generate another" loop.
func runInteractive(start time.Time, logger *logfmtLogger, opts *cliOptions, cfg *config.Config, token string) error {
	logger.info("tui.start", "reason", tuiReason(opts.prompt == "", token == "", opts.provider == ""))

	tui.ClearScreen()

	dotenv, _ := config.LoadDotEnv(".env")
	provider := fallback(opts.provider, "openai")

	if token == "" {
		tui.RenderBanner()
		t, err := tui.RunTokenCapture(tui.Defaults{
			Provider:  provider,
			NeedToken: true,
		})
		if err != nil {
			return fmt.Errorf("tui token capture: %w", err)
		}
		if t == nil || t.Cancelled {
			return errors.New("cancelled")
		}
		provider = t.Provider
		token = t.Token
		if t.Save {
			switch provider {
			case "openai":
				cfg.Tokens.OpenAI = token
			case "openrouter":
				cfg.Tokens.OpenRouter = token
			case "elevenlabs":
				cfg.Tokens.ElevenLabs = token
			case "replicate":
				cfg.Tokens.Replicate = token
			case "xai":
				cfg.Tokens.Xai = token
			}
			if err := cfg.SaveTokens(); err != nil {
				logger.error("config.save_failed", "err", err.Error())
			} else {
				logger.info("config.token_saved", "provider", provider, "path", cfg.Path)
			}
		}
		tui.ClearScreen()
	}

	opts.provider = provider
	resolvedModel := config.ResolveModel(cfg, opts.modelKey, opts.provider)
	if opts.provider == curds.ProviderElevenLabs && opts.directModel != "" {
		resolvedModel = opts.directModel
	}
	applyModelOutputDefaults(opts, cfg, resolvedModel, logger)

	defaults := tui.Defaults{
		Provider:      opts.provider,
		Token:         token,
		AspectRatio:   opts.aspectRatio,
		Quality:       opts.quality,
		NumImages:     opts.numImages,
		OutputFormat:  opts.outputFormat,
		OutputPath:    opts.outputPath,
		InlinePreview: shouldShowInline(opts.inline, true) && curds.SupportsInlineImages(),
	}

	settings := tui.SettingsValues{
		Provider:          cfg.Provider,
		OutputDirectory:   cfg.Output.Directory,
		OutputFormat:      cfg.Output.Format,
		OutputCompression: cfg.Output.Compression,
		OpenAIToken:       cfg.Tokens.OpenAI,
		ReplicateToken:    cfg.Tokens.Replicate,
		OpenRouterToken:   cfg.Tokens.OpenRouter,
		Quality:           cfg.Defaults.Quality,
		AspectRatio:       cfg.Defaults.AspectRatio,
		Background:        cfg.Defaults.Background,
		Moderation:        cfg.Defaults.Moderation,
		NumberOfImages:    cfg.Defaults.NumberOfImages,
	}

	settingsChanged := false
	saveSettings := func(s tui.SettingsValues) error {
		cfg.Provider = s.Provider
		cfg.Output.Directory = s.OutputDirectory
		cfg.Output.Format = s.OutputFormat
		cfg.Output.Compression = s.OutputCompression
		cfg.Tokens.OpenAI = s.OpenAIToken
		cfg.Tokens.Replicate = s.ReplicateToken
		cfg.Tokens.OpenRouter = s.OpenRouterToken
		cfg.Defaults.Quality = s.Quality
		cfg.Defaults.AspectRatio = s.AspectRatio
		cfg.Defaults.Background = s.Background
		cfg.Defaults.Moderation = s.Moderation
		cfg.Defaults.NumberOfImages = s.NumberOfImages

		// Mirror the same fields onto the live opts so the *next* generation
		// (without restarting curds) picks up the new defaults.
		opts.provider = s.Provider
		opts.aspectRatio = s.AspectRatio
		opts.quality = s.Quality
		opts.numImages = s.NumberOfImages
		opts.outputFormat = s.OutputFormat
		opts.outputCompression = s.OutputCompression
		opts.background = s.Background
		opts.moderation = s.Moderation

		// The generate callback resolves the selected provider token from the
		// updated config for each call, preserving the same key precedence.
		if err := cfg.SaveTokens(); err != nil {
			logger.error("config.save_failed", "err", err.Error())
			return err
		}
		settingsChanged = true
		logger.info("config.saved", "path", cfg.Path)
		return nil
	}

	gen := func(ctx context.Context, req tui.GenerateRequest, logsink io.Writer) tui.GenerateResult {
		// Apply per-iteration overrides from the form.
		opts.prompt = req.Prompt
		opts.provider = req.Provider
		if opts.provider == "" {
			opts.provider = config.PreferredProvider(cfg, opts.modelKey, dotenv, os.Getenv)
		}
		resolvedModel = config.ResolveModel(cfg, opts.modelKey, opts.provider)
		if opts.provider == curds.ProviderElevenLabs {
			if err := selectElevenLabsRoute(opts, cfg, dotenv, logger); err != nil {
				return tui.GenerateResult{Err: err}
			}
			if opts.directModel != "" {
				resolvedModel = opts.directModel
			}
		}
		callToken := ""
		if req.Provider == provider && !settingsChanged {
			callToken = req.Token
		}
		if cfgToken := config.ResolveToken(opts.provider, cfg, dotenv, os.Getenv); cfgToken != "" {
			callToken = cfgToken
		}
		if opts.tokenFlag != "" {
			callToken = opts.tokenFlag
		}
		opts.aspectRatio = req.AspectRatio
		opts.quality = req.Quality
		opts.numImages = req.NumImages
		opts.outputFormat = req.OutputFormat
		if curds.IsAudioModel(resolvedModel) && !flagWasSet("output-format") {
			// The TUI's format picker only offers image/video containers; an
			// audio model keeps its own (mp3, or wav for a .wav -output).
			opts.outputFormat = audioOutputFormat(opts.outputPath)
		}

		applyModelOutputDefaults(opts, cfg, resolvedModel, logger)

		// Refresh output path each iteration so the timestamp is current.
		var err error
		opts.outputPath, err = ensureDefaultOutputPath(cfg, opts.outputFormat)
		if err != nil {
			return tui.GenerateResult{Err: err}
		}

		// Apply timeout from CLI flags.
		callCtx := ctx
		if opts.timeout > 0 {
			var stop context.CancelFunc
			callCtx, stop = context.WithTimeout(ctx, opts.timeout)
			defer stop()
		}

		// Logs go through both the on-screen panel and the CLI logger so the
		// terminal still shows curds.completed when the TUI exits.
		libReq := buildLibRequest(opts, callToken, resolvedModel, logsink)

		res, err := newClient().Generate(callCtx, libReq)
		if err != nil {
			return tui.GenerateResult{Err: err}
		}
		if res == nil || (len(res.Images) == 0 && len(res.Videos) == 0 && len(res.Audios) == 0) {
			return tui.GenerateResult{Err: errors.New("no assets returned")}
		}
		paths, err := saveResult(opts, res)
		if err != nil {
			return tui.GenerateResult{Err: err}
		}
		maybeCropCaptions(opts, len(res.Videos), paths, logsink)
		maybeStripAudio(opts, len(res.Videos), paths, logsink)
		maybeTrimAudio(resolvedModel, opts.duration, len(res.Audios), paths, logsink)
		fmt.Fprint(logsink, curds.FormatLogLine(
			"info", "curds.completed",
			[]any{
				"images", len(res.Images),
				"videos", len(res.Videos),
				"audios", len(res.Audios),
				"total_bytes", totalResultBytes(res),
				"duration_ms", time.Since(start).Milliseconds(),
				"paths", strings.Join(paths, ","),
			},
			false, // log panel doesn't ANSI-render the inline color
		))
		if opts.open {
			if oerr := openInViewer(paths); oerr != nil {
				fmt.Fprint(logsink, curds.FormatLogLine("error", "open.failed",
					[]any{"err", oerr.Error()}, false))
			} else {
				fmt.Fprint(logsink, curds.FormatLogLine("info", "open.launched",
					[]any{"viewer", viewerName(), "count", len(paths)}, false))
			}
		}
		return tui.GenerateResult{Paths: paths}
	}

	if err := tui.RunInteractive(defaults, gen, settings, saveSettings); err != nil {
		return fmt.Errorf("tui: %w", err)
	}
	return nil
}

func buildLibRequest(opts *cliOptions, token, model string, logger io.Writer) *curds.Request {
	audio := !opts.noAudio
	return &curds.Request{
		Provider:          opts.provider,
		Token:             token,
		Model:             model,
		Prompt:            opts.prompt,
		AspectRatio:       opts.aspectRatio,
		Size:              opts.size,
		Quality:           opts.quality,
		NumImages:         opts.numImages,
		OutputFormat:      opts.outputFormat,
		OutputCompression: opts.outputCompression,
		Background:        opts.background,
		Moderation:        opts.moderation,
		Audio:             opts.audio,
		InputVideo:        opts.inputVideo,
		Duration:          opts.duration,
		Instrumental:      instrumentalFlag(opts),
		Lyrics:            opts.lyrics,
		Voice:             opts.voice,
		Emotion:           opts.emotion,
		Speed:             opts.speed,
		Pitch:             opts.pitch,
		Instructions:      opts.instructions,
		Stability:         floatFlag(opts.stability, "stability"),
		Style:             floatFlag(opts.style, "style"),
		SimilarityBoost:   floatFlag(opts.similarity, "similarity"),
		SpeakerBoost:      speakerBoostFlag(opts),
		SyncMode:          opts.syncMode,
		SyncTemperature:   opts.syncTemperature,
		ActiveSpeaker:     opts.activeSpeaker,
		NoFallback:        opts.noFallback,
		User:              opts.user,
		ReplicateBYOKey:   opts.replicateBYOKey,
		InputImages:       []string(opts.inputImages),
		Mask:              opts.mask,
		LastFrameImage:    opts.lastFrameImage,
		ReferenceImages:   []string(opts.referenceImages),
		ReferenceVideos:   []string(opts.referenceVideos),
		ReferenceAudios:   []string(opts.referenceAudios),
		VideoDuration:     opts.videoDuration,
		ImageResolution:   opts.imageResolution,
		VideoResolution:   opts.videoResolution,
		GenerateAudio:     &audio,
		Seed:              opts.seed,
		Scale:             opts.scale,
		FaceEnhance:       opts.faceEnhance,
		PollInterval:      opts.pollInterval,
		Logger:            logger,
		Verbose:           opts.verbose,
	}
}

func totalBytes(images []curds.Image) int {
	t := 0
	for _, img := range images {
		t += len(img.Bytes)
	}
	return t
}

func totalVideoBytes(videos []curds.Video) int {
	t := 0
	for _, video := range videos {
		t += len(video.Bytes)
	}
	return t
}

func totalAudioBytes(audios []curds.Audio) int {
	t := 0
	for _, a := range audios {
		t += len(a.Bytes)
	}
	return t
}

func totalResultBytes(res *curds.Result) int {
	if res == nil {
		return 0
	}
	return totalBytes(res.Images) + totalVideoBytes(res.Videos) + totalAudioBytes(res.Audios)
}

// openInViewer launches the generated assets in the OS viewer.
// macOS uses `open -a Preview`, Linux uses `xdg-open`, Windows uses `start`.
// On unsupported platforms it returns an error rather than silently no-oping.
func openInViewer(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		args := append([]string{"-a", "Preview"}, paths...)
		return exec.Command("open", args...).Run()
	case "linux":
		// xdg-open opens one file at a time; fan out.
		for _, p := range paths {
			if err := exec.Command("xdg-open", p).Start(); err != nil {
				return err
			}
		}
		return nil
	case "windows":
		for _, p := range paths {
			if err := exec.Command("cmd", "/C", "start", "", p).Start(); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
}

func viewerName() string {
	switch runtime.GOOS {
	case "darwin":
		return "Preview"
	case "linux":
		return "xdg-open"
	case "windows":
		return "shell start"
	}
	return runtime.GOOS
}

func parseFlags() (*cliOptions, error) {
	opts := &cliOptions{}

	// ContinueOnError + a discarded writer hands us the error instead of the
	// stdlib printing a terse one-liner, dumping the whole help, and exiting.
	// We render both the message and the help ourselves.
	flag.CommandLine.Init("curds", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)

	flag.StringVar(&opts.provider, "provider", "", "Provider: openai, openrouter, replicate, xai, elevenlabs (default: from config or auto-detect; -model tts-elevenlabs / music pick elevenlabs when its token resolves)")
	flag.StringVar(&opts.tokenFlag, "token", "", "Provider API token (overrides config/.env/env)")
	flag.StringVar(&opts.modelKey, "model", "", "Model key from config (default: config.default_model, or config.default_video_model for mp4 output)")
	flag.StringVar(&opts.prompt, "prompt", "", "Prompt text (reads stdin if omitted; otherwise launches TUI)")
	flag.StringVar(&opts.outputPath, "output", "", "Output file path (default: <output.directory>/<ms>.<format>)")

	flag.StringVar(&opts.aspectRatio, "aspect-ratio", "", "Aspect ratio override (default: config.defaults.aspect_ratio)")
	flag.StringVar(&opts.size, "size", "", "Explicit image dimensions WxH (overrides -aspect-ratio; OpenAI rounds to its supported grid)")
	flag.StringVar(&opts.outputFormat, "output-format", "", "Output format: webp, png, jpeg, mp4, mp3, wav")
	flag.StringVar(&opts.quality, "quality", "", "Quality: low, medium, high, xhigh, max, auto")
	flag.IntVar(&opts.numImages, "number-of-images", 0, "Number of images (1-10)")
	flag.IntVar(&opts.outputCompression, "output-compression", -1, "Output compression 0-100 (openai webp/jpeg)")
	flag.StringVar(&opts.background, "background", "", "Background: auto, opaque, transparent (GPT Image 2.5/2.6 or MAI-Image-2.7/Flash with PNG/WebP)")
	flag.StringVar(&opts.moderation, "moderation", "", "Moderation: auto, low")
	flag.StringVar(&opts.user, "user", "", "End-user identifier (openai only)")
	flag.StringVar(&opts.replicateBYOKey, "replicate-openai-api-key", "", "BYO OpenAI key for Replicate (replicate provider only)")

	flag.Var(&opts.inputImages, "input-image", fmt.Sprintf("Input image(s); repeat or comma-separate, up to %d for image models (Seedance 2.5 takes one first frame plus up to 30 references)", curds.MaxInputImages))
	flag.StringVar(&opts.mask, "mask", "", "Mask image file (openai edits only)")
	flag.StringVar(&opts.lastFrameImage, "last-frame-image", "", "Seedance last-frame image (requires one -input-image first frame)")
	flag.Var(&opts.referenceImages, "reference-image", "Reference image(s); repeat or comma-separate (Seedance 2.5 up to 30, Seedance 2.0 up to 9, MiniMax H3 up to 9; xai grok-imagine-video)")
	flag.Var(&opts.referenceVideos, "reference-video", "Seedance reference video(s); repeat or comma-separate (2.5 up to 10, 2.0 up to 3)")
	flag.Var(&opts.referenceAudios, "reference-audio", "Seedance reference audio(s); repeat or comma-separate (2.5 up to 10, 2.0 up to 3)")
	flag.IntVar(&opts.videoDuration, "video-duration", 0, "Video duration in seconds: Grok/xai 1-15; Seedance 2.5 -1 or 4-30; Seedance 2.0 -1 or 4-15 (default: 5)")
	flag.StringVar(&opts.imageResolution, "image-resolution", "", "Image resolution: flux-2-pro 0.5mp/1mp/2mp/4mp; flux-3 768sq/1k/1.5k/2k/4k; flux-3.1 1k/1.5k/2k/2.5k/3.5k/4k; nano-banana-2/2.1 1k/2k/4k; nano-banana-3 1k/2k/4k/8k")
	flag.StringVar(&opts.videoResolution, "video-resolution", "", "Video resolution: Kling 720p/1080p/4k (default: 1080p); MiniMax H3 768p/2k (default: 768p); Grok/xai 480p/720p; Seedance 2.5 480p/720p, Seedance 2.0 also 1080p (default: 720p)")
	flag.BoolVar(&opts.noAudio, "no-audio", false, "Disable Seedance synchronized audio generation")
	flag.BoolVar(&opts.stripAudio, "strip-audio", true, "Strip the audio track from generated videos via ffmpeg if installed (default: true)")
	flag.IntVar(&opts.seed, "seed", 0, "Random seed for supported Replicate models (0 = random)")
	flag.StringVar(&opts.audio, "audio", "", "Audio track for kling-avatar / lipsync: mp3, wav, m4a, aac (kling-avatar), wav (lipsync)")
	flag.StringVar(&opts.inputVideo, "input-video", "", "Source video for -model lipsync (mp4)")
	flag.StringVar(&opts.syncMode, "sync-mode", "", "lipsync sync_mode: loop, bounce, cut_off, silence, remap (default: loop)")
	flag.Float64Var(&opts.syncTemperature, "sync-temperature", -1, "lipsync temperature 0-1 (default: 0.5, the model's own default)")
	flag.BoolVar(&opts.activeSpeaker, "active-speaker", false, "lipsync: animate the active speaker in the source video")
	flag.BoolVar(&opts.cropCaptions, "crop-captions", false, "Crop generated videos to the top 74% of the frame, removing captions some avatar/lip-sync models burn in (ffmpeg, re-encodes video)")
	flag.BoolVar(&opts.noFallback, "no-fallback", false, "Disable the automatic Seedance→Kling 3.0 retry when Seedance rejects a face as sensitive")
	flag.BoolVar(&opts.instrumental, "instrumental", true, "Music models: render an instrumental track (default: true for -model music, false for -model music-vocal; -lyrics implies vocals)")
	flag.StringVar(&opts.lyrics, "lyrics", "", "Song lyrics for -model music-vocal: TEXT, or @file.txt (newlines and [Verse]/[Chorus] tags welcome)")
	flag.Float64Var(&opts.duration, "duration", 0, "Audio length in seconds: -model music 5-300 on Replicate, 3-600 on the direct ElevenLabs route; -model sfx 1-190 (default 10); -model music-vocal trims the render locally")
	flag.StringVar(&opts.voice, "voice", "", "TTS voice: -model tts a Gemini voice from the enum (default Kore); -model tts-minimax any system or cloned voice id (default English_Wiselady); -model tts-elevenlabs any voice id or account voice name on the direct ElevenLabs route (default George), else a name from the Replicate enum (default Rachel); -model tts-openai a name from its enum (default sage)")
	flag.StringVar(&opts.emotion, "emotion", "", "TTS delivery emotion for -model tts-minimax: auto, happy, sad, angry, fearful, disgusted, surprised, calm, fluent, neutral (default: auto)")
	flag.Float64Var(&opts.speed, "speed", 0, "TTS speaking rate (0 = model default): -model tts-minimax 0.5-2; -model tts-elevenlabs 0.7-1.2; -model tts-openai 0.25-4. -model tts (Gemini) has no speed knob")
	flag.IntVar(&opts.pitch, "pitch", 0, "TTS pitch shift in semitones for -model tts-minimax: -12..12 (default: 0)")
	flag.StringVar(&opts.instructions, "instructions", "", "TTS delivery steering for -model tts (Gemini style prompt: tone, pace, accent) and -model tts-openai (gpt-4o-mini-tts), e.g. \"crisp British RP, dry\"")
	flag.Float64Var(&opts.stability, "stability", -1, "TTS voice stability for -model tts-elevenlabs: 0-1 (default: 0.5)")
	flag.Float64Var(&opts.style, "style", -1, "TTS style exaggeration for -model tts-elevenlabs: 0-1 (default: 0; direct route: eleven_multilingual_v2 only)")
	flag.Float64Var(&opts.similarity, "similarity", 0, "TTS similarity_boost for -model tts-elevenlabs on the direct ElevenLabs route: 0-1 (default: the voice's setting)")
	flag.BoolVar(&opts.speakerBoost, "speaker-boost", false, "TTS use_speaker_boost for -model tts-elevenlabs on the direct ElevenLabs route (eleven_multilingual_v2); -speaker-boost=false turns it off")
	flag.StringVar(&opts.ttsModel, "tts-model", "", "ElevenLabs model_id for -model tts-elevenlabs on the direct ElevenLabs route (default: "+curds.DefaultElevenLabsTTSModel+"; also eleven_v3, eleven_multilingual_v2, eleven_flash_v2_5)")
	flag.Float64Var(&opts.scale, "scale", 0, "Upscale factor: -model upscale 1-8 (default: 4); -model upscale-esrgan 1-10 (default: 4); -model upscale-pro 2, 4, or 6")

	flag.BoolVar(&opts.faceEnhance, "face-enhance", false, "Run GFPGAN face enhancement: -model upscale-esrgan or -model upscale-pro only")

	flag.DurationVar(&opts.pollInterval, "poll-interval", 2*time.Second, "Polling interval for replicate")
	flag.DurationVar(&opts.timeout, "timeout", 10*time.Minute, "Overall timeout (0 disables)")
	flag.BoolVar(&opts.verbose, "verbose", false, "Verbose debug logs to stderr")
	flag.BoolVar(&opts.noTUI, "no-tui", false, "Never enter interactive TUI; fail with an error instead")
	flag.BoolVar(&opts.open, "open", false, "Open generated assets in the OS default viewer (macOS: Preview)")
	flag.StringVar(&opts.inline, "inline", "auto", "Show generated images inline in the terminal: auto|on|off (auto = on in TUI, off otherwise)")
	flag.BoolVar(&opts.showVersion, "version", false, "Print the curds version and exit")

	setupUsage()
	if err := flag.CommandLine.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, &usageError{err: explainFlagError(err)}
	}

	opts.provider = strings.ToLower(strings.TrimSpace(opts.provider))
	// Zero means "use the default" inside Request, but an explicit CLI count
	// must be in range before applyConfigDefaults replaces that sentinel.
	if flagWasSet("number-of-images") && (opts.numImages < 1 || opts.numImages > 10) {
		return nil, &usageError{err: fmt.Errorf("-number-of-images must be 1-10, got %d", opts.numImages)}
	}
	if opts.outputCompression > 100 {
		return nil, &usageError{err: fmt.Errorf("output-compression must be 0-100, got %d", opts.outputCompression)}
	}
	if opts.syncTemperature < -1 || opts.syncTemperature > 1 {
		return nil, &usageError{err: fmt.Errorf("sync-temperature must be 0-1, got %v", opts.syncTemperature)}
	}
	if opts.duration < 0 {
		return nil, &usageError{err: fmt.Errorf("-duration must be positive, got %g", opts.duration)}
	}
	if opts.speed < 0 {
		return nil, &usageError{err: fmt.Errorf("-speed must be positive, got %g", opts.speed)}
	}
	if opts.stability < -1 || opts.stability > 1 {
		return nil, &usageError{err: fmt.Errorf("-stability must be 0-1, got %v", opts.stability)}
	}
	if opts.style < -1 || opts.style > 1 {
		return nil, &usageError{err: fmt.Errorf("-style must be 0-1, got %v", opts.style)}
	}
	if opts.similarity < 0 || opts.similarity > 1 {
		return nil, &usageError{err: fmt.Errorf("-similarity must be 0-1, got %v", opts.similarity)}
	}
	opts.similaritySet = flagWasSet("similarity")
	opts.speakerBoostSet = flagWasSet("speaker-boost")
	return opts, nil
}

// usageError marks a command-line usage problem so main() can exit 2, which is
// what the EXIT CODES section of the help promises.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// undefinedFlagPrefix is the stdlib flag package's wording for an unknown flag.
// Matching on it is the only way to recover the name the user actually typed —
// the package does not expose it. If a future Go release reworks the string we
// fall through to returning the error unchanged, which is still correct.
const undefinedFlagPrefix = "flag provided but not defined: -"

// explainFlagError turns a stdlib flag error into one actionable line. For an
// unknown flag it names the real flags that look closest, because the failure
// we keep hitting is a plausible-looking short form (-o, -n, -v) that curds
// deliberately does not define: one canonical long name per flag.
func explainFlagError(err error) error {
	msg := err.Error()
	if !strings.HasPrefix(msg, undefinedFlagPrefix) {
		return err
	}
	typed := strings.TrimPrefix(msg, undefinedFlagPrefix)
	if near := suggestFlags(typed, definedFlagNames()); len(near) > 0 {
		return fmt.Errorf("unknown flag -%s; did you mean %s? (curds -help lists every flag)",
			typed, joinOr(near))
	}
	return fmt.Errorf("unknown flag -%s; curds -help lists every flag", typed)
}

// definedFlagNames returns every registered flag name.
func definedFlagNames() []string {
	var names []string
	flag.VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })
	return names
}

// maxSuggestions caps the candidate list so the message stays one line.
const maxSuggestions = 3

// suggestFlags ranks defined flag names by how plausibly they are what `typed`
// meant. A name qualifies if `typed` is a prefix of it (covers -o, -n, -out) or
// if it is within a small edit distance (covers typos like -promt). Ranking is
// edit distance, then length, then alphabetical, so the ordering is stable.
func suggestFlags(typed string, defined []string) []string {
	typed = strings.ToLower(typed)
	if typed == "" {
		return nil
	}
	// Scale the typo tolerance to the input: one edit on a short flag turns it
	// into a different real flag, so only allow that on longer names.
	tolerance := 1
	if len(typed) >= 5 {
		tolerance = 2
	}

	type cand struct {
		name string
		dist int
	}
	var cands []cand
	for _, name := range defined {
		lower := strings.ToLower(name)
		d := levenshtein(typed, lower)
		// A shared prefix catches near-misses that edit distance does not:
		// "version" and "verbose" are 4 edits apart but share "ver".
		if strings.HasPrefix(lower, typed) || d <= tolerance || commonPrefixLen(lower, typed) >= minSharedPrefix {
			cands = append(cands, cand{name: name, dist: d})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		if len(cands[i].name) != len(cands[j].name) {
			return len(cands[i].name) < len(cands[j].name)
		}
		return cands[i].name < cands[j].name
	})
	if len(cands) > maxSuggestions {
		cands = cands[:maxSuggestions]
	}
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, "-"+c.name)
	}
	return out
}

// minSharedPrefix is how many leading characters two names must share before
// one is offered as a suggestion for the other.
const minSharedPrefix = 3

// commonPrefixLen returns the number of leading runes a and b share.
func commonPrefixLen(a, b string) int {
	ar, br := []rune(a), []rune(b)
	n := 0
	for n < len(ar) && n < len(br) && ar[n] == br[n] {
		n++
	}
	return n
}

// joinOr renders a candidate list as prose: "-a", "-a or -b", "-a, -b or -c".
func joinOr(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

// levenshtein returns the edit distance between a and b.
func levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	curr := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		curr[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}
	return prev[len(br)]
}

func setupUsage() {
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprint(out, helpText())
	}
}

// helpText returns the full help. Structured for both LLMs (predictable
// section headers, types and allowed values inline, complete examples) and
// humans (man-page conventions, no Markdown noise on stdout).
func helpText() string {
	return `NAME
  curds — generate images, videos, music, sound effects, and speech from text prompts

SYNOPSIS
  curds [flags]
  curds -prompt PROMPT [flags]
  echo PROMPT | curds [flags]
  curds run [flags] OWNER/MODEL[:VERSION] [key=value ...]   (raw passthrough)
  curds voices [-search TEXT] [-accent A] [-gender G]        (find ElevenLabs voices)

DESCRIPTION
  Generates images using nano-banana-3 (default; GPT Image 2.6, 2.5, 2,
  FLUX.2 [pro], FLUX 3/3.1, MAI-Image-2.7/Flash, and Nano Banana 2/2.1 are
  also available), videos with Seedance 2.5 on Replicate
  (default for mp4; Seedance 2.0 for 1080p, Kling 3.0, MiniMax H3, Grok
  Imagine Video also selectable), music and sound effects with ElevenLabs
  Music (-model music), MiniMax Music 2.6 (-model music-vocal) and Stable
  Audio 2.5 (-model sfx), text to speech with Gemini 3.8/3.1 Flash TTS (-model
  tts), MiniMax Speech 2.8 HD (-model tts-minimax), ElevenLabs v3 (-model
  tts-elevenlabs) and OpenAI gpt-4o-mini-tts (-model tts-openai),
  talking heads and lip-sync with Kling Avatar 2.0 (-model kling-avatar) and
  Sync Labs lipsync-2-pro (-model lipsync), removes backgrounds
  with bria/remove-background (-model remove-bg), or upscales images with
  prunaai/p-image-upscale (-model upscale; Real-ESRGAN via -model
  upscale-esrgan, Topaz via -model upscale-pro) on Replicate. Saves to
  ~/Desktop/curds/<unix_milli>.<format> unless -output is given. Auto-creates
  ~/.config/curds/config.toml on first run. Drops into an interactive TUI
  when prompt or token is missing (suppress with -no-tui). The separate
  "curds run" subcommand drives any Replicate model with raw inputs; see
  RUN SUBCOMMAND below or "curds run -h". With an ElevenLabs key,
  -model tts-elevenlabs and -model music call the ElevenLabs API directly
  instead of Replicate (see ELEVENLABS DIRECT); "curds voices" finds voices.

PROVIDERS
  openai     OpenAI Image API direct   [recommended for OpenAI models]
             Endpoints: POST /v1/images/generations
                        POST /v1/images/edits   (when -input-image or -mask is set)
                        POST /v1/audio/speech   (for -model tts-openai / tts-1-hd)
             Default model: gpt-image-2.6 (id gpt-image-2.6-flare)
             Also available: -model gpt-image-2.6-sunburst (alias sunburst),
                             -model gpt-image-2.5, -model gpt-image-2.5-sunburst,
                             -model gpt-image-2,
                             -model tts-openai (gpt-4o-mini-tts),
                             -model tts-1-hd
             Why prefer this: lower latency, lower cost, full parameter
             surface (any valid -size, -output-compression, -user, etc.),
             and immediate b64_json responses (no polling).

  openrouter OpenRouter image, video, and speech APIs
             Endpoints: POST /api/v1/images (including reference edits)
                        POST /api/v1/videos + job polling/content
                        POST /api/v1/audio/speech
             Default image: google/gemini-nano-banana-3
             OpenRouter-only images: flux-3.1, mai-image-2.7, mai-image-2.7-flash.
             Gemini 3.8: -model tts-gemini-3.8 / tts-gemini-3.8-lite
             Mapped models: GPT Image 2.6/2.5/2, FLUX.2/3, Nano Banana 2/2.1,
                            Seedance 2.5/2, Kling 3.0, MiniMax H3, Grok video,
                            Gemini TTS, MiniMax speech, ElevenLabs v4/v3.
             Key: OPENROUTER_API_KEY or [tokens] openrouter.
             Native keys win, then Replicate, then OpenRouter; force this
             route with -provider openrouter. No masked edits, music, sfx,
             avatars, background removal, or upscaling on this route.
             ElevenLabs uses preset voice names (default george); v4 is
             the default. Account voices need direct ElevenLabs.

  replicate  Replicate hosted
             Endpoint:  POST /v1/models/<owner>/<name>/predictions
            Default image model: google/nano-banana-3
            Default video model: bytedance/seedance-2.5
            Also available: -model gpt-image-2.6, sunburst, gpt-image-2.5,
                            gpt-image-2.5-sunburst, gpt-image-2, flux-2-pro, flux-3,
                            nano-banana-2, nano-banana-2.1, nano-banana-3,
                            seedance-2 (1080p), kling-v3, kling-avatar,
                            minimax-h3, lipsync,
                            music, music-vocal (alias minimax-music), sfx,
                            tts, tts-minimax, tts-elevenlabs,
                            grok-imagine-video-1.5, upscale, upscale-esrgan,
                            upscale-pro
            Raw passthrough: -model owner/name via the "curds run" subcommand
                             runs any Replicate model with caller-supplied
                             inputs (see RUN SUBCOMMAND).
             Use when: you don't have direct OpenAI access yet, or you
             want to run a non-OpenAI image or video model hosted on Replicate.
             Tradeoffs: extra hop adds latency, the gpt-image-2 wrapper
             restricts -aspect-ratio to 1:1, 3:2, 2:3 only, and there's
             no -size / -output-compression passthrough.

  xai        xAI native video API
             Endpoints: POST /v1/videos/generations
                        GET  /v1/videos/{request_id}   (async polling)
             Default model: grok-imagine-video
             Why prefer this: ~half the Replicate cost at 720p, plus
             text-to-video (image optional), reference images, 480p/720p, and
             durations up to 15s. Video-only — no image generation.
             Used for default mp4 when neither Replicate nor OpenRouter is set.

  elevenlabs ElevenLabs API direct
             Endpoints: POST /v1/text-to-speech/{voice_id}  (-model tts-elevenlabs)
                        POST /v1/music                      (-model music)
                        GET  /v2/voices, GET /v1/shared-voices (curds voices)
             Default models: eleven_v4 (TTS; -tts-model to change),
                             music_v2_5 (music)
             Used automatically for -model tts-elevenlabs and -model music
             whenever an elevenlabs token resolves; otherwise speech prefers
             OpenRouter v4, then Replicate v3. Music falls back to Replicate.
             -provider replicate explicitly selects v3 for speech.
             See ELEVENLABS DIRECT.

  Automatic routing (leave config.provider empty):
    1. Native OpenAI / ElevenLabs / xAI key for the requested model.
    2. Replicate key when that model has a Replicate mapping.
    3. OpenRouter key when that model has an OpenRouter mapping.
  Gemini tts prefers OpenRouter 3.8 over Replicate 3.1. Explicit version
  keys tts-gemini-3.1 / tts-gemini-3.8 never change generations.
  Exception for tts-elevenlabs: ElevenLabs v4 -> OpenRouter v4 -> Replicate v3.
  V3 is a fallback only when no v4 key is available, or explicitly selected.
  -provider or config.provider pins the provider; the CLI flag wins.
  When -provider is set and -model is omitted, its configured model is kept
  if supported; otherwise that provider's default model is used.
  Incompatible explicit provider/model pairs are rejected locally.
  Missing keys never cause a different explicitly requested model to be used.
  Without -model, the configured model is kept when supported, otherwise the
  selected provider's default is used. The default video remains Seedance
  with Replicate or OpenRouter; xAI is used if neither key is available.

CAPABILITIES BY CONFIGURED KEYS
  Recommended baseline: OPENROUTER_API_KEY + REPLICATE_API_TOKEN.
  Add ELEVENLABS_API_KEY for account/custom voices, voice discovery, and
  direct speech/music. V4 speech already works with OpenRouter + Replicate.
  Leave config.provider empty for the choices below.

  OR = OpenRouter, Rep = Replicate, EL = ElevenLabs, - = unavailable.
  Each cell is the selected route with only that column's keys configured.

  Method                       OR only   Rep only  OR + Rep  OR + Rep + EL
  ---------------------------  --------  --------  --------  -------------
  GPT Image 2.6 / 2.5          OR        Rep       Rep       Rep
  GPT 2 / FLUX 2/3 / Nano 2.1  OR        Rep       Rep       Rep
  FLUX 3.1 / MAI 2.7 / Flash   OR        -         OR        OR
  Reference-image edits        OR        Rep       Rep       Rep
  Seedance/Kling/H3/Grok 1.5   OR        Rep       Rep       Rep
  Native Grok video model      OR        -         OR        OR
  Gemini speech (tts)          OR 3.8    Rep 3.1   OR 3.8    OR 3.8
  MiniMax speech               OR        Rep       Rep       Rep
  ElevenLabs speech            OR v4     Rep v3    OR v4     EL v4
  Music                        -         Rep       Rep       EL
  Songs / sound effects        -         Rep       Rep       Rep
  Avatars / lip-sync           -         Rep       Rep       Rep
  Remove background / upscale  -         Rep       Rep       Rep
  ElevenLabs account voices    -         -         -         EL
  Raw inputs (curds run)       -         Rep       Rep       Rep

  OpenAI speech and masked edits need OPENAI_API_KEY in addition.
  XAI_API_KEY optionally enables direct native Grok video.
  Provider-specific model, resolution, reference and voice limits apply.

MODELS
  nano-banana-2.1          Google image and editing model; 14 references, 1k/2k/4k, PNG or JPEG.
                           Replicate id google/nano-banana-2.1, OpenRouter id
                           google/gemini-nano-banana-2.1. nano-banana-2 stays
                           available explicitly.
  nano-banana-3            default image model. Google Nano Banana 3: 14 references, 1k/2k/4k/8k,
                           PNG or JPEG; -background transparent on Replicate.
                           No 1:4, 1:8, 4:1 or 8:1. Replicate id
                           google/nano-banana-3, OpenRouter id
                           google/gemini-nano-banana-3.
  gpt-image-2.6            GPT Image 2.6 Flare (id gpt-image-2.6-flare).
                           Use for fast iteration. Default for -provider openai.
  gpt-image-2.6-sunburst   GPT Image 2.6 Sunburst for detailed visual work.
                           Select with either the full key or -model sunburst.
  gpt-image-latest         The newest GPT Image Flare (now gpt-image-2.6-flare).
                           Moves to each new version; sunburst does the same
                           for Sunburst.
  gpt-image-2.5            GPT Image 2.5 Flare.
  gpt-image-2.5-sunburst   GPT Image 2.5 Sunburst.
  flux-3                  FLUX.3 image generation/editing; 10 references,
                           768sq/1k/1.5k/2k/4k. Separate from flux-2-pro.
  flux-3.1                 Higher quality and lower cost than FLUX 3. OpenRouter
                           only. Up to 10 references and one image per request.
                           Low quality selects fast mode. High, xhigh and max
                           select high quality. Auto uses the model default (high).
  mai-image-2.7            Near GPT Image 2.6 Flare quality at much lower cost.
  mai-image-2.7-flash      Fast, low-cost MAI tier. Both MAI models use OpenRouter,
                           accept up to 5 references and produce one image. Use
                           -aspect-ratio and -background. Quality must be auto.
                           Explicit size, image resolution and seed are unsupported.
  tts-gemini-3.8           Gemini 3.8 Flash TTS via OpenRouter.
  tts-gemini-3.8-lite      faster Gemini 3.8 TTS via OpenRouter.
  tts-gemini-3.1           explicit legacy Gemini 3.1 via Replicate/OpenRouter.
  gpt-image-2              previous generation; OpenAI id gpt-image-2,
                           Replicate id openai/gpt-image-2.

TOKEN RESOLUTION (first non-empty wins)
  1. -token flag
  2. ~/.config/curds/config.toml [tokens] section
  3. .env file in cwd
  4. environment: OPENAI_API_KEY (openai), REPLICATE_API_TOKEN (replicate),
     XAI_API_KEY (xai), ELEVENLABS_API_KEY (elevenlabs),
     OPENROUTER_API_KEY (openrouter)

EXIT CODES
  0  success
  1  upstream error, generation failed, or user cancelled
  2  invalid flag combination or missing required input

FLAGS

  Core
    -prompt   STRING            prompt text. If omitted, reads stdin when
                                piped, otherwise opens the TUI.
    -output   PATH              output file path
                                default: ~/Desktop/curds/<unix_milli>.<format>
                                extension drives -output-format unless set
    -version                    print the curds version and exit
    -no-tui                     never enter interactive TUI; fail instead
    -open                       open generated assets in OS viewer
                                (macOS: Preview, linux: xdg-open, win: start)
    -inline   {auto|on|off}     show images inline in the terminal
                                (auto = on in TUI mode if supported, off
                                otherwise; supported terminals: iTerm2,
                                WezTerm, VS Code, Konsole, Tabby, Ghostty)
    -verbose                    include debug-level logs on stderr
    -timeout  DURATION          overall timeout (default 10m, 0 disables)

  Provider & auth
    -provider {openai|openrouter|replicate|xai|elevenlabs}
                                      backend (default: auto-detect)
    -token    STRING                  API token (overrides config/.env/env)
    -model    KEY                     model key from config
                                      (default: config.default_model, or
                                      config.default_video_model for mp4)
    -user     STRING                  end-user identifier (openai only)
    -replicate-openai-api-key STRING  BYO OpenAI key passed through
                                      Replicate (replicate only)

  Image parameters
    -aspect-ratio       RATIO              see ASPECT RATIOS (default: 1:1)
    -size               WxH                explicit pixel size (openai)
                                           rounded to gpt-image-2/2.5
                                           constraints (multiples of 16)
    -quality            {low|medium|high|xhigh|max|auto}  default: auto
    -number-of-images   N                  1-10 (default: 1)
    -image-resolution   VALUE              flux-3: 768sq, 1k, 1.5k, 2k, 4k;
                                           flux-3.1: 1k, 1.5k, 2k, 2.5k, 3.5k, 4k;
                                           flux-2-pro: 0.5mp, 1mp, 2mp, 4mp,
                                           match_input_image (default: 1mp);
                                           nano-banana-2/2.1: 1k, 2k, 4k;
                                           nano-banana-3 adds 8k
                                           (default: 1k). MAI rejects this flag.
    -output-format      {webp|png|jpeg|mp4|mp3|wav}
                                           default: webp, mp4 for video,
                                           mp3 for audio (wav when -output
                                           ends in .wav). An mp3/wav output
                                           needs an audio model.
    -output-compression 0-100              openai webp/jpeg (default: 90)
    -background         {auto|opaque|transparent} default: auto
                                           transparent requires PNG/WebP output and
                                           GPT Image 2.5/2.6 or MAI-Image-2.7/Flash.
    -moderation         {auto|low}         default: auto

  Reference images / edits
    -input-image PATH           reference image(s); repeat or comma-separate,
                                up to 16 total. Accepts file paths,
                                http(s) URLs, or data: URLs.
                                OpenAI switches to /v1/images/edits.
    -mask        PATH           mask file (openai edits only,
                                PNG with alpha channel)

  Segmentation / background removal
    -model remove-bg            run bria/remove-background on Replicate.
                                Requires exactly one -input-image (file path,
                                http(s) URL, or data URL). No -prompt.
                                Output is a transparent PNG matching the
                                input dimensions. Output format is forced
                                to png and -aspect-ratio / -size are
                                ignored.

  Upscaling / super-resolution
    -model upscale              run prunaai/p-image-upscale on Replicate.
                                Requires exactly one -input-image (file path,
                                http(s) URL, or data URL). No -prompt.
                                Output is a PNG by default (-output-format
                                png/jpeg/webp selectable); -aspect-ratio /
                                -size are ignored. No face enhancement.
    -scale N                    upscale factor, 1-8 (default: 4)
    -model upscale-esrgan       run nightmareai/real-esrgan instead — the
                                2021-era upscaler, and the one with GFPGAN
                                face enhancement. -scale accepts 1-10
                                (default: 4); -face-enhance allowed.
    -face-enhance               run GFPGAN face enhancement. -model
                                upscale-esrgan and -model upscale-pro only;
                                a usage error (exit 2) elsewhere.
    -model upscale-pro          run topazlabs/image-upscale instead — a
                                modern alternative to Real-ESRGAN. -scale
                                accepts 2, 4, or 6 (omit for enhance-only);
                                -face-enhance requires a -scale.

  Video (xai / Replicate / OpenRouter)
    -poll-interval DURATION     status poll cadence (default: 2s)
    -video-duration N           Seedance 2.5: -1 or 4-30 seconds;
                                Seedance 2.0: -1 or 4-15; Kling: 3-15;
                                MiniMax H3: 4-15; xai/Grok: 1-15
                                (default: 5)
    -video-resolution VALUE      Kling: 720p, 1080p, 4k (default: 1080p);
                                Kling Avatar: 720p (std) or 1080p (pro),
                                default 1080p;
                                MiniMax H3: 768p, 2k (default: 768p);
                                Grok/xai: 480p, 720p;
                                Seedance 2.5: 480p, 720p (default: 720p),
                                Seedance 2.0 also 1080p;
                                lipsync ignores it
    -no-audio                    disable Seedance / Kling synchronized audio
                                (MiniMax H3 and xai/Grok always emit audio)
    -strip-audio                 remove the audio track from generated
                                videos via ffmpeg (default: true; off for
                                kling-avatar / lipsync, whose audio is the
                                point). xai/Grok always emit audio and the
                                x.ai API has no
                                mute option, so this is the way to get silent
                                clips. No-op without ffmpeg on PATH; pass
                                -strip-audio=false to keep audio.
    -seed N                      random seed for supported Replicate models
    -last-frame-image PATH       Seedance / Kling / MiniMax H3 last frame;
                                requires -input-image
    -input-image PATH            Seedance first frame, or references when
                                more than one is given (Seedance 2.5 takes a
                                first frame plus up to 30 references);
                                Kling / MiniMax H3 first frame (0 or 1);
                                xai/Grok image-to-video source (1)
    -reference-image PATH        Seedance 2.5 up to 30, Seedance 2.0 /
                                MiniMax H3 up to 9; xai grok-imagine-video
                                refs
    -reference-video PATH        Seedance reference video(s): 2.5 up to 10,
                                2.0 up to 3; MiniMax H3 up to 3
    -reference-audio PATH        Seedance reference audio(s): 2.5 up to 10,
                                2.0 up to 3; MiniMax H3 up to 3

  Talking heads / lip-sync (Replicate)
    -model kling-avatar          Kling Avatar 2.0: one portrait
                                 (-input-image) plus one audio clip
                                 (-audio: mp3, wav, m4a, aac) become a
                                 lip-synced talking head. -prompt is
                                 optional (actions/emotion/camera);
                                 -video-resolution 720p/1080p selects
                                 std/pro (default: pro). Audio is kept.
    -model lipsync               Sync Labs lipsync-2-pro: re-animates the
                                 mouth in -input-video (mp4) to match
                                 -audio (wav). No prompt. Audio is kept.
    -input-video PATH            lipsync source video
    -audio PATH                  audio track for kling-avatar / lipsync
    -sync-mode VALUE             lipsync: loop, bounce, cut_off, silence,
                                 remap (default: loop)
    -sync-temperature 0-1        lipsync temperature (default: 0.5)
    -active-speaker              lipsync: animate the active speaker
    -crop-captions               crop generated videos to the top 74% of
                                 the frame, centered, removing captions
                                 some avatar/lip-sync models burn into the
                                 bottom. ffmpeg re-encodes the video
                                 (crf 16) and copies the audio. Default:
                                 false; no-op without ffmpeg on PATH.
    -no-fallback                 disable the automatic Seedance→Kling 3.0
                                 retry described under SEEDANCE FACE
                                 REJECTION below

  Music & sound effects (Replicate)
    -model music                 ElevenLabs Music (elevenlabs/music): a
                                 score or loop from -prompt, instrumental by
                                 default, exact -duration. Direct on the
                                 ElevenLabs API (music_v2_5) when an
                                 elevenlabs token resolves.
    -model music-vocal           MiniMax Music 2.6 (minimax/music-2.6): a
                                 full song with vocals. Add -lyrics (alias
                                 -model minimax-music).
    -model sfx                   Stable Audio 2.5
                                 (stability-ai/stable-audio-2.5): sound
                                 effects, ambience, short cues, 1-190s.
    -duration SECONDS            -model music: 5-300 on Replicate, 3-600 on
                                 the direct ElevenLabs route, sent as
                                 music_length_ms (omit it and the model picks
                                 the length). -model sfx: 1-190 (default
                                 10). -model music-vocal ignores length
                                 upstream (2-3 min renders), so curds trims
                                 the result to -duration with a 2s fade-out
                                 via ffmpeg.
    -instrumental                render an instrumental track. Default: true
                                 for -model music, false for -model
                                 music-vocal. -lyrics implies vocals.
                                 Ignored by -model sfx.
    -lyrics TEXT|@FILE           song lyrics for -model music-vocal; [Verse]
                                 /[Chorus] tags and newlines pass through.
                                 Without -lyrics the model writes them from
                                 the prompt.

  Text to speech
    -model tts                   Gemini 3.8 Flash TTS on OpenRouter,
                                 with Gemini 3.1 on Replicate as fallback:
                                 preset voices and a natural-language style
                                 prompt via -instructions ("warm, slow,
                                 British"). Returns WAV; an mp3 -output is
                                 transcoded via ffmpeg.
    -model tts-minimax           MiniMax Speech 2.8 HD
                                 (minimax/speech-2.8-hd) on Replicate:
                                 narration with -voice, -emotion, -speed,
                                 and -pitch.
    -model tts-elevenlabs        ElevenLabs v4: direct ElevenLabs first,
                                 then OpenRouter. Audio tags are interpreted.
                                 Without either key, falls back to Replicate
                                 v3 (or use -provider replicate explicitly).
                                 V4: -stability / -similarity; no -style/speed.
                                 Replicate v3: -voice / -stability / -style;
                                 bracketed tags are spoken aloud.
    -model tts-openai            OpenAI gpt-4o-mini-tts via the openai
                                 provider: accepts -instructions
                                 ("crisp British RP, dry"). -model tts-1-hd
                                 is the earlier model (no -instructions).
    -voice NAME                  voice name/id (defaults: Kore for -model
                                 tts, English_Wiselady for -model
                                 tts-minimax, George for ElevenLabs direct,
                                 george on OpenRouter, Rachel on Replicate,
                                 and sage for -model tts-openai).
                                 -model tts-minimax takes any system voice
                                 or cloned id; OpenRouter ElevenLabs uses
                                 preset names such as george/sarah/lily.
                                 Other enums are listed in TEXT TO SPEECH. On the
                                 direct ElevenLabs route -voice is any voice
                                 id, or a name from your account (default
                                 George, JBFqnCBsd6RMkjVDRZzb).
    -emotion VALUE               -model tts-minimax only: auto, happy, sad,
                                 angry, fearful, disgusted, surprised, calm,
                                 fluent, neutral (default: auto).
    -speed N                     speaking rate (0 = model default):
                                 -model tts-minimax 0.5-2; -model
                                 tts-elevenlabs 0.7-1.2 (direct route:
                                 eleven_multilingual_v2 / flash only);
                                 -model tts-openai 0.25-4. -model tts
                                 (Gemini) has no speed knob; steer pace
                                 with -instructions.
    -pitch N                     -model tts-minimax only: shift in semitones,
                                 -12..12 (default: 0).
    -instructions TEXT           style/delivery steering for -model tts
                                 (Gemini's style prompt: tone, pace, accent)
                                 and -model tts-openai (gpt-4o-mini-tts),
                                 e.g. "crisp British RP, dry".
    -stability N                 -model tts-elevenlabs only: voice stability
                                 0-1 (default: 0.5).
    -style N                     -model tts-elevenlabs only: style
                                 exaggeration 0-1 (default: 0). Direct
                                 route: eleven_multilingual_v2 only.
    -similarity N                direct ElevenLabs route only:
                                 similarity_boost 0-1 (default: the voice's
                                 setting). Not on eleven_v3.
    -speaker-boost               direct ElevenLabs route only:
                                 use_speaker_boost (eleven_multilingual_v2);
                                 -speaker-boost=false turns it off.
    -tts-model ID                direct ElevenLabs route only: the model_id
                                 (default eleven_v4; also eleven_v4_turbo,
                                 eleven_v3, eleven_multilingual_v2,
                                 eleven_flash_v2_5).

MUSIC & SOUND EFFECTS
  Three Replicate models turn a prompt into audio; all save mp3 or wav and
  require -no-tui (or a prompt) like any other model.

  -model music        ElevenLabs Music (elevenlabs/music) is the default music
                      model: a score, cue, or loop from -prompt, instrumental
                      by default (-instrumental=false for vocals), and it
                      honors -duration exactly (5-300s, default 10). With an
                      elevenlabs token it runs on the ElevenLabs API instead
                      (POST /v1/music, music_v2_5, 3-600s); see ELEVENLABS
                      DIRECT.
  -model music-vocal  MiniMax Music 2.6 (minimax/music-2.6; alias
                      -model minimax-music) writes a full song with vocals.
                      -prompt sets the style; -lyrics TEXT (or @song.txt)
                      supplies the words, with [Verse]/[Chorus] tags and
                      newlines; with neither set it writes lyrics from the
                      prompt. -lyrics also works with no -prompt.
  -model sfx          Stable Audio 2.5 (stability-ai/stable-audio-2.5) makes
                      sound effects, ambience, and short music, 1-190s
                      (-duration, default 10), with optional -seed. It picks
                      its own container: curds transcodes to the requested one
                      via ffmpeg when available, else saves the container that
                      came back (with a warning).

  -duration is in seconds. music_length_ms is sent upstream for music; sfx
  gets an integer duration. music-vocal ignores the length upstream, so curds
  trims the downloaded render to -duration with a 2s fade-out via ffmpeg
  (event=audio.trimmed; without ffmpeg it logs audio.trim_skipped and keeps
  the full render).

  -lyrics is music-vocal only; passing it to another model is a usage error.
  -aspect-ratio, -size, -quality, -background, and -moderation are ignored by
  audio models (not sent). For any other audio model on Replicate use the raw
  passthrough: curds run OWNER/MODEL key=value ...


TEXT TO SPEECH
  Three models read -prompt (or stdin) aloud; all save mp3 or wav and require
  -no-tui (or a prompt) like any other model.

  -model tts            Gemini 3.1 Flash TTS (google/gemini-3.1-flash-tts) on
                        Replicate is the default TTS model: 30 voices, 70+
                        languages (the language follows the model's own
                        default, en-US), and a natural-language style prompt.
                        -instructions describes how to speak it ("warm and
                        slow, British accent"); -voice picks from the enum
                        below (default Kore). Text and style prompt are each
                        capped at 4000 bytes. The model returns WAV, so a
                        -output .mp3 is transcoded locally via ffmpeg.
  -model tts-minimax    MiniMax Speech 2.8 HD (minimax/speech-2.8-hd) on
                        Replicate: natural narration from up to 10000
                        characters, with <#0.5#> pause markers. -voice takes
                        any system voice id or a cloned id (default
                        English_Wiselady); -emotion, -speed (0.5-2), and
                        -pitch (-12..12) tune the delivery. curds asks for
                        44.1 kHz output (256 kbps mp3) and turns on English
                        normalization so numbers and dates read naturally.
  -model tts-elevenlabs  Prefer v4: direct ElevenLabs, then OpenRouter.
                        V4 interprets audio tags and takes -stability and
                        -similarity. Direct: account voice IDs/names, default
                        George. OpenRouter: preset names, default george.
                        Only with no v4 key (or -provider replicate) use
                        Replicate v3: -voice, -stability, -style, and -speed.
                        V3 on Replicate reads bracketed tags aloud and uses
                        its voice enum below (default Rachel).
                        Saves mp3; .wav is transcoded locally via ffmpeg.
  -model tts-openai     OpenAI gpt-4o-mini-tts via the openai provider's
                        POST /v1/audio/speech endpoint. -instructions steers
                        accent and tone ("crisp British RP, dry"); -voice
                        picks from the OpenAI enum (default sage). -model
                        tts-1-hd is the earlier model on the same endpoint and
                        takes no -instructions. Text is capped at 4096
                        characters.

  -voice values:
    gemini-3.1-flash-tts  Achernar, Achird, Algenib, Algieba, Alnilam, Aoede,
                        Autonoe, Callirrhoe, Charon, Despina, Enceladus,
                        Erinome, Fenrir, Gacrux, Iapetus, Kore, Laomedeia,
                        Leda, Orus, Pulcherrima, Puck, Rasalgethi, Sadachbia,
                        Sadaltager, Schedar, Sulafat, Umbriel, Vindemiatrix,
                        Zephyr, Zubenelgenubi
    Replicate v3        Rachel, Drew, Clyde, Paul, Aria, Domi, Dave, Roger,
                        Fin, Sarah, James, Jane, Juniper, Arabella, Hope,
                        Bradford, Reginald, Gaming, Austin, Kuon, Blondie,
                        Priyanka, Alexandra, Monika, Mark, Grimblewood
    OpenAI speech        alloy, ash, ballad, coral, echo, fable, onyx, nova,
                        sage, shimmer, verse, marin, cedar
    minimax/speech-2.8-hd  any system voice id or cloned id; list them with
                        curds run -schema minimax/speech-2.8-hd

  On the direct ElevenLabs route (an elevenlabs token is set), -model
  Direct ElevenLabs and OpenRouter v4 use different voice/settings contracts
  from Replicate v3; see ELEVENLABS DIRECT and the provider guidance above.

  Flags that do not apply to the chosen TTS model are usage errors (exit 2):
  -emotion / -pitch belong to -model tts-minimax, -stability / -style to
  -model tts-elevenlabs, and -instructions to -model tts and -model
  tts-openai. -speed applies to -model tts-minimax / tts-elevenlabs /
  tts-openai (Gemini has no speed knob), and -voice applies to all four, each
  with its own range and enum. Pipe a script in:
  cat script.txt | curds -model tts -output line.wav

ELEVENLABS DIRECT
  When an elevenlabs token resolves ([tokens] elevenlabs in the config, .env,
  or ELEVENLABS_API_KEY), -model tts-elevenlabs and -model music call the
  ElevenLabs API directly. Without that key, speech prefers OpenRouter v4,
  then Replicate v3; music uses Replicate. -provider replicate explicitly
  selects the Replicate route. Every run logs which route it took:
  event=elevenlabs.route route=direct|openrouter|replicate model=... reason=...

  Text to speech: POST /v1/text-to-speech/{voice_id} with -tts-model as the
  model_id (default eleven_v4, ElevenLabs' highest-quality model; also
  eleven_v4_turbo, eleven_v3, eleven_multilingual_v2, eleven_flash_v2_5).
    -voice     any voice id (account, premade, or shared library — ElevenLabs
               adds a library voice to your account on first use), or a name
               from your account (GET /v2/voices; "George" matches "George -
               Warm, Captivating Storyteller"). Default: George. Find voices
               with "curds voices".
    text       audio tags in square brackets ([whispers], [laughs], [sighs],
               [strong French accent]) are interpreted as delivery
               directions on eleven_v4 and eleven_v3 — unlike Replicate's
               elevenlabs/v3, which reads them aloud. Text caps: eleven_v4
               10000 characters, eleven_v3 5000.
    settings   -stability (all models); -similarity (all but eleven_v3);
               -style, -speaker-boost (eleven_multilingual_v2); -speed
               0.7-1.2 (eleven_multilingual_v2, eleven_flash_v2_5). A knob
               the model does not take is a usage error naming
               -tts-model eleven_multilingual_v2. -instructions, -emotion,
               and -pitch do not apply.
    output     mp3 asks for mp3_44100_192 and steps down to mp3_44100_128
               when the plan refuses it (event=elevenlabs.format_fallback;
               192 kbps needs the Creator tier). wav asks for wav_44100 (Pro
               tier), then wav_24000.

  Music: POST /v1/music with model_id music_v2_5, -prompt, force_instrumental
  from -instrumental (default true), and music_length_ms from -duration
  (3-600s; omit it and the model picks the length). mp3 asks for
  mp3_48000_320, then 192 kbps, then mp3_44100_128. The endpoint has no wav,
  so a .wav -output is transcoded locally via ffmpeg.

VOICES SUBCOMMAND
  curds voices [-search TEXT] [-accent ACCENT] [-gender GENDER] [-age AGE]
               [-source all|account|library] [-limit N]
    Lists your account's voices (GET /v2/voices) and searches the shared
    voice library (GET /v1/shared-voices), one logfmt line per voice:
    source, id, name, accent, age, gender, description. Pass the id to
    -voice. Needs an elevenlabs token. See "curds voices -h".

RUN SUBCOMMAND
  curds run [flags] OWNER/MODEL[:VERSION] [key=value ...]
    Creates one Replicate prediction with exactly the inputs given — no field
    mapping, no curds defaults — then polls it and downloads the output.
    Use it for models curds does not wrap first-class.
      key=@file        upload a local file as a data URL
      key=5 key=true key='["a","b"]' key='"text"'
                       sent as that JSON value
      key=plaintext    any value that is not JSON is sent as a string
      ref=@a.png ref=@b.png
                       repeating a key sends an array
    Flags: -output PATH (default <output.directory>/<unix_milli>.<ext>, with
    -1, -2, … suffixes when the model returns several files), -schema (print
    the model's inputs — name, type, default, enum, min/max, description —
    one per line, then exit), -json (print the final prediction JSON instead
    of downloading; applied automatically when the output has no URLs),
    -token, -poll-interval, -timeout, -verbose. Output paths go to stdout;
    tokens come from the same chain as the main command. See "curds run -h".

SEEDANCE FACE REJECTION
  Both Seedance versions (2.5 and 2.0) reject any input image containing a
  realistic human face with "flagged as sensitive (E005)". When a Seedance
  prediction fails that way and the request carried an image, curds retries
  once on Kling 3.0 with the same prompt, the first image as start_image, the
  last frame as end_image, the duration clamped to Kling's 3-15s, and a mapped
  ratio and resolution.
  Logged as event=model.fallback. -no-fallback turns the retry off and returns
  the original error (with hint="retry with -model kling-v3" in the log).

ASPECT RATIOS
  Replicate gpt-image-2 accepts only:  1:1, 3:2, 2:3
  Grok Imagine Video 1.5 accepts:       auto, 16:9, 4:3, 1:1,
                                       9:16, 3:4, 3:2, 2:3
  xai grok-imagine-video accepts:       auto, 1:1, 16:9, 9:16,
                                       4:3, 3:4, 3:2, 2:3
  Seedance 2.5 accepts:                 16:9, 4:3, 1:1, 3:4,
                                       9:16, 21:9, adaptive
  Seedance 2.0 accepts:                 16:9, 4:3, 1:1, 3:4,
                                       9:16, 21:9, 9:21, adaptive
  MiniMax H3 accepts:                   21:9, 16:9, 4:3, 1:1, 3:4,
                                       9:16, adaptive
  Kling 3.0 accepts:                    16:9, 9:16, 1:1
  Kling Avatar 2.0, lipsync accept:    no -aspect-ratio — the portrait or
                                       source video defines the frame
  music, sfx, tts models accept:       no -aspect-ratio — audio has no frame
                                       (-size / -quality are ignored too)
  FLUX.2 [pro] accepts:                 match_input_image, 1:1, 16:9,
                                       3:2, 2:3, 4:5, 5:4, 9:16, 3:4, 4:3
                                       (or -size WxH, 256-2048 per edge)
  FLUX 3 and 3.1 accept:                auto, 21:9, 2:1, 16:9, 3:2, 7:5,
                                       4:3, 5:4, 1:1, 4:5, 3:4, 5:7, 2:3,
                                       9:16, 1:2, 9:21
  MAI-Image-2.7 and Flash accept:       auto, 1:1, 4:3, 3:4, 16:9, 9:16,
                                       3:2, 2:3
  Nano Banana 2 accepts:                match_input_image, 1:1, 1:4, 1:8,
                                       2:3, 3:2, 3:4, 4:1, 4:3, 4:5, 5:4,
                                       8:1, 9:16, 16:9, 21:9

  OpenAI GPT Image 2, 2.5 and 2.6 constraints:
    - both edges multiples of 16
    - max edge <= 3840 px
    - long edge / short edge <= 3:1
    - total pixels in [655,360 .. 8,294,400]

  Named ratios (mapped to multiples-of-16 sizes):
    1:1        1024x1024
    3:2        1536x1024
    2:3        1024x1536
    4:3        1536x1152
    3:4        1152x1536
    16:9       2048x1152    ~1080p+ landscape
    9:16       1152x2048    ~1080p+ portrait
    21:9       2688x1152
    9:21       1152x2688
    2:1        2048x1024
    1:2        1024x2048
    16:9-4k    3840x2160
    9:16-4k    2160x3840

  Custom -size values are rounded automatically:
    -size 1920x1080  ->  1920x1088   (1080 isn't on the 16-pixel grid)
    -size 5000x1000  ->  3024x1008   (clamped to max edge then 3:1 ratio)

LOGGING
  Every stage writes a logfmt event to stderr:
    ts=...  level={info|error|debug}  event=NAME  key=value ...
  TTY:    output is colorized
  Pipes:  plain logfmt, safe for log collectors
  -verbose: include debug-level events (request bodies, polling cadence)

CONFIG FILE
  Path:    ~/.config/curds/config.toml
  Override: $CURDS_CONFIG
  Schema:  see "default_model", [output], [tokens], [defaults], [models.<key>]
           Auto-written on first run; tokens added by the TUI when you say so.

EXAMPLES
  # Simplest — uses the configured aspect ratio + auto-detected provider
  curds -prompt "a watercolor fox in a meadow"

  # Pipe a long prompt from a file
  cat prompt.txt | curds -aspect-ratio 9:16 -quality high

  # Force OpenAI, ~1080p landscape, custom output
  curds -provider openai -aspect-ratio 16:9 \
        -prompt "neon cyberpunk city skyline" -output /tmp/city.webp

  # GPT Image 2.6 Sunburst for detailed visual work
  curds -model gpt-image-2.6-sunburst -quality max \
        -prompt "editorial still" -output /tmp/still.webp

  # Compose from reference images (OpenAI /v1/images/edits)
  curds -input-image ref1.png,ref2.png \
        -prompt "combine into a gift basket on white"

  # Inpainting via mask (OpenAI only — mask is PNG with alpha)
  curds -input-image lounge.png -mask mask.png \
        -prompt "add a flamingo in the pool"

  # Generate 4 variants in one call (GPT Image; Nano Banana returns one)
  curds -model gpt-image-2.6 -prompt "watercolor fox" -number-of-images 4

  # Scripted use — never enter TUI
  curds -no-tui -prompt "$PROMPT" -output "$OUT"

  # Generate and open in Preview (macOS)
  curds -open -prompt "a watercolor fox in a meadow"

  # Cheap, fast image via FLUX.2 [pro] on Replicate
  curds -model flux-2-pro -aspect-ratio 16:9 -image-resolution 2mp \
        -prompt "a watercolor fox in a meadow" -output /tmp/fox.png

  # 4K composite from two references via Nano Banana 2
  curds -model nano-banana-2 -image-resolution 4k \
        -input-image hero.png,logo.png \
        -prompt "hero shot with the logo on the bottle" -output /tmp/comp.png

  # Generate video with the default video model (Seedance 2.5 via Replicate):
  #   text-to-video, no input image required
  curds -prompt "a slow serene time-lapse of the milky way" -output /tmp/sky.mp4

  # Kling 3.0: image-to-video with an end frame, 1080p, 10s, lip-synced audio
  curds -model kling-v3 -input-image start.png -last-frame-image end.png \
        -prompt "the character turns and speaks to camera" \
        -video-resolution 1080p -video-duration 10 -output /tmp/kling.mp4

  # MiniMax H3 on Replicate: image-to-video from a first frame, 2K, 10s
  curds -model minimax-h3 -input-image still.png \
        -prompt "a smooth product turn with soft studio camera motion" \
        -video-resolution 2k -video-duration 10 -output /tmp/h3.mp4

  # Native xAI image-to-video with a reference image, 720p, 10s
  curds -provider xai -input-image still.png \
        -prompt "a smooth product turn with soft studio camera motion" \
        -video-resolution 720p -video-duration 10 -output /tmp/xai.mp4

  # Force the Replicate Grok 1.5 wrapper instead of native xAI
  curds -provider replicate -model grok-imagine-video-1.5 -input-image still.png \
        -prompt "a smooth product turn with soft studio camera motion" \
        -output /tmp/grok.mp4

  # Generate a Seedance 2.5 video via Replicate (480p/720p, up to 30s)
  curds -provider replicate -model seedance-2.5 \
        -prompt "a cinematic 20 second shot of a glass sculpture forming" \
        -aspect-ratio 16:9 -video-duration 20 -output /tmp/seedance.mp4

  # Seedance 2.0 with 1080p, or Seedance 2.5 with a 6-frame character sheet
  curds -model seedance-2 -video-resolution 1080p \
        -prompt "a cinematic 5 second shot of a glass sculpture forming" \
        -output /tmp/seedance-1080p.mp4
  curds -model seedance-2.5 -reference-image char1.png,char2.png,char3.png \
        -prompt "the character walks through a rainy market" \
        -output /tmp/seedance-refs.mp4

  # Remove the background → transparent PNG (BRIA RMBG 2.0 on Replicate)
  curds -provider replicate -model remove-bg \
        -input-image photo.jpg -output cutout.png

  # Upscale 4x → PNG (prunaai/p-image-upscale on Replicate)
  curds -provider replicate -model upscale \
        -input-image small.jpg -scale 4 -output big.png

  # Same upscaler, WebP output instead of PNG
  curds -provider replicate -model upscale -output-format webp \
        -input-image small.jpg -scale 2 -output big.webp

  # Real-ESRGAN: portrait with face enhancement
  curds -provider replicate -model upscale-esrgan -face-enhance \
        -input-image headshot.jpg -output headshot-4x.png

  # Upscale 4x with Topaz instead (better on faces and text)
  curds -model upscale-pro -input-image small.jpg -scale 4 \
        -face-enhance -output big.png

  # Talking head: animate a portrait with an audio clip (Kling Avatar 2.0)
  curds -model kling-avatar -input-image portrait.png -audio voice.mp3 \
        -prompt "she smiles and explains the product, gentle camera push" \
        -output /tmp/avatar.mp4

  # Lip-sync an existing video to a new audio track (sync/lipsync-2-pro)
  curds -model lipsync -input-video clip.mp4 -audio voice.wav \
        -sync-mode loop -output /tmp/lipsync.mp4

  # Avatar render with the burned-in caption band cropped off
  curds -model kling-avatar -input-image portrait.png -audio voice.mp3 \
        -crop-captions -output /tmp/avatar.mp4

  # Score: a 45-second instrumental cue with an exact length (ElevenLabs Music)
  curds -model music -duration 45 \
        -prompt "tense minimal synth score, slow build, no drums" \
        -output /tmp/score.mp3

  # Song with lyrics read from a file (MiniMax Music 2.6)
  curds -model music-vocal -lyrics @song.txt -duration 60 \
        -prompt "warm indie-folk duet, acoustic guitar and brushed drums" \
        -output /tmp/song.mp3

  # 8-second ambience sound effect (Stable Audio 2.5)
  curds -model sfx -duration 8 \
        -prompt "steady heavy rain on a tin roof, distant thunder" \
        -output /tmp/rain.wav

  # Narration with a voice and emotion (MiniMax Speech 2.8 HD)
  curds -model tts-minimax -voice English_Deep-VoicedGentleman -emotion calm \
        -prompt "Chapter one. The rain had not stopped for a week." \
        -output /tmp/line.mp3

  # Default TTS: Gemini 3.1 Flash TTS with a style prompt
  curds -model tts -voice Kore -instructions "warm and slow, British accent" \
        -prompt "The results, I'm afraid, are conclusive." \
        -output /tmp/line.wav

  # ElevenLabs v3 on Replicate with stability/style knobs (text is read verbatim)
  curds -provider replicate -model tts-elevenlabs -voice Rachel -style 0.8 \
        -prompt "Oh, brilliant. Another Monday." \
        -output /tmp/line.mp3

  # ElevenLabs direct (needs an elevenlabs token): find a narrator, then
  # speak with eleven_v4, audio tags interpreted
  curds voices -search narrator -accent british -gender female
  curds -model tts-elevenlabs -voice 3XD5qTvPWht0mpTnYXY0 -stability 0.4 \
        -prompt "[whispers] It was a very long day." -output /tmp/line.mp3

  # OpenAI gpt-4o-mini-tts with delivery instructions
  curds -model tts-openai -voice sage -instructions "crisp British RP, dry" \
        -prompt "The results, I'm afraid, are conclusive." \
        -output /tmp/line.wav

  # Read a whole script from a file
  cat script.txt | curds -model tts-minimax -output /tmp/narration.wav

  # Any other audio model, raw inputs (see "curds run -h")
  curds run -schema owner/audio-model

  # Any Replicate model, raw inputs (see "curds run -h")
  curds run -schema sync/lipsync-2-pro
  curds run sync/lipsync-2-pro video=@clip.mp4 audio=@voice.wav sync_mode=loop

FILES
  ~/.config/curds/config.toml    config (auto-created)
  ~/Desktop/curds/               default output directory (auto-created)
  .env                           optional; read from cwd

ENVIRONMENT
  CURDS_CONFIG                   override config file path
  OPENAI_API_KEY                 fallback OpenAI token
  OPENROUTER_API_KEY             fallback OpenRouter token
  REPLICATE_API_TOKEN            fallback Replicate token
  XAI_API_KEY                    fallback xAI token
  ELEVENLABS_API_KEY             fallback ElevenLabs key (direct TTS/music)
  XDG_CONFIG_HOME                respected for default config path
  CURDS_NO_UPDATE_CHECK          set to 1 to skip the daily update check

VERSIONING
  Releases use Go-compatible CalVer: v0.YYYYMMDD.N.
  YYYYMMDD is the UTC release date; N starts at 0 and increments for another
  release on the same date. Run curds -version to print the current version.
  Once a day curds looks up the latest GitHub release in the background and,
  when it is newer, prints the upgrade command on stderr:
    go install github.com/gersham/curds/cmd/curds@latest
`
}

func applyConfigDefaults(opts *cliOptions, cfg *config.Config) {
	if opts.provider == "" && cfg.Provider != "" {
		opts.provider = cfg.Provider
	}
	if opts.modelKey == "" {
		opts.modelKey = cfg.DefaultModel
	}
	if opts.aspectRatio == "" {
		opts.aspectRatio = cfg.Defaults.AspectRatio
	}
	if opts.quality == "" {
		opts.quality = cfg.Defaults.Quality
	}
	if opts.numImages == 0 {
		opts.numImages = cfg.Defaults.NumberOfImages
	}
	if opts.outputFormat == "" {
		opts.outputFormat = cfg.Output.Format
	}
	if opts.outputCompression == -1 {
		opts.outputCompression = cfg.Output.Compression
	}
	if opts.background == "" {
		opts.background = cfg.Defaults.Background
	}
	if opts.moderation == "" {
		opts.moderation = cfg.Defaults.Moderation
	}

	// If -output has an extension and -output-format wasn't explicitly set, derive
	// the format from the extension so the bytes match the filename.
	if opts.outputPath != "" && !flagWasSet("output-format") {
		if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(opts.outputPath), ".")); ext != "" {
			switch ext {
			case "webp", "png", "mp4", "mp3", "wav":
				opts.outputFormat = ext
			case "jpeg", "jpg":
				opts.outputFormat = "jpeg"
			}
		}
	}
	if !flagWasSet("model") && opts.outputFormat == "mp4" {
		opts.modelKey = cfg.DefaultVideoModel
	}
}

func applyModelOutputDefaults(opts *cliOptions, cfg *config.Config, model string, logger *logfmtLogger) {
	// The talking-head models exist to produce a voice track, so -strip-audio
	// stays off for them unless the user asked for it explicitly.
	if curds.IsKlingAvatarModel(model) || curds.IsLipsyncModel(model) {
		if opts.stripAudio && !flagWasSet("strip-audio") {
			opts.stripAudio = false
			if logger != nil {
				logger.info("audio.strip_disabled", "model", model, "reason", "the generated audio is the point")
			}
		}
	}
	switch {
	case curds.IsVideoModel(model):
		if !flagWasSet("output-format") {
			opts.outputFormat = "mp4"
		}
		if !flagWasSet("aspect-ratio") {
			switch {
			case curds.IsGrokImagineVideoModel(model), curds.IsXaiVideoModel(model):
				opts.aspectRatio = "auto"
			case curds.IsMinimaxVideoModel(model), curds.IsKlingVideoModel(model),
				curds.IsSeedanceModel(model):
				// None of these accept "auto", and 1:1 is a poor video
				// default; landscape matches the models' own defaults.
				opts.aspectRatio = "16:9"
			}
		}
	case curds.IsAudioModel(model):
		// Audio models emit mp3 or wav only. Default to mp3, honoring an
		// explicit .wav -output extension; the bytes and the name are then
		// reconciled after download (stable-audio-2.5 picks its own container).
		if !flagWasSet("output-format") {
			opts.outputFormat = audioOutputFormat(opts.outputPath)
		}
	case curds.IsSegmentationModel(model), curds.IsUpscaleModel(model):
		// bria/remove-background returns a transparent PNG and the upscalers
		// return an upscaled PNG. Forcing PNG here avoids saving with the
		// wrong extension when output.format is webp.
		if !flagWasSet("output-format") {
			opts.outputFormat = "png"
		}
	case curds.IsNanoBananaImageModel(model) || (opts.provider == curds.ProviderOpenRouter && curds.IsFluxImageModel(model)):
		// Nano Banana 2 emits jpg or png only, so webp — whether from config or
		// from an -output extension — would fail validation on every run.
		if !flagWasSet("output-format") && opts.outputFormat == "webp" {
			opts.outputFormat = "png"
		}
	default:
		return
	}
	if !flagWasSet("output") {
		if path, err := ensureDefaultOutputPath(cfg, opts.outputFormat); err == nil {
			opts.outputPath = path
		}
		return
	}
	// An explicit -output whose extension the model cannot emit (e.g.
	// -output cut.webp for remove-bg, which only returns PNG) would otherwise
	// save one format under another's name. Retarget the extension instead.
	if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(opts.outputPath), ".")); ext != "" {
		if normalizeFormatExt(ext) != opts.outputFormat {
			opts.outputPath = strings.TrimSuffix(opts.outputPath, filepath.Ext(opts.outputPath)) + "." + opts.outputFormat
			if logger != nil {
				logger.info("output.extension_retargeted", "model", model, "format", opts.outputFormat, "path", opts.outputPath)
			}
		}
	}
}

// audioOutputFormat picks the container for an audio model: wav when -output
// names one, mp3 otherwise. Callers apply it only when -output-format was left
// unset, so an explicit flag always wins.
func audioOutputFormat(outputPath string) string {
	if strings.ToLower(strings.TrimPrefix(filepath.Ext(outputPath), ".")) == "wav" {
		return "wav"
	}
	return "mp3"
}

// normalizeFormatExt maps a file extension onto curds' output-format spelling.
func normalizeFormatExt(ext string) string {
	if ext == "jpg" {
		return "jpeg"
	}
	return ext
}

func ensureDefaultOutputPath(cfg *config.Config, format string) (string, error) {
	dir := config.ExpandTilde(cfg.Output.Directory)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if format == "" {
		format = "webp"
	}
	name := fmt.Sprintf("%d.%s", time.Now().UnixMilli(), format)
	return filepath.Join(dir, name), nil
}

func saveResult(opts *cliOptions, res *curds.Result) ([]string, error) {
	if res == nil {
		return nil, nil
	}
	switch {
	case len(res.Audios) > 0:
		return saveAudios(opts, res.Audios)
	case len(res.Videos) > 0:
		return saveVideos(opts, res.Videos)
	}
	return saveImages(opts, res.Images)
}

func saveImages(opts *cliOptions, images []curds.Image) ([]string, error) {
	origExt := filepath.Ext(opts.outputPath)
	stem := strings.TrimSuffix(opts.outputPath, origExt)
	ext := origExt
	if ext == "" {
		ext = "." + opts.outputFormat
	}

	paths := make([]string, 0, len(images))
	for i, img := range images {
		imageExt := ext
		if img.Format != "" && img.Format != opts.outputFormat {
			imageExt = "." + img.Format
		}
		var path string
		switch {
		case len(images) > 1:
			path = fmt.Sprintf("%s-%d%s", stem, i+1, imageExt)
		case origExt == "" || imageExt != ext:
			path = stem + imageExt
		default:
			path = opts.outputPath
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(path, img.Bytes, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", path, err)
		}
		if opts.verbose && img.RevisedPrompt != "" {
			fmt.Fprint(os.Stderr, curds.FormatLogLine(
				"info", "openai.revised_prompt",
				[]any{"index", i, "prompt", img.RevisedPrompt},
				curds.IsTerminalWriter(os.Stderr),
			))
		}
		fmt.Println(path)
		paths = append(paths, path)
	}
	return paths, nil
}

func saveVideos(opts *cliOptions, videos []curds.Video) ([]string, error) {
	origExt := filepath.Ext(opts.outputPath)
	stem := strings.TrimSuffix(opts.outputPath, origExt)
	ext := origExt
	if ext == "" {
		ext = ".mp4"
	}

	paths := make([]string, 0, len(videos))
	for i, video := range videos {
		var path string
		switch {
		case len(videos) > 1:
			path = fmt.Sprintf("%s-%d%s", stem, i+1, ext)
		case origExt == "":
			path = stem + ext
		default:
			path = opts.outputPath
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(path, video.Bytes, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", path, err)
		}
		fmt.Println(path)
		paths = append(paths, path)
	}
	return paths, nil
}

// saveAudios writes each rendered audio asset. The audio models mostly return
// the container curds requested, but stable-audio-2.5 picks its own, so when
// the downloaded container differs curds transcodes to the requested one when
// ffmpeg is on PATH and otherwise keeps the model's container under its own
// extension (with a warning) rather than naming wav bytes .mp3.
func saveAudios(opts *cliOptions, audios []curds.Audio) ([]string, error) {
	origExt := filepath.Ext(opts.outputPath)
	stem := strings.TrimSuffix(opts.outputPath, origExt)
	ext := origExt
	if ext == "" {
		ext = "." + opts.outputFormat
	}

	paths := make([]string, 0, len(audios))
	for i, audio := range audios {
		var path string
		switch {
		case len(audios) > 1:
			path = fmt.Sprintf("%s-%d%s", stem, i+1, ext)
		case origExt == "":
			path = stem + ext
		default:
			path = opts.outputPath
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		path, err := writeAudioAsset(opts, audio, path, os.Stderr)
		if err != nil {
			return nil, err
		}
		fmt.Println(path)
		paths = append(paths, path)
	}
	return paths, nil
}

// writeAudioAsset writes one audio asset to path and returns the path actually
// written. When the model returned a different container than requested it
// transcodes via ffmpeg if available; otherwise the file keeps the container it
// came in, so path's extension is retargeted to match.
func writeAudioAsset(opts *cliOptions, audio curds.Audio, path string, w io.Writer) (string, error) {
	want := opts.outputFormat
	actual := strings.ToLower(strings.TrimSpace(audio.Format))
	if actual == "" {
		actual = want
	}
	if actual == want {
		return path, os.WriteFile(path, audio.Bytes, 0o644)
	}
	if ffmpeg, err := lookPath("ffmpeg"); err == nil {
		if err := transcodeAudio(ffmpeg, audio.Bytes, actual, path); err != nil {
			return path, fmt.Errorf("transcode %s to %s: %w", actual, want, err)
		}
		return path, nil
	}
	retargeted := strings.TrimSuffix(path, filepath.Ext(path)) + "." + actual
	fmt.Fprint(w, curds.FormatLogLine("warn", "audio.format_mismatch",
		[]any{
			"model_returned", actual, "requested", want, "path", retargeted,
			"hint", "install ffmpeg to transcode",
		}, curds.IsTerminalWriter(w)))
	return retargeted, os.WriteFile(retargeted, audio.Bytes, 0o644)
}

// transcodeAudio re-encodes audioBytes (a from-container file) into path,
// letting ffmpeg pick the encoder from path's extension. The source bytes go
// through a sibling temp file so a failure never leaves a partial result.
func transcodeAudio(ffmpeg string, audioBytes []byte, from, path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "curds-audio-*."+from)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(audioBytes); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	cmd := exec.Command(ffmpeg, "-y", "-loglevel", "error", "-i", tmpName, path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// lookPath is exec.LookPath behind a variable so tests can exercise the
// "ffmpeg is not installed" branches without manipulating PATH.
var lookPath = exec.LookPath

// audioTrimFade is the fade-out curds applies when it trims a MiniMax Music
// 2.6 render, so the cut does not click.
const audioTrimFade = 2.0

// maybeTrimAudio shortens a MiniMax Music 2.6 render to -duration. That model
// ignores the requested length upstream (it renders 2-3 minutes), so the only
// way to honor -duration is to cut the downloaded file, with a 2s fade-out.
// Like maybeStripAudio it skips cleanly without ffmpeg, logs either way, and
// treats a failure as non-fatal: the untrimmed render is preserved.
func maybeTrimAudio(model string, seconds float64, audioCount int, paths []string, w io.Writer) {
	if !curds.IsMusicVocalModel(model) || seconds <= 0 || audioCount == 0 {
		return
	}
	color := curds.IsTerminalWriter(w)
	ffmpeg, err := lookPath("ffmpeg")
	if err != nil {
		fmt.Fprint(w, curds.FormatLogLine("warn", "audio.trim_skipped",
			[]any{
				"reason", "ffmpeg not found on PATH", "path", strings.Join(paths, ","),
				"hint", "install ffmpeg to trim music-vocal output to -duration",
			}, color))
		return
	}
	for _, p := range paths {
		if err := trimAudioInPlace(ffmpeg, p, seconds); err != nil {
			fmt.Fprint(w, curds.FormatLogLine("error", "audio.trim_failed",
				[]any{"path", p, "err", err.Error()}, color))
			continue
		}
		fmt.Fprint(w, curds.FormatLogLine("info", "audio.trimmed",
			[]any{"path", p, "duration_s", seconds}, color))
	}
}

// trimAudioInPlace rewrites path as the first seconds of itself with a 2s
// fade-out. The fade needs a re-encode, so the audio codec is chosen from the
// file's own extension (mp3 stays mp3, wav stays wav). It writes to a sibling
// temp file and atomically renames over the original so a failure never
// corrupts the render.
func trimAudioInPlace(ffmpeg, path string, seconds float64) error {
	ext := filepath.Ext(path)
	if ext == "" {
		ext = ".mp3"
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "curds-trim-*"+ext)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	args := trimAudioArgs(path, tmpName, seconds)
	if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// trimAudioArgs is the ffmpeg argument vector for a trim: keep the first
// seconds, fade the last 2s out, re-encode into tmpPath.
func trimAudioArgs(path, tmpPath string, seconds float64) []string {
	fadeStart := seconds - audioTrimFade
	if fadeStart < 0 {
		fadeStart = 0
	}
	return []string{
		"-y", "-loglevel", "error",
		"-i", path,
		"-t", formatSeconds(seconds),
		"-af", "afade=t=out:st=" + formatSeconds(fadeStart) + ":d=" + formatSeconds(audioTrimFade),
		tmpPath,
	}
}

// formatSeconds renders a duration for ffmpeg without a trailing ".0".
func formatSeconds(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// maybeStripAudio removes the audio track from each generated video file when
// -strip-audio is enabled. xAI/Grok always generate audio and the x.ai API has
// no mute option, so post-processing is the only way to get silent clips. Uses
// ffmpeg stream-copy (no re-encode). If ffmpeg is missing, it logs a skip and
// leaves the file untouched; a strip failure is logged but not fatal — the
// generated video is preserved either way. Events go to w as logfmt lines.
func maybeStripAudio(opts *cliOptions, videoCount int, paths []string, w io.Writer) {
	if !opts.stripAudio || videoCount == 0 {
		return
	}
	color := curds.IsTerminalWriter(w)
	ffmpeg, err := lookPath("ffmpeg")
	if err != nil {
		fmt.Fprint(w, curds.FormatLogLine("warn", "audio.strip_skipped",
			[]any{"reason", "ffmpeg not found on PATH", "hint", "install ffmpeg or pass -strip-audio=false"}, color))
		return
	}
	for _, p := range paths {
		if strings.ToLower(filepath.Ext(p)) != ".mp4" {
			continue
		}
		if err := stripAudioInPlace(ffmpeg, p); err != nil {
			fmt.Fprint(w, curds.FormatLogLine("error", "audio.strip_failed",
				[]any{"path", p, "err", err.Error()}, color))
			continue
		}
		fmt.Fprint(w, curds.FormatLogLine("info", "audio.stripped", []any{"path", p}, color))
	}
}

// stripAudioInPlace rewrites path with its audio track removed, copying the
// remaining streams without re-encoding. It writes to a sibling temp file and
// atomically renames over the original so a failure never corrupts the result.
func stripAudioInPlace(ffmpeg, path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "curds-noaudio-*.mp4")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	// -c copy: stream-copy (no re-encode); -an: drop all audio streams.
	cmd := exec.Command(ffmpeg, "-y", "-loglevel", "error", "-i", path, "-c", "copy", "-an", tmpName)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// captionCropPercent is how much of the frame survives -crop-captions: the top
// 74%, centered horizontally, drops the caption band some avatar and lip-sync
// models burn into the bottom of the frame.
const captionCropPercent = 0.74

// maybeCropCaptions crops each generated video file to the top 74% of the frame
// when -crop-captions is set, re-encoding the video (crf 16) and copying the
// audio. Like maybeStripAudio it skips cleanly without ffmpeg, logs either way,
// and treats a failure as non-fatal: the generated video is preserved.
func maybeCropCaptions(opts *cliOptions, videoCount int, paths []string, w io.Writer) {
	if !opts.cropCaptions || videoCount == 0 {
		return
	}
	color := curds.IsTerminalWriter(w)
	ffmpeg, err := lookPath("ffmpeg")
	if err != nil {
		fmt.Fprint(w, curds.FormatLogLine("warn", "captions.crop_skipped",
			[]any{"reason", "ffmpeg not found on PATH", "hint", "install ffmpeg or pass -crop-captions=false"}, color))
		return
	}
	for _, p := range paths {
		if strings.ToLower(filepath.Ext(p)) != ".mp4" {
			continue
		}
		if err := cropCaptionsInPlace(ffmpeg, p); err != nil {
			fmt.Fprint(w, curds.FormatLogLine("error", "captions.crop_failed",
				[]any{"path", p, "err", err.Error()}, color))
			continue
		}
		fmt.Fprint(w, curds.FormatLogLine("info", "captions.cropped", []any{"path", p}, color))
	}
}

// cropCaptionsInPlace rewrites path as the top crop-captions fraction of the
// frame, centered horizontally. Video is re-encoded (the geometry changes, so a
// stream copy is impossible); audio is copied. It writes to a sibling temp file
// and atomically renames over the original so a failure never corrupts the
// result.
func cropCaptionsInPlace(ffmpeg, path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "curds-crop-*.mp4")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	// Dimensions are rounded to even numbers: h264 4:2:0 refuses an odd edge,
	// and 74% of a typical frame width rarely lands on one.
	filter := fmt.Sprintf(
		"crop=trunc(iw*%v/2)*2:trunc(ih*%v/2)*2:(iw-trunc(iw*%v/2)*2)/2:0",
		captionCropPercent, captionCropPercent, captionCropPercent,
	)
	cmd := exec.Command(ffmpeg, "-y", "-loglevel", "error", "-i", path,
		"-vf", filter, "-c:v", "libx264", "-crf", "16", "-preset", "medium", "-c:a", "copy", tmpName)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// validateMediaInputs enforces the media-input contract for the models whose
// inputs are files rather than a prompt, so a missing one is a usage error
// (exit 2) naming the flag instead of an upstream 400.
func validateMediaInputs(model string, opts *cliOptions) error {
	switch {
	case curds.IsKlingAvatarModel(model):
		if len(opts.inputImages) != 1 {
			return fmt.Errorf("model %s requires exactly one -input-image portrait, got %d", model, len(opts.inputImages))
		}
		if strings.TrimSpace(opts.audio) == "" {
			return fmt.Errorf("model %s requires -audio PATH (mp3, wav, m4a, or aac)", model)
		}
	case curds.IsLipsyncModel(model):
		if strings.TrimSpace(opts.inputVideo) == "" {
			return fmt.Errorf("model %s requires -input-video PATH (mp4)", model)
		}
		if strings.TrimSpace(opts.audio) == "" {
			return fmt.Errorf("model %s requires -audio PATH (wav)", model)
		}
	}
	return nil
}

// validateVideoFlags mirrors the per-version video contract so a flag the
// chosen model cannot honor fails as a usage error (exit 2) naming the way
// out, instead of an upstream 400 after the paid round trip. The library
// re-checks the same contract for non-CLI callers.
func validateVideoFlags(model string, opts *cliOptions) error {
	if !curds.IsSeedance25Model(model) {
		return nil
	}
	switch res := strings.ToLower(strings.TrimSpace(opts.videoResolution)); res {
	case "", "480p", "720p":
		return nil
	default:
		return fmt.Errorf("-video-resolution %s is not available on Seedance 2.5 (480p/720p only); choose -video-resolution 720p, or -model seedance-2 / -model kling-v3 for %s", res, res)
	}
}

// validateUpscaleFlags mirrors the one upscale contract the CLI cannot defer:
// -face-enhance belongs to the upscalers that implement it. Passing it to the
// default prunaai/p-image-upscale would otherwise reach the model and come
// back as an ignored field or an upstream error.
func validateUpscaleFlags(model string, opts *cliOptions) error {
	if opts.faceEnhance && curds.IsPrunaUpscaleModel(model) {
		return errors.New("-face-enhance is not supported by -model upscale (prunaai/p-image-upscale); use -model upscale-pro or -model upscale-esrgan")
	}
	return nil
}

// resolveLyrics turns -lyrics @file.txt into the file's contents. A bare value
// is the lyrics themselves. Runs before validation so the model checks see the
// real text.
func resolveLyrics(opts *cliOptions) error {
	if !strings.HasPrefix(opts.lyrics, "@") {
		return nil
	}
	path := strings.TrimPrefix(opts.lyrics, "@")
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read -lyrics file: %w", err)
	}
	opts.lyrics = strings.TrimSpace(string(b))
	return nil
}

// instrumentalFlag reads -instrumental only when the user actually passed it,
// so the library can apply the model's own default (true for -model music,
// false for -model music-vocal) and let -lyrics imply vocals.
func instrumentalFlag(opts *cliOptions) *bool {
	if !flagWasSet("instrumental") {
		return nil
	}
	v := opts.instrumental
	return &v
}

// floatFlag reads a float flag only when the user passed it, so the library
// can treat nil as "model default" (0 is a valid -stability / -style value).
func floatFlag(v float64, name string) *float64 {
	if !flagWasSet(name) {
		return nil
	}
	return &v
}

// speakerBoostFlag reads -speaker-boost only when the user passed it, so the
// voice's stored setting applies otherwise and -speaker-boost=false can turn
// it off.
func speakerBoostFlag(opts *cliOptions) *bool {
	if !opts.speakerBoostSet {
		return nil
	}
	v := opts.speakerBoost
	return &v
}

// sentinelFloat turns a -1-defaulted flag into nil (unset) or its value.
func sentinelFloat(v float64) *float64 {
	if v < 0 {
		return nil
	}
	return &v
}

// selectElevenLabsRoute decides where -model tts-elevenlabs and -model music
// run. With an elevenlabs token (config, .env, or ELEVENLABS_API_KEY) they call
// the ElevenLabs API directly. Speech otherwise prefers OpenRouter v4,
// falling back to Replicate v3; music falls back to Replicate. -provider replicate
// keeps them on Replicate even with a token; -provider elevenlabs, or a raw
// eleven_* / music_v* model id, asks for the direct route outright. On the
// direct route it sets opts.provider and opts.directModel (the model_id sent
// upstream). Either way the decision is logged as event=elevenlabs.route.
func selectElevenLabsRoute(opts *cliOptions, cfg *config.Config, dotenv map[string]string, logger *logfmtLogger) error {
	replicateModel := config.ResolveModel(cfg, opts.modelKey, curds.ProviderReplicate)
	rawDirect := curds.IsElevenLabsDirectTTSModel(opts.modelKey) || curds.IsElevenLabsDirectMusicModel(opts.modelKey)
	tts := curds.IsTTSElevenLabsModel(replicateModel) || curds.IsElevenLabsDirectTTSModel(opts.modelKey)
	music := curds.IsMusicModel(replicateModel) || curds.IsElevenLabsDirectMusicModel(opts.modelKey)
	ttsModel := strings.TrimSpace(opts.ttsModel)
	switch {
	case !tts && !music:
		if ttsModel != "" {
			return &usageError{err: errors.New("-tts-model is only supported by -model tts-elevenlabs (the direct ElevenLabs route)")}
		}
		return nil
	case music && ttsModel != "":
		return &usageError{err: errors.New("-tts-model applies to -model tts-elevenlabs, not -model music")}
	case ttsModel != "" && !curds.IsElevenLabsDirectTTSModel(ttsModel):
		return &usageError{err: fmt.Errorf("-tts-model %q is not an ElevenLabs text-to-speech model id (e.g. %s, eleven_v3, eleven_multilingual_v2)", ttsModel, curds.DefaultElevenLabsTTSModel)}
	}

	var reason string
	switch {
	case (flagWasSet("provider") || cfg.Provider != "") && opts.provider == curds.ProviderElevenLabs:
		reason = "-provider elevenlabs"
	case flagWasSet("provider") || cfg.Provider != "":
		if opts.provider != curds.ProviderReplicate {
			// Any other provider fails the provider/model pair check next.
			return nil
		}
		logger.info("elevenlabs.route", "route", "replicate", "model", replicateModel, "reason", "-provider replicate")
		if ttsModel != "" {
			return &usageError{err: errors.New("-tts-model needs the direct ElevenLabs route; Replicate's elevenlabs/v3 has a fixed model (drop -provider replicate)")}
		}
		return nil
	case opts.provider == curds.ProviderOpenRouter:
		if ttsModel != "" {
			return &usageError{err: errors.New("-tts-model requires the direct ElevenLabs route; use -model elevenlabs/eleven-v4 with -provider openrouter")}
		}
		logger.info("elevenlabs.route", "route", "openrouter", "model",
			config.ResolveModel(cfg, opts.modelKey, curds.ProviderOpenRouter), "reason", "selected OpenRouter route")
		return nil
	case rawDirect:
		reason = "elevenlabs model id"
	case config.ResolveToken(curds.ProviderElevenLabs, cfg, dotenv, os.Getenv) != "":
		reason = "elevenlabs token"
	default:
		logger.info("elevenlabs.route", "route", "replicate", "model", replicateModel, "reason", "no elevenlabs token")
		if ttsModel != "" {
			return &usageError{err: fmt.Errorf("-tts-model needs the direct ElevenLabs route: set [tokens] elevenlabs in %s or ELEVENLABS_API_KEY", cfg.Path)}
		}
		return nil
	}

	model := curds.DefaultElevenLabsMusicModel
	switch {
	case tts && ttsModel != "":
		model = ttsModel
	case rawDirect:
		model = curds.CanonicalModel(opts.modelKey)
	case tts:
		model = curds.DefaultElevenLabsTTSModel
	}
	opts.provider = curds.ProviderElevenLabs
	opts.directModel = model
	logger.info("elevenlabs.route", "route", "direct", "model", model, "reason", reason)
	return nil
}

// validateAudioFlags enforces the audio contract before any network call: an
// mp3/wav output needs an audio model, -lyrics belongs to -model music-vocal,
// -duration has to sit inside the model's own range, and the TTS delivery
// flags (voice, emotion, speed, pitch, instructions, stability, style) belong
// to a text-to-speech model. Each failure is a usage error (exit 2) naming the
// flag.
func validateAudioFlags(model string, opts *cliOptions) error {
	if !curds.IsTTSModel(model) && hasTTSFlags(opts) {
		return errors.New("-voice, -emotion, -speed, -pitch, -instructions, -stability, -style, -similarity, and -speaker-boost need a text-to-speech model: pass -model tts, -model tts-elevenlabs, or -model tts-openai")
	}
	if !curds.IsAudioModel(model) {
		if opts.outputFormat == "mp3" || opts.outputFormat == "wav" {
			return fmt.Errorf("-output-format %s needs an audio model: pass -model music, -model music-vocal, -model sfx, or a text-to-speech model", opts.outputFormat)
		}
		if strings.TrimSpace(opts.lyrics) != "" {
			return errors.New("-lyrics is only supported by -model music-vocal")
		}
		return nil
	}
	if curds.IsTTSModel(model) {
		return validateTTSFlags(model, opts)
	}
	if strings.TrimSpace(opts.lyrics) != "" && !curds.IsMusicVocalModel(model) {
		return fmt.Errorf("-lyrics is only supported by -model music-vocal (%s renders instrumentals)", model)
	}
	switch {
	case curds.IsMusicModel(model):
		if opts.duration != 0 && (opts.duration < 5 || opts.duration > 300) {
			return fmt.Errorf("-duration must be 5-300 seconds for -model music, got %g", opts.duration)
		}
	case curds.IsElevenLabsDirectMusicModel(model):
		if opts.duration != 0 && (opts.duration < curds.MinElevenLabsMusicSeconds || opts.duration > curds.MaxElevenLabsMusicSeconds) {
			return fmt.Errorf("-duration must be %d-%d seconds for -model music on the direct ElevenLabs route, got %g",
				curds.MinElevenLabsMusicSeconds, curds.MaxElevenLabsMusicSeconds, opts.duration)
		}
	case curds.IsSFXModel(model):
		if opts.duration != 0 && (opts.duration < 1 || opts.duration > 190) {
			return fmt.Errorf("-duration must be 1-190 seconds for -model sfx, got %g", opts.duration)
		}
	case curds.IsMusicVocalModel(model):
		if opts.duration != 0 && opts.duration < 1 {
			return fmt.Errorf("-duration must be at least 1 second for -model music-vocal, got %g", opts.duration)
		}
	}
	return nil
}

// hasTTSFlags reports whether the caller passed any of the TTS-only flags.
// -stability / -style / -similarity are detected by flag presence because 0 is
// a valid value for each.
func hasTTSFlags(opts *cliOptions) bool {
	return strings.TrimSpace(opts.voice) != "" || strings.TrimSpace(opts.emotion) != "" ||
		opts.speed != 0 || opts.pitch != 0 || strings.TrimSpace(opts.instructions) != "" ||
		flagWasSet("stability") || flagWasSet("style") || opts.similaritySet || opts.speakerBoostSet
}

// validateTTSFlags checks the text-to-speech contract per model: miniMax's
// emotion/speed/pitch, ElevenLabs' stability/style, and OpenAI's
// instructions (gpt-4o-mini-tts only). Voices are validated against the
// model's enum (MiniMax voice ids are free-form, so cloned ids work), and the
// per-model text cap is enforced before any request.
func validateTTSFlags(model string, opts *cliOptions) error {
	if opts.provider == curds.ProviderOpenRouter && curds.IsTTSElevenLabsModel(model) {
		model = "eleven_v3"
	} else if opts.provider == curds.ProviderOpenRouter {
		model = curds.CanonicalModel(model)
	}
	if opts.duration != 0 {
		return errors.New("-duration is only supported by the music and sfx models; text-to-speech runs as long as the text")
	}
	if flagWasSet("instrumental") {
		return errors.New("-instrumental is only supported by the music models")
	}
	if strings.TrimSpace(opts.lyrics) != "" {
		return errors.New("-lyrics is only supported by -model music-vocal")
	}
	if (opts.similaritySet || opts.speakerBoostSet) && !curds.IsElevenLabsDirectTTSModel(model) {
		return errors.New("-similarity and -speaker-boost need the direct ElevenLabs route: -model tts-elevenlabs with an elevenlabs token (ELEVENLABS_API_KEY or [tokens] elevenlabs)")
	}
	textLen := utf8.RuneCountInString(opts.prompt)
	switch {
	case curds.IsTTSGeminiModel(model):
		// -1 is the flag's "model default" sentinel, so any value at or above
		// zero means the caller asked for stability/style.
		if opts.stability >= 0 || opts.style >= 0 {
			return errors.New("-stability and -style are only supported by -model tts-elevenlabs")
		}
		if opts.emotion != "" {
			return errors.New("-emotion is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.pitch != 0 {
			return errors.New("-pitch is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.speed != 0 {
			return errors.New("-speed is not supported by -model tts (Gemini 3.1 Flash TTS); steer pace with -instructions")
		}
		if opts.voice != "" && !curds.GeminiTTSVoices[opts.voice] {
			return fmt.Errorf("-voice %q is not a valid -model tts voice (valid: %s)", opts.voice, curds.SortedNames(curds.GeminiTTSVoices))
		}
		if len(opts.prompt) > curds.MaxGeminiTTSBytes {
			return fmt.Errorf("text is %d bytes; -model tts accepts at most %d", len(opts.prompt), curds.MaxGeminiTTSBytes)
		}
		if len(opts.instructions) > curds.MaxGeminiTTSBytes {
			return fmt.Errorf("-instructions is %d bytes; -model tts accepts at most %d", len(opts.instructions), curds.MaxGeminiTTSBytes)
		}
	case curds.IsTTSSpeechModel(model):
		if opts.instructions != "" {
			return errors.New("-instructions is only supported by -model tts (Gemini 3.1 Flash TTS) and -model tts-openai (gpt-4o-mini-tts)")
		}
		if flagWasSet("stability") || flagWasSet("style") {
			return errors.New("-stability and -style are only supported by -model tts-elevenlabs")
		}
		if opts.emotion != "" && !curds.MinimaxTTSEmotions[opts.emotion] {
			return fmt.Errorf("-emotion must be one of %s, got %q", curds.SortedNames(curds.MinimaxTTSEmotions), opts.emotion)
		}
		if opts.speed != 0 && (opts.speed < 0.5 || opts.speed > 2) {
			return fmt.Errorf("-speed must be 0.5-2 for -model tts-minimax, got %g", opts.speed)
		}
		if opts.pitch < -12 || opts.pitch > 12 {
			return fmt.Errorf("-pitch must be -12..12 for -model tts-minimax, got %d", opts.pitch)
		}
		if textLen > curds.MaxTTSTextChars {
			return fmt.Errorf("text is %d characters; -model tts-minimax accepts at most %d", textLen, curds.MaxTTSTextChars)
		}
	case curds.IsTTSElevenLabsModel(model):
		if opts.instructions != "" {
			return errors.New("-instructions is only supported by -model tts (Gemini 3.1 Flash TTS) and -model tts-openai (gpt-4o-mini-tts)")
		}
		if opts.emotion != "" {
			return errors.New("-emotion is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.pitch != 0 {
			return errors.New("-pitch is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.speed != 0 && (opts.speed < 0.7 || opts.speed > 1.2) {
			return fmt.Errorf("-speed must be 0.7-1.2 for -model tts-elevenlabs, got %g", opts.speed)
		}
		if opts.stability > 1 {
			return fmt.Errorf("-stability must be 0-1 for -model tts-elevenlabs, got %g", opts.stability)
		}
		if opts.style > 1 {
			return fmt.Errorf("-style must be 0-1 for -model tts-elevenlabs, got %g", opts.style)
		}
		if opts.voice != "" && !curds.ElevenLabsTTSVoices[opts.voice] {
			return fmt.Errorf("-voice %q is not a valid -model tts-elevenlabs voice on Replicate (valid: %s; any voice id works on the direct ElevenLabs route)", opts.voice, curds.SortedNames(curds.ElevenLabsTTSVoices))
		}
	case curds.IsElevenLabsDirectTTSModel(model):
		// Any voice id or account voice name: the provider resolves names.
		if opts.instructions != "" {
			return errors.New("-instructions is not supported on the direct ElevenLabs route; put audio tags such as [whispers] in the text instead")
		}
		if opts.emotion != "" {
			return errors.New("-emotion is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.pitch != 0 {
			return errors.New("-pitch is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		var similarity *float64
		if opts.similaritySet {
			similarity = &opts.similarity
		}
		if err := curds.CheckElevenLabsVoiceSettings(model, sentinelFloat(opts.stability), similarity,
			sentinelFloat(opts.style), opts.speed, opts.speakerBoostSet); err != nil {
			return err
		}
		if max := curds.ElevenLabsMaxChars(model); max > 0 && textLen > max {
			return fmt.Errorf("text is %d characters; %s accepts at most %d", textLen, model, max)
		}
	case curds.IsOpenAITTSModel(model):
		if opts.emotion != "" {
			return errors.New("-emotion is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if opts.pitch != 0 {
			return errors.New("-pitch is only supported by -model tts-minimax (MiniMax Speech 2.8 HD)")
		}
		if flagWasSet("stability") || flagWasSet("style") {
			return errors.New("-stability and -style are only supported by -model tts-elevenlabs")
		}
		if opts.speed != 0 && (opts.speed < 0.25 || opts.speed > 4) {
			return fmt.Errorf("-speed must be 0.25-4 for -model tts-openai, got %g", opts.speed)
		}
		if opts.voice != "" && !curds.OpenAITTSVoices[opts.voice] {
			return fmt.Errorf("-voice %q is not a valid OpenAI speech voice (valid: %s)", opts.voice, curds.SortedNames(curds.OpenAITTSVoices))
		}
		if opts.instructions != "" && !curds.IsOpenAITTSMiniModel(model) {
			return fmt.Errorf("-instructions is only supported by gpt-4o-mini-tts, not %s", model)
		}
		if textLen > curds.MaxOpenAITTSChars {
			return fmt.Errorf("text is %d characters; -model tts-openai accepts at most %d", textLen, curds.MaxOpenAITTSChars)
		}
	}
	return nil
}

func flagWasSet(name string) bool {
	seen := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			seen = true
		}
	})
	return seen
}

func envVarFor(provider string) string {
	switch provider {
	case "openai":
		return "OPENAI_API_KEY"
	case "openrouter":
		return "OPENROUTER_API_KEY"
	case "replicate":
		return "REPLICATE_API_TOKEN"
	case "xai":
		return "XAI_API_KEY"
	case "elevenlabs":
		return "ELEVENLABS_API_KEY"
	}
	return "(unknown)"
}

func fallback(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func tuiReason(noPrompt, noToken, noProvider bool) string {
	parts := []string{}
	if noProvider {
		parts = append(parts, "no_provider")
	}
	if noToken {
		parts = append(parts, "no_token")
	}
	if noPrompt {
		parts = append(parts, "no_prompt")
	}
	return strings.Join(parts, ",")
}

// ============================================================================
// CLI logger — uses the shared formatter so library and CLI events look
// identical and TTY/color detection is in one place.
// ============================================================================

type logfmtLogger struct {
	w     io.Writer
	color bool
}

func newLogger(w io.Writer) *logfmtLogger {
	return &logfmtLogger{w: w, color: curds.IsTerminalWriter(w)}
}

func (l *logfmtLogger) info(event string, kv ...any)  { l.write("info", event, kv...) }
func (l *logfmtLogger) error(event string, kv ...any) { l.write("error", event, kv...) }

func (l *logfmtLogger) write(level, event string, kv ...any) {
	if l == nil || l.w == nil {
		return
	}
	fmt.Fprint(l.w, curds.FormatLogLine(level, event, kv, l.color))
}
