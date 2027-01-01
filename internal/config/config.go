package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	RegionOverseas = "cc"
	RegionChina    = "cn"

	BaseURLOverseas = "https://api-prod.xteink.cc"
	BaseURLChina    = "https://api-prod.xteink.cn"

	// Web portals where users sign in and can copy their xt_token.
	PortalURLOverseas = "https://xtcloud.xteink.com/device"
	PortalURLChina    = "https://www.xteink.cn/device"
)

// PortalURL returns the XT-Cloud web portal for a region ("" if unknown).
func PortalURL(region string) string {
	switch region {
	case RegionOverseas:
		return PortalURLOverseas
	case RegionChina:
		return PortalURLChina
	}
	return ""
}

// Config holds non-secret user preferences stored in ~/.config/xteink-cli/config.json.
type Config struct {
	Region        string            `json:"region,omitempty"`
	BaseURL       string            `json:"base_url,omitempty"`
	DefaultDevice string            `json:"default_device,omitempty"`
	DeviceAliases map[string]string `json:"device_aliases,omitempty"`
	Email         string            `json:"email,omitempty"`
	UserNumber    int64             `json:"user_number,omitempty"`
	Nickname      string            `json:"nickname,omitempty"`
}

// Dir returns the configuration directory path.
func Dir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("XTEINK_CONFIG_DIR")); custom != "" {
		return custom, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "xteink-cli"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "xteink-cli"), nil
}

// Path returns the path to config.json.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads config.json, returning an empty default Config if it does not exist yet.
func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{Region: RegionOverseas}, nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.Region == "" {
		cfg.Region = RegionOverseas
	}
	return &cfg, nil
}

// Save atomically writes config.json with 0600 permissions.
func (c *Config) Save() error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir %s: %w", dir, err)
	}
	path := filepath.Join(dir, "config.json")
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit config %s: %w", path, err)
	}
	return nil
}

// EffectiveBaseURL resolves the API origin from overrides, env vars, and region.
func EffectiveBaseURL(overrideRegion, overrideBaseURL string, cfg *Config) (string, string, error) {
	if u := strings.TrimRight(strings.TrimSpace(overrideBaseURL), "/"); u != "" {
		return u, inferRegion(u, cfg), nil
	}
	if u := strings.TrimRight(strings.TrimSpace(os.Getenv("XTEINK_BASE_URL")), "/"); u != "" {
		return u, inferRegion(u, cfg), nil
	}
	if cfg != nil && strings.TrimSpace(cfg.BaseURL) != "" && overrideRegion == "" {
		u := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		return u, inferRegion(u, cfg), nil
	}
	region := strings.ToLower(strings.TrimSpace(overrideRegion))
	if region == "" {
		region = strings.ToLower(strings.TrimSpace(os.Getenv("XTEINK_REGION")))
	}
	if region == "" && cfg != nil {
		region = strings.ToLower(strings.TrimSpace(cfg.Region))
	}
	if region == "" {
		region = RegionOverseas
	}
	base, err := BaseURLForRegion(region)
	if err != nil {
		return "", "", err
	}
	return base, region, nil
}

// BaseURLForRegion maps cc/overseas or cn/china to its production API host.
func BaseURLForRegion(region string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "", "cc", "overseas", "global":
		return BaseURLOverseas, nil
	case "cn", "china":
		return BaseURLChina, nil
	default:
		return "", fmt.Errorf("unsupported region %q (use cc or cn)", region)
	}
}

// NormalizeRegion normalizes aliases like "overseas" -> "cc" and "china" -> "cn".
func NormalizeRegion(region string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "", "cc", "overseas", "global":
		return RegionOverseas, nil
	case "cn", "china":
		return RegionChina, nil
	case "auto":
		return "auto", nil
	default:
		return "", fmt.Errorf("unsupported region %q (use auto, cc, or cn)", region)
	}
}

func inferRegion(baseURL string, cfg *Config) string {
	lower := strings.ToLower(baseURL)
	if strings.Contains(lower, ".xteink.cn") {
		return RegionChina
	}
	if strings.Contains(lower, ".xteink.cc") {
		return RegionOverseas
	}
	if cfg != nil && cfg.Region != "" {
		return cfg.Region
	}
	return RegionOverseas
}
