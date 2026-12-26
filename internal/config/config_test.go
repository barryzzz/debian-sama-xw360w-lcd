package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeAndAtomicSave(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")

	// Legacy config without explicit style infers logo_carousel and clamps brightness
	if err := os.WriteFile(cfgPath, []byte(`{"logo":"assets/about-logo.png","brightness":150}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := Load(cfgPath)
	if loaded.Style != "logo_carousel" || loaded.Brightness != 100 || loaded.SampleInterval != 1.0 {
		t.Fatalf("unexpected legacy load: %+v", loaded)
	}

	saved, err := Save(cfgPath, map[string]any{
		"style":           "dual_arc_cockpit",
		"sample_interval": 0.5,
		"fps":             14,
		"startup_delay":   5,
	}, false)
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if saved.Style != "dual_arc_cockpit" || saved.SampleInterval != 0.5 || saved.FPS != 14.0 || saved.StartupDelay != 5.0 {
		t.Fatalf("unexpected saved config: %+v", saved)
	}

	clamped := NormalizeMap(map[string]any{
		"sample_interval": 0.01,
		"fps":             999,
		"orientation":     "invalid",
	})
	if clamped.SampleInterval != 0.25 || clamped.FPS != 24.0 || clamped.Orientation != "portrait" {
		t.Fatalf("unexpected clamped config: %+v", clamped)
	}
}
