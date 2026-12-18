// Package desktop owns application interaction, not product use cases.
package desktop

import (
	"log/slog"
	"sync/atomic"

	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/fault"
)

const CloseRequested = "app:close-requested"

type Info struct {
	DiagnosticsAvailable bool   `json:"diagnosticsAvailable"`
	Name                 string `json:"name"`
	Version              string `json:"version"`
	AppID                string `json:"appID"`
	Server               bool   `json:"server"`
	PreviewUpdates       bool   `json:"previewUpdates,omitempty"`
	UpdateConfigured     bool   `json:"updateConfigured"`
}
type Service struct {
	info     Info
	state    *appstate.State
	controls *Controls
	logger   *slog.Logger
}

// Controls are never registered with Wails: they are composition-only callbacks.
type Controls struct {
	Ready            atomic.Bool
	Approved         atomic.Bool
	Emit             func(string, any)
	Background       func() (BackgroundState, error)
	SwitchBackground func(string) (BackgroundState, error)
}

// BackgroundState keeps the selected mode separate from the runtime's health.
type BackgroundState struct {
	Mode   string `json:"mode"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func (s *Service) GetBackground() (BackgroundState, error) {
	if s.controls.Background == nil {
		return BackgroundState{}, nil
	}
	return s.controls.Background()
}

func (s *Service) SwitchBackground(mode string) (BackgroundState, error) {
	if s.info.Server || s.controls.SwitchBackground == nil {
		return BackgroundState{}, fault.New("DESKTOP_ONLY", "Use the Windows desktop app to change the background mode.")
	}
	if mode != "service" && mode != "tray" {
		return BackgroundState{}, fault.New("INVALID_MODE", "Select System tray or Windows service.")
	}
	done, err := s.state.Begin()
	if err != nil {
		return BackgroundState{}, err
	}
	defer done()
	return s.controls.SwitchBackground(mode)
}

func New(info Info, state *appstate.State, controls *Controls, logger *slog.Logger) *Service {
	return &Service{info: info, state: state, controls: controls, logger: logger}
}
func (s *Service) GetInfo() Info { return s.info }

// ChooseStyleFolder opens a folder dialog that lists the files inside. Only a folder can be chosen.
func (s *Service) ChooseStyleFolder() (string, error) {
	if s.info.Server {
		return "", fault.New("DESKTOP_ONLY", "Folder selection is available in the desktop app.")
	}
	return chooseStyleFolder()
}
func (s *Service) Ready() {
	if !s.controls.Ready.Swap(true) {
		s.logger.Info("desktop_ui_ready")
	}
}
func (s *Service) ConfirmQuit() error {
	if s.info.Server {
		return fault.New("DESKTOP_ONLY", "終了操作はデスクトップ版で行ってください。")
	}
	if err := s.state.PrepareExit(); err != nil {
		return err
	}
	s.controls.ApproveQuit()
	return nil
}
func (c *Controls) ShouldQuit() bool {
	if c.Approved.Load() || !c.Ready.Load() {
		return true
	}
	c.Emit(CloseRequested, nil)
	return false
}
func (c *Controls) ApproveQuit() {
	c.Approved.Store(true)
}
func (s *Service) ReportFrontendError(message string) {
	if len(message) > 2000 {
		message = message[:2000]
	}
	// Callers send exception descriptions only, never input data or API payloads.
	s.logger.Error("frontend_unhandled", "message", message)
}
