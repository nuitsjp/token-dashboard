package agentconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"token-monitor-turzx/internal/fault"
)

// UpdateRemote validates and updates only nodeName, collector.enabled, and
// collector.collectLimits in the agent's JSON config file, preserving the
// existing file structure, permissions (e.g. 0600), and env-only tokens.
func UpdateRemote(path, nodeName string, collectorEnabled, collectLimits bool) (Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, fmt.Errorf("stat config file: %w", err)
	}
	current, err := Load(path)
	if err != nil {
		return Config{}, err
	}
	if !current.AllowRemoteConfig {
		return Config{}, fault.New("REMOTE_CONFIG_DISABLED", "Remote configuration is disabled on this agent.")
	}

	fields := map[string]string{}
	trimmedName := strings.TrimSpace(nodeName)
	if trimmedName == "" {
		fields["nodeName"] = "Enter a device name."
	}
	if !current.Hub.Enabled && !collectorEnabled {
		fields["collectorEnabled"] = "Keep Collector enabled on a Collector-only agent."
	}
	if len(fields) > 0 {
		return Config{}, fault.Validation(fields)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return Config{}, fault.New("CONFIG_INVALID", "The agent config file could not be parsed.")
	}

	doc["nodeName"] = trimmedName
	collectorObj, ok := doc["collector"].(map[string]any)
	if !ok || collectorObj == nil {
		collectorObj = map[string]any{}
	}
	collectorObj["enabled"] = collectorEnabled
	collectorObj["collectLimits"] = collectLimits
	doc["collector"] = collectorObj

	// Validate the effective config (including env-supplied tokens) before touching disk.
	candidate := current
	candidate.NodeName = trimmedName
	candidate.Collector.Enabled = collectorEnabled
	cl := collectLimits
	candidate.Collector.CollectLimits = &cl
	if err := validate(&candidate); err != nil {
		return Config{}, fault.New("VALIDATION", err.Error())
	}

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

	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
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
