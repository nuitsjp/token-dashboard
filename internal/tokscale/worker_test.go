package tokscale

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("TOKSCALE_TEST_HELPER") == "stdio" {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var req stdioRequest
			if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
				fmt.Println(`{"ok":false,"error":"bad"}`)
				continue
			}
			switch req.Op {
			case "ping":
				fmt.Println(`{"ok":true}`)
			case "antigravity_status":
				fmt.Println(`{"ok":true,"data":{"detectedConnections":0}}`)
			case "graph":
				fmt.Printf(`{"ok":true,"data":{"summary":{"clients":%q},"contributions":[]}}`+"\n", req.Clients)
			default:
				fmt.Println(`{"ok":false,"error":"unsupported"}`)
			}
		}
		os.Exit(0)
	}
	if os.Getenv("TOKSCALE_TEST_HELPER") == "unsupported" {
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestWorkerReusesProcessAndExitsOnIdle(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(exe, t.TempDir(), append(os.Environ(), "TOKSCALE_TEST_HELPER=stdio"), 120*time.Millisecond)
	defer w.Close()

	out1, err := w.Graph(context.Background(), GraphRequest{Clients: []string{"claude"}})
	if err != nil || !strings.Contains(string(out1), "claude") {
		t.Fatalf("first Graph: out=%s err=%v", out1, err)
	}
	w.mu.Lock()
	pid1 := w.cmd.Process.Pid
	w.mu.Unlock()

	out2, err := w.AntigravityStatus(context.Background())
	if err != nil || !strings.Contains(string(out2), `"detectedConnections":0`) {
		t.Fatalf("AntigravityStatus: out=%s err=%v", out2, err)
	}
	w.mu.Lock()
	pid2 := w.cmd.Process.Pid
	w.mu.Unlock()
	if pid1 != pid2 {
		t.Fatalf("expected same worker process, got pid1=%d pid2=%d", pid1, pid2)
	}

	// Wait past idle timeout; worker must terminate itself to free memory.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		alive := w.cmd != nil
		w.mu.Unlock()
		if !alive {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("worker did not exit after idle timeout")
}

func TestWorkerDetectsUnsupportedBinary(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(exe, t.TempDir(), append(os.Environ(), "TOKSCALE_TEST_HELPER=unsupported"), time.Second)
	defer w.Close()

	_, err = w.Graph(context.Background(), GraphRequest{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}
