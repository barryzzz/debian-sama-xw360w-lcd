package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/metrics"
	"sama-xw360w-lcd/internal/render"
	"sama-xw360w-lcd/internal/service"
)

const MaxUploadBytes = 8 * 1024 * 1024

var uploadNameRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

type MetricsBroker struct {
	sampler  *metrics.Sampler
	mu       sync.RWMutex
	latest   metrics.SystemMetrics
	history  map[string][]float64
	lastRead atomic.Int64
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewMetricsBroker(interval time.Duration) *MetricsBroker {
	s := metrics.NewSampler(interval)
	s.Prime()
	b := &MetricsBroker{
		sampler: s,
		history: map[string][]float64{},
	}
	b.lastRead.Store(time.Now().Unix())
	return b
}

func (b *MetricsBroker) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		select {
		case <-time.After(120 * time.Millisecond):
		case <-ctx.Done():
			return
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			// Skip background polling (and nvidia-smi forks) when no HTTP client is active.
			if time.Now().Unix()-b.lastRead.Load() <= 15 {
				m := b.sampler.Sample(true)
				h := b.sampler.History()
				b.mu.Lock()
				b.latest = m
				b.history = h
				b.mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (b *MetricsBroker) Stop() {
	if b.cancel != nil {
		b.cancel()
		b.wg.Wait()
	}
}

func (b *MetricsBroker) Snapshot() (metrics.SystemMetrics, map[string][]float64) {
	b.lastRead.Store(time.Now().Unix())
	b.mu.RLock()
	m := b.latest
	h := make(map[string][]float64, len(b.history))
	for k, v := range b.history {
		cp := make([]float64, len(v))
		copy(cp, v)
		h[k] = cp
	}
	b.mu.RUnlock()
	if m.CPUTemp == nil && m.CPULoad == nil && m.RAMPercent == nil {
		m = b.sampler.Sample(true)
		h = b.sampler.History()
	}
	return m, h
}

type Server struct {
	ProjectRoot    string
	ConfigPath     string
	LayoutsDir     string
	UploadsDir     string
	WebUIDir       string
	Broker         *MetricsBroker
	lastActivity   atomic.Int64
	closeHintAt    atomic.Int64
	idleTimeout    time.Duration

	renderMu sync.Mutex
	cockpit  *render.DualArcCockpitStyle
	cyber    *render.CyberHudGridStyle
	logoPath string
	logoDash *render.LogoDashboard
}

func NewServer(projectRoot string) *Server {
	s := &Server{
		ProjectRoot: projectRoot,
		ConfigPath:  filepath.Join(projectRoot, "config.json"),
		LayoutsDir:  filepath.Join(projectRoot, "user_data", "layouts"),
		UploadsDir:  filepath.Join(projectRoot, "user_data", "uploads"),
		WebUIDir:    filepath.Join(projectRoot, "web_ui"),
		Broker:      NewMetricsBroker(time.Second),
	}
	s.lastActivity.Store(time.Now().UnixNano())
	s.Broker.Start()
	return s
}

func (s *Server) Close() {
	if s.Broker != nil {
		s.Broker.Stop()
	}
}

func (s *Server) getLogoDashboardLocked(logoPath string) (*render.LogoDashboard, error) {
	if s.logoDash != nil && s.logoPath == logoPath {
		return s.logoDash, nil
	}
	d, err := render.NewLogoDashboard(logoPath)
	if err != nil {
		return nil, err
	}
	s.logoPath = logoPath
	s.logoDash = d
	return d, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writePNG(w http.ResponseWriter, img *image.RGBA) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func readJSONBody(r *http.Request) (map[string]any, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxUploadBytes*2+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxUploadBytes*2 {
		return nil, fmt.Errorf("请求体过大")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("请求体必须是 JSON 对象：%w", err)
	}
	return out, nil
}

func overrideMetrics(base metrics.SystemMetrics, ov map[string]any) metrics.SystemMetrics {
	if len(ov) == 0 {
		return base
	}
	parseF := func(key string, cur *float64) *float64 {
		raw, ok := ov[key]
		if !ok || raw == nil || raw == "" {
			return cur
		}
		switch x := raw.(type) {
		case float64:
			v := x
			return &v
		case string:
			if v, err := strconv.ParseFloat(x, 64); err == nil {
				return &v
			}
		}
		return cur
	}
	base.CPULoad = parseF("cpu_load", base.CPULoad)
	base.CPUTemp = parseF("cpu_temp", base.CPUTemp)
	base.GPULoad = parseF("gpu_load", base.GPULoad)
	base.GPUTemp = parseF("gpu_temp", base.GPUTemp)
	base.RAMPercent = parseF("ram_percent", base.RAMPercent)
	base.RAMUsedGB = parseF("ram_used_gb", base.RAMUsedGB)
	base.RAMTotalGB = parseF("ram_total_gb", base.RAMTotalGB)
	base.CPUPowerW = parseF("cpu_power_w", base.CPUPowerW)
	base.GPUPowerW = parseF("gpu_power_w", base.GPUPowerW)
	base.GPUClockMHz = parseF("gpu_clock_mhz", base.GPUClockMHz)
	base.GPUMemPercent = parseF("gpu_mem_percent", base.GPUMemPercent)
	base.CPUClockMHz = parseF("cpu_clock_mhz", base.CPUClockMHz)
	base.DiskPercent = parseF("disk_percent", base.DiskPercent)
	if raw, ok := ov["pump_rpm"]; ok && raw != nil && raw != "" {
		switch x := raw.(type) {
		case float64:
			v := int(x)
			base.PumpRPM = &v
		case string:
			if v, err := strconv.Atoi(x); err == nil {
				base.PumpRPM = &v
			}
		}
	}
	return base
}

func fallbackHistory(history map[string][]float64, m metrics.SystemMetrics, simulated bool) map[string][]float64 {
	if !simulated {
		for _, v := range history {
			if len(v) >= 4 {
				return history
			}
		}
	}
	valOr := func(p *float64, def float64) float64 {
		if p == nil {
			return def
		}
		return *p
	}
	clamp := func(v, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	cpu := valOr(m.CPULoad, 34)
	gpu := valOr(m.GPULoad, 48)
	ct := valOr(m.CPUTemp, 46)
	gt := valOr(m.GPUTemp, 41)
	ram := valOr(m.RAMPercent, 44)
	wave := []float64{-14, -9, -4, 3, -2, 8, 12, 6, 1, -5, 4, 9, 3, 0}
	out := map[string][]float64{
		"cpu_load":    make([]float64, len(wave)),
		"gpu_load":    make([]float64, len(wave)),
		"cpu_temp":    make([]float64, len(wave)),
		"gpu_temp":    make([]float64, len(wave)),
		"ram_percent": make([]float64, len(wave)),
	}
	for i, d := range wave {
		rd := wave[len(wave)-1-i]
		out["cpu_load"][i] = clamp(cpu+d, 2, 100)
		out["gpu_load"][i] = clamp(gpu+rd*0.9, 2, 100)
		out["cpu_temp"][i] = clamp(ct+d*0.35, 25, 95)
		out["gpu_temp"][i] = clamp(gt+d*0.35, 25, 95)
		out["ram_percent"][i] = clamp(ram+d*0.2, 5, 100)
	}
	return out
}

func sanitizeUploadName(raw string) string {
	base := filepath.Base(raw)
	ext := strings.ToLower(filepath.Ext(base))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stem = strings.Trim(uploadNameRe.ReplaceAllString(stem, "-"), "-_")
	if len(stem) > 40 {
		stem = stem[:40]
	}
	if stem == "" {
		stem = "img"
	}
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
		ext = ".png"
	}
	return fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path != "/api/ui-closed" {
		s.lastActivity.Store(time.Now().UnixNano())
		s.closeHintAt.Store(0)
	}
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, r, path)
	case http.MethodPost:
		s.handlePost(w, r, path)
	case http.MethodDelete:
		s.handleDelete(w, r, path)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
	}
}

func (s *Server) serveStatic(w http.ResponseWriter, rel string) {
	clean := strings.TrimPrefix(rel, "/")
	if clean == "" {
		clean = "index.html"
	}
	baseAbs, _ := filepath.Abs(s.WebUIDir)
	targetAbs, err := filepath.Abs(filepath.Join(baseAbs, clean))
	if err != nil || !strings.HasPrefix(targetAbs, baseAbs) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}
	data, err := os.ReadFile(targetAbs)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(targetAbs))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) serveAsset(w http.ResponseWriter, raw string) {
	if strings.TrimSpace(raw) == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Asset not found"})
		return
	}
	p := raw
	if !filepath.IsAbs(p) {
		p = filepath.Join(s.ProjectRoot, p)
	}
	targetAbs, err := filepath.Abs(p)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Asset not found"})
		return
	}
	assetsRoot, _ := filepath.Abs(filepath.Join(s.ProjectRoot, "assets"))
	uploadsRoot, _ := filepath.Abs(s.UploadsDir)
	if !strings.HasPrefix(targetAbs, assetsRoot+string(os.PathSeparator)) &&
		!strings.HasPrefix(targetAbs, uploadsRoot+string(os.PathSeparator)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden asset path"})
		return
	}
	data, err := os.ReadFile(targetAbs)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Asset not found"})
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(targetAbs))
	if ctype == "" {
		ctype = "image/png"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "max-age=60")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, path string) {
	q := r.URL.Query()
	switch {
	case path == "/api/health":
		cfg := config.Load(s.ConfigPath)
		m, _ := s.Broker.Snapshot()
		lcdSt, _ := service.GetStatus(service.LCDService)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"engine":        "go",
			"style":         cfg.Style,
			"custom_layout": cfg.CustomLayout,
			"lcd_service":   lcdSt,
			"metrics":       m,
		})
	case path == "/api/state":
		cfg := config.Load(s.ConfigPath)
		m, hist := s.Broker.Snapshot()
		svcs := map[string]service.Status{}
		for _, u := range service.AllowedServices {
			st, _ := service.GetStatus(u)
			svcs[u] = st
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"engine":             "go",
			"config":             cfg,
			"presets":            render.Presets,
			"layouts":            render.ListLayouts(s.LayoutsDir),
			"metric_sources":     render.MetricSources,
			"assets":             render.ListAssets(s.ProjectRoot, s.UploadsDir),
			"official_themes":    []any{},
			"valid_styles":       config.ValidStyles,
			"valid_orientations": config.ValidOrientations,
			"services":           svcs,
			"hardware":           service.InspectHardware(),
			"metrics":            m,
			"history":            hist,
		})
	case path == "/api/metrics":
		m, hist := s.Broker.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{"metrics": m, "history": hist})
	case path == "/api/config":
		writeJSON(w, http.StatusOK, map[string]any{"config": config.Load(s.ConfigPath)})
	case path == "/api/layouts":
		writeJSON(w, http.StatusOK, map[string]any{"layouts": render.ListLayouts(s.LayoutsDir)})
	case strings.HasPrefix(path, "/api/layouts/"):
		id := strings.Trim(strings.TrimPrefix(path, "/api/layouts/"), "/")
		lay, err := render.LoadLayout(s.LayoutsDir, id)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该 DIY 布局"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"layout": lay})
	case strings.HasPrefix(path, "/api/template/"):
		tplID := strings.Trim(strings.TrimPrefix(path, "/api/template/"), "/")
		writeJSON(w, http.StatusOK, map[string]any{"layout": render.MakeTemplateLayout(tplID)})
	case path == "/api/assets":
		writeJSON(w, http.StatusOK, map[string]any{"assets": render.ListAssets(s.ProjectRoot, s.UploadsDir)})
	case path == "/api/asset-file":
		s.serveAsset(w, q.Get("path"))
	case path == "/api/logs":
		unit := q.Get("unit")
		if unit == "" {
			unit = service.LCDService
		}
		lines, _ := strconv.Atoi(q.Get("lines"))
		if lines <= 0 {
			lines = 60
		}
		res, err := service.ReadLogs(unit, lines)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	case path == "/api/preview/current.png" || strings.HasPrefix(path, "/api/preview/preset/"):
		s.handlePreviewGet(w, r, path)
	case path == "/" || path == "/index.html":
		s.serveStatic(w, "index.html")
	case strings.HasPrefix(path, "/static/"):
		s.serveStatic(w, strings.TrimPrefix(path, "/static/"))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
	}
}

