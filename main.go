package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/desktop"
	"token-monitor-turzx/internal/diagnostics"
	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hub"
	"token-monitor-turzx/internal/localusage"
	"token-monitor-turzx/internal/presence"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/styles"
	"token-monitor-turzx/internal/turzx"
	"token-monitor-turzx/internal/updates"
	"token-monitor-turzx/internal/usage"
)

//go:embed all:frontend/dist
var webAssets embed.FS

//go:embed build/app.json
var configJSON []byte

//go:embed themes/gauges/* themes/bars/* themes/services/*/*
var embeddedThemes embed.FS

// Fixed at build time through -ldflags -X (see scripts/build.mjs): the release CI sets
// the version from the tag, and the desktop E2E also sets a local update source.
// An empty value keeps the one in build/app.json.
var buildVersion, buildUpdateSource, buildUpdatePublicKey string

type appConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Executable      string `json:"executable"`
	Version         string `json:"version"`
	UpdateSource    string `json:"updateSource"`
	UpdatePublicKey string `json:"updatePublicKey"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "起動できません:", err)
		showStartupFailure()
		os.Exit(1)
	}
}

func run() error {
	var cfg appConfig
	if err := json.Unmarshal(configJSON, &cfg); err != nil {
		return err
	}
	for target, value := range map[*string]string{&cfg.Version: buildVersion, &cfg.UpdateSource: buildUpdateSource, &cfg.UpdatePublicKey: buildUpdatePublicKey} {
		if value != "" {
			*target = value
		}
	}
	if cfg.ID == "" || cfg.Name == "" {
		return fmt.Errorf("build/app.json: id and name are required")
	}
	if _, err := updates.CompareVersion(cfg.Version, "0.0.0"); err != nil {
		return err
	}
	dir := os.Getenv("WAILS_DATA_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(base, cfg.ID)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("WAILS_DATA_DIR must be absolute")
	}
	logger, logs, err := diagnostics.Open(filepath.Join(dir, "logs"), production)
	diagnosticsAvailable := err == nil
	if err != nil {
		// Diagnostics must not prevent useful operation. This fallback is
		// explicit and visible; it never substitutes business data.
		logger = slog.Default()
		logger.Warn("診断ログを保存できません。標準エラー出力を使用します。", "cause", err)
	} else {
		defer logs.Close()
	}
	logger.Info("starting", "version", cfg.Version, "os", runtime.GOOS, "arch", runtime.GOARCH, "server", serverMode)
	root, err := fs.Sub(webAssets, "frontend/dist")
	if err != nil {
		return err
	}
	port, err := serverPort()
	if err != nil {
		return err
	}
	state := &appstate.State{}
	var app *application.App
	var windowMu sync.Mutex
	var window *application.WebviewWindow
	var windowOpen atomic.Bool
	emit := func(name string, data any) {
		if app != nil && (serverMode || windowOpen.Load()) {
			app.Event.Emit(name, data)
		}
	}
	controls := &desktop.Controls{Emit: emit}

	configChanged := make(chan struct{}, 1)
	notifyConfigChanged := func() {
		select {
		case configChanged <- struct{}{}:
		default:
		}
	}

	deviceMonitor := turzx.NewMonitor(func() {
		notifyConfigChanged()
		emit("settings:changed", nil)
	})
	settingsService := settings.New(filepath.Join(dir, "settings.json"), cfg.ID, deviceMonitor.List, logger)
	info := desktop.Info{Name: cfg.Name, Version: cfg.Version, AppID: cfg.ID, Server: serverMode, UpdateConfigured: cfg.UpdateSource != "" && cfg.UpdatePublicKey != "", DiagnosticsAvailable: diagnosticsAvailable}
	appService := desktop.New(info, state, controls, logger)
	styleService := styles.New(filepath.Join(dir, "styles"), logger)
	updateConfig := updates.Config{
		AppID: cfg.ID, Version: cfg.Version, Arch: runtime.GOARCH, Source: cfg.UpdateSource, PublicKey: cfg.UpdatePublicKey,
		CacheDir: filepath.Join(dir, "updates"), Enabled: runtime.GOOS == "windows" && !serverMode,
	}
	updateService := updates.New(updateConfig, state, logger, emit, updates.LaunchInstaller, controls.ApproveQuit)
	usageState := usage.NewState()

	themesSub, err := fs.Sub(embeddedThemes, "themes")
	if err != nil {
		return err
	}
	renderer, err := display.NewSVGRenderer(themesSub, func(id string) (map[string][]byte, error) {
		return styles.ReadFiles(styleService, id)
	})
	if err != nil {
		return fmt.Errorf("initialize resvg renderer: %w", err)
	}
	defer renderer.Close()
	renderer.SetPreviewActive(func() bool { return serverMode || windowOpen.Load() })

	displayService := &display.Service{
		State:  usageState,
		Logger: logger,
		Cycle: func() (bool, time.Duration) {
			on, seconds := settings.CycleSetting(settingsService)
			return on, cycleEvery(seconds)
		},
		Hidden:        func() ([]string, error) { return settings.HiddenLimits(settingsService) },
		Show:          func(keys []string, shown bool) error { return settings.SetLimitsShown(settingsService, keys, shown) },
		ShiftEvery:    shiftInterval(),
		ConfigChanged: configChanged,
		Renderer:      renderer,
		RecordFrames:  serverMode || os.Getenv("WAILS_WEBVIEW_DEBUG_PORT") != "",
	}
	builtins := renderer.BuiltinThemes()
	settings.ConfigureDisplay(settingsService, builtins)
	styles.Configure(styleService, builtins, func(id string, remove func() error) error {
		return settings.DeleteStyle(settingsService, id, remove)
	}, func() {
		renderer.InvalidateExternals()
		notifyConfigChanged()
		emit("styles:changed", nil)
	})
	styles.ConfigureValidator(styleService, func(files map[string][]byte) error {
		_, validateErr := renderer.ValidateThemeFiles(files)
		return validateErr
	})
	settings.ConfigureCatalog(settingsService, func(selected string) (map[string]display.Theme, error) {
		return styles.Catalog(styleService, selected)
	})
	displayService.PreviewConfiguration = func(id string) (display.Configuration, error) {
		return settings.PreviewConfiguration(settingsService, id)
	}
	displayService.Configuration = func() (display.Configuration, error) {
		config, err := settings.DisplayConfiguration(settingsService)
		config.CycleEvery = cycleEvery(config.CycleSeconds)
		return config, err
	}
	displayService.RecoverStyle = func(failed display.Configuration, failure *display.StyleFailure, validate func(display.Configuration) error) (bool, error) {
		changed, err := settings.RecoverStyle(settingsService, failed, failure, validate)
		if changed && failure.Loading {
			emit("styles:changed", nil)
		}
		return changed, err
	}

	output := display.NewOutput(displayService.Configuration, logger)
	output.Redraw = usageState.Touch
	output.DeviceChanged = deviceMonitor.Changed()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	openWindow := func() {
		windowMu.Lock()
		existing := window
		windowMu.Unlock()
		if existing != nil {
			existing.Show()
			existing.Restore()
			existing.Focus()
			return
		}
		title := cfg.Name + " v" + cfg.Version
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title: title, Width: 1330, Height: 880, URL: "/",
			Windows: application.WindowsWindow{Theme: application.Dark},
		})
		w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			windowMu.Lock()
			if window == w {
				window = nil
			}
			windowMu.Unlock()
			windowOpen.Store(false)
			controls.Ready.Store(false)
		})
		windowMu.Lock()
		window = w
		windowMu.Unlock()
		windowOpen.Store(true)
		w.Show()
		w.Focus()
	}

	options := application.Options{
		Name: cfg.Name, Description: "利用状況を TURZX に表示する常駐アプリ", Logger: logger,
		Assets:       application.AssetOptions{Handler: application.BundledAssetFileServer(root), DisableLogging: true},
		Services:     []application.Service{application.NewService(settingsService), application.NewService(appService), application.NewService(styleService), application.NewService(updateService), application.NewService(displayService)},
		MarshalError: fault.Marshal,
		ShouldQuit:   controls.ShouldQuit,
		OnShutdown: func() {
			stop()
			if !serverMode {
				output.Wait()
			}
		},
		Server: application.ServerOptions{Host: "127.0.0.1", Port: port},
		Windows: application.WindowsOptions{
			WebviewUserDataPath:           filepath.Join(dir, "webview"),
			DisableQuitOnLastWindowClosed: true,
		},
	}
	if port := os.Getenv("WAILS_WEBVIEW_DEBUG_PORT"); port != "" && !production {
		// Development only: lets Playwright CLI attach to the WebView2 over CDP.
		options.Windows.AdditionalBrowserArgs = []string{"--remote-debugging-port=" + port}
	}
	if !serverMode {
		// A deterministic per-product key, not a secret or an updater key.
		key := sha256.Sum256([]byte(cfg.ID + ":single-instance"))
		options.SingleInstance = &application.SingleInstanceOptions{UniqueID: cfg.ID, EncryptionKey: key, OnSecondInstanceLaunch: func(application.SecondInstanceData) {
			application.InvokeSync(openWindow)
		}}
	}
	app = application.New(options)
	sink := func(display.Frame) {}
	if !serverMode {
		go deviceMonitor.Run(ctx)
		go output.Run(ctx)
		sink = output.Submit
	}
	settingsService.OnDisplaySaved = func() {
		notifyConfigChanged()
		usageState.Touch()
		emit("settings:changed", nil)
	}
	settingsService.OnStyleNotice = func() { emit("styles:changed", nil) }
	// The server build is for tests, which cannot press keys, so it never counts idle time as away.
	conditions := presence.New(func(away bool) { display.SetAway(displayService, away) })
	idleAfter := func() int { return settings.AwayMinutesSetting(settingsService) * 60 }
	if serverMode {
		idleAfter = func() int { return math.MaxInt32 }
	}
	go presence.Watch(ctx, conditions, idleAfter)
	sourceChanged := make(chan struct{}, 1)
	settingsService.OnSaved = func() {
		notifyConfigChanged()
		emit("settings:changed", nil)
		select {
		case sourceChanged <- struct{}{}:
		default:
		}
	}
	go display.RunPresentation(ctx, displayService, renderer, redrawInterval(), sink, emit)
	go runUsageSource(ctx, settingsService, usageState, logger, sourceChanged, dir)
	updateReady := func(string) {}
	if !serverMode {
		// The app lives in the task tray with zero WebView2 processes until the window is opened.
		if slices.Contains(os.Args[1:], "--show") {
			// The installer's launch option: show the window once, for the first use.
			app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
				application.InvokeSync(openWindow)
			})
		}
		menu := application.NewMenu()
		update := menu.Add("").SetHidden(true)
		menu.Add("Open").OnClick(func(*application.Context) { application.InvokeSync(openWindow) })
		menu.AddSeparator()
		menu.Add("Exit").OnClick(func(*application.Context) {
			// Exit from the tray quits without a dialogue unless work is in progress.
			if err := state.PrepareExit(); err != nil {
				application.InvokeSync(openWindow)
				emit(desktop.CloseRequested, nil)
				return
			}
			controls.ApproveQuit()
			app.Quit()
		})
		tray := app.SystemTray.New()
		tray.SetTooltip(cfg.Name)
		tray.SetMenu(menu)
		tray.OnClick(func() { application.InvokeSync(openWindow) })
		setUpdate := func(label string) {
			application.InvokeSync(func() {
				update.SetLabel(label).SetHidden(label == "")
				// The Windows tray builds its popup when the menu is set.
				tray.SetMenu(menu)
			})
		}
		update.OnClick(func(*application.Context) {
			// Same path as the window's button; a failure keeps the app running.
			if err := updateService.Apply(); err != nil {
				setUpdate("")
				application.InvokeSync(openWindow)
				return
			}
			app.Quit()
		})
		updateReady = func(version string) { setUpdate("Update and restart (v" + version + ")") }
	}
	{
		if serverMode {
			// Server mode has no tray and never emits ApplicationStarted.
			go updates.Run(ctx, updateService, updateReady)
		} else {
			// The tray menu can be rebuilt only once the application is running.
			app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
				go updates.Run(ctx, updateService, updateReady)
			})
		}
	}
	return app.Run()
}

func runUsageSource(ctx context.Context, service *settings.Service, state *usage.State, logger *slog.Logger, changed <-chan struct{}, dataDir string) {
	for {
		source, err := settings.Source(service)
		var cancel context.CancelFunc
		var done chan struct{}
		if err != nil {
			logger.Warn("usage_source_unavailable", "cause", err)
		} else {
			state.SetSource(source)
			child, stop := context.WithCancel(ctx)
			cancel, done = stop, make(chan struct{})
			go func() {
				defer close(done)
				if source == "Hub" {
					hub.New(func() (string, string, error) { return settings.Connection(service) }, state, logger).Run(child)
				} else {
					path, err := os.Executable()
					if err != nil {
						logger.Warn("local_usage_unavailable", "cause", err)
						return
					}
					localusage.New(filepath.Join(filepath.Dir(path), "tokscale.exe"), filepath.Join(dataDir, "tokscale"), filepath.Join(dataDir, "local-scan.json"), localIntervals(), state, logger).Run(child)
				}
			}()
		}
		select {
		case <-ctx.Done():
			if cancel != nil {
				cancel()
				<-done
			}
			return
		case <-changed:
			if cancel != nil {
				cancel()
				<-done
			}
		}
	}
}

// shortIntervals lets the E2E tests shorten the app's waits so that they do not wait for real time.
// Only the server build, which the tests use, reads it.
func shortIntervals() bool {
	return serverMode && os.Getenv("WAILS_TEST_INTERVALS") == "short"
}

// localIntervals are the waits of local reading.
func localIntervals() localusage.Intervals {
	if shortIntervals() {
		return localusage.Intervals{Settle: 200 * time.Millisecond, Graph: time.Second, Poll: time.Second, Limits: time.Second, MaxSyncDelay: 4 * time.Second}
	}
	return localusage.DefaultIntervals
}

// cycleEvery is how long each page stays for the saved seconds; the E2E tests wait a tenth of it.
func cycleEvery(seconds int) time.Duration {
	if shortIntervals() {
		return time.Duration(seconds) * 100 * time.Millisecond
	}
	return time.Duration(seconds) * time.Second
}

// redrawInterval is the longest time between two images, which keeps the time until reset current.
func redrawInterval() time.Duration {
	if shortIntervals() {
		return time.Second
	}
	return time.Minute
}

// shiftInterval is how long the TURZX image stays at one offset against burn-in.
func shiftInterval() time.Duration {
	if shortIntervals() {
		return time.Second
	}
	return 3 * time.Minute
}

func serverPort() (int, error) {
	if s := os.Getenv("WAILS_SERVER_PORT"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65536 {
			return n, nil
		}
		return 0, fmt.Errorf("invalid WAILS_SERVER_PORT")
	}
	return 34115, nil
}
