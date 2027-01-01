package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultServerURL is the official Archive-at-Home WebSocket endpoint.
const DefaultServerURL = "wss://api.archive-at-home.org/ws"

// ErrConfigNeedsSetup indicates the config file is missing required fields or still contains template placeholders.
var ErrConfigNeedsSetup = errors.New("config needs setup")

// Config holds the node configuration
type Config struct {
	Node struct {
		ID        string `yaml:"id"`        // Unique node identifier
		Signature string `yaml:"signature"` // ED25519 signature (Base64 encoded)
	} `yaml:"node"`

	Server struct {
		URL string `yaml:"url"` // WebSocket server URL (e.g., wss://api.archive-at-home.org/ws)
	} `yaml:"server"`

	EHentai struct {
		Cookie    string `yaml:"cookie"`      // EHentai cookie (ipb_member_id=xxx; ipb_pass_hash=xxx; optionally igneous=xxx)
		MaxGPCost int    `yaml:"max_gp_cost"` // Maximum GP cost per day (-1 for unlimited, 0 for free-quota-only)
		Proxy     string `yaml:"proxy"`       // Optional proxy URL for E-Hentai/ExHentai only (http://, https://, socks5://, socks5h://)
	} `yaml:"ehentai"`

	Task struct {
		GPCostWillingness int `yaml:"gp_cost_willingness"` // Contributor willingness to spend GP (1-5)
	} `yaml:"task"`

	Database struct {
		Path string `yaml:"path"` // SQLite database path (default: /data/db.db or ./data/db.db)
	} `yaml:"database"`

	Dashboard struct {
		Enabled bool   `yaml:"enabled"` // Whether to enable the dashboard (default: true)
		Address string `yaml:"address"` // Dashboard server address (default: :8090)
	} `yaml:"dashboard"`

	RemoteControl struct {
		Enabled           bool   `yaml:"enabled"`             // Opt-in remote config updates from node owner (/account)
		RequireSignature  *bool  `yaml:"require_signature"`   // Optional: nil/auto (true when secret is set, false when secret is empty for account-bound mode)
		Secret            string `yaml:"secret"`              // Optional owner-only local HMAC secret (leave empty for account-bound passwordless mode)
		AllowCookieUpdate bool   `yaml:"allow_cookie_update"` // Opt-in permission for remote cookie hot-reload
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

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isExistingDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// BuildDefaultTemplate generates an editable config.yaml template.
func BuildDefaultTemplate(dbPath string) string {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = "./data/db.db"
	}
	return fmt.Sprintf(`# Archive-at-Home Node 配置文件
# 填完 node.id、node.signature、ehentai.cookie 后保存，程序将在 10 秒内自动检测并启动（或重启容器）

server:
  url: "%s"

node:
  # 联系平台管理员获取节点 ID 与 ED25519 签名
  id: "node-001"
  signature: "SIGNATURE_HERE"

ehentai:
  # 至少包含 ipb_member_id=...; ipb_pass_hash=...; （非捐赠账号建议补充 igneous=...）
  cookie: ""
  # 每日 GP 消耗上限：-1=不限制，0=仅使用免费配额（不消耗 GP）
  max_gp_cost: -1
  # 可选：仅用于访问 E-Hentai / ExHentai 的代理，支持 http://、https://、socks5://、socks5h://（可带 user:pass@），留空直连
  proxy: ""

task:
  # GP 消耗意愿（1-5），越高越优先被分配 GP 任务
  gp_cost_willingness: 3

database:
  path: "%s"

dashboard:
  enabled: true
  address: ":8090"

# 可选：启用节点主官网远程调参（/account -> 我的节点）
# - 留空 secret（或 require_signature: false）：绑定账户免密模式，直接信任绑定的 TG 账号身份
# - 填入 secret（≥8位）：零信任 HMAC 签名模式，连管理员也无法代改
remote_control:
  enabled: false
  require_signature: false
  secret: ""
  allow_cookie_update: false
`, DefaultServerURL, dbPath)
}

// CandidatePaths returns ordered candidate config paths.
func CandidatePaths(explicitPath string) []string {
	if p := strings.TrimSpace(explicitPath); p != "" {
		return []string{p}
	}
	if envPath := strings.TrimSpace(os.Getenv("CONFIG_PATH")); envPath != "" {
		return []string{envPath}
	}
	return []string{
		"config.yaml",
		"/data/config.yaml",
		"/config/config.yaml",
		"./data/config.yaml",
	}
}

// ResolveOrInit locates an existing config.yaml across common paths;
// if none exists, it creates a starter template in /data/config.yaml (Docker) or ./config.yaml (binary).
func ResolveOrInit(explicitPath string) (resolvedPath string, created bool, err error) {
	for _, p := range CandidatePaths(explicitPath) {
		if isRegularFile(p) {
			return p, false, nil
		}
	}

	target := strings.TrimSpace(explicitPath)
	if target == "" {
		target = strings.TrimSpace(os.Getenv("CONFIG_PATH"))
	}
	if target == "" {
		switch {
		case isExistingDir("/data"):
			target = "/data/config.yaml"
		case isExistingDir("/config"):
			target = "/config/config.yaml"
		default:
			target = "config.yaml"
		}
	}

	if isExistingDir(target) {
		return target, false, fmt.Errorf("%s is a directory, not a file (mount a directory to /data or /config instead, or mount a file to /config.yaml)", target)
	}

	dbPath := "./data/db.db"
	if strings.HasPrefix(target, "/data/") || isExistingDir("/data") {
		dbPath = "/data/db.db"
	}

	dir := filepath.Dir(target)
	if dir != "" && dir != "." {
		if mkErr := os.MkdirAll(dir, 0755); mkErr != nil {
			return target, false, fmt.Errorf("create config directory %s: %w", dir, mkErr)
		}
	}

	if writeErr := os.WriteFile(target, []byte(BuildDefaultTemplate(dbPath)), 0644); writeErr != nil {
		return target, false, fmt.Errorf("write starter config %s: %w", target, writeErr)
	}
	return target, true, nil
}

// HasEnvConfig reports whether required AAH_* environment variables are provided.
func HasEnvConfig() bool {
	return strings.TrimSpace(os.Getenv("AAH_NODE_ID")) != "" &&
		strings.TrimSpace(os.Getenv("AAH_NODE_SIGNATURE")) != "" &&
		strings.TrimSpace(os.Getenv("AAH_EHENTAI_COOKIE")) != ""
}

// LoadFromEnv loads configuration directly from AAH_* environment variables (ideal for NAS / iKuai GUI).
func LoadFromEnv() (*Config, error) {
	var cfg Config
	cfg.Node.ID = strings.TrimSpace(os.Getenv("AAH_NODE_ID"))
	cfg.Node.Signature = strings.TrimSpace(os.Getenv("AAH_NODE_SIGNATURE"))
	cfg.Server.URL = strings.TrimSpace(os.Getenv("AAH_SERVER_URL"))
	if cfg.Server.URL == "" {
		cfg.Server.URL = DefaultServerURL
	}
	cfg.EHentai.Cookie = strings.TrimSpace(os.Getenv("AAH_EHENTAI_COOKIE"))
	cfg.EHentai.Proxy = strings.TrimSpace(os.Getenv("AAH_EHENTAI_PROXY"))
	cfg.EHentai.MaxGPCost = -1
	if v := strings.TrimSpace(os.Getenv("AAH_MAX_GP_COST")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_MAX_GP_COST: %w", err)
		}
		cfg.EHentai.MaxGPCost = n
	}

	cfg.Task.GPCostWillingness = 3
	if v := strings.TrimSpace(os.Getenv("AAH_GP_WILLINGNESS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_GP_WILLINGNESS: %w", err)
		}
		cfg.Task.GPCostWillingness = n
	}

	cfg.Database.Path = strings.TrimSpace(os.Getenv("AAH_DB_PATH"))
	if cfg.Database.Path == "" {
		if isExistingDir("/data") {
			cfg.Database.Path = "/data/db.db"
		} else {
			cfg.Database.Path = "./data/db.db"
		}
	}

	cfg.Dashboard.Enabled = true
	if v := strings.TrimSpace(os.Getenv("AAH_DASHBOARD_ENABLED")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_DASHBOARD_ENABLED: %w", err)
		}
		cfg.Dashboard.Enabled = b
	}
	cfg.Dashboard.Address = strings.TrimSpace(os.Getenv("AAH_DASHBOARD_ADDR"))
	if cfg.Dashboard.Address == "" {
		cfg.Dashboard.Address = ":8090"
	}

	if v := strings.TrimSpace(os.Getenv("AAH_REMOTE_CONTROL_ENABLED")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_REMOTE_CONTROL_ENABLED: %w", err)
		}
		cfg.RemoteControl.Enabled = b
	}
	if v := strings.TrimSpace(os.Getenv("AAH_REMOTE_CONTROL_REQUIRE_SIGNATURE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_REMOTE_CONTROL_REQUIRE_SIGNATURE: %w", err)
		}
		cfg.RemoteControl.RequireSignature = &b
	}
	cfg.RemoteControl.Secret = strings.TrimSpace(os.Getenv("AAH_REMOTE_CONTROL_SECRET"))
	if v := strings.TrimSpace(os.Getenv("AAH_REMOTE_CONTROL_ALLOW_COOKIE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid AAH_REMOTE_CONTROL_ALLOW_COOKIE: %w", err)
		}
		cfg.RemoteControl.AllowCookieUpdate = b
	}

	if err := validateConfig(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func isPlaceholder(val string, samples ...string) bool {
	v := strings.TrimSpace(val)
	if v == "" {
		return true
	}
	for _, s := range samples {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func validateConfig(cfg *Config) error {
	cfg.Node.ID = strings.TrimSpace(cfg.Node.ID)
	cfg.Node.Signature = strings.TrimSpace(cfg.Node.Signature)
	cfg.Server.URL = strings.TrimSpace(cfg.Server.URL)
	cfg.EHentai.Cookie = strings.TrimSpace(cfg.EHentai.Cookie)
	cfg.EHentai.Proxy = strings.TrimSpace(cfg.EHentai.Proxy)
	if cfg.EHentai.Proxy == "" {
		cfg.EHentai.Proxy = strings.TrimSpace(os.Getenv("AAH_EHENTAI_PROXY"))
	}
	cfg.Database.Path = strings.TrimSpace(cfg.Database.Path)
	cfg.Dashboard.Address = strings.TrimSpace(cfg.Dashboard.Address)
	cfg.RemoteControl.Secret = strings.TrimSpace(cfg.RemoteControl.Secret)

	if cfg.Server.URL == "" {
		cfg.Server.URL = DefaultServerURL
	}
	if cfg.Database.Path == "" {
		if isExistingDir("/data") {
			cfg.Database.Path = "/data/db.db"
		} else {
			cfg.Database.Path = "./data/db.db"
		}
	}
	if cfg.Task.GPCostWillingness == 0 {
		cfg.Task.GPCostWillingness = 3
	}
	if cfg.Dashboard.Address == "" {
		cfg.Dashboard.Address = ":8090"
	}

	if cfg.Node.ID == "" {
		return fmt.Errorf("%w: node.id is required", ErrConfigNeedsSetup)
	}
	if isPlaceholder(cfg.Node.Signature, "SIGNATURE_HERE", "base64-signature") {
		return fmt.Errorf("%w: node.signature is required (replace placeholder with your ED25519 signature)", ErrConfigNeedsSetup)
	}
	if isPlaceholder(cfg.EHentai.Cookie, "your-ehentai-cookie") {
		return fmt.Errorf("%w: ehentai.cookie is required", ErrConfigNeedsSetup)
	}
	if cfg.EHentai.Proxy != "" {
		u, err := url.Parse(cfg.EHentai.Proxy)
		if err != nil || u.Host == "" {
			return fmt.Errorf("invalid ehentai.proxy URL %q (expected e.g. http://127.0.0.1:7890 or socks5://127.0.0.1:1080)", cfg.EHentai.Proxy)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return fmt.Errorf("unsupported ehentai.proxy scheme %q (supported: http, https, socks5, socks5h)", u.Scheme)
		}
	}
	if cfg.Task.GPCostWillingness < 1 || cfg.Task.GPCostWillingness > 5 {
		return fmt.Errorf("task.gp_cost_willingness must be between 1 and 5")
	}
	if cfg.RemoteControl.Enabled && cfg.RemoteControlRequiresSignature() && len(cfg.RemoteControl.Secret) < 8 {
		return fmt.Errorf("remote_control.secret must be at least 8 characters when remote_control.require_signature is enabled")
	}
	return nil
}

// RemoteControlRequiresSignature reports whether remote config updates must carry an HMAC-SHA256 signature.
// When require_signature is omitted, signature verification is automatically enabled if secret is non-empty,
// and disabled (account-bound passwordless mode) if secret is empty.
func (c *Config) RemoteControlRequiresSignature() bool {
	if c.RemoteControl.RequireSignature != nil {
		return *c.RemoteControl.RequireSignature
	}
	return strings.TrimSpace(c.RemoteControl.Secret) != ""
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

	if err := validateConfig(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}
