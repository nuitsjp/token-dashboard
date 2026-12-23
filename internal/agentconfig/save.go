package agentconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubwire"
)

func UpdateRemote(path string, req fleet.RemoteConfigSave) (Config, error) {
	c, err := effective(path)
	if err != nil {
		return Config{}, err
	}
	fields := map[string]string{}
	c.NodeName = strings.TrimSpace(req.NodeName)
	if c.NodeName == "" {
		c.NodeName, err = os.Hostname()
		if err != nil {
			return Config{}, err
		}
	}
	c.Collector.Enabled = req.CollectorEnabled
	c.Collector.CollectLimits = &req.CollectLimits
	if c.Collector.Enabled {
		if _, err := collector.ResolveTokscale(c.Collector.TokscalePath); err != nil {
			fields["collectorEnabled"] = "tokscale binary was not found on this agent."
		}
	}
	c.Hub.Enabled = req.HubEnabled
	c.Hub.Name = strings.TrimSpace(req.HubName)
	if v := strings.TrimSpace(req.HubListen); v != "" {
		if !hubwire.ValidListenAddress(v) {
			fields["hubListen"] = "Enter a valid host:port address."
		}
		c.Hub.Listen = v
	}
	setToken := func(key, env, input string, dst *string) {
		if input == "" {
			return
		}
		switch {
		case os.Getenv(env) != "":
			fields[key] = "This token is managed by an environment variable."
		case strings.ContainsFunc(input, unicode.IsControl) || strings.TrimSpace(input) == "":
			fields[key] = "Enter a token without control characters."
		default:
			*dst = strings.TrimSpace(input)
		}
	}
	setToken("hubIngestToken", EnvIngestToken, req.HubIngestToken, &c.Hub.IngestToken)
	setToken("hubReadToken", EnvReadToken, req.HubReadToken, &c.Hub.ReadToken)
	c.Upstream.Enabled = req.UpstreamEnabled && (c.Hub.Enabled || c.Collector.Enabled)
	if c.Upstream.Enabled {
		origin, ok := hubinvite.ParseOrigin(req.UpstreamURL)
		if !ok {
			fields["upstreamUrl"] = "Enter an http:// or https:// URL with a host and an optional port."
		}
		previous, _ := hubinvite.ParseOrigin(c.Upstream.URL)
		c.Upstream.URL = origin
		if os.Getenv(EnvUpstreamIngestToken) == "" {
			if previous != origin {
				c.Upstream.IngestToken = ""
			}
			setToken("upstreamToken", EnvUpstreamIngestToken, req.UpstreamToken, &c.Upstream.IngestToken)
		}
		if c.Upstream.IngestToken == "" {
			fields["upstreamToken"] = "Enter the upstream ingest token for this destination."
		}
	}
	if len(fields) > 0 {
		return Config{}, fault.Validation(fields)
	}
	c.defaults()
	if err := validate(&c); err != nil {
		return Config{}, fault.New("VALIDATION", err.Error())
	}
	return persist(path, c)
}

func persist(path string, candidate Config) (Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return Config{}, fault.New("CONFIG_INVALID", "The agent config file could not be parsed.")
	}

	section := func(key string) map[string]any {
		v, _ := doc[key].(map[string]any)
		if v == nil {
			v = map[string]any{}
			doc[key] = v
		}
		return v
	}
	doc["nodeName"] = candidate.NodeName
	if candidate.NodeID != "" {
		doc["nodeId"] = candidate.NodeID
	}
	if candidate.HubID != "" {
		doc["hubId"] = candidate.HubID
	}
	col, hub, up := section("collector"), section("hub"), section("upstream")
	col["enabled"], col["collectLimits"] = candidate.Collector.Enabled, candidate.Collector.ShouldCollectLimits()
	hub["enabled"], hub["name"], hub["listen"] = candidate.Hub.Enabled, candidate.Hub.Name, candidate.Hub.Listen
	// Never reactivate a previous destination's file token when the override is removed.
	if old, _ := up["url"].(string); os.Getenv(EnvUpstreamIngestToken) != "" && old != candidate.Upstream.URL {
		delete(up, "ingestToken")
	}
	up["enabled"], up["url"] = candidate.Upstream.Enabled, candidate.Upstream.URL
	mode := info.Mode().Perm()
	writeToken := func(obj map[string]any, key, env, value string) {
		if os.Getenv(env) == "" && value != "" {
			obj[key] = value
		}
		if t, _ := obj[key].(string); t != "" {
			mode = 0600
		}
	}
	writeToken(hub, "ingestToken", EnvIngestToken, candidate.Hub.IngestToken)
	writeToken(hub, "readToken", EnvReadToken, candidate.Hub.ReadToken)
	writeToken(up, "ingestToken", EnvUpstreamIngestToken, candidate.Upstream.IngestToken)
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Config{}, err
	}
	encoded = append(encoded, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".agent-config-*.tmp")
	if err != nil {
		return Config{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return Config{}, err
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return Config{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return Config{}, err
	}
	if err := tmp.Close(); err != nil {
		return Config{}, err
	}

	var renameErr error
	for range 10 {
		if renameErr = os.Rename(tmpPath, path); renameErr == nil {
			return candidate, nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return Config{}, renameErr
}
