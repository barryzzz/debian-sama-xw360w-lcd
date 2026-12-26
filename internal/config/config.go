package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
)

var ValidStyles = []string{
	"logo_carousel",
	"dual_arc_cockpit",
	"cyber_hud_grid",
	"custom",
	"official",
	"simple",
}

var ValidOrientations = []string{
	"portrait",
	"landscape",
	"reverse-portrait",
	"reverse-landscape",
}

var ValidLogLevels = []string{"DEBUG", "INFO", "WARNING", "ERROR"}

// Config represents config.json with 100% compatibility with the Python v0.2.0 schema.
type Config struct {
	Style             string  `json:"style"`
	CustomLayout      *string `json:"custom_layout"`
	Logo              *string `json:"logo"`
	Background        *string `json:"background"`
	Theme             *string `json:"theme"`
	Orientation       string  `json:"orientation"`
	Brightness        int     `json:"brightness"`
	SampleInterval    float64 `json:"sample_interval"`
	SlideSeconds      float64 `json:"slide_seconds"`
	TransitionSeconds float64 `json:"transition_seconds"`
	Sheen             bool    `json:"sheen"`
	FPS               float64 `json:"fps"`
	Sweep             float64 `json:"sweep"`
	WakeOnResume      bool    `json:"wake_on_resume"`
	StartupDelay      float64 `json:"startup_delay"`
	LogLevel          string  `json:"log_level"`
	ManagerHost       string  `json:"manager_host"`
	ManagerPort       int     `json:"manager_port"`
	AutoApply         bool    `json:"auto_apply"`
}

func strPtr(s string) *string { return &s }

func DefaultConfig() Config {
	return Config{
		Style:             "logo_carousel",
		CustomLayout:      nil,
		Logo:              strPtr("assets/about-logo.png"),
		Background:        nil,
		Theme:             nil,
		Orientation:       "portrait",
		Brightness:        85,
		SampleInterval:    1.0,
		SlideSeconds:      4.0,
		TransitionSeconds: 0.45,
		Sheen:             true,
		FPS:               18.0,
		Sweep:             1.0,
		WakeOnResume:      true,
		StartupDelay:      0.0,
		LogLevel:          "INFO",
		ManagerHost:       "127.0.0.1",
		ManagerPort:       18360,
		AutoApply:         true,
	}
}

func contains(list []string, val string) bool {
	for _, s := range list {
		if s == val {
			return true
		}
	}
	return false
}

func clampFloat(v, def, lo, hi float64, decimals int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = def
	}
	if v < lo {
		v = lo
	} else if v > hi {
		v = hi
	}
	scale := math.Pow(10, float64(decimals))
	return math.Round(v*scale) / scale
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func asFloat(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	}
	return def
}

func asBool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func asOptString(v any) *string {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		return &s
	}
	return nil
}

