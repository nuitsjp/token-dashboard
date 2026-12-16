package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/fault"
)

const ProgressEvent = "updates:progress"

const updateCheckInterval = 6 * time.Hour

type Config struct {
	AppID, Version, Arch, Source, PublicKey, CacheDir string
	Enabled                                           bool
}
type Status struct {
	Configured bool   `json:"configured"`
	Available  bool   `json:"available"`
	Version    string `json:"version"`
	Notes      string `json:"notes"`
	Phase      string `json:"phase"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
}
type Service struct {
	cfg           Config
	mu            sync.Mutex
	busy          bool
	manifest      *Manifest
	staged        string
	status        Status
	client        *http.Client
	state         *appstate.State
	logger        *slog.Logger
	publish       func(string, any)
	launch        func(string) error
	approveQuit   func()
	readyNotified string
}

func New(cfg Config, state *appstate.State, logger *slog.Logger, publish func(string, any), launch func(string) error, approveQuit func()) *Service {
	return &Service{cfg: cfg, state: state, logger: logger, publish: publish, launch: launch, approveQuit: approveQuit, client: newHTTPClient(), status: Status{Configured: cfg.Source != "" && cfg.PublicKey != "", Phase: "idle"}}
}
func (s *Service) GetStatus() Status { s.mu.Lock(); defer s.mu.Unlock(); return s.status }
func (s *Service) acquire() (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil, fault.New("BUSY", "別の更新操作が実行中です。")
	}
	s.busy = true
	return func() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }, nil
}
func (s *Service) report(phase string, downloaded, total int64) {
	s.mu.Lock()
	s.status.Phase = phase
	s.status.Downloaded = downloaded
	s.status.Total = total
	status := s.status
	s.mu.Unlock()
	s.publish(ProgressEvent, status)
}

func (s *Service) replaceStatus(status Status) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
	s.publish(ProgressEvent, status)
}

func removeStage(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
	_ = os.Remove(filepath.Dir(path))
}

func sameInstaller(a, b Manifest) bool {
	return a.AppID == b.AppID && a.Version == b.Version && a.OS == b.OS && a.Arch == b.Arch &&
		a.Filename == b.Filename && a.Size == b.Size && strings.EqualFold(a.SHA256, b.SHA256)
}

func (s *Service) Check(ctx context.Context) (status Status, err error) {
	defer func() { err = fault.Boundary(s.logger, "updates.check", err) }()
	release, err := s.acquire()
	if err != nil {
		return status, err
	}
	defer release()
	if s.cfg.Source == "" || s.cfg.PublicKey == "" {
		return status, fault.New("UPDATE_NOT_CONFIGURED", "更新元と公開鍵が設定されていません。")
	}
	s.mu.Lock()
	previousStatus := s.status
	previousStage := s.staged
	var previousManifest *Manifest
	if s.manifest != nil {
		m := *s.manifest
		previousManifest = &m
	}
	s.mu.Unlock()
	if previousStatus.Phase != "ready" {
		s.report("checking", 0, 0)
	}
	defer func() {
		if err != nil {
			// A transient check failure must not hide an installer that was
			// already verified and staged. Apply performs the final hash check.
			ready := previousStatus.Phase == "ready" && previousManifest != nil && previousStage != "" &&
				verifyInstaller(previousStage, previousManifest) == nil
			if ready {
				s.replaceStatus(previousStatus)
			} else {
				s.report("failed", 0, 0)
			}
		}
	}()
	key, err := base64.StdEncoding.DecodeString(s.cfg.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return status, fault.New("UPDATE_CONFIGURATION", "更新用公開鍵が不正です。")
	}
	filename, targetOS := ManifestName, "windows"
	if s.cfg.AppID == AgentID {
		targetOS = runtime.GOOS
		filename = AgentManifestName(targetOS, s.cfg.Arch)
	}
	reader, err := openSource(ctx, s.client, s.cfg.Source, filename)
	if err != nil {
		return status, err
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, maxManifestSize+1))
	if err != nil {
		return status, err
	}
	m, err := Verify(b, ed25519.PublicKey(key))
	if err != nil {
		s.logger.Warn("update_verification_failed", "cause", err)
		return status, fault.New("UPDATE_UNTRUSTED", "更新情報の署名を確認できませんでした。")
	}
	if m.AppID != s.cfg.AppID || m.Arch != s.cfg.Arch || m.OS != targetOS {
		return status, fault.New("UPDATE_TARGET", "更新ファイルの対象アプリまたはCPUが一致しません。")
	}
	cmp, err := CompareVersion(m.Version, s.cfg.Version)
	if err != nil {
		return status, err
	}
	keepReady := previousStatus.Phase == "ready" && previousManifest != nil && previousStage != "" &&
		sameInstaller(*previousManifest, m) && verifyInstaller(previousStage, &m) == nil
	s.mu.Lock()
	s.manifest = &m
	oldStage := s.staged
	s.staged = ""
	keptStage := ""
	status = Status{Configured: true, Available: cmp > 0, Version: m.Version, Notes: m.Notes, Phase: "checked"}
	if keepReady {
		status.Phase = "ready"
		status.Downloaded = m.Size
		status.Total = m.Size
		s.staged = previousStage
		keptStage = previousStage
	}
	s.status = status
	s.mu.Unlock()
	if oldStage != "" && oldStage != keptStage {
		removeStage(oldStage)
	}
	s.publish(ProgressEvent, status)
	return status, nil
}
func (s *Service) Download(ctx context.Context) (status Status, err error) {
	defer func() { err = fault.Boundary(s.logger, "updates.download", err) }()
	release, err := s.acquire()
	if err != nil {
		return status, err
	}
	defer release()
	s.mu.Lock()
	m := s.manifest
	available := s.status.Available
	current := s.status
	staged := s.staged
	s.mu.Unlock()
	if m == nil || !available {
		return status, fault.New("UPDATE_NOT_CHECKED", "先に新版の有無を確認してください。")
	}
	if current.Phase == "ready" && staged != "" && verifyInstaller(staged, m) == nil {
		return current, nil
	}
	if current.Phase == "ready" && staged != "" {
		// Do not retain a staged file that no longer matches its signed
		// manifest. A fresh download below will be verified before staging.
		s.mu.Lock()
		if s.staged == staged {
			s.staged = ""
			current = s.status
			current.Phase = "checked"
			current.Downloaded = 0
			current.Total = 0
			s.status = current
		}
		s.mu.Unlock()
		removeStage(staged)
		s.publish(ProgressEvent, current)
	}
	if err = os.MkdirAll(s.cfg.CacheDir, 0700); err != nil {
		return status, err
	}
	stageDir, err := os.MkdirTemp(s.cfg.CacheDir, "update-")
	if err != nil {
		return status, err
	}
	path := filepath.Join(stageDir, m.Filename)
	defer func() {
		if err != nil {
			os.RemoveAll(stageDir)
			s.report("failed", 0, m.Size)
		}
	}()
	source, err := openSource(ctx, s.client, s.cfg.Source, m.Filename)
	if err != nil {
		return status, err
	}
	defer source.Close()
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return status, err
	}
	h := sha256.New()
	var copied int64
	writer := io.MultiWriter(target, h)
	limited := io.LimitReader(source, m.Size+1)
	buf := make([]byte, 64*1024)
	s.report("downloading", 0, m.Size)
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		n, readErr := limited.Read(buf)
		if n > 0 {
			var written int
			written, err = writer.Write(buf[:n])
			copied += int64(written)
			if err != nil {
				break
			}
			if written != n {
				err = io.ErrShortWrite
				break
			}
			s.report("downloading", copied, m.Size)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			err = readErr
			break
		}
	}
	if err == nil {
		err = target.Sync()
	}
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return status, err
	}
	if copied != m.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.SHA256) {
		return status, fault.New("UPDATE_UNTRUSTED", "更新ファイルのサイズまたはハッシュが一致しません。")
	}
	s.mu.Lock()
	previous := s.staged
	s.staged = path
	s.mu.Unlock()
	if previous != "" {
		removeStage(previous)
	}
	s.report("ready", copied, m.Size)
	return s.GetStatus(), nil
}

func (s *Service) notifyReady(version string, onReady func(string)) {
	if onReady == nil {
		return
	}
	s.mu.Lock()
	if s.readyNotified == version {
		s.mu.Unlock()
		return
	}
	s.readyNotified = version
	s.mu.Unlock()
	onReady(version)
}

func runOnce(ctx context.Context, s *Service, onReady func(version string)) {
	status, err := s.Check(ctx)
	if err == nil && status.Available && status.Phase != "ready" {
		status, err = s.Download(ctx)
	}
	if err != nil {
		s.logger.Warn("update_not_staged", "code", fault.Public(err).Code)
		return
	}
	if status.Phase == "ready" {
		s.notifyReady(status.Version, onReady)
	}
}

// runWithTicker is kept separate so tests can drive the six-hour loop with a
// virtual ticker instead of waiting for wall-clock time.
func runWithTicker(ctx context.Context, s *Service, onReady func(version string), ticks <-chan time.Time) {
	// Leftovers from a download interrupted by exit are never trusted.
	os.RemoveAll(s.cfg.CacheDir)
	runOnce(ctx, s, onReady)
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok || ctx.Err() != nil {
				return
			}
			runOnce(ctx, s, onReady)
		}
	}
}

// Run checks at startup and every six hours thereafter, staging a verified
// installer in the background. Applying an update remains an explicit action.
func Run(ctx context.Context, s *Service, onReady func(version string)) {
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()
	runWithTicker(ctx, s, onReady, ticker.C)
}

// ApplyVersion accepts only a version from a Hub. The update source, public
// key, product and launch method are always local. This is not a Wails method.
func ApplyVersion(ctx context.Context, s *Service, version string) error {
	status := s.GetStatus()
	if status.Phase != "ready" || status.Version != version {
		status, err := s.Check(ctx)
		if err != nil {
			return err
		}
		if !status.Available || status.Version != version {
			return errors.New("requested version is not available")
		}
		if _, err := s.Download(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.apply(version)
}

func (s *Service) Apply() error { return s.apply("") }

func (s *Service) apply(version string) (err error) {
	defer func() { err = fault.Boundary(s.logger, "updates.apply", err) }()
	release, err := s.acquire()
	if err != nil {
		return err
	}
	defer release()
	if !s.cfg.Enabled {
		return fault.New("DESKTOP_ONLY", "更新の適用はWindowsデスクトップ版で実行してください。")
	}
	s.mu.Lock()
	path, m := s.staged, s.manifest
	s.mu.Unlock()
	if path == "" || m == nil || (version != "" && m.Version != version) {
		return fault.New("UPDATE_NOT_READY", "更新ファイルを先に取得してください。")
	}
	if err = s.state.PrepareExit(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			s.state.AbortExit()
		}
	}()
	// Check again immediately before execution; a successful download is not a
	// permanent trust decision about a mutable file on disk.
	if err = verifyInstaller(path, m); err != nil {
		s.report("untrusted", 0, m.Size)
		return fault.New("UPDATE_UNTRUSTED", "適用前の再検証に失敗しました。")
	}
	if s.launch == nil {
		return errors.New("installer launcher is not configured")
	}
	if err = s.launch(path); err != nil {
		return fmt.Errorf("could not launch installer: %w", err)
	}
	s.report("handed-off", m.Size, m.Size)
	s.approveQuit()
	return nil
}

func verifyInstaller(path string, m *Manifest) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, m.Size+1))
	if err != nil {
		return err
	}
	if n != m.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.SHA256) {
		return errors.New("installer size or hash changed")
	}
	return nil
}
