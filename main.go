package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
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

	"token-monitor-turzx/internal/analytics"
	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/desktop"
	"token-monitor-turzx/internal/diagnostics"
	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hub"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubupstream"
	"token-monitor-turzx/internal/localusage"
	"token-monitor-turzx/internal/notifications"
	"token-monitor-turzx/internal/presence"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/styles"
	"token-monitor-turzx/internal/tray"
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
	if handled, err := backgroundCommand(cfg); handled {
		// A service has no interactive desktop. Installers wait for our exit
		// code and report failures in their own UI.
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return nil
	}
	dir := os.Getenv("WAILS_DATA_DIR")
	if dir == "" {
		var err error
		dir, err = defaultDataDirectory(cfg.ID)
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("WAILS_DATA_DIR must be absolute")
	}
	logger, logs, err := diagnostics.Open(filepath.Join(dir, "logs"), production)
	diagnosticsAvailable := err == nil
	if err != nil {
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
	var widgetWin *application.WebviewWindow
	var popoverWin *application.WebviewWindow
	var windowOpen atomic.Bool
	var widgetOpen atomic.Bool
	var popoverOpen atomic.Bool

	anyUIOpen := func() bool {
		return serverMode || windowOpen.Load() || widgetOpen.Load() || popoverOpen.Load()
	}
	emit := func(name string, data any) {
		if app != nil && anyUIOpen() {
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
	if serverMode && os.Getenv("WAILS_UI_MOCK") == "1" {
		info.UIMock = true
		info.Version = "2.0.8"
	}
	appService := desktop.New(info, state, controls, logger)
	styleService := styles.New(filepath.Join(dir, "styles"), logger)
	updateConfig := updates.Config{
		AppID: cfg.ID, Version: cfg.Version, Arch: runtime.GOARCH, Source: cfg.UpdateSource, PublicKey: cfg.UpdatePublicKey,
		CacheDir: filepath.Join(dir, "updates"), Enabled: runtime.GOOS == "windows" && !serverMode,
	}
	var refreshUpdateMenu func(updates.Status)
	updateService := updates.New(updateConfig, state, logger, func(name string, data any) {
		emit(name, data)
		if status, ok := data.(updates.Status); ok && refreshUpdateMenu != nil {
			refreshUpdateMenu(status)
		}
	}, func(path string) error {
		// Sample the main window at handoff, including for remote updates.
		showMain := application.InvokeSyncWithResult(func() bool {
			windowMu.Lock()
			w := window
			windowMu.Unlock()
			return w != nil && w.IsVisible() && !w.IsMinimised()
		})
		return updates.LaunchInstaller(path, showMain)
	}, controls.ApproveQuit)
	var quitAfterUpdate func()
	if updateConfig.Enabled {
		quitAfterUpdate = func() { app.Quit() }
	}
	networkUpdates := fleet.NewService(updateService, cfg.Version, quitAfterUpdate)
	usageState := usage.NewState()

	alertEngine := notifications.Open(filepath.Join(dir, "notification-state.json"), func(ev notifications.Event) {
		if !serverMode && runtime.GOOS == "windows" {
			notifications.SendWindowsToast(cfg.ID, ev)
		}
		emit("notifications:changed", nil)
	}, logger)
	analyticsService := analytics.New(usageState, alertEngine)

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
	renderer.SetPreviewActive(anyUIOpen)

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

	showMain := func(route string) {
		windowMu.Lock()
		existing := window
		windowMu.Unlock()
		if existing != nil {
			existing.Show()
			existing.Restore()
			existing.Focus()
			if route != "" {
				existing.EmitEvent("main:navigate", route)
			}
			return
		}
		if route == "" {
			route = "/dashboard"
		}
		title := cfg.Name + " v" + cfg.Version
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title: title, Width: 1330, Height: 880, URL: "/#" + route,
			Frameless: true,
			Windows:   application.WindowsWindow{Theme: application.Dark},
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

	openWindow := func() { showMain("") }
	openPopover := func() {
		windowMu.Lock()
		existing := popoverWin
		windowMu.Unlock()
		if existing != nil {
			existing.Show()
			existing.Focus()
			return
		}
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Title: "Token Dashboard — Quick Summary", Width: 380, Height: 440, URL: "/#/popover",
			AlwaysOnTop: true,
			Windows:     application.WindowsWindow{Theme: application.Dark},
		})
		w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
			windowMu.Lock()
			if popoverWin == w {
				popoverWin = nil
			}
			windowMu.Unlock()
			popoverOpen.Store(false)
		})
		windowMu.Lock()
		popoverWin = w
		windowMu.Unlock()
		popoverOpen.Store(true)
		w.Show()
		w.Focus()
	}

	var refreshMiniMenu func(bool)
	syncWidgetWindow := func() {
		if serverMode || app == nil {
			return
		}
		wCfg := settings.WidgetSetting(settingsService)
		refreshMiniMenu(wCfg.Enabled)
		windowMu.Lock()
		existing := widgetWin
		windowMu.Unlock()
		if !wCfg.Enabled {
			if existing != nil {
				existing.Close()
			}
			return
		}
		if existing != nil {
			existing.SetAlwaysOnTop(!wCfg.Unpinned)
			return
		}
		width, height := 296, 432
		if wCfg.Width >= 264 && wCfg.Height >= 192 {
			width, height = wCfg.Width, wCfg.Height
		}
		opts := application.WebviewWindowOptions{
			Title: "Token Dashboard Widget", Width: width, Height: height, URL: "/#/widget",
			MinWidth: 264, MinHeight: 192,
			AlwaysOnTop: !wCfg.Unpinned,
			Frameless:   true,
			// The main window owns the single taskbar button; Mini mode stays reachable from the tray.
			Windows: application.WindowsWindow{Theme: application.Dark, WindowDidMoveDebounceMS: 350, HiddenOnTaskbar: true},
		}
		if screen := app.Screen.GetPrimary(); screen != nil {
			area := screen.WorkArea
			opts.InitialPosition = application.WindowXY
			opts.X, opts.Y = area.X+area.Width-opts.Width-16, area.Y+16
		}
		if wCfg.X != nil && wCfg.Y != nil {
			// Only restore if the drag handle is still on a connected screen.
			for _, screen := range app.Screen.GetAll() {
				area := screen.WorkArea
				x, y := *wCfg.X+opts.Width/2, *wCfg.Y+12
				if x >= area.X && x < area.X+area.Width && y >= area.Y && y < area.Y+area.Height {
					opts.InitialPosition = application.WindowXY
					opts.X = max(area.X, min(*wCfg.X, area.X+area.Width-width))
					opts.Y = max(area.Y, min(*wCfg.Y, area.Y+area.Height-height))
					break
				}
			}
		}
		w := app.Window.NewWithOptions(opts)
		var pendingBounds *time.Timer
		saveBounds := func(*application.WindowEvent) {
			x, y := w.Position()
			width, height := w.Size()
			if width < 264 || height < 192 {
				return
			}
			windowMu.Lock()
			defer windowMu.Unlock()
			if pendingBounds != nil {
				pendingBounds.Stop()
			}
			pendingBounds = time.AfterFunc(250*time.Millisecond, func() {
				windowMu.Lock()
				active := widgetWin == w
				windowMu.Unlock()
				if !active {
					return
				}
				if err := settings.SaveWidgetBounds(settingsService, x, y, width, height); err != nil {
					logger.Warn("widget_bounds_save_failed")
				}
			})
		}
		w.OnWindowEvent(events.Common.WindowDidMove, saveBounds)
		w.OnWindowEvent(events.Common.WindowDidResize, saveBounds)
		w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			if !controls.Approved.Load() {
				if err := settings.SetWidgetEnabled(settingsService, false); err != nil {
					logger.Warn("widget_close_failed")
					e.Cancel()
					return
				}
			}
			windowMu.Lock()
			if widgetWin == w {
				widgetWin = nil
				widgetOpen.Store(false)
			}
			windowMu.Unlock()
			if !controls.Approved.Load() {
				emit("settings:changed", nil)
				application.InvokeAsync(func() { refreshMiniMenu(false) })
			}
		})
		windowMu.Lock()
		widgetWin = w
		windowMu.Unlock()
		widgetOpen.Store(true)
		w.Show()
	}

	options := application.Options{
		Name: cfg.Name, Description: "AI利用状況を収集・集約・表示する常駐アプリ", Logger: logger,
		Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(root), DisableLogging: true},
		Services: []application.Service{
			application.NewService(settingsService),
			application.NewService(appService),
			application.NewService(styleService),
			application.NewService(updateService),
			application.NewService(networkUpdates),
			application.NewService(displayService),
			application.NewService(analyticsService),
		},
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
		options.Windows.AdditionalBrowserArgs = []string{"--remote-debugging-port=" + port}
	}
	if !serverMode {
		key := sha256.Sum256([]byte(cfg.ID + ":single-instance"))
		options.SingleInstance = &application.SingleInstanceOptions{UniqueID: cfg.ID, EncryptionKey: key, OnSecondInstanceLaunch: func(application.SecondInstanceData) {
			application.InvokeSync(openWindow)
		}}
	}
	app = application.New(options)
	if !serverMode {
		settingsService.WriteClipboard = app.Clipboard.SetText
	} else if shortIntervals() {
		// E2E servers must never write test credentials to the user's clipboard.
		settingsService.WriteClipboard = func(string) bool { return true }
	}
	sink := func(display.Frame) {}
	if !serverMode {
		go func() {
			if err := deviceMonitor.Run(ctx); err != nil {
				logger.Error("turzx_monitor_failed", "cause", err)
			}
		}()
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
	notifySourceChanged := func() {
		usageState.InvalidateConnection()
		select {
		case sourceChanged <- struct{}{}:
		default:
		}
	}
	settingsService.OnSaved = func() {
		notifyConfigChanged()
		emit("settings:changed", nil)
		notifySourceChanged()
	}
	settingsService.OnRolesSaved = func() {
		emit("settings:changed", nil)
		notifySourceChanged()
	}
	settingsService.OnWidgetSaved = func() {
		emit("settings:changed", nil)
		if !serverMode {
			application.InvokeAsync(syncWidgetWindow)
		}
	}
	alertsConfigChanged := make(chan struct{}, 1)
	settingsService.OnNotificationsSaved = func() {
		emit("settings:changed", nil)
		select {
		case alertsConfigChanged <- struct{}{}:
		default:
		}
	}

	worker := usageWorker{
		settings: settingsService, state: usageState, logger: logger, changed: sourceChanged,
		dir: dir, fleet: networkUpdates, version: cfg.Version,
	}
	var setServiceMenu func(bool)
	updateReady := func(string) {}
	if !serverMode {
		if slices.Contains(os.Args[1:], "--show") {
			app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
				application.InvokeSync(openWindow)
			})
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			application.InvokeAsync(syncWidgetWindow)
		})
		menu := application.NewMenu()
		update := menu.Add("").SetHidden(true)
		menu.Add("Open").OnClick(func(*application.Context) { application.InvokeSync(openWindow) })
		mini := menu.AddCheckbox("Mini mode", settings.WidgetSetting(settingsService).Enabled)
		menu.Add("Quick Summary").OnClick(func(*application.Context) { application.InvokeSync(openPopover) })
		menu.AddSeparator()
		exitApp := func(*application.Context) {
			if err := state.PrepareExit(); err != nil {
				application.InvokeSync(openWindow)
				emit(desktop.CloseRequested, nil)
				return
			}
			controls.ApproveQuit()
			app.Quit()
		}
		exit := menu.Add("Exit").OnClick(exitApp)

		openDashboard := func() { showMain("/dashboard") }
		app.Event.On("widget:open-dashboard", func(*application.CustomEvent) {
			application.InvokeSync(openDashboard)
		})
		widgetMenu := app.ContextMenu.New()
		widgetMenu.Add("Open dashboard").OnClick(func(*application.Context) { application.InvokeSync(openDashboard) })
		widgetMenu.Add("Settings").OnClick(func(*application.Context) {
			application.InvokeSync(func() { showMain("/desktop-widget") })
		})
		widgetMenu.AddSeparator()
		widgetMenu.Add("Close widget").OnClick(func(*application.Context) {
			application.InvokeSync(func() {
				windowMu.Lock()
				w := widgetWin
				windowMu.Unlock()
				if w != nil {
					w.Close()
				}
			})
		})
		app.ContextMenu.Add("widget", widgetMenu)

		sysTray := app.SystemTray.New()
		initial := tray.Summarize(usageState.Latest())
		sysTray.SetTooltip(initial.Tooltip)
		sysTray.SetIcon(tray.RenderIconICO())
		sysTray.SetMenu(menu)
		sysTray.OnClick(func() { application.InvokeSync(openWindow) })

		refreshMiniMenu = func(enabled bool) {
			mini.SetChecked(enabled)
			sysTray.SetMenu(menu)
		}
		mini.OnClick(func(*application.Context) {
			if err := settings.SetWidgetEnabled(settingsService, mini.Checked()); err != nil {
				logger.Warn("widget_toggle_failed")
				application.InvokeSync(func() { refreshMiniMenu(settings.WidgetSetting(settingsService).Enabled) })
				return
			}
			settingsService.OnWidgetSaved()
		})
		setServiceMenu = func(service bool) {
			application.InvokeAsync(func() {
				if service {
					exit.SetLabel("Exit desktop app")
				} else {
					exit.SetLabel("Exit")
				}
				sysTray.SetMenu(menu)
			})
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			if controls.Background != nil {
				current, err := controls.Background()
				if err == nil && current.Mode == "service" {
					setServiceMenu(true)
				}
			}
		})

		// Wait for tray registration before changing the tooltip.
		watchTray := func() {
			ch, unsub := usageState.Subscribe()
			defer unsub()
			last := initial
			for {
				sum := tray.Summarize(usageState.Latest())
				if sum.Tooltip != last.Tooltip {
					last = sum
					application.InvokeAsync(func() { sysTray.SetTooltip(sum.Tooltip) })
				}
				select {
				case <-ctx.Done():
					return
				case <-ch:
				}
			}
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			go watchTray()
		})

		refreshUpdateMenu = func(status updates.Status) {
			switch status.Phase {
			case "ready", "checked", "failed", "untrusted":
			default:
				return
			}
			application.InvokeSync(func() {
				update.SetLabel("Review updates (v" + status.Version + ")").SetHidden(status.Phase != "ready")
				sysTray.SetMenu(menu)
			})
		}
		update.OnClick(func(*application.Context) {
			application.InvokeSync(openWindow)
		})
		updateReady = func(version string) {
			notifications.SendWindowsToast(cfg.ID, notifications.Event{
				Kind:  "update_ready",
				Title: "Token Dashboard v" + version + " is ready",
				Body:  "Open Token Dashboard to update this PC or review all devices.",
			})
		}
	}
	if !info.UIMock {
		if serverMode {
			go updates.Run(ctx, updateService, updateReady)
		} else {
			app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
				go updates.Run(ctx, updateService, updateReady)
			})
		}
	}
	shutdown, err := startBackground(ctx, worker, controls, setServiceMenu)
	if err != nil {
		return err
	}
	defer shutdown()
	go display.RunPresentation(ctx, displayService, renderer, redrawInterval(), sink, emit)
	go runAlertsAndEvents(ctx, usageState, settingsService, alertEngine, alertsConfigChanged, emit)
	err = app.Run()
	stop()
	return err
}