func (s *Server) handlePreviewGet(w http.ResponseWriter, r *http.Request, path string) {
	cfg := config.Load(s.ConfigPath)
	q := r.URL.Query()
	liveM, liveH := s.Broker.Snapshot()

	sim := q.Get("simulate") == "1"
	ov := map[string]any{}
	if sim {
		ov = map[string]any{
			"cpu_load": 42.0, "cpu_temp": 54.0, "gpu_load": 68.0, "gpu_temp": 58.0,
			"ram_percent": 49.0, "ram_used_gb": 15.6, "ram_total_gb": 32.0,
			"gpu_power_w": 145.0, "gpu_clock_mhz": 2460.0,
			"cpu_power_w": 62.0, "cpu_clock_mhz": 4800.0,
			"pump_rpm": 2650.0, "disk_percent": 52.0,
		}
	}
	for k, vals := range q {
		if len(vals) > 0 {
			ov[k] = vals[len(vals)-1]
		}
	}
	m := overrideMetrics(liveM, ov)
	hist := fallbackHistory(liveH, m, sim)

	var styleID string
	if path == "/api/preview/current.png" {
		styleID = q.Get("style")
		if styleID == "" {
			styleID = cfg.Style
		}
	} else {
		styleID = strings.TrimSuffix(strings.TrimPrefix(path, "/api/preview/preset/"), ".png")
	}
	customID := q.Get("custom_layout")
	if customID == "" && cfg.CustomLayout != nil {
		customID = *cfg.CustomLayout
	}

	var img *image.RGBA
	s.renderMu.Lock()
	switch styleID {
	case "logo_carousel":
		logoPath := config.ResolvePath(s.ProjectRoot, cfg.Logo)
		if logoPath == "" {
			logoPath = filepath.Join(s.ProjectRoot, "assets", "about-logo.png")
		}
		dash, err := s.getLogoDashboardLocked(logoPath)
		if err != nil {
			s.renderMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		slide := q.Get("slide")
		if slide != "cpu" && slide != "gpu" && slide != "temp" {
			slide = "cpu"
		}
		img = dash.Render(m, slide, nil)
	case "dual_arc_cockpit":
		if s.cockpit == nil {
			s.cockpit = render.NewDualArcCockpitStyle()
		}
		img = render.CloneRGBA(s.cockpit.Render(m, hist, time.Now()))
	case "cyber_hud_grid":
		if s.cyber == nil {
			s.cyber = render.NewCyberHudGridStyle()
		}
		img = render.CloneRGBA(s.cyber.Render(m, hist, time.Now()))
	case "custom":
		var lay *render.DIYLayout
		if customID != "" {
			lay, _ = render.LoadLayout(s.LayoutsDir, customID)
		}
		if lay == nil {
			tpl := render.MakeTemplateLayout("starter")
			lay = &tpl
		}
		img = render.NewCustomLayoutRenderer(*lay, s.ProjectRoot).Render(m, hist, time.Now())
	default:
		bgPath := config.ResolvePath(s.ProjectRoot, cfg.Background)
		img = render.SimpleFrame(m.CPUTemp, m.CPULoad, bgPath, false)
	}
	s.renderMu.Unlock()
	writePNG(w, img)
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/api/ui-closed" {
		s.closeHintAt.Store(time.Now().UnixNano())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	switch {
	case path == "/api/config":
		restartSvc, _ := body["restart_service"].(bool)
		delete(body, "restart_service")
		updated, err := config.Save(s.ConfigPath, body, false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		var svcRes any
		if restartSvc {
			res, _ := service.Control(service.LCDService, "restart")
			svcRes = res
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": updated, "service_result": svcRes})

	case path == "/api/layouts":
		rawLay := body
		if nested, ok := body["layout"].(map[string]any); ok {
			rawLay = nested
		}
		saved, err := render.SaveLayout(s.LayoutsDir, rawLay)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		var cfgOut any
		if applyNow, _ := body["apply"].(bool); applyNow {
			c, _ := config.Save(s.ConfigPath, map[string]any{"style": "custom", "custom_layout": saved.ID}, false)
			cfgOut = c
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "layout": saved, "config": cfgOut})

	case path == "/api/preview/custom":
		rawLay := body
		if nested, ok := body["layout"].(map[string]any); ok {
			rawLay = nested
		}
		lay := render.NormalizeLayout(rawLay)
		liveM, liveH := s.Broker.Snapshot()
		simOv, _ := body["metrics"].(map[string]any)
		m := overrideMetrics(liveM, simOv)
		hist := fallbackHistory(liveH, m, len(simOv) > 0)
		img := render.NewCustomLayoutRenderer(lay, s.ProjectRoot).Render(m, hist, time.Now())
		writePNG(w, img)

	case path == "/api/assets/upload":
		filename, _ := body["filename"].(string)
		b64, _ := body["data_base64"].(string)
		if strings.HasPrefix(b64, "data:") {
			if _, rest, ok := strings.Cut(b64, ","); ok {
				b64 = rest
			}
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的 base64 图片数据"})
			return
		}
		if len(raw) > MaxUploadBytes {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "图片大小不能超过 8 MB"})
			return
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("不支持或损坏的图片文件：%v", err)})
			return
		}
		if err := os.MkdirAll(s.UploadsDir, 0o755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		target := filepath.Join(s.UploadsDir, sanitizeUploadName(filename))
		if err := os.WriteFile(target, raw, 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		rel := config.RelativeToRoot(s.ProjectRoot, target)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"asset":  render.AssetInfo{Name: filepath.Base(target), Path: rel, Kind: "upload"},
			"assets": render.ListAssets(s.ProjectRoot, s.UploadsDir),
		})

	case path == "/api/service/install":
		writeJSON(w, http.StatusOK, service.InstallUserServices(s.ProjectRoot))

	case strings.HasPrefix(path, "/api/service/"):
		parts := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/service/"), "/"), "/")
		if len(parts) != 2 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的服务操作路径"})
			return
		}
		res, err := service.Control(parts[0], parts[1])
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)

	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, _ *http.Request, path string) {
	if strings.HasPrefix(path, "/api/layouts/") {
		id := strings.Trim(strings.TrimPrefix(path, "/api/layouts/"), "/")
		if !render.DeleteLayout(s.LayoutsDir, id) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该 DIY 布局"})
			return
		}
		cfg := config.Load(s.ConfigPath)
		if cfg.CustomLayout != nil && *cfg.CustomLayout == id {
			cfg, _ = config.Save(s.ConfigPath, map[string]any{"custom_layout": nil, "style": "logo_carousel"}, false)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id, "config": cfg})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
}

