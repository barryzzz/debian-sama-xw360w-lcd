package render

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/metrics"
)

type MetricSourceInfo struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Unit  string  `json:"unit"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Kind  string  `json:"kind"`
}

var MetricSources = []MetricSourceInfo{
	{ID: "cpu_load", Label: "CPU 使用率", Unit: "%", Min: 0, Max: 100, Kind: "load"},
	{ID: "cpu_temp", Label: "CPU 温度", Unit: "°C", Min: 20, Max: 95, Kind: "temp"},
	{ID: "gpu_load", Label: "GPU 使用率", Unit: "%", Min: 0, Max: 100, Kind: "load"},
	{ID: "gpu_temp", Label: "GPU 温度", Unit: "°C", Min: 20, Max: 95, Kind: "temp"},
	{ID: "ram_percent", Label: "内存使用率", Unit: "%", Min: 0, Max: 100, Kind: "load"},
	{ID: "ram_used_gb", Label: "已用内存", Unit: "GB", Min: 0, Max: 64, Kind: "value"},
	{ID: "cpu_power_w", Label: "CPU 功耗", Unit: "W", Min: 0, Max: 250, Kind: "value"},
	{ID: "gpu_power_w", Label: "GPU 功耗", Unit: "W", Min: 0, Max: 350, Kind: "value"},
	{ID: "gpu_clock_mhz", Label: "GPU 频率", Unit: "MHz", Min: 0, Max: 3000, Kind: "value"},
	{ID: "gpu_mem_percent", Label: "显存占用", Unit: "%", Min: 0, Max: 100, Kind: "load"},
	{ID: "cpu_clock_mhz", Label: "CPU 频率", Unit: "GHz", Min: 0, Max: 6, Kind: "ghz"},
	{ID: "pump_rpm", Label: "水泵转速", Unit: "RPM", Min: 0, Max: 3500, Kind: "value"},
	{ID: "disk_percent", Label: "磁盘占用", Unit: "%", Min: 0, Max: 100, Kind: "load"},
	{ID: "time_hm", Label: "当前时间 (HH:MM)", Unit: "", Min: 0, Max: 100, Kind: "text"},
	{ID: "time_hms", Label: "当前时间 (HH:MM:SS)", Unit: "", Min: 0, Max: 100, Kind: "text"},
	{ID: "date_md", Label: "日期 (MM-DD)", Unit: "", Min: 0, Max: 100, Kind: "text"},
	{ID: "date_ymd", Label: "日期 (YYYY-MM-DD)", Unit: "", Min: 0, Max: 100, Kind: "text"},
	{ID: "weekday", Label: "星期 (MON..SUN)", Unit: "", Min: 0, Max: 100, Kind: "text"},
}

var metricSourceMap = func() map[string]MetricSourceInfo {
	m := make(map[string]MetricSourceInfo, len(MetricSources))
	for _, s := range MetricSources {
		m[s.ID] = s
	}
	return m
}()

type DIYCanvas struct {
	BackgroundColor   string  `json:"background_color"`
	BackgroundImage   *string `json:"background_image"`
	BackgroundOpacity float64 `json:"background_opacity"`
	BezelStyle        string  `json:"bezel_style"`
	BezelColor        string  `json:"bezel_color"`
	BezelWidth        int     `json:"bezel_width"`
	ClipCircle        bool    `json:"clip_circle"`
}

// DIYLayout preserves all element fields in map[string]any for 100% frontend JSON round-trip compatibility.
type DIYLayout struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Canvas      DIYCanvas        `json:"canvas"`
	Elements    []map[string]any `json:"elements"`
}

type AssetInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

var slugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func SanitizeLayoutID(raw string) string {
	s := slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "-")
	s = strings.Trim(s, "-_")
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" {
		return "custom-diy"
	}
	return s
}

func mStr(m map[string]any, k, def string) string {
	if v, ok := m[k].(string); ok && v != "" {
		return v
	}
	return def
}

func mFloat(m map[string]any, k string, def float64) float64 {
	switch x := m[k].(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case json.Number:
		if v, err := x.Float64(); err == nil {
			return v
		}
	}
	return def
}

func mInt(m map[string]any, k string, def int) int {
	return int(math.Round(mFloat(m, k, float64(def))))
}

func mBool(m map[string]any, k string, def bool) bool {
	if b, ok := m[k].(bool); ok {
		return b
	}
	return def
}

func NormalizeLayout(raw map[string]any) DIYLayout {
	if raw == nil {
		raw = map[string]any{}
	}
	id := SanitizeLayoutID(mStr(raw, "id", mStr(raw, "name", "my-diy")))
	name := strings.TrimSpace(mStr(raw, "name", id))
	if len([]rune(name)) > 64 {
		name = string([]rune(name)[:64])
	}
	desc := strings.TrimSpace(mStr(raw, "description", ""))

	cRaw, _ := raw["canvas"].(map[string]any)
	if cRaw == nil {
		cRaw = map[string]any{}
	}
	var bgImg *string
	if s, ok := cRaw["background_image"].(string); ok && strings.TrimSpace(s) != "" {
		cp := strings.TrimSpace(s)
		bgImg = &cp
	}
	bezelStyle := mStr(cRaw, "bezel_style", "double")
	switch bezelStyle {
	case "none", "single", "double", "ticks", "neon":
	default:
		bezelStyle = "double"
	}
	bezelW := mInt(cRaw, "bezel_width", 4)
	if bezelW < 1 {
		bezelW = 1
	} else if bezelW > 14 {
		bezelW = 14
	}
	canvas := DIYCanvas{
		BackgroundColor:   mStr(cRaw, "background_color", "#0E1621"),
		BackgroundImage:   bgImg,
		BackgroundOpacity: clamp01(mFloat(cRaw, "background_opacity", 0.45)),
		BezelStyle:        bezelStyle,
		BezelColor:        mStr(cRaw, "bezel_color", "#3D654F"),
		BezelWidth:        bezelW,
		ClipCircle:        mBool(cRaw, "clip_circle", true),
	}

	var elements []map[string]any
	if rawElems, ok := raw["elements"].([]any); ok {
		for idx, item := range rawElems {
			em, ok := item.(map[string]any)
			if !ok {
				continue
			}
			etype := mStr(em, "type", "text")
			switch etype {
			case "text", "metric", "bar", "arc", "sparkline", "image", "shape", "clock":
			default:
				continue
			}
			cp := make(map[string]any, len(em)+5)
			for k, v := range em {
				cp[k] = v
			}
			cp["id"] = mStr(em, "id", fmt.Sprintf("%s_%d", etype, idx+1))
			cp["type"] = etype
			cp["x"] = mInt(em, "x", 240)
			cp["y"] = mInt(em, "y", 240)
			cp["visible"] = mBool(em, "visible", true)
			op := mFloat(em, "opacity", 1.0)
			if op < 0.05 {
				op = 0.05
			} else if op > 1.0 {
				op = 1.0
			}
			cp["opacity"] = op
			elements = append(elements, cp)
		}
	}
	if elements == nil {
		elements = []map[string]any{}
	}

	return DIYLayout{
		ID:          id,
		Name:        name,
		Description: desc,
		Canvas:      canvas,
		Elements:    elements,
	}
}

func NormalizeLayoutFromStruct(l DIYLayout) DIYLayout {
	data, _ := json.Marshal(l)
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	return NormalizeLayout(m)
}

func MakeTemplateLayout(templateID string) DIYLayout {
	switch templateID {
	case "blank":
		return NormalizeLayout(map[string]any{
			"id": "custom-blank", "name": "空白画布", "description": "从零开始自由组合元素",
			"canvas": map[string]any{"background_color": "#0D141D", "bezel_style": "double", "bezel_color": "#7DCFFF", "bezel_width": 4, "clip_circle": true},
			"elements": []any{
				map[string]any{"id": "title_1", "type": "text", "x": 240, "y": 140, "text": "MY SAMA LCD", "font_size": 24, "font_style": "mono_bold", "color": "#7DCFFF", "align": "center", "bg_pill": true},
				map[string]any{"id": "cpu_temp_1", "type": "metric", "x": 240, "y": 240, "source": "cpu_temp", "font_size": 64, "unit_size": 28, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#9ECE6A", "dynamic_color": true, "show_unit": true, "align": "center"},
			},
		})
	case "dual_arc_cockpit":
		return NormalizeLayout(map[string]any{
			"id": "diy-cockpit", "name": "DIY 双弧仪表", "description": "基于双弧驾驶舱的可编辑模板",
			"canvas": map[string]any{"background_color": "#091018", "bezel_style": "ticks", "bezel_color": "#264158", "bezel_width": 3, "clip_circle": true},
			"elements": []any{
				map[string]any{"id": "arc_cpu", "type": "arc", "x": 240, "y": 240, "source": "cpu_load", "radius": 196, "thickness": 18, "start_angle": 135, "sweep_angle": 90, "min_val": 0, "max_val": 100, "color": "#9ECE6A", "track_color": "#182838", "dynamic_color": true, "show_value": false},
				map[string]any{"id": "arc_gpu", "type": "arc", "x": 240, "y": 240, "source": "gpu_load", "radius": 196, "thickness": 18, "start_angle": 315, "sweep_angle": 90, "min_val": 0, "max_val": 100, "color": "#7DCFFF", "track_color": "#182838", "dynamic_color": true, "show_value": false},
				map[string]any{"id": "clock_top", "type": "metric", "x": 240, "y": 96, "source": "time_hm", "font_size": 42, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#7DCFFF", "show_unit": false, "align": "center"},
				map[string]any{"id": "lbl_cpu", "type": "text", "x": 164, "y": 176, "text": "CPU", "font_size": 16, "font_style": "mono_bold", "color": "#9ECE6A", "align": "center", "bg_pill": true},
				map[string]any{"id": "val_cpu_temp", "type": "metric", "x": 164, "y": 234, "source": "cpu_temp", "font_size": 46, "unit_size": 20, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#9ECE6A", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "lbl_gpu", "type": "text", "x": 316, "y": 176, "text": "GPU", "font_size": 16, "font_style": "mono_bold", "color": "#7DCFFF", "align": "center", "bg_pill": true},
				map[string]any{"id": "val_gpu_temp", "type": "metric", "x": 316, "y": 234, "source": "gpu_temp", "font_size": 46, "unit_size": 20, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#7DCFFF", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "bar_ram", "type": "bar", "x": 240, "y": 344, "source": "ram_percent", "width": 200, "height": 12, "min_val": 0, "max_val": 100, "color": "#BB9AF7", "track_color": "#1B2A39", "dynamic_color": true},
				map[string]any{"id": "lbl_ram", "type": "metric", "x": 240, "y": 374, "source": "ram_percent", "prefix": "RAM ", "font_size": 20, "unit_size": 15, "font_style": "mono_bold", "color": "#C8D6E5", "accent_color": "#BB9AF7", "show_unit": true, "align": "center"},
			},
		})
	case "cyber_hud_grid":
		return NormalizeLayout(map[string]any{
			"id": "diy-cyber-hud", "name": "DIY 赛博矩阵", "description": "基于赛博四象限的可编辑模板",
			"canvas": map[string]any{"background_color": "#0A0E14", "bezel_style": "neon", "bezel_color": "#7DCFFF", "bezel_width": 3, "clip_circle": true},
			"elements": []any{
				map[string]any{"id": "hud_time", "type": "metric", "x": 240, "y": 78, "source": "time_hms", "font_size": 28, "font_style": "mono_bold", "color": "#7DCFFF", "show_unit": false, "align": "center"},
				map[string]any{"id": "card_tl", "type": "shape", "shape": "rect", "x": 158, "y": 168, "width": 148, "height": 84, "fill_color": "#121C27", "border_color": "#26445A", "border_width": 1, "radius": 12},
				map[string]any{"id": "card_tr", "type": "shape", "shape": "rect", "x": 322, "y": 168, "width": 148, "height": 84, "fill_color": "#121C27", "border_color": "#26445A", "border_width": 1, "radius": 12},
				map[string]any{"id": "cpu_val", "type": "metric", "x": 158, "y": 166, "source": "cpu_temp", "prefix": "CPU ", "font_size": 28, "unit_size": 16, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#9ECE6A", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "gpu_val", "type": "metric", "x": 322, "y": 166, "source": "gpu_temp", "prefix": "GPU ", "font_size": 28, "unit_size": 16, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#7DCFFF", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "spark_cpu", "type": "sparkline", "x": 240, "y": 318, "source": "cpu_load", "width": 260, "height": 88, "line_color": "#9ECE6A", "fill_color": "#244329", "bg_color": "#101923", "border_color": "#26445A", "max_val": 100},
			},
		})
	default:
		return NormalizeLayout(map[string]any{
			"id": "diy-omarchy-studio", "name": "DIY 极简徽标屏", "description": "Logo + 双指标 + 进度条自定义模板",
			"canvas": map[string]any{"background_color": "#101922", "bezel_style": "double", "bezel_color": "#3D654F", "bezel_width": 4, "clip_circle": true},
			"elements": []any{
				map[string]any{"id": "logo_main", "type": "image", "x": 240, "y": 144, "path": "assets/about-logo.png", "width": 196, "height": 176, "keep_aspect": true, "circular_mask": false},
				map[string]any{"id": "divider_line", "type": "shape", "shape": "line", "x": 240, "y": 258, "width": 280, "height": 2, "fill_color": "#3D654F"},
				map[string]any{"id": "cpu_badge", "type": "text", "x": 156, "y": 292, "text": "CPU", "font_size": 16, "font_style": "mono_bold", "color": "#9ECE6A", "align": "center", "bg_pill": true},
				map[string]any{"id": "cpu_temp_val", "type": "metric", "x": 156, "y": 344, "source": "cpu_temp", "font_size": 44, "unit_size": 20, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#9ECE6A", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "gpu_badge", "type": "text", "x": 324, "y": 292, "text": "GPU", "font_size": 16, "font_style": "mono_bold", "color": "#7DCFFF", "align": "center", "bg_pill": true},
				map[string]any{"id": "gpu_temp_val", "type": "metric", "x": 324, "y": 344, "source": "gpu_temp", "font_size": 44, "unit_size": 20, "font_style": "mono_bold", "color": "#F0F6FC", "accent_color": "#7DCFFF", "dynamic_color": true, "show_unit": true, "align": "center"},
				map[string]any{"id": "cpu_load_bar", "type": "bar", "x": 240, "y": 398, "source": "cpu_load", "width": 220, "height": 10, "min_val": 0, "max_val": 100, "color": "#9ECE6A", "track_color": "#1B2A39", "dynamic_color": true},
			},
		})
	}
}

func LayoutFilePath(layoutsDir, id string) string {
	return filepath.Join(layoutsDir, SanitizeLayoutID(id)+".json")
}

func ListLayouts(layoutsDir string) []DIYLayout {
	out := []DIYLayout{}
	entries, err := os.ReadDir(layoutsDir)
	if err != nil {
		return out
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(layoutsDir, name))
		if err != nil {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			continue
		}
		lay := NormalizeLayout(raw)
		lay.ID = strings.TrimSuffix(name, ".json")
		out = append(out, lay)
	}
	return out
}

func LoadLayout(layoutsDir, id string) (*DIYLayout, error) {
	path := LayoutFilePath(layoutsDir, id)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	lay := NormalizeLayout(raw)
	lay.ID = strings.TrimSuffix(filepath.Base(path), ".json")
	return &lay, nil
}

func SaveLayout(layoutsDir string, raw map[string]any) (DIYLayout, error) {
	lay := NormalizeLayout(raw)
	if err := os.MkdirAll(layoutsDir, 0o755); err != nil {
		return lay, err
	}
	target := LayoutFilePath(layoutsDir, lay.ID)
	tmp, err := os.CreateTemp(layoutsDir, ".layout-*.json")
	if err != nil {
		return lay, err
	}
	tmpName := tmp.Name()
	enc, err := json.MarshalIndent(lay, "", "  ")
	if err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return lay, err
	}
	enc = append(enc, '\n')
	if _, err := tmp.Write(enc); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return lay, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return lay, err
	}
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return lay, err
	}
	return lay, nil
}

func DeleteLayout(layoutsDir, id string) bool {
	target := LayoutFilePath(layoutsDir, id)
	if err := os.Remove(target); err == nil {
		return true
	}
	return false
}

func ListAssets(projectRoot, uploadsDir string) []AssetInfo {
	items := []AssetInfo{}
	defaultLogo := filepath.Join(projectRoot, "assets", "about-logo.png")
	if _, err := os.Stat(defaultLogo); err == nil {
		items = append(items, AssetInfo{Name: "Omarchy 默认 Logo", Path: "assets/about-logo.png", Kind: "builtin"})
	}
	entries, err := os.ReadDir(uploadsDir)
	if err != nil {
		return items
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		full := filepath.Join(uploadsDir, name)
		items = append(items, AssetInfo{
			Name: name,
			Path: config.RelativeToRoot(projectRoot, full),
			Kind: "upload",
		})
	}
	return items
}

func ResolveMetricValue(source string, m metrics.SystemMetrics, now time.Time) (*float64, string) {
	switch source {
	case "time_hm":
		return nil, now.Format("15:04")
	case "time_hms":
		return nil, now.Format("15:04:05")
	case "date_md":
		return nil, now.Format("01-02")
	case "date_ymd":
		return nil, now.Format("2006-01-02")
	case "weekday":
		return nil, weekdaysEN[now.Weekday()]
	case "cpu_clock_mhz":
		if m.CPUClockMHz == nil {
			return nil, "--"
		}
		ghz := *m.CPUClockMHz / 1000.0
		return &ghz, fmt.Sprintf("%.1f", ghz)
	case "cpu_load":
		return m.CPULoad, FormatIntOpt(m.CPULoad)
	case "cpu_temp":
		return m.CPUTemp, FormatIntOpt(m.CPUTemp)
	case "gpu_load":
		return m.GPULoad, FormatIntOpt(m.GPULoad)
	case "gpu_temp":
		return m.GPUTemp, FormatIntOpt(m.GPUTemp)
	case "ram_percent":
		return m.RAMPercent, FormatIntOpt(m.RAMPercent)
	case "ram_used_gb":
		if m.RAMUsedGB == nil {
			return nil, "--"
		}
		return m.RAMUsedGB, fmt.Sprintf("%.1f", *m.RAMUsedGB)
	case "cpu_power_w":
		return m.CPUPowerW, FormatIntOpt(m.CPUPowerW)
	case "gpu_power_w":
		return m.GPUPowerW, FormatIntOpt(m.GPUPowerW)
	case "gpu_clock_mhz":
		return m.GPUClockMHz, FormatIntOpt(m.GPUClockMHz)
	case "gpu_mem_percent":
		return m.GPUMemPercent, FormatIntOpt(m.GPUMemPercent)
	case "pump_rpm":
		if m.PumpRPM == nil {
			return nil, "--"
		}
		v := float64(*m.PumpRPM)
		return &v, fmt.Sprintf("%d", *m.PumpRPM)
	case "disk_percent":
		return m.DiskPercent, FormatIntOpt(m.DiskPercent)
	default:
		return nil, "--"
	}
}

func dynamicMetricColor(source string, num *float64, fallback color.RGBA) color.RGBA {
	if num == nil {
		return fallback
	}
	meta, ok := metricSourceMap[source]
	if !ok {
		return fallback
	}
	if meta.Kind == "temp" {
		return TempColor(num)
	}
	if meta.Kind == "load" {
		return LoadColor(num, fallback, 65, 85)
	}
	return fallback
}

type CustomLayoutRenderer struct {
	Layout      DIYLayout
	projectRoot string
	base        *image.RGBA
	clipAlpha   []float32
	mu          sync.Mutex
	imgCache    map[string]*image.RGBA
}

func NewCustomLayoutRenderer(layout DIYLayout, projectRoot string) *CustomLayoutRenderer {
	norm := NormalizeLayoutFromStruct(layout)
	r := &CustomLayoutRenderer{
		Layout:      norm,
		projectRoot: projectRoot,
		imgCache:    map[string]*image.RGBA{},
	}
	r.base = r.buildBase()
	r.clipAlpha = buildCircleMask(216.0)
	return r
}

func buildCircleMask(radius float64) []float32 {
	out := make([]float32, Size*Size)
	for y := 0; y < Size; y++ {
		dy := float64(y) - (Center - 0.5)
		for x := 0; x < Size; x++ {
			dx := float64(x) - (Center - 0.5)
			dist := math.Hypot(dx, dy)
			out[y*Size+x] = float32(clamp01((radius-dist)/2.0 + 0.5))
		}
	}
	return out
}

func (r *CustomLayoutRenderer) resolveAsset(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	p := raw
	if !filepath.IsAbs(p) {
		p = filepath.Join(r.projectRoot, p)
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

func (r *CustomLayoutRenderer) buildBase() *image.RGBA {
	bg := ParseHexColor(r.Layout.Canvas.BackgroundColor, RGB(14, 22, 33))
	base := NewCanvas(Size, Size, bg)
	if r.Layout.Canvas.BackgroundImage != nil {
		if path := r.resolveAsset(*r.Layout.Canvas.BackgroundImage); path != "" {
			if src, err := LoadImageRGBA(path); err == nil {
				sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
				side := min(sw, sh)
				crop := CropRGBA(src, image.Rect((sw-side)/2, (sh-side)/2, (sw-side)/2+side, (sh-side)/2+side))
				resized := ResizeRGBA(crop, Size, Size)
				CompositeOver(base, resized, 0, 0, r.Layout.Canvas.BackgroundOpacity)
			}
		}
	}
	return base
}

func (r *CustomLayoutRenderer) drawBezel(canvas *image.RGBA) {
	style := r.Layout.Canvas.BezelStyle
	if style == "none" {
		return
	}
	col := ParseHexColor(r.Layout.Canvas.BezelColor, ColorBezelOuter)
	w := float64(r.Layout.Canvas.BezelWidth)

	switch style {
	case "single":
		StrokeCircle(canvas, Center, Center, 228.0-w/2.0, w, RGBA(col.R, col.G, col.B, 235))
	case "double":
		StrokeCircle(canvas, Center, Center, 228.0-w/2.0, w, RGBA(col.R, col.G, col.B, 230))
		dim := RGBA(uint8(float64(col.R)*0.55), uint8(float64(col.G)*0.55), uint8(float64(col.B)*0.55), 180)
		StrokeCircle(canvas, Center, Center, 228.0-w-6.0, 1.0, dim)
	case "ticks":
		StrokeCircle(canvas, Center, Center, 226.0, math.Max(1, w/2.0), RGBA(col.R, col.G, col.B, 150))
		for deg := 0; deg < 360; deg += 6 {
			rad := float64(deg) * math.Pi / 180.0
			major := deg%30 == 0
			rOut := 224.0
			rIn := 219.0
			alpha := uint8(120)
			lw := 1.0
			if major {
				rIn = 213.0
				alpha = 235
				lw = 2.0
			}
			DrawLineAA(canvas, Center+rIn*math.Cos(rad), Center+rIn*math.Sin(rad), Center+rOut*math.Cos(rad), Center+rOut*math.Sin(rad), lw, RGBA(col.R, col.G, col.B, alpha))
		}
	case "neon":
		for _, layer := range []struct {
			extra float64
			alpha uint8
		}{{6, 40}, {3, 95}, {0, 240}} {
			StrokeCircle(canvas, Center, Center, 226.0, w+layer.extra, RGBA(col.R, col.G, col.B, layer.alpha))
		}
	}
}

func (r *CustomLayoutRenderer) loadElemImage(rawPath string, w, h int, keepAspect, circularMask bool) *image.RGBA {
	key := fmt.Sprintf("%s|%d|%d|%v|%v", rawPath, w, h, keepAspect, circularMask)
	r.mu.Lock()
	if cached, ok := r.imgCache[key]; ok {
		r.mu.Unlock()
		return cached
	}
	r.mu.Unlock()

	p := r.resolveAsset(rawPath)
	if p == "" {
		return nil
	}
	src, err := LoadImageRGBA(p)
	if err != nil {
		return nil
	}
	w = max(8, min(480, w))
	h = max(8, min(480, h))
	nw, nh := w, h
	if keepAspect {
		scale := math.Min(float64(w)/float64(max(1, src.Bounds().Dx())), float64(h)/float64(max(1, src.Bounds().Dy())))
		nw = max(1, int(math.Round(float64(src.Bounds().Dx())*scale)))
		nh = max(1, int(math.Round(float64(src.Bounds().Dy())*scale)))
	}
	img := ResizeRGBA(src, nw, nh)
	if circularMask {
		cx, cy := float64(nw)/2.0, float64(nh)/2.0
		rad := math.Min(cx, cy)
		for y := 0; y < nh; y++ {
			for x := 0; x < nw; x++ {
				d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
				cov := clamp01(rad + 0.5 - d)
				o := img.PixOffset(x, y)
				if cov <= 0 {
					img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = 0, 0, 0, 0
				} else if cov < 1 {
					img.Pix[o] = clampByte(float64(img.Pix[o]) * cov)
					img.Pix[o+1] = clampByte(float64(img.Pix[o+1]) * cov)
					img.Pix[o+2] = clampByte(float64(img.Pix[o+2]) * cov)
					img.Pix[o+3] = clampByte(float64(img.Pix[o+3]) * cov)
				}
			}
		}
	}
	r.mu.Lock()
	r.imgCache[key] = img
	r.mu.Unlock()
	return img
}

func (r *CustomLayoutRenderer) FrameKey(m metrics.SystemMetrics, now time.Time) string {
	var b strings.Builder
	b.WriteString(r.Layout.ID)
	for _, el := range r.Layout.Elements {
		if !mBool(el, "visible", true) {
			continue
		}
		etype := mStr(el, "type", "")
		switch etype {
		case "metric", "bar", "arc", "sparkline":
			_, txt := ResolveMetricValue(mStr(el, "source", ""), m, now)
			b.WriteByte('|')
			b.WriteString(mStr(el, "id", ""))
			b.WriteByte('=')
			b.WriteString(txt)
		case "clock":
			fmtStr := "15:04"
			if mBool(el, "show_seconds", false) {
				fmtStr = "15:04:05"
			}
			b.WriteByte('|')
			b.WriteString(mStr(el, "id", ""))
			b.WriteByte('=')
			b.WriteString(now.Format(fmtStr))
		}
	}
	return b.String()
}

func (r *CustomLayoutRenderer) Render(m metrics.SystemMetrics, history map[string][]float64, now time.Time) *image.RGBA {
	content := image.NewRGBA(image.Rect(0, 0, Size, Size))
	for _, el := range r.Layout.Elements {
		if !mBool(el, "visible", true) {
			continue
		}
		x := float64(mInt(el, "x", 240))
		y := float64(mInt(el, "y", 240))
		op := clamp01(mFloat(el, "opacity", 1.0))

		switch mStr(el, "type", "") {
		case "shape":
			r.renderShape(content, el, x, y, op)
		case "image":
			r.renderImage(content, el, int(x), int(y), op)
		case "text":
			r.renderText(content, el, x, y, op)
		case "metric":
			r.renderMetric(content, el, x, y, op, m, now)
		case "bar":
			r.renderBar(content, el, x, y, op, m, now)
		case "arc":
			r.renderArc(content, el, x, y, op, m, now)
		case "sparkline":
			r.renderSparkline(content, el, x, y, op, m, history)
		case "clock":
			r.renderClock(content, el, x, y, op, now)
		}
	}

	out := CloneRGBA(r.base)
	if r.Layout.Canvas.ClipCircle {
		for y := 0; y < Size; y++ {
			for x := 0; x < Size; x++ {
				maskA := float64(r.clipAlpha[y*Size+x])
				if maskA <= 0.002 {
					continue
				}
				o := content.PixOffset(x, y)
				a := content.Pix[o+3]
				if a == 0 {
					continue
				}
				var cr, cg, cb uint8
				if a == 255 {
					cr, cg, cb = content.Pix[o], content.Pix[o+1], content.Pix[o+2]
				} else {
					fa := float64(a) / 255.0
					cr = clampByte(float64(content.Pix[o]) / fa)
					cg = clampByte(float64(content.Pix[o+1]) / fa)
					cb = clampByte(float64(content.Pix[o+2]) / fa)
				}
				BlendPixel(out, x, y, color.RGBA{R: cr, G: cg, B: cb, A: a}, maskA)
			}
		}
	} else {
		CompositeOver(out, content, 0, 0, 1.0)
	}
	r.drawBezel(out)
	return out
}

func (r *CustomLayoutRenderer) renderShape(img *image.RGBA, el map[string]any, x, y, op float64) {
	shape := mStr(el, "shape", "rect")
	w := math.Max(2, mFloat(el, "width", 120))
	h := math.Max(2, mFloat(el, "height", 60))
	var fill, border *color.RGBA
	if fc := mStr(el, "fill_color", ""); fc != "" {
		c := WithAlpha(ParseHexColor(fc, RGB(22, 35, 48)), op)
		fill = &c
	}
	if bc := mStr(el, "border_color", ""); bc != "" {
		c := WithAlpha(ParseHexColor(bc, RGB(60, 90, 115)), op)
		border = &c
	}
	bw := math.Max(0, mFloat(el, "border_width", 1))

	switch shape {
	case "line":
		if fill == nil {
			c := WithAlpha(ColorBezelOuter, op)
			fill = &c
		}
		DrawRoundedRect(img, x-w/2, y-h/2, x+w/2, y+math.Max(1, h/2), math.Max(1, h/2), fill, nil, 0)
	case "circle":
		rad := math.Max(4, mFloat(el, "radius", w/2))
		if fill != nil {
			FillCircle(img, x, y, rad, *fill)
		}
		if border != nil && bw > 0 {
			StrokeCircle(img, x, y, rad, bw, *border)
		}
	default:
		rad := math.Max(0, mFloat(el, "radius", 12))
		DrawRoundedRect(img, x-w/2, y-h/2, x+w/2, y+h/2, rad, fill, border, bw)
	}
}

func (r *CustomLayoutRenderer) renderImage(img *image.RGBA, el map[string]any, x, y int, op float64) {
	rawPath := mStr(el, "path", "")
	if rawPath == "" {
		return
	}
	loaded := r.loadElemImage(rawPath, mInt(el, "width", 160), mInt(el, "height", 160), mBool(el, "keep_aspect", true), mBool(el, "circular_mask", false))
	if loaded == nil {
		return
	}
	CompositeOver(img, loaded, x-loaded.Bounds().Dx()/2, y-loaded.Bounds().Dy()/2, op)
}

func (r *CustomLayoutRenderer) renderText(img *image.RGBA, el map[string]any, x, y, op float64) {
	txt := mStr(el, "text", "")
	if txt == "" {
		return
	}
	fs := max(10, min(120, mInt(el, "font_size", 20)))
	face := LoadFace(fs, mStr(el, "font_style", "mono_bold"))
	col := ParseHexColor(mStr(el, "color", "#F0F6FC"), ColorText)
	align := mStr(el, "align", "center")
	anchor := "mm"
	if align == "left" {
		anchor = "lm"
	} else if align == "right" {
		anchor = "rm"
	}
	if mBool(el, "bg_pill", false) {
		tm := MeasureText(txt, face)
		padX := math.Max(10, float64(fs)/2.0)
		padY := math.Max(5, float64(fs)/4.0)
		var bx0, bx1 float64
		if align == "left" {
			bx0, bx1 = x-padX, x+float64(tm.Width)+padX
		} else if align == "right" {
			bx0, bx1 = x-float64(tm.Width)-padX, x+padX
		} else {
			bx0, bx1 = x-float64(tm.Width)/2.0-padX, x+float64(tm.Width)/2.0+padX
		}
		by0 := y - float64(tm.Height)/2.0 - padY
		by1 := y + float64(tm.Height)/2.0 + padY
		bgFill := WithAlpha(ParseHexColor(mStr(el, "pill_bg", "#162330"), ColorBadgeBG), op*0.92)
		border := WithAlpha(col, op*0.58)
		DrawRoundedRect(img, bx0, by0, bx1, by1, math.Max(6, (by1-by0)/2.0), &bgFill, &border, 1.0)
	}
	DrawText(img, x, y, txt, face, WithAlpha(col, op), anchor)
}

func (r *CustomLayoutRenderer) renderMetric(img *image.RGBA, el map[string]any, x, y, op float64, m metrics.SystemMetrics, now time.Time) {
	src := mStr(el, "source", "cpu_temp")
	num, valTxt := ResolveMetricValue(src, m, now)
	meta := metricSourceMap[src]
	prefix := mStr(el, "prefix", "")
	unit := ""
	if mBool(el, "show_unit", true) {
		unit = mStr(el, "unit_override", meta.Unit)
	}
	fs := max(10, min(120, mInt(el, "font_size", 44)))
	us := max(8, min(80, mInt(el, "unit_size", max(12, int(float64(fs)*0.48)))))
	fstyle := mStr(el, "font_style", "mono_bold")
	baseCol := ParseHexColor(mStr(el, "color", "#F0F6FC"), ColorText)
	accBase := ParseHexColor(mStr(el, "accent_color", mStr(el, "color", "#9ECE6A")), ColorCPU)
	acc := accBase
	if mBool(el, "dynamic_color", false) {
		acc = dynamicMetricColor(src, num, accBase)
	}

	vf := LoadFace(fs, fstyle)
	uf := LoadFace(us, fstyle)
	mainTxt := prefix + valTxt
	align := mStr(el, "align", "center")

	if unit == "" {
		anchor := "mm"
		if align == "left" {
			anchor = "lm"
		} else if align == "right" {
			anchor = "rm"
		}
		DrawText(img, x, y, mainTxt, vf, WithAlpha(baseCol, op), anchor)
		return
	}
	vm := MeasureText(mainTxt, vf)
	um := MeasureText(unit, uf)
	gap := max(2, fs/16)
	totalW := float64(vm.Width + gap + um.Width)
	baselineY := y + float64(vm.Height)*0.36
	startX := x - totalW/2.0
	if align == "left" {
		startX = x
	} else if align == "right" {
		startX = x - totalW
	}
	DrawText(img, startX, baselineY, mainTxt, vf, WithAlpha(baseCol, op), "ls")
	DrawText(img, startX+float64(vm.Width+gap), baselineY, unit, uf, WithAlpha(acc, op), "ls")
}

func (r *CustomLayoutRenderer) renderBar(img *image.RGBA, el map[string]any, x, y, op float64, m metrics.SystemMetrics, now time.Time) {
	src := mStr(el, "source", "cpu_load")
	meta := metricSourceMap[src]
	num, _ := ResolveMetricValue(src, m, now)
	lo := mFloat(el, "min_val", meta.Min)
	hi := mFloat(el, "max_val", meta.Max)
	w := math.Max(20, math.Min(420, mFloat(el, "width", 200)))
	h := math.Max(4, math.Min(48, mFloat(el, "height", 10)))
	rad := math.Min(h/2, mFloat(el, "radius", h/2))
	baseCol := ParseHexColor(mStr(el, "color", "#9ECE6A"), ColorCPU)
	if mBool(el, "dynamic_color", false) {
		baseCol = dynamicMetricColor(src, num, baseCol)
	}
	track := WithAlpha(ParseHexColor(mStr(el, "track_color", "#1B2A39"), ColorTrack), op)
	fill := WithAlpha(baseCol, op)

	x0, y0 := x-w/2, y-h/2
	DrawRoundedRect(img, x0, y0, x0+w, y0+h, rad, &track, nil, 0)
	if num != nil && hi > lo {
		if frac := clamp01((*num - lo) / (hi - lo)); frac > 0 {
			fw := math.Max(h, math.Round(w*frac))
			DrawRoundedRect(img, x0, y0, x0+fw, y0+h, rad, &fill, nil, 0)
		}
	}
}

func (r *CustomLayoutRenderer) renderArc(img *image.RGBA, el map[string]any, x, y, op float64, m metrics.SystemMetrics, now time.Time) {
	src := mStr(el, "source", "cpu_load")
	meta := metricSourceMap[src]
	num, valTxt := ResolveMetricValue(src, m, now)
	lo := mFloat(el, "min_val", meta.Min)
	hi := mFloat(el, "max_val", meta.Max)
	rad := math.Max(24, math.Min(225, mFloat(el, "radius", 90)))
	thick := math.Max(3, math.Min(40, mFloat(el, "thickness", 14)))
	startAng := mFloat(el, "start_angle", 135)
	sweepAng := math.Max(10, math.Min(360, mFloat(el, "sweep_angle", 270)))
	baseCol := ParseHexColor(mStr(el, "color", "#7DCFFF"), ColorGPU)
	if mBool(el, "dynamic_color", false) {
		baseCol = dynamicMetricColor(src, num, baseCol)
	}
	track := WithAlpha(ParseHexColor(mStr(el, "track_color", "#1B2A39"), ColorTrack), op)
	fill := WithAlpha(baseCol, op)

	DrawArcWithCaps(img, x, y, rad, thick, startAng, startAng+sweepAng, track)
	if num != nil && hi > lo {
		if frac := clamp01((*num - lo) / (hi - lo)); frac > 0 {
			DrawArcWithCaps(img, x, y, rad, thick, startAng, startAng+sweepAng*frac, fill)
		}
	}
	if mBool(el, "show_value", false) {
		fs := max(12, mInt(el, "font_size", 28))
		DrawText(img, x, y, valTxt+meta.Unit, LoadFace(fs, "mono_bold"), WithAlpha(ColorText, op), "mm")
	}
}

func (r *CustomLayoutRenderer) renderSparkline(img *image.RGBA, el map[string]any, x, y, op float64, m metrics.SystemMetrics, history map[string][]float64) {
	src := mStr(el, "source", "cpu_load")
	w := math.Max(40, math.Min(400, mFloat(el, "width", 240)))
	h := math.Max(24, math.Min(200, mFloat(el, "height", 80)))
	x0, y0 := x-w/2, y-h/2
	x1, y1 := x0+w, y0+h

	bg := WithAlpha(ParseHexColor(mStr(el, "bg_color", "#101923"), RGB(0x10, 0x19, 0x23)), op*0.92)
	border := WithAlpha(ParseHexColor(mStr(el, "border_color", "#26445A"), RGB(0x26, 0x44, 0x5A)), op)
	lineC := WithAlpha(ParseHexColor(mStr(el, "line_color", "#9ECE6A"), ColorCPU), op)
	fillC := WithAlpha(ParseHexColor(mStr(el, "fill_color", "#244329"), RGB(0x24, 0x43, 0x29)), op*0.65)
	DrawRoundedRect(img, x0, y0, x1, y1, 10, &bg, &border, 1.0)

	gridC := WithAlpha(ColorDivider, op*0.6)
	for _, f := range []float64{0.25, 0.5, 0.75} {
		gy := math.Round(y0 + h*f)
		DrawLineAA(img, x0+6, gy, x1-6, gy, 1.0, gridC)
	}

	samples := append([]float64(nil), history[src]...)
	if len(samples) == 0 {
		if val, _ := ResolveMetricValue(src, m, time.Now()); val != nil {
			samples = []float64{*val, *val}
		}
	}
	if len(samples) == 1 {
		samples = []float64{samples[0], samples[0]}
	}
	if len(samples) > 48 {
		samples = samples[len(samples)-48:]
	}
	if len(samples) >= 2 {
		maximum := math.Max(1.0, mFloat(el, "max_val", 100))
		pad := 6.0
		iw, ih := math.Max(2, w-pad*2), math.Max(2, h-pad*2)
		pts := make([]Point, len(samples))
		for i, s := range samples {
			px := x0 + pad + float64(i)*iw/float64(len(samples)-1)
			py := y1 - pad - ih*clamp01(s/maximum)
			pts[i] = Point{X: px, Y: py}
		}
		poly := make([]Point, 0, len(pts)+2)
		poly = append(poly, Point{X: pts[0].X, Y: y1 - pad})
		poly = append(poly, pts...)
		poly = append(poly, Point{X: pts[len(pts)-1].X, Y: y1 - pad})
		FillPolygon(img, poly, fillC)
		DrawPolyline(img, pts, 2.0, lineC)
	}
}

func (r *CustomLayoutRenderer) renderClock(img *image.RGBA, el map[string]any, x, y, op float64, now time.Time) {
	col := WithAlpha(ParseHexColor(mStr(el, "color", "#F0F6FC"), ColorText), op)
	acc := WithAlpha(ParseHexColor(mStr(el, "accent_color", "#7DCFFF"), ColorGPU), op)
	if mStr(el, "style", "digital") == "digital" {
		fmtStr := "15:04"
		if mBool(el, "show_seconds", false) {
			fmtStr = "15:04:05"
		}
		fs := max(14, min(96, mInt(el, "font_size", 36)))
		DrawText(img, x, y, now.Format(fmtStr), LoadFace(fs, "mono_bold"), col, "mm")
		return
	}
	rad := math.Max(24, math.Min(180, mFloat(el, "radius", 68)))
	StrokeCircle(img, x, y, rad, 2.0, acc)
	for tick := 0; tick < 12; tick++ {
		ang := float64(tick*30-90) * math.Pi / 180.0
		lw := 1.0
		if tick%3 == 0 {
			lw = 2.0
		}
		DrawLineAA(img, x+(rad-9)*math.Cos(ang), y+(rad-9)*math.Sin(ang), x+(rad-2)*math.Cos(ang), y+(rad-2)*math.Sin(ang), lw, col)
	}
	hAng := ((float64(now.Hour()%12)+float64(now.Minute())/60.0)*30.0 - 90.0) * math.Pi / 180.0
	mAng := ((float64(now.Minute())+float64(now.Second())/60.0)*6.0 - 90.0) * math.Pi / 180.0
	DrawLineAA(img, x, y, x+rad*0.52*math.Cos(hAng), y+rad*0.52*math.Sin(hAng), 4.0, col)
	DrawLineAA(img, x, y, x+rad*0.76*math.Cos(mAng), y+rad*0.76*math.Sin(mAng), 3.0, acc)
	if mBool(el, "show_seconds", true) {
		sAng := (float64(now.Second())*6.0 - 90.0) * math.Pi / 180.0
		DrawLineAA(img, x, y, x+rad*0.84*math.Cos(sAng), y+rad*0.84*math.Sin(sAng), 2.0, WithAlpha(ColorHot, op))
	}
	FillCircle(img, x, y, 4.0, acc)
}