func runAlertsAndEvents(ctx context.Context, state *usage.State, settingsSvc *settings.Service, engine *notifications.Engine, cfgChanged <-chan struct{}, emit func(string, any)) {
	ch, unsub := state.Subscribe()
	defer unsub()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	evaluate := func() {
		stats := state.Latest()
		if stats == nil {
			return
		}
		engine.Evaluate(stats, settings.NotificationsSetting(settingsSvc), time.Now())
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			emit("usage:changed", nil)
			evaluate()
		case <-state.ConnectionChanged():
			emit("connection:changed", nil)
		case <-cfgChanged:
			evaluate()
		case now := <-ticker.C:
			state.RefreshActivity(now)
			evaluate()
		}
	}
}

type usageWorker struct {
	settings    *settings.Service
	state       *usage.State
	logger      *slog.Logger
	changed     <-chan struct{}
	dir         string
	fleet       *fleet.Service
	version     string
	historyHome string
	limits      chan hubstore.Limits
}

// run runs the display data source (Local or Remote Hub) independently from
// the local Collector, Built-in Hub, and Upstream Link roles.
// A handover waits for local resources, never for a remote Hub to be online.
func (w usageWorker) run(ctx context.Context, ready chan<- error) {
	service, state, logger, changed, dataDir, networkUpdates := w.settings, w.state, w.logger, w.changed, w.dir, w.fleet
	for {
		source, err := settings.Source(service)
		roles, rolesErr := settings.Roles(service)
		startErr := errors.Join(err, rolesErr)
		if ready != nil && roles.CollectorEnabled {
			if _, statErr := os.Stat(tokscaleSiblingPath()); statErr != nil {
				startErr = errors.Join(startErr, statErr)
			}
		}
		var cancel context.CancelFunc
		var wg sync.WaitGroup
		if err != nil {
			logger.Warn("usage_source_unavailable", "cause", err)
		} else {
			state.SetSource(source)
			child, stop := context.WithCancel(ctx)
			cancel = stop

			// Without a desktop, keep the local history durable even when the
			// PC only displays its own usage and has no upstream connection.
			serviceCollector := w.historyHome != "" && roles.CollectorEnabled
			needStore := rolesErr == nil && (roles.HubEnabled || roles.UpstreamEnabled || roles.CollectorEnabled && !roles.DisplayEnabled || serviceCollector)
			var store *hubstore.Store
			if needStore {
				storeHubID := ""
				if roles.HubEnabled {
					storeHubID = roles.HubID
				}
				if s, openErr := hubstore.Open(dataDir, storeHubID); openErr != nil {
					startErr = errors.Join(startErr, openErr)
					logger.Warn("builtin_hub_store_failed", "cause", openErr)
					if roles.HubEnabled {
						state.ListenResult(false)
					}
					if roles.UpstreamEnabled {
						state.SendResult(false)
					}
					if roles.CollectorEnabled {
						state.CollectResult(false)
					}
				} else {
					store = s
					displaySource := ""
					if roles.DisplayEnabled {
						displaySource = "local"
						if source == "Hub" {
							displaySource = "parent"
						}
					}
					store.SetHost(hubstore.Host{Version: w.version,
						NodeID: roles.NodeID, NodeName: roles.NodeName, HubName: roles.HubName,
						CollectorEnabled: roles.CollectorEnabled, DisplaySource: displaySource,
					})
				}
			}

			// Sending, subscribing and deployment management use one parent.
			link := hubupstream.Config{OnResult: state.SendResult, OnHub: state.SetUpstream}
			if store != nil && roles.UpstreamEnabled {
				link.BaseURL = roles.UpstreamURL
				link.IngestToken = roles.UpstreamToken
			}
			if roles.HubEnabled {
				link.HubID = roles.HubID
			}
			if roles.DisplayEnabled && source == "Hub" {
				address, token, connErr := settings.Connection(service)
				if connErr != nil || token == "" || (link.BaseURL != "" && address != link.BaseURL) {
					startErr = errors.Join(startErr, errors.New("Hub subscription settings are unavailable"))
					state.ReadResult(false)
					logger.Warn("hub_subscription_unavailable")
				} else {
					link.BaseURL = address
					link.ReadToken = token
					link.Receiver = hub.New(state)
				}
			}
			if link.BaseURL != "" && link.BaseURL == roles.UpdateURL {
				link.UpdateToken = roles.UpstreamUpdateToken
				link.AllowRemoteUpdate = roles.AllowRemoteUpdate
				link.AllowRemoteConfig = roles.AllowRemoteConfig
			}
			manager := fleet.Attach(networkUpdates, child, fleet.Config{
				NodeID:      roles.NodeID,
				HubID:       link.HubID,
				Name:        roles.NodeName,
				Dir:         dataDir,
				Parent:      roles.UpstreamEnabled || (roles.DisplayEnabled && source == "Hub"),
				Allow:       link.AllowRemoteUpdate || (roles.HubEnabled && !roles.UpstreamEnabled && source != "Hub" && roles.AllowRemoteUpdate),
				AllowConfig: link.AllowRemoteConfig || (roles.HubEnabled && !roles.UpstreamEnabled && source != "Hub" && roles.AllowRemoteConfig),
				GetConfig: func() (fleet.RemoteConfigView, error) {
					snap, err := settings.RemoteSnapshot(service)
					if err != nil {
						return fleet.RemoteConfigView{}, err
					}
					return desktopRemoteConfigView(snap), nil
				},
				SetConfig: func(req fleet.RemoteConfigSave) (fleet.RemoteConfigView, func(), error) {
					snap, notify, err := settings.ApplyRemote(service, desktopRemoteRolesUpdate(req))
					if err != nil {
						return fleet.RemoteConfigView{}, nil, err
					}
					return desktopRemoteConfigView(snap), notify, nil
				},
				Store:  store,
				Logger: logger,
			})
			link.Fleet = manager

			// 1. Built-in Hub WebSocket server (independent of display source).
			if store != nil && roles.HubEnabled {
				if srv, srvErr := hubserver.New(hubserver.Config{
					Fleet: manager, UpdateToken: roles.HubUpdateToken,
					IngestToken: roles.HubIngestToken,
					ReadToken:   roles.HubReadToken,
				}, store, logger); srvErr != nil {
					startErr = errors.Join(startErr, srvErr)
					state.ListenResult(false)
					logger.Warn("builtin_hub_init_failed", "cause", srvErr)
				} else if ln, listenErr := net.Listen("tcp", roles.HubListen); listenErr != nil {
					startErr = errors.Join(startErr, listenErr)
					state.ListenResult(false)
					logger.Warn("builtin_hub_listen_failed", "cause", listenErr)
				} else {
					state.ListenResult(true)
					httpSrv := &http.Server{
						Handler:           srv.Handler(),
						ReadHeaderTimeout: 10 * time.Second,
						BaseContext:       func(net.Listener) context.Context { return child },
					}
					wg.Go(func() {
						go func() {
							<-child.Done()
							sCtx, sCancel := context.WithTimeout(context.Background(), 3*time.Second)
							defer sCancel()
							_ = httpSrv.Shutdown(sCtx)
						}()
						if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
							state.ListenResult(false)
							logger.Warn("builtin_hub_serve_failed", "cause", serveErr)
						}
					})
				}
			}

			// 2. Maintain the parent session independently of local Hub clients.
			if link.BaseURL != "" {
				if fwd, fwdErr := hubupstream.New(link, store, logger); fwdErr != nil {
					startErr = errors.Join(startErr, fwdErr)
					if link.IngestToken != "" {
						state.SendResult(false)
					}
					if link.Receiver != nil {
						state.ReadResult(false)
					}
					logger.Warn("upstream_link_init_failed", "cause", fwdErr)
				} else {
					wg.Go(func() { fwd.Run(child) })
				}
			}

			// 3. Collect into the store even with Display off.
			if store != nil && roles.CollectorEnabled {
				tokPath := tokscaleSiblingPath()
				pollInt := 30 * time.Second
				limitsInt := 2 * time.Minute
				if shortIntervals() {
					pollInt, limitsInt = time.Second, time.Second
				}
				if col, colErr := collector.New(collector.Config{
					NodeID:            roles.NodeID,
					NodeName:          roles.NodeName,
					OnResult:          state.CollectResult,
					DataDir:           dataDir,
					TokscalePath:      tokPath,
					CollectLimits:     roles.CollectLimits,
					HistoryHome:       w.historyHome,
					DesktopLimits:     w.limits,
					LocalReaderActive: roles.DisplayEnabled && source != "Hub" && !roles.HubEnabled,
					PollInterval:      pollInt,
					LimitsInterval:    limitsInt,
				}, func(snap hubstore.NodeSnapshot) error {
					_, ingestErr := store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{snap}})
					return ingestErr
				}, logger); colErr != nil {
					startErr = errors.Join(startErr, colErr)
					state.CollectResult(false)
					logger.Warn("builtin_collector_init_failed", "cause", colErr)
				} else {
					wg.Go(func() { col.Run(child) })
				}
			}

			// 4. Keep the local topology available independently of the displayed totals.
			showStore := roles.DisplayEnabled && (roles.HubEnabled || serviceCollector) && source == "Local"
			if store != nil {
				wg.Go(func() {
					snap, updatesCh, unsub := store.Subscribe()
					defer unsub()
					publishStore := func(s hubstore.StreamSnapshot) {
						if !showStore {
							state.SetLocalSnapshot(s)
							return
						}
						if !roles.HubEnabled {
							// Do not display other devices left over from a former Hub role.
							for _, node := range s.Nodes {
								if node.NodeID == roles.NodeID {
									s.Nodes = []hubstore.NodeSnapshot{node}
									s.Limits = hubstore.MergeLimits(map[string]hubstore.NodeSnapshot{node.NodeID: node})
									state.Set(usage.BuildStatsFromSnapshot(s, time.Now()))
									state.ReadResult(true)
									return
								}
							}
							return
						}
						state.Set(usage.BuildStatsFromSnapshot(s, time.Now()))
						state.ReadResult(true)
					}
					publishStore(snap)
					for {
						select {
						case <-child.Done():
							return
						case _, ok := <-updatesCh:
							if !ok {
								return
							}
							publishStore(store.Snapshot())
						}
					}
				})
			}
			switch {
			case !roles.DisplayEnabled || source == "Hub":
				// A remote display is served by the parent link above.
			case roles.HubEnabled || serviceCollector:
				if store == nil {
					state.ReadResult(false)
				}
			default:
				wg.Go(func() {
					tokPath := tokscaleSiblingPath()
					if tokPath == "" {
						state.ReadResult(false)
						logger.Warn("local_usage_unavailable")
						return
					}
					localusage.New(tokPath, filepath.Join(dataDir, "tokscale"), filepath.Join(dataDir, "local-scan.json"), localIntervals(), state, logger).Run(child)
				})
			}
		}

		if ready != nil {
			ready <- startErr
			ready = nil
		}
		select {
		case <-ctx.Done():
		case <-changed:
		}
		if cancel != nil {
			cancel()
			wg.Wait()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func tokscaleSiblingPath() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	name := "tokscale"
	if runtime.GOOS == "windows" {
		name = "tokscale.exe"
	}
	return filepath.Join(filepath.Dir(path), name)
}

