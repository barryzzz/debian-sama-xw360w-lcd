package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/render"
)

func TestWebServerFullAPIAndPreviews(t *testing.T) {
	tmp := t.TempDir()
	// Copy real web_ui + create sample logo
	assetsDir := filepath.Join(tmp, "assets")
	uiDir := filepath.Join(tmp, "web_ui")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<html>SAMA XW360W Go</html>"), 0o644)

	logo := render.NewCanvas(480, 480, color.RGBA{R: 16, G: 25, B: 34, A: 255})
	render.FillCircle(logo, 240, 240, 110, color.RGBA{R: 158, G: 206, B: 106, A: 255})
	f, err := os.Create(filepath.Join(assetsDir, "about-logo.png"))
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, logo)
	f.Close()

	srv := NewServer(tmp)
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. GET /api/state
	resp, err := http.Get(ts.URL + "/api/state")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/state failed: %v", err)
	}
	var st map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st["engine"] != "go" {
		t.Fatalf("expected engine=go, got %v", st["engine"])
	}
	if presets, ok := st["presets"].([]any); !ok || len(presets) != 3 {
		t.Fatalf("expected 3 presets, got %v", st["presets"])
	}

	// 2. POST /api/config
	cfgBody := `{"style":"cyber_hud_grid","sample_interval":0.5,"fps":14,"brightness":77}`
	resp, err = http.Post(ts.URL+"/api/config", "application/json", bytes.NewBufferString(cfgBody))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/config failed: %v", err)
	}
	resp.Body.Close()
	loaded := config.Load(filepath.Join(tmp, "config.json"))
	if loaded.Style != "cyber_hud_grid" || loaded.SampleInterval != 0.5 || loaded.Brightness != 77 {
		t.Fatalf("config not saved properly: %+v", loaded)
	}

	// 3. Preset PNG previews (all 3 styles)
	for _, style := range []string{"logo_carousel", "dual_arc_cockpit", "cyber_hud_grid"} {
		r, err := http.Get(ts.URL + "/api/preview/preset/" + style + ".png?simulate=1")
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("preview %s failed: %v status=%d", style, err, r.StatusCode)
		}
		img, err := png.Decode(r.Body)
		r.Body.Close()
		if err != nil || img.Bounds().Dx() != 480 || img.Bounds().Dy() != 480 {
			t.Fatalf("invalid 480x480 PNG for %s: err=%v bounds=%v", style, err, img.Bounds())
		}
	}

	// 4. POST /api/layouts & /api/preview/custom
	tpl := render.MakeTemplateLayout("dual_arc_cockpit")
	tpl.ID = "go-diy-test"
	tpl.Name = "Go DIY 测试"
	layPayload, _ := json.Marshal(map[string]any{"layout": tpl, "apply": true})
	resp, err = http.Post(ts.URL+"/api/layouts", "application/json", bytes.NewReader(layPayload))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/layouts failed: %v", err)
	}
	resp.Body.Close()

	prevPayload, _ := json.Marshal(map[string]any{
		"layout":  tpl,
		"metrics": map[string]any{"cpu_temp": 72, "cpu_load": 85},
	})
	resp, err = http.Post(ts.URL+"/api/preview/custom", "application/json", bytes.NewReader(prevPayload))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/preview/custom failed: %v", err)
	}
	customImg, err := png.Decode(resp.Body)
	resp.Body.Close()
	if err != nil || customImg.Bounds().Dx() != 480 || customImg.Bounds().Dy() != 480 {
		t.Fatalf("invalid custom preview PNG")
	}

	// 5. POST /api/assets/upload
	var imgBuf bytes.Buffer
	_ = png.Encode(&imgBuf, render.NewCanvas(32, 32, color.RGBA{R: 125, G: 207, B: 255, A: 255}))
	upPayload, _ := json.Marshal(map[string]any{
		"filename":    "icon.png",
		"data_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(imgBuf.Bytes()),
	})
	resp, err = http.Post(ts.URL+"/api/assets/upload", "application/json", bytes.NewReader(upPayload))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/assets/upload failed: %v", err)
	}
	var upRes map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&upRes)
	resp.Body.Close()
	if upRes["ok"] != true {
		t.Fatalf("upload not ok: %v", upRes)
	}

	// 6. Static UI
	resp, err = http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET / failed: %v", err)
	}
	resp.Body.Close()

	// Ensure image.Rectangle is checked
	var _ image.Rectangle = customImg.Bounds()
}