func OpenManagerWindow(url string) {
	for _, browser := range []string{"chromium", "google-chrome", "brave"} {
		if exe, err := exec.LookPath(browser); err == nil {
			cmd := exec.Command(exe, fmt.Sprintf("--app=%s", url), "--window-size=1260,820")
			_ = cmd.Start()
			return
		}
	}
	if opener, err := exec.LookPath("xdg-open"); err == nil {
		cmd := exec.Command(opener, url)
		_ = cmd.Start()
	}
}

func Serve(ctx context.Context, projectRoot, host string, port int, openBrowser bool, idleTimeout time.Duration) error {
	srv := NewServer(projectRoot)
	srv.idleTimeout = idleTimeout
	defer srv.Close()

	addr := fmt.Sprintf("%s:%d", host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{Handler: srv}
	url := fmt.Sprintf("http://%s", addr)
	log.Printf("[INFO] SAMA XW360W Go 管理后台已启动：%s", url)
	if openBrowser {
		OpenManagerWindow(url)
	}

	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if idleTimeout > 0 {
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			const closeGrace = 3 * time.Second
			for {
				select {
				case <-srvCtx.Done():
					return
				case <-ticker.C:
					now := time.Now()
					if closedNs := srv.closeHintAt.Load(); closedNs > 0 {
						if now.Sub(time.Unix(0, closedNs)) >= closeGrace {
							log.Printf("[INFO] 管理页面已关闭，管理后台自动退出释放内存")
							cancel()
							return
						}
					}
					idle := now.Sub(time.Unix(0, srv.lastActivity.Load()))
					if idle >= idleTimeout {
						log.Printf("[INFO] 管理后台空闲超过 %v，自动退出释放内存", idleTimeout)
						cancel()
						return
					}
				}
			}
		}()
	}

	go func() {
		<-srvCtx.Done()
		shutCtx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	err = httpSrv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}
