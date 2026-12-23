// Package tokscale manages an on-demand resident stdio worker for the bundled
// tokscale binary so active incremental scans avoid process spawn, conhost, and
// repeated pricing catalog loads, while automatically exiting when idle.
package tokscale

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// ErrUnsupported indicates the configured tokscale binary does not implement
// the TOKEN_DASHBOARD_SERVE_STDIO protocol (for example, an upstream CLI or a
// test fake binary).
var ErrUnsupported = errors.New("tokscale stdio worker unsupported")

const defaultIdleTimeout = 90 * time.Second

// GraphRequest specifies one local graph query executed by the resident worker.
type GraphRequest struct {
	Clients          []string `json:"clients,omitempty"`
	Since            string   `json:"since,omitempty"`
	Until            string   `json:"until,omitempty"`
	Today            bool     `json:"today,omitempty"`
	Home             string   `json:"home,omitempty"`
	IncrementalSince int64    `json:"incrementalSince,omitempty"`
}

type stdioRequest struct {
	Op               string   `json:"op"`
	Clients          []string `json:"clients,omitempty"`
	Since            string   `json:"since,omitempty"`
	Until            string   `json:"until,omitempty"`
	Today            bool     `json:"today,omitempty"`
	Home             string   `json:"home,omitempty"`
	IncrementalSince int64    `json:"incrementalSince,omitempty"`
}

type stdioResponse struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Worker keeps at most one offline tokscale stdio process alive during active
// bursts and terminates it after IdleTimeout of inactivity so idle memory is 0.
type Worker struct {
	executable  string
	configDir   string
	baseEnv     []string
	idleTimeout time.Duration

	mu          sync.Mutex
	unsupported bool
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	reader      *bufio.Reader
	idleTimer   *time.Timer
	closed      bool
}

// NewWorker constructs an on-demand worker for executable using configDir.
func NewWorker(executable, configDir string, baseEnv []string, idleTimeout time.Duration) *Worker {
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	return &Worker{
		executable:  executable,
		configDir:   configDir,
		baseEnv:     append([]string(nil), baseEnv...),
		idleTimeout: idleTimeout,
	}
}

// Graph executes an offline graph query through the resident worker.
// Returns ErrUnsupported if executable does not support the stdio protocol.
func (w *Worker) Graph(ctx context.Context, req GraphRequest) ([]byte, error) {
	return w.call(ctx, stdioRequest{
		Op:               "graph",
		Clients:          req.Clients,
		Since:            req.Since,
		Until:            req.Until,
		Today:            req.Today,
		Home:             req.Home,
		IncrementalSince: req.IncrementalSince,
	})
}

// AntigravityStatus queries Antigravity connections through the resident worker.
func (w *Worker) AntigravityStatus(ctx context.Context) ([]byte, error) {
	return w.call(ctx, stdioRequest{Op: "antigravity_status"})
}

// Close terminates any running worker process immediately.
func (w *Worker) Close() {
	w.mu.Lock()
	w.closed = true
	w.stopLocked()
	w.mu.Unlock()
}

func (w *Worker) call(ctx context.Context, req stdioRequest) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, context.Canceled
	}
	if w.unsupported {
		return nil, ErrUnsupported
	}
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	if w.cmd == nil {
		if err := w.startLocked(); err != nil {
			return nil, err
		}
	}

	raw, err := w.roundTripLocked(ctx, req)
	if err != nil {
		// If the resident worker crashed or timed out, tear it down cleanly.
		w.stopLocked()
		return nil, err
	}
	w.armIdleLocked()
	return raw, nil
}

func (w *Worker) startLocked() error {
	cmd := exec.Command(w.executable)
	env := w.baseEnv
	if len(env) == 0 {
		env = os.Environ()
	}
	env = append(append([]string(nil), env...),
		"TOKSCALE_CONFIG_DIR="+w.configDir,
		"TOKEN_DASHBOARD_SERVE_STDIO=1",
		"TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1",
	)
	if !hasEnv(env, "RAYON_NUM_THREADS") && runtime.GOMAXPROCS(0) > 2 {
		env = append(env, "RAYON_NUM_THREADS=2")
	}
	cmd.Env = env
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	hideWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return err
	}

	w.cmd = cmd
	w.stdin = stdin
	w.reader = bufio.NewReaderSize(stdout, 256<<10)

	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := w.roundTripLocked(pingCtx, stdioRequest{Op: "ping"}); err != nil {
		w.stopLocked()
		w.unsupported = true
		return ErrUnsupported
	}
	return nil
}

func (w *Worker) roundTripLocked(ctx context.Context, req stdioRequest) ([]byte, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	type result struct {
		line []byte
		err  error
	}
	done := make(chan result, 1)
	stdin := w.stdin
	reader := w.reader
	go func() {
		if _, err := stdin.Write(payload); err != nil {
			done <- result{err: err}
			return
		}
		line, err := reader.ReadBytes('\n')
		done <- result{line: line, err: err}
	}()

	select {
	case <-ctx.Done():
		w.stopLocked()
		return nil, ctx.Err()
	case res := <-done:
		if res.err != nil {
			return nil, res.err
		}
		var resp stdioResponse
		if err := json.Unmarshal(res.line, &resp); err != nil {
			return nil, fmt.Errorf("decode tokscale worker response: %w", err)
		}
		if !resp.OK {
			return nil, fmt.Errorf("tokscale worker: %s", resp.Error)
		}
		return resp.Data, nil
	}
}

func (w *Worker) armIdleLocked() {
	if w.closed {
		return
	}
	w.idleTimer = time.AfterFunc(w.idleTimeout, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.idleTimer = nil
		w.stopLocked()
	})
}

func (w *Worker) stopLocked() {
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	if w.stdin != nil {
		_ = w.stdin.Close()
		w.stdin = nil
	}
	if w.cmd != nil {
		cmd := w.cmd
		w.cmd = nil
		w.reader = nil
		if cmd.Process != nil {
			// Give stdin EOF a brief moment to exit cleanly, then force kill.
			exited := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(exited)
			}()
			select {
			case <-exited:
			case <-time.After(300 * time.Millisecond):
				_ = cmd.Process.Kill()
				<-exited
			}
		}
	}
}

func hasEnv(env []string, key string) bool {
	prefix := key + "="
	for _, entry := range env {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}
