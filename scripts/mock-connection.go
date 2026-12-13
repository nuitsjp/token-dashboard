//go:build ignore

// Run from the repository root after building the verification server:
// go run scripts/mock-connection.go
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/turzx"
)

func sample(i int) hubstore.StreamSnapshot {
	now := time.Now()
	snapshot := hubstore.StreamSnapshot{HubID: "linux-hub", GeneratedAt: now}
	add := func(id, name string, tokens int64, age time.Duration, via ...string) {
		seen := now.Add(-age)
		snapshot.Nodes = append(snapshot.Nodes, hubstore.NodeSnapshot{
			SchemaVersion: 1, NodeID: id, NodeName: name, Via: via, UpdatedAt: seen, LastSeenAt: seen,
			Days: map[string]hubstore.DailyUsage{now.Format("2006-01-02"): {Tokens: hubstore.TokenCounts{Input: tokens}}},
		})
	}
	add("desktop", "Desktop A", 1200000, 0)
	add("laptop", "Laptop B", 850000+int64(i%2)*10000, 0)
	add("server", "Server C", 1300000, 0, "office-hub")
	add("travel", "Laptop D", 500000, time.Hour, "office-hub")
	add("worker", "Build worker", 950000, 0, "lab-hub", "office-hub")
	return snapshot
}

func stream(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/stream" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	tick := time.NewTicker(8 * time.Second)
	defer tick.Stop()
	for i := 0; ; i++ {
		snapshot := sample(i)
		data, err := json.Marshal(snapshot)
		if err != nil {
			panic(err)
		}
		if _, err = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

func run() error {
	builtin := flag.Bool("builtin", false, "Show the built-in Hub on port 35129")
	flag.Parse()
	dir, err := os.MkdirTemp("", "connection-preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	hub := httptest.NewServer(http.HandlerFunc(stream))
	defer hub.Close()
	defer hub.CloseClientConnections()
	service := settings.New(filepath.Join(dir, "settings.json"), "io.github.nuitsjp.token-dashboard", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	port := "34128"
	roles := &settings.RolesSave{NodeID: "preview-pc", NodeName: "Preview PC"}
	request := settings.SaveRequest{Source: "Hub", URL: hub.URL, Token: "preview", Roles: roles}
	if *builtin {
		port = "35129"
		request.Source = "Local"
		roles.HubEnabled = true
		roles.HubID = "built-in"
		roles.HubListen = "127.0.0.1:35130"
		roles.HubReadToken = "preview-read"
		roles.HubIngestToken = "preview-send"
		store, err := hubstore.Open(dir, roles.HubID)
		if err != nil {
			return err
		}
		if _, err = store.Ingest(hubstore.IngestRequest{Nodes: sample(0).Nodes}); err != nil {
			return err
		}
	}
	_, err = service.Save(request)
	if err != nil {
		return err
	}
	app := exec.Command("bin/token-dashboard-server.exe")
	app.Env = append(os.Environ(), "WAILS_DATA_DIR="+dir, "WAILS_SERVER_PORT="+port)
	app.Stdout, app.Stderr = os.Stdout, os.Stderr
	fmt.Println("http://127.0.0.1:" + port + "/#/connection")
	return app.Run()
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