// NormalizeMap merges partial raw JSON map onto defaults and validates every field.
func NormalizeMap(raw map[string]any) Config {
	cfg := DefaultConfig()
	if raw == nil {
		return cfg
	}

	if v, exists := raw["custom_layout"]; exists {
		cfg.CustomLayout = asOptString(v)
	}
	if v, exists := raw["logo"]; exists {
		cfg.Logo = asOptString(v)
	}
	if v, exists := raw["background"]; exists {
		cfg.Background = asOptString(v)
	}
	if v, exists := raw["theme"]; exists {
		cfg.Theme = asOptString(v)
	}

	styleRaw, hasStyle := raw["style"]
	styleStr, _ := styleRaw.(string)
	if !hasStyle || !contains(ValidStyles, styleStr) {
		if cfg.Theme != nil {
			cfg.Style = "official"
		} else if cfg.Logo != nil {
			cfg.Style = "logo_carousel"
		} else {
			cfg.Style = "simple"
		}
	} else {
		cfg.Style = styleStr
	}

	if v, ok := raw["orientation"].(string); ok && contains(ValidOrientations, v) {
		cfg.Orientation = v
	}
	if v, ok := raw["brightness"]; ok {
		cfg.Brightness = clampInt(int(math.Round(asFloat(v, 85))), 0, 100)
	}
	if v, ok := raw["sample_interval"]; ok {
		cfg.SampleInterval = clampFloat(asFloat(v, 1.0), 1.0, 0.25, 10.0, 2)
	}
	if v, ok := raw["slide_seconds"]; ok {
		cfg.SlideSeconds = clampFloat(asFloat(v, 4.0), 4.0, 1.0, 60.0, 2)
	}
	if v, ok := raw["transition_seconds"]; ok {
		cfg.TransitionSeconds = clampFloat(asFloat(v, 0.45), 0.45, 0.0, 2.0, 2)
	}
	if v, ok := raw["sheen"]; ok {
		cfg.Sheen = asBool(v, true)
	}
	if v, ok := raw["fps"]; ok {
		cfg.FPS = clampFloat(asFloat(v, 18.0), 18.0, 1.0, 24.0, 1)
	}
	if v, ok := raw["sweep"]; ok {
		cfg.Sweep = clampFloat(asFloat(v, 1.0), 1.0, 0.0, 5.0, 2)
	}
	if v, ok := raw["wake_on_resume"]; ok {
		cfg.WakeOnResume = asBool(v, true)
	}
	if v, ok := raw["startup_delay"]; ok {
		cfg.StartupDelay = clampFloat(asFloat(v, 0.0), 0.0, 0.0, 60.0, 1)
	}
	if v, ok := raw["log_level"].(string); ok {
		upper := strings.ToUpper(strings.TrimSpace(v))
		if contains(ValidLogLevels, upper) {
			cfg.LogLevel = upper
		}
	}
	if v, ok := raw["manager_host"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.ManagerHost = strings.TrimSpace(v)
	}
	if v, ok := raw["manager_port"]; ok {
		cfg.ManagerPort = clampInt(int(math.Round(asFloat(v, 18360))), 1024, 65535)
	}
	if v, ok := raw["auto_apply"]; ok {
		cfg.AutoApply = asBool(v, true)
	}
	return cfg
}

// ToMap converts Config to a generic map so partial updates merge cleanly.
func (c Config) ToMap() map[string]any {
	data, _ := json.Marshal(c)
	out := make(map[string]any)
	_ = json.Unmarshal(data, &out)
	return out
}

func Load(path string) Config {
	data, err := os.ReadFile(path)
	if err != nil {
		return DefaultConfig()
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return DefaultConfig()
	}
	return NormalizeMap(raw)
}

// Save atomically merges updates onto the existing config file and writes JSON.
func Save(path string, updates map[string]any, replace bool) (Config, error) {
	merged := make(map[string]any)
	if !replace {
		merged = Load(path).ToMap()
	}
	for k, v := range updates {
		merged[k] = v
	}
	normalized := NormalizeMap(merged)

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return normalized, err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return normalized, err
	}
	tmpName := tmp.Name()
	enc, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return normalized, err
	}
	enc = append(enc, '\n')
	if _, err := tmp.Write(enc); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return normalized, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return normalized, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return normalized, err
	}
	return normalized, nil
}

// DetectProjectRoot locates the repository root from working directory or executable path.
func DetectProjectRoot() string {
	if env := os.Getenv("SAMA_LCD_ROOT"); env != "" {
		if abs, err := filepath.Abs(env); err == nil {
			return abs
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if hasRootMarkers(cwd) {
			return cwd
		}
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			dir := filepath.Dir(resolved)
			for i := 0; i < 4; i++ {
				if hasRootMarkers(dir) {
					return dir
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
		}
	}
	cwd, _ := os.Getwd()
	return cwd
}

func hasRootMarkers(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "config.example.json")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "web_ui")); err == nil {
		return true
	}
	return false
}

func ResolvePath(root string, raw *string) string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return ""
	}
	p := strings.TrimSpace(*raw)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

func RelativeToRoot(root, path string) string {
	absRoot, err1 := filepath.Abs(root)
	absPath, err2 := filepath.Abs(path)
	if err1 != nil || err2 != nil {
		return path
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}

func FileMtime(path string) int64 {
	if path == "" {
		return 0
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.ModTime().UnixNano()
}