func shortIntervals() bool {
	return serverMode && os.Getenv("WAILS_TEST_INTERVALS") == "short"
}

func localIntervals() localusage.Intervals {
	if shortIntervals() {
		return localusage.Intervals{Settle: 200 * time.Millisecond, Graph: time.Second, Poll: time.Second, Limits: time.Second, MaxSyncDelay: 4 * time.Second}
	}
	return localusage.DefaultIntervals
}

func cycleEvery(seconds int) time.Duration {
	if shortIntervals() {
		return time.Duration(seconds) * 100 * time.Millisecond
	}
	return time.Duration(seconds) * time.Second
}

func redrawInterval() time.Duration {
	if shortIntervals() {
		return time.Second
	}
	return time.Minute
}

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

func desktopRemoteConfigView(r settings.RemoteRoles) fleet.RemoteConfigView {
	return fleet.RemoteConfigView{
		Kind:              "desktop",
		NodeID:            r.NodeID,
		HubID:             r.HubID,
		NodeName:          r.NodeName,
		CollectorEnabled:  r.CollectorEnabled,
		CollectLimits:     r.CollectLimits,
		HubEnabled:        r.HubEnabled,
		HubName:           r.HubName,
		HubListen:         r.HubListen,
		HubIngestTokenSet: r.HubIngestTokenSet,
		HubReadTokenSet:   r.HubReadTokenSet,
		HubUpdateTokenSet: r.HubUpdateTokenSet,
		UpstreamEnabled:   r.UpstreamEnabled,
		UpstreamReadSet:   r.UpstreamReadSet,
		DisplayEnabled:    r.DisplayEnabled,
		DisplaySource:     r.DisplaySource,
	}
}

func desktopRemoteRolesUpdate(req fleet.RemoteConfigSave) settings.RemoteRolesUpdate {
	return settings.RemoteRolesUpdate{
		NodeName:            req.NodeName,
		CollectorEnabled:    req.CollectorEnabled,
		CollectLimits:       req.CollectLimits,
		HubEnabled:          req.HubEnabled,
		HubName:             req.HubName,
		HubListen:           req.HubListen,
		HubIngestToken:      req.HubIngestToken,
		HubReadToken:        req.HubReadToken,
		HubUpdateToken:      req.HubUpdateToken,
		ClearHubUpdateToken: req.ClearHubUpdateToken,
		UpstreamEnabled:     req.UpstreamEnabled,
		DisplayEnabled:      req.DisplayEnabled,
		DisplaySource:       req.DisplaySource,
	}
}
