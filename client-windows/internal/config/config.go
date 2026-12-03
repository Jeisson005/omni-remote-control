package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	ServerURL         string        `json:"server_url"`
	Token             string        `json:"-"`
	DeviceID          string        `json:"device_id"`
	DeviceName        string        `json:"device_name"`
	HeartbeatInterval time.Duration `json:"heartbeat_interval"`
	MetricsInterval   time.Duration `json:"metrics_interval"`
	AgentVersion      string        `json:"agent_version"`
}

// DataDir is where install.ps1 writes config.env and device-id:
// %LOCALAPPDATA%\OmniAgent (the agent runs as the logged-on user).
func DataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(base, "OmniAgent")
}

// loadEnvFile sets KEY=VALUE lines from config.env for keys not already set
// (a Scheduled Task has no environment of its own).
func loadEnvFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}
}

func LoadConfig() *Config {
	loadEnvFile(filepath.Join(DataDir(), "config.env"))

	serverURL := os.Getenv("OMNI_SERVER_URL")
	if serverURL == "" {
		serverURL = "wss://omni.jeisson.top/ws/devices"
	}

	hostname, _ := os.Hostname()
	deviceName := os.Getenv("OMNI_DEVICE_NAME")
	if deviceName == "" {
		deviceName = hostname
	}

	deviceID := getOrCreateDeviceID()

	heartbeatSec := 86400 // 24 hours
	if s := os.Getenv("OMNI_HEARTBEAT_SECONDS"); s != "" {
		if d, err := time.ParseDuration(s + "s"); err == nil {
			heartbeatSec = int(d.Seconds())
		}
	}

	metricsSec := 3600 // 1 hora por defecto
	if s := os.Getenv("OMNI_METRICS_SECONDS"); s != "" {
		if d, err := time.ParseDuration(s + "s"); err == nil {
			metricsSec = int(d.Seconds())
		}
	}

	return &Config{
		ServerURL:         serverURL,
		Token:             strings.TrimSpace(os.Getenv("OMNI_TOKEN")),
		DeviceID:          deviceID,
		DeviceName:        deviceName,
		HeartbeatInterval: time.Duration(heartbeatSec) * time.Second,
		MetricsInterval:   time.Duration(metricsSec) * time.Second,
		AgentVersion:      "v0.2.0",
	}
}

func getOrCreateDeviceID() string {
	if id := os.Getenv("OMNI_DEVICE_ID"); id != "" {
		return id
	}

	programData := DataDir()

	paths := []string{
		filepath.Join(programData, "device-id"),
		filepath.Join(".", ".omni-device-id"),
	}

	for _, p := range paths {
		if data, err := os.ReadFile(p); err == nil {
			id := strings.TrimSpace(string(data))
			if len(id) >= 8 {
				return id
			}
		}
	}

	// Generar nuevo ID
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	generatedID := "windows-" + hex.EncodeToString(buf)

	targetDir := programData
	_ = os.MkdirAll(targetDir, 0755)
	_ = os.WriteFile(filepath.Join(targetDir, "device-id"), []byte(generatedID), 0644)
	_ = os.WriteFile(".omni-device-id", []byte(generatedID), 0644)

	return generatedID
}
