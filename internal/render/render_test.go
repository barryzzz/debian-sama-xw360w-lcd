package render

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"sama-xw360w-lcd/internal/metrics"
)

func f64(v float64) *float64 { return &v }
func iPtr(v int) *int        { return &v }

func sampleMetrics() metrics.SystemMetrics {
	return metrics.SystemMetrics{
		CPUTemp:     f64(54.2),
		CPULoad:     f64(42.5),
		GPUTemp:     f64(58.0),
		GPULoad:     f64(68.0),
		RAMPercent:  f64(48.0),
		RAMUsedGB:   f64(15.4),
		RAMTotalGB:  f64(32.0),
		CPUPowerW:   f64(64.0),
		GPUPowerW:   f64(148.0),
		GPUClockMHz: f64(2520.0),
		CPUClockMHz: f64(4850.0),
		PumpRPM:     iPtr(2680),
		DiskPercent: f64(54.0),
	}
}

func TestAllThreePresetsAndDIYRenderCleanly(t *testing.T) {
	tmp := t.TempDir()
	logoPath := filepath.Join(tmp, "logo.png")
	logo := NewCanvas(480, 480, RGB(16, 25, 34))
	FillCircle(logo, 240, 240, 120, color.RGBA{R: 158, G: 206, B: 106, A: 255})
	f, err := os.Create(logoPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, logo)
	f.Close()

	m := sampleMetrics()
	hist := map[string][]float64{
		"cpu_load": {20, 30, 42, 50, 45, 42},
		"gpu_load": {15, 35, 55, 68, 64, 68},
	}
	now := time.Date(2026, 12, 26, 21, 5, 10, 0, time.Local)

	dash, err := NewLogoDashboard(logoPath)
	if err != nil {
		t.Fatalf("NewLogoDashboard: %v", err)
	}
	f1 := dash.Render(m, "cpu", nil)
	sheenVal := 0.5
	f1Sheen := dash.Render(m, "cpu", &sheenVal)
	if string(f1.Pix) == string(f1Sheen.Pix) {
		t.Fatalf("expected sheen to brighten logo")
	}
	panel, px, py := dash.RenderPanelRegion(m, "temp")
	if px != PanelBox.Min.X || py != PanelBox.Min.Y || panel.Bounds().Dx() != PanelBox.Dx() || panel.Bounds().Dy() != PanelBox.Dy() {
		t.Fatalf("panel box mismatch")
	}
	trans, tx, ty := dash.RenderTransitionRegion(m, "cpu", "gpu", 0.5)
	if tx != PanelBox.Min.X || ty != PanelBox.Min.Y || trans.Bounds().Dx() != PanelBox.Dx() {
		t.Fatalf("transition box mismatch")
	}

	cockpit := NewDualArcCockpitStyle()
	f2 := cockpit.Render(m, hist, now)
	cyber := NewCyberHudGridStyle()
	f3 := cyber.Render(m, hist, now)

	if string(f1.Pix) == string(f2.Pix) || string(f2.Pix) == string(f3.Pix) {
		t.Fatalf("expected all 3 presets to render distinct frames")
	}

	// Empty sensors must not panic
	empty := metrics.SystemMetrics{}
	_ = dash.Render(empty, "temp", nil)
	_ = cockpit.Render(empty, nil, now)
	_ = cyber.Render(empty, nil, now)

	// DIY layout with all 8 widget types + persistence
	lay := MakeTemplateLayout("starter")
	lay.ID = "all-widgets"
	lay.Elements = append(lay.Elements,
		map[string]any{"id": "a1", "type": "arc", "x": 240, "y": 240, "source": "gpu_load", "radius": 200, "thickness": 12, "show_value": true},
		map[string]any{"id": "s1", "type": "sparkline", "x": 240, "y": 310, "source": "cpu_load", "width": 200, "height": 60},
		map[string]any{"id": "c1", "type": "clock", "style": "analog", "x": 120, "y": 120, "radius": 36, "show_seconds": true},
		map[string]any{"id": "c2", "type": "clock", "style": "digital", "x": 350, "y": 120, "font_size": 20},
	)
	layDir := filepath.Join(tmp, "layouts")
	saved, err := SaveLayout(layDir, map[string]any{
		"id": lay.ID, "name": lay.Name, "canvas": lay.Canvas, "elements": lay.Elements,
	})
	if err != nil {
		t.Fatalf("SaveLayout: %v", err)
	}
	loaded, err := LoadLayout(layDir, saved.ID)
	if err != nil || loaded == nil {
		t.Fatalf("LoadLayout: %v", err)
	}
	diyImg := NewCustomLayoutRenderer(*loaded, tmp).Render(m, hist, now)
	if diyImg.Bounds().Dx() != 480 || diyImg.Bounds().Dy() != 480 {
		t.Fatalf("unexpected diy size: %v", diyImg.Bounds())
	}
	if !DeleteLayout(layDir, saved.ID) {
		t.Fatalf("DeleteLayout failed")
	}
}
