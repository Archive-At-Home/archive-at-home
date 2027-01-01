package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds the node configuration
type Config struct {
	Node struct {
		ID        string `yaml:"id"`        // Unique node identifier
		Signature string `yaml:"signature"` // ED25519 signature (Base64 encoded)
	} `yaml:"node"`

	Server struct {
		URL string `yaml:"url"` // WebSocket server URL (e.g., ws://localhost:8080/ws)
	} `yaml:"server"`

	EHentai struct {
		Cookie    string `yaml:"cookie"`      // EHentai cookie (ipb_member_id=xxx; ipb_pass_hash=xxx; optionally igneous=xxx)
		MaxGPCost int    `yaml:"max_gp_cost"` // Maximum GP cost per day (-1 for unlimited)
	} `yaml:"ehentai"`

	Task struct {
		GPCostWillingness int `yaml:"gp_cost_willingness"` // Contributor willingness to spend GP (1-5)
	} `yaml:"task"`

	Database struct {
		Path string `yaml:"path"` // SQLite database path (default: ./data/db.db)
	} `yaml:"database"`

	Dashboard struct {
		Enabled bool   `yaml:"enabled"` // Whether to enable the dashboard (default: false)
		Address string `yaml:"address"` // Dashboard server address (default: :8090)
	} `yaml:"dashboard"`

	RemoteControl struct {
		Enabled           bool   `yaml:"enabled"`             // Opt-in zero-trust remote config updates from node owner
		Secret            string `yaml:"secret"`              // Owner-only local HMAC secret (NEVER sent to server)
		AllowCookieUpdate bool   `yaml:"allow_cookie_update"` // Opt-in permission for signed remote cookie hot-reload
	} `yaml:"remote_control"`
}

// RuntimeOverrides stores owner-authorized runtime config changes inside the writable /data directory
// so changes survive container restarts even when config.yaml is mounted read-only (:ro).
type RuntimeOverrides struct {
	Paused            *bool   `json:"paused,omitempty"`
	FreeQuotaOnly     *bool   `json:"free_quota_only,omitempty"`
	GPCostWillingness *int    `json:"gp_cost_willingness,omitempty"`
	MaxGPCost         *int    `json:"max_gp_cost,omitempty"`
	Cookie            *string `json:"cookie,omitempty"`
	UpdatedAt         int64   `json:"updated_at,omitempty"`
}

// OverridesPath returns the path to node_overrides.json beside the SQLite database file.
func OverridesPath(dbPath string) string {
	dir := filepath.Dir(dbPath)
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "node_overrides.json")
}

// LoadOverrides loads persisted runtime overrides if present.
func LoadOverrides(dbPath string) (*RuntimeOverrides, error) {
	path := OverridesPath(dbPath)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ov RuntimeOverrides
	if err := json.Unmarshal(data, &ov); err != nil {
		return nil, err
	}
	return &ov, nil
}

// SaveOverrides atomically writes runtime overrides beside the database file with 0600 permissions.
func SaveOverrides(dbPath string, ov *RuntimeOverrides) error {
	path := OverridesPath(dbPath)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ov, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads the configuration from a YAML file
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config file: %w", err)
	}

	// Validate required fields
	if cfg.Node.ID == "" {
		return nil, fmt.Errorf("node.id is required")
	}
	if cfg.Node.Signature == "" {
		return nil, fmt.Errorf("node.signature is required")
	}
	if cfg.Server.URL == "" {
		return nil, fmt.Errorf("server.url is required")
	}
	if cfg.EHentai.Cookie == "" {
		return nil, fmt.Errorf("ehentai.cookie is required")
	}
	if cfg.Database.Path == "" {
		return nil, fmt.Errorf("database.path is required")
	}
	if cfg.Task.GPCostWillingness < 1 || cfg.Task.GPCostWillingness > 5 {
		return nil, fmt.Errorf("task.gp_cost_willingness must be between 1 and 5")
	}
	cfg.RemoteControl.Secret = strings.TrimSpace(cfg.RemoteControl.Secret)
	if cfg.RemoteControl.Enabled && len(cfg.RemoteControl.Secret) < 8 {
		return nil, fmt.Errorf("remote_control.secret must be at least 8 characters when remote_control.enabled is true")
	}

	return &cfg, nil
}
