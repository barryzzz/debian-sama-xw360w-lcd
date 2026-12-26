package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"sama-xw360w-lcd/internal/metrics"
)

type PresetInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	EnName      string   `json:"en_name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

var Presets = []PresetInfo{
	{
		ID:          "logo_carousel",
		Name:        "品牌徽标轮播",
		EnName:      "Omarchy Logo Carousel",
		Description: "上半区展示品牌徽标与柔光扫光，下半区平滑轮播 CPU / GPU / 温度面板（支持 18 FPS 局部刷新）",
		Tags:        []string{"轮播动画", "局部高刷", "经典布局"},
	},
	{
		ID:          "dual_arc_cockpit",
		Name:        "双弧仪表驾驶舱",
		EnName:      "Dual-Arc Cockpit",
		Description: "左右对称 CPU / GPU 双弧形转速表 + 顶部实时时钟 + 中央双温度核心读数 + 底部内存与功耗条",
		Tags:        []string{"双弧仪表", "全览同屏", "实时时钟"},
	},
	{
		ID:          "cyber_hud_grid",
		Name:        "赛博四象限矩阵",
		EnName:      "Cyber HUD Telemetry",
		Description: "战术刻度外环 + 2×2 暗色玻璃数据卡片（CPU/GPU/内存/功耗频率）+ 底部双曲线实时负载波形图",
		Tags:        []string{"四象限卡片", "实时波形", "极客风"},
	},
}

var weekdaysEN = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}

// FullFrameRenderer is implemented by DualArcCockpitStyle, CyberHudGridStyle, and CustomLayoutRenderer.
type FullFrameRenderer interface {
	Render(m metrics.SystemMetrics, history map[string][]float64, now time.Time) *image.RGBA
	FrameKey(m metrics.SystemMetrics, now time.Time) string
}

// DualArcCockpitStyle is Preset 2: symmetric CPU/GPU radial arcs + clock + dual temp + RAM/power capsule.
type DualArcCockpitStyle struct {
	base *image.RGBA
	work *image.RGBA
}

func NewDualArcCockpitStyle() *DualArcCockpitStyle {
	img := image.NewRGBA(image.Rect(0, 0, Size, Size))
	ringRGB := RGB(34, 56, 74)
	for y := 0; y < Size; y++ {
		dy := float64(y) - (Center - 0.5)
		for x := 0; x < Size; x++ {
			dx := float64(x) - (Center - 0.5)
			dist := math.Hypot(dx, dy)
			t := clamp01(dist / 240.0)
			r := 15.0*(1.0-t) + 7.0*t
			g := 25.0*(1.0-t) + 11.0*t
			b := 36.0*(1.0-t) + 17.0*t
			o := img.PixOffset(x, y)
			img.Pix[o] = clampByte(r)
			img.Pix[o+1] = clampByte(g)
			img.Pix[o+2] = clampByte(b)
			img.Pix[o+3] = 255
			if a := clamp01(1.8-math.Abs(dist-227.5)) * 0.65; a > 0 {
				BlendPixel(img, x, y, ringRGB, a)
			}
		}
	}

	// Radial tick marks along both gauge arcs
	for deg := 128; deg <= 232; deg += 5 {
		drawCockpitTick(img, deg, (deg-128)%25 == 0)
	}
	for deg := 308; deg <= 412; deg += 5 {
		drawCockpitTick(img, deg, (deg-308)%25 == 0)
	}

	trackCol := RGB(0x17, 0x26, 0x35)
	DrawArcWithCaps(img, Center, Center, 203.0, 15.0, 128.0, 232.0, trackCol)
	DrawArcWithCaps(img, Center, Center, 203.0, 15.0, 308.0, 412.0, trackCol)

	hair := RGB(0x20, 0x34, 0x47)
	DrawRoundedRect(img, 146, 134, 334, 136, 1, &hair, nil, 0)
	DrawRoundedRect(img, 128, 316, 352, 318, 1, &hair, nil, 0)
	DrawRoundedRect(img, 239, 158, 241, 298, 1, &hair, nil, 0)

	return &DualArcCockpitStyle{
		base: img,
		work: image.NewRGBA(image.Rect(0, 0, Size, Size)),
	}
}

func drawCockpitTick(img *image.RGBA, deg int, major bool) {
	rad := float64(deg%360) * math.Pi / 180.0
	rOut := 219.0
	rIn := 214.0
	col := RGB(0x1F, 0x33, 0x45)
	w := 1.0
	if major {
		rIn = 209.0
		col = RGB(0x3D, 0x5B, 0x73)
		w = 2.0
	}
	DrawLineAA(img, Center+rIn*math.Cos(rad), Center+rIn*math.Sin(rad), Center+rOut*math.Cos(rad), Center+rOut*math.Sin(rad), w, col)
}

func (s *DualArcCockpitStyle) FrameKey(m metrics.SystemMetrics, now time.Time) string {
	pwr := m.GPUPowerW
	if pwr == nil {
		pwr = m.CPUPowerW
	}
	pump := -1
	if m.PumpRPM != nil {
		pump = *m.PumpRPM
	}
	return fmt.Sprintf("cockpit|%s|%s|%s|%s|%s|%s|%s|%d",
		now.Format("15:04:02")[:5]+now.Format("02"),
		FormatIntOpt(m.CPULoad), FormatIntOpt(m.GPULoad),
		FormatIntOpt(m.CPUTemp), FormatIntOpt(m.GPUTemp),
		FormatIntOpt(m.RAMPercent), FormatIntOpt(pwr), pump,
	)
}

func (s *DualArcCockpitStyle) Render(m metrics.SystemMetrics, _ map[string][]float64, now time.Time) *image.RGBA {
	img := s.work
	if img == nil {
		img = CloneRGBA(s.base)
	} else {
		copy(img.Pix, s.base.Pix)
	}
	cpuC := LoadColor(m.CPULoad, ColorCPU, 70, 85)
	gpuC := LoadColor(m.GPULoad, ColorGPU, 75, 90)
	cpuTC := TempColor(m.CPUTemp)
	gpuTC := TempColor(m.GPUTemp)

	if m.CPULoad != nil {
		if f := clamp01(*m.CPULoad / 100.0); f > 0.005 {
			DrawArcWithCaps(img, Center, Center, 203.0, 15.0, 128.0, 128.0+104.0*f, cpuC)
		}
	}
	if m.GPULoad != nil {
		if f := clamp01(*m.GPULoad / 100.0); f > 0.005 {
			DrawArcWithCaps(img, Center, Center, 203.0, 15.0, 412.0-104.0*f, 412.0, gpuC)
		}
	}

	DrawText(img, Center, 76, now.Format("15:04"), LoadFace(42, "mono_bold"), ColorText, "mm")
	dateLabel := fmt.Sprintf("%s · %s", now.Format("01-02"), weekdaysEN[now.Weekday()])
	DrawText(img, Center, 114, dateLabel, LoadFace(15, "mono_bold"), ColorMuted, "mm")

	cols := []struct {
		cx     float64
		label  string
		temp   *float64
		tColor color.RGBA
		load   *float64
		lColor color.RGBA
	}{
		{158, "CPU", m.CPUTemp, cpuTC, m.CPULoad, cpuC},
		{322, "GPU", m.GPUTemp, gpuTC, m.GPULoad, gpuC},
	}
	badgeFace := LoadFace(16, "mono_bold")
	subFace := LoadFace(17, "mono_bold")
	pillFill := RGB(0x14, 0x22, 0x30)
	for _, c := range cols {
		border := BlendRGB(RGB(12, 20, 29), c.lColor, 0.65)
		DrawRoundedRect(img, c.cx-34, 156, c.cx+34, 182, 13, &pillFill, &border, 1.0)
		DrawText(img, c.cx, 169, c.label, badgeFace, c.lColor, "mm")
		DrawValueWithUnit(img, c.cx, 248, FormatIntOpt(c.temp), "°C", 50, 22, ColorText, c.tColor, 2)
		DrawText(img, c.cx, 282, fmt.Sprintf("LOAD %s%%", FormatIntOpt(c.load)), subFace, c.lColor, "mm")
	}

	ramColor := LoadColor(m.RAMPercent, RGB(0xBB, 0x9A, 0xF7), 75, 90)
	capFill := RGB(0x11, 0x1D, 0x2A)
	capBorder := RGB(0x21, 0x35, 0x48)
	DrawRoundedRect(img, 128, 334, 352, 398, 18, &capFill, &capBorder, 1.0)

	infoFace := LoadFace(15, "mono_bold")
	ramText := fmt.Sprintf("RAM %s%%", FormatIntOpt(m.RAMPercent))
	var secText string
	var secColor color.RGBA
	switch {
	case m.GPUPowerW != nil:
		secText = fmt.Sprintf("GPU %.0fW", math.Round(*m.GPUPowerW))
		secColor = ColorGPU
	case m.CPUPowerW != nil:
		secText = fmt.Sprintf("CPU %.0fW", math.Round(*m.CPUPowerW))
		secColor = ColorCPU
	case m.PumpRPM != nil:
		secText = fmt.Sprintf("PUMP %dR", *m.PumpRPM)
		secColor = ColorCool
	default:
		secText = fmt.Sprintf("DISK %s%%", FormatIntOpt(m.DiskPercent))
		secColor = ColorMuted
	}
	DrawText(img, 146, 354, ramText, infoFace, ramColor, "lm")
	DrawText(img, 334, 354, secText, infoFace, secColor, "rm")

	DrawRoundedRect(img, 146, 374, 334, 383, 4, &ColorTrack, nil, 0)
	if m.RAMPercent != nil && *m.RAMPercent > 0 {
		fw := math.Max(9, math.Round(188*clamp01(*m.RAMPercent/100.0)))
		DrawRoundedRect(img, 146, 374, 146+fw, 383, 4, &ramColor, nil, 0)
	}
	DrawText(img, Center, 416, "SAMA COCKPIT", LoadFace(11, "mono_bold"), RGB(0x4E, 0x67, 0x7D), "mm")
	return img
}

// CyberHudGridStyle is Preset 3: tactical 4-quadrant neon HUD + 2x2 cards + dual sparkline.
type CyberHudGridStyle struct {
	base *image.RGBA
	work *image.RGBA
}

func NewCyberHudGridStyle() *CyberHudGridStyle {
	img := NewCanvas(Size, Size, RGB(0x0A, 0x0E, 0x14))
	StrokeCircle(img, Center, Center, 226.0, 2.0, RGB(0x19, 0x2B, 0x3C))
	StrokeCircle(img, Center, Center, 216.0, 1.0, RGB(0x13, 0x20, 0x2D))

	quads := []struct {
		start, end float64
		col        color.RGBA
	}{
		{235, 305, RGB(0x7D, 0xCF, 0xFF)},
		{325, 395, RGB(0x9E, 0xCE, 0x6A)},
		{55, 125, RGB(0xBB, 0x9A, 0xF7)},
		{145, 215, RGB(0xFF, 0x9E, 0x64)},
	}
	for _, q := range quads {
		DrawArcWithCaps(img, Center, Center, 226.0, 4.0, q.start, q.end, q.col)
	}

	tickCol := RGB(0x2C, 0x45, 0x5C)
	for deg := 0; deg < 360; deg += 15 {
		rad := float64(deg) * math.Pi / 180.0
		rOut := 219.0
		rIn := 216.5
		if deg%45 == 0 {
			rIn = 214.0
		}
		DrawLineAA(img, Center+rIn*math.Cos(rad), Center+rIn*math.Sin(rad), Center+rOut*math.Cos(rad), Center+rOut*math.Sin(rad), 1.0, tickCol)
	}

	cardFill := RGB(0x11, 0x19, 0x23)
	cards := []struct {
		x0, y0, x1, y1 float64
		border         color.RGBA
	}{
		{80, 118, 234, 198, RGB(0x26, 0x4A, 0x3B)},
		{246, 118, 400, 198, RGB(0x22, 0x43, 0x5C)},
		{80, 208, 234, 288, RGB(0x3D, 0x2F, 0x5C)},
		{246, 208, 400, 288, RGB(0x54, 0x3B, 0x28)},
	}
	for _, c := range cards {
		b := c.border
		DrawRoundedRect(img, c.x0, c.y0, c.x1, c.y1, 12, &cardFill, &b, 1.0)
	}

	sparkFill := RGB(0x0F, 0x17, 0x20)
	sparkBorder := RGB(0x21, 0x38, 0x4D)
	DrawRoundedRect(img, 106, 302, 374, 394, 12, &sparkFill, &sparkBorder, 1.0)
	gridCol := RGB(0x18, 0x27, 0x36)
	for _, frac := range []float64{0.33, 0.66} {
		gy := math.Round(324 + 62*frac)
		DrawLineAA(img, 116, gy, 364, gy, 1.0, gridCol)
	}
	return &CyberHudGridStyle{
		base: img,
		work: image.NewRGBA(image.Rect(0, 0, Size, Size)),
	}
}

func (s *CyberHudGridStyle) FrameKey(m metrics.SystemMetrics, now time.Time) string {
	pwr := m.GPUPowerW
	if pwr == nil {
		pwr = m.CPUPowerW
	}
	return fmt.Sprintf("cyber|%s|%s|%s|%s|%s|%s|%s|%s",
		now.Format("15:04:05"),
		FormatIntOpt(m.CPULoad), FormatIntOpt(m.GPULoad),
		FormatIntOpt(m.CPUTemp), FormatIntOpt(m.GPUTemp),
		FormatIntOpt(m.RAMPercent), FormatIntOpt(pwr), FormatIntOpt(m.CPUClockMHz),
	)
}

func drawCyberCard(
	img *image.RGBA,
	x0, y0, x1, y1 float64,
	title, rightTag string,
	rightColor color.RGBA,
	mainVal, unit string,
	accent color.RGBA,
	progress *float64,
) {
	lblFace := LoadFace(13, "mono_bold")
	DrawText(img, x0+12, y0+16, title, lblFace, ColorMuted, "lm")
	DrawText(img, x1-12, y0+16, rightTag, lblFace, rightColor, "rm")

	vf := LoadFace(30, "mono_bold")
	uf := LoadFace(15, "mono_bold")
	vm := MeasureText(mainVal, vf)
	baseY := y0 + 57
	DrawText(img, x0+12, baseY, mainVal, vf, ColorText, "ls")
	DrawText(img, x0+12+float64(vm.Width)+3, baseY, unit, uf, accent, "ls")

	bx0, by0, bw, bh := x0+12, y1-13, (x1-x0)-24, 6.0
	DrawRoundedRect(img, bx0, by0, bx0+bw, by0+bh, 3, &ColorTrack, nil, 0)
	if progress != nil && *progress > 0 {
		fw := math.Max(bh, math.Round(bw*clamp01(*progress)))
		DrawRoundedRect(img, bx0, by0, bx0+fw, by0+bh, 3, &accent, nil, 0)
	}
}

func (s *CyberHudGridStyle) Render(m metrics.SystemMetrics, history map[string][]float64, now time.Time) *image.RGBA {
	img := s.work
	if img == nil {
		img = CloneRGBA(s.base)
	} else {
		copy(img.Pix, s.base.Pix)
	}
	DrawText(img, Center, 66, "SYSTEM TELEMETRY", LoadFace(12, "mono_bold"), ColorMuted, "mm")
	DrawText(img, Center, 92, now.Format("15:04:05"), LoadFace(26, "mono_bold"), ColorGPU, "mm")

	var cpuProg, gpuProg, ramProg, c4Prog *float64
	if m.CPULoad != nil {
		v := *m.CPULoad / 100.0
		cpuProg = &v
	}
	drawCyberCard(img, 80, 118, 234, 198, "CPU", fmt.Sprintf("%s°C", FormatIntOpt(m.CPUTemp)), TempColor(m.CPUTemp), FormatIntOpt(m.CPULoad), "%", LoadColor(m.CPULoad, ColorCPU, 70, 85), cpuProg)

	if m.GPULoad != nil {
		v := *m.GPULoad / 100.0
		gpuProg = &v
	}
	drawCyberCard(img, 246, 118, 400, 198, "GPU", fmt.Sprintf("%s°C", FormatIntOpt(m.GPUTemp)), TempColor(m.GPUTemp), FormatIntOpt(m.GPULoad), "%", LoadColor(m.GPULoad, ColorGPU, 75, 90), gpuProg)

	ramTag := "--G"
	if m.RAMUsedGB != nil {
		ramTag = fmt.Sprintf("%.1fG", *m.RAMUsedGB)
	}
	if m.RAMPercent != nil {
		v := *m.RAMPercent / 100.0
		ramProg = &v
	}
	drawCyberCard(img, 80, 208, 234, 288, "RAM", ramTag, RGB(0xBB, 0x9A, 0xF7), FormatIntOpt(m.RAMPercent), "%", LoadColor(m.RAMPercent, RGB(0xBB, 0x9A, 0xF7), 75, 90), ramProg)

	pwrAccent := RGB(0xFF, 0x9E, 0x64)
	var c4Title, c4Tag, c4Val, c4Unit string
	switch {
	case m.GPUPowerW != nil:
		c4Title = "GPU PWR"
		c4Tag = "LIVE"
		if m.GPUClockMHz != nil {
			c4Tag = fmt.Sprintf("%.0fM", math.Round(*m.GPUClockMHz))
		}
		c4Val = fmt.Sprintf("%.0f", math.Round(*m.GPUPowerW))
		c4Unit = "W"
		v := math.Min(1.0, *m.GPUPowerW/300.0)
		c4Prog = &v
	case m.CPUPowerW != nil:
		c4Title = "CPU PWR"
		c4Tag = "RAPL"
		if m.CPUClockMHz != nil {
			c4Tag = fmt.Sprintf("%.1fG", *m.CPUClockMHz/1000.0)
		}
		c4Val = fmt.Sprintf("%.0f", math.Round(*m.CPUPowerW))
		c4Unit = "W"
		v := math.Min(1.0, *m.CPUPowerW/200.0)
		c4Prog = &v
	case m.CPUClockMHz != nil:
		c4Title = "CPU CLK"
		c4Tag = fmt.Sprintf("DISK %s%%", FormatIntOpt(m.DiskPercent))
		c4Val = fmt.Sprintf("%.1f", *m.CPUClockMHz/1000.0)
		c4Unit = "GHz"
		v := math.Min(1.0, *m.CPUClockMHz/5500.0)
		c4Prog = &v
	default:
		c4Title = "DISK"
		c4Tag = "ROOT"
		c4Val = FormatIntOpt(m.DiskPercent)
		c4Unit = "%"
		if m.DiskPercent != nil {
			v := *m.DiskPercent / 100.0
			c4Prog = &v
		}
	}
	drawCyberCard(img, 246, 208, 400, 288, c4Title, c4Tag, pwrAccent, c4Val, c4Unit, pwrAccent, c4Prog)

	// Bottom dual-line sparkline
	legendFace := LoadFace(11, "mono_bold")
	DrawText(img, 118, 314, "LOAD TREND", legendFace, ColorMuted, "lm")
	FillCircle(img, 273, 314, 3, ColorCPU)
	DrawText(img, 280, 314, "CPU", legendFace, ColorCPU, "lm")
	FillCircle(img, 325, 314, 3, ColorGPU)
	DrawText(img, 332, 314, "GPU", legendFace, ColorGPU, "lm")

	gx0, gy0, gx1, gy1 := 116.0, 326.0, 364.0, 386.0
	gw, gh := gx1-gx0, gy1-gy0

	lines := []struct {
		key string
		cur *float64
		col color.RGBA
	}{
		{"gpu_load", m.GPULoad, ColorGPU},
		{"cpu_load", m.CPULoad, ColorCPU},
	}
	for _, ln := range lines {
		series := append([]float64(nil), history[ln.key]...)
		if len(series) == 0 && ln.cur != nil {
			series = []float64{*ln.cur, *ln.cur}
		}
		if len(series) == 1 {
			series = []float64{series[0], series[0]}
		}
		if len(series) > 40 {
			series = series[len(series)-40:]
		}
		if len(series) >= 2 {
			pts := make([]Point, len(series))
			for i, v := range series {
				px := gx0 + float64(i)*gw/float64(len(series)-1)
				py := gy1 - gh*clamp01(v/100.0)
				pts[i] = Point{X: px, Y: py}
			}
			DrawPolyline(img, pts, 2.0, ln.col)
		}
	}
	return img
}

// SimpleFrame renders the minimal fallback or show-once TEST screen.
func SimpleFrame(temp, usage *float64, bgPath string, trial bool) *image.RGBA {
	var img *image.RGBA
	if bgPath != "" {
		if loaded, err := LoadImageRGBA(bgPath); err == nil {
			img = ResizeRGBA(loaded, Size, Size)
		}
	}
	if img == nil {
		img = NewCanvas(Size, Size, RGB(0x10, 0x19, 0x22))
	}
	StrokeCircle(img, Center, Center, 232, 5, RGB(0x3F, 0x78, 0x94))
	DrawText(img, 93, 66, "CPU", LoadFace(44, "sans_bold"), RGB(0x75, 0xD6, 0xE6), "la")
	if trial {
		DrawText(img, 88, 190, "TEST", LoadFace(68, "sans_bold"), RGB(255, 255, 255), "la")
		DrawText(img, 184, 390, "UP", LoadFace(22, "sans_bold"), RGB(0x75, 0xD6, 0xE6), "la")
	} else {
		t := "--"
		if temp != nil {
			t = fmt.Sprintf("%.1f", *temp)
		}
		u := "--"
		if usage != nil {
			u = fmt.Sprintf("%.0f", math.Round(*usage))
		}
		DrawText(img, 90, 147, t+"°C", LoadFace(59, "sans_bold"), RGB(255, 255, 255), "la")
		DrawText(img, 89, 285, "LOAD", LoadFace(32, "sans_bold"), RGB(0x75, 0xD6, 0xE6), "la")
		DrawText(img, 215, 280, u+"%", LoadFace(55, "sans_bold"), RGB(255, 255, 255), "la")
	}
	return img
}
