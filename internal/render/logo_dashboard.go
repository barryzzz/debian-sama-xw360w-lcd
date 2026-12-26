package render

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"sama-xw360w-lcd/internal/metrics"
)

var (
	Slides = []string{"cpu", "gpu", "temp"}

	LogoBox  = image.Rect(132, 34, 348, 258)
	PanelBox = image.Rect(84, 266, 396, 422)

	ColorCPU        = RGB(0x9E, 0xCE, 0x6A)
	ColorGPU        = RGB(0x7D, 0xCF, 0xFF)
	ColorTemp       = RGB(0xFF, 0x9E, 0x64)
	ColorCool       = RGB(0x7D, 0xCF, 0xFF)
	ColorWarn       = RGB(0xE0, 0xAF, 0x68)
	ColorHot        = RGB(0xF7, 0x76, 0x8E)
	ColorText       = RGB(0xF0, 0xF6, 0xFC)
	ColorMuted      = RGB(0x8E, 0xA4, 0xBA)
	ColorDivider    = RGB(0x22, 0x34, 0x45)
	ColorTrack      = RGB(0x1B, 0x2A, 0x39)
	ColorBadgeBG    = RGB(0x16, 0x23, 0x30)
	ColorBezelOuter = RGB(0x3D, 0x65, 0x4F)
	ColorBezelInner = RGB(0x1E, 0x31, 0x41)
)

const (
	logoMaxWidth      = 244
	logoMaxHeight     = 220
	logoTop           = 36
	dividerY          = 269
	slideShiftPx      = 46
	sheenSlant        = 0.7
	sheenHalfWidth    = 48.0
	sheenHighlight    = 175.0
	bezelOuterRadius  = 226.5
	bezelOuterHalf    = 2.6
	bezelInnerRadius  = 218.5
	bezelInnerHalf    = 0.75
	contentClipRadius = 212.0
)

func FormatIntOpt(v *float64) string {
	if v == nil {
		return "--"
	}
	return fmt.Sprintf("%.0f", math.Round(*v))
}

func LoadColor(val *float64, base color.RGBA, warnAt, hotAt float64) color.RGBA {
	if val == nil {
		return base
	}
	if *val >= hotAt {
		return ColorHot
	}
	if *val >= warnAt {
		return ColorWarn
	}
	return base
}

func TempColor(tempC *float64) color.RGBA {
	if tempC == nil {
		return ColorMuted
	}
	if *tempC >= 80.0 {
		return ColorHot
	}
	if *tempC >= 65.0 {
		return ColorWarn
	}
	if *tempC >= 45.0 {
		return ColorCPU
	}
	return ColorCool
}

func tempProgress(tempC *float64) float64 {
	if tempC == nil {
		return 0
	}
	v := (*tempC - 20.0) / 75.0
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// LogoDashboard is Preset 1 (logo_carousel) with fast partial-region updates (~18 FPS).
type LogoDashboard struct {
	LogoPath       string
	BGRGB          color.RGBA
	baseWithBezel  *image.RGBA
	logoBase       *image.RGBA
	logoMask       []float32
	logoSheenPos   []float32
	sheenStart     float32
	sheenEnd       float32
	panelBase      *image.RGBA
	panelClipAlpha []float32
}

func NewLogoDashboard(logoPath string) (*LogoDashboard, error) {
	src, err := LoadImageRGBA(logoPath)
	if err != nil {
		return nil, err
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	bg := color.RGBA{R: src.Pix[0], G: src.Pix[1], B: src.Pix[2], A: 255}

	// Auto-crop foreground bounding box matching dashboard.py
	minX, minY := sw, sh
	maxX, maxY := -1, -1
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			o := src.PixOffset(x, y)
			dr := absInt(int(src.Pix[o]) - int(bg.R))
			dg := absInt(int(src.Pix[o+1]) - int(bg.G))
			db := absInt(int(src.Pix[o+2]) - int(bg.B))
			if max(dr, max(dg, db)) > 24 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	cropped := src
	if maxX >= minX && maxY >= minY {
		cropped = CropRGBA(src, image.Rect(minX, minY, maxX+1, maxY+1))
	}

	cw, ch := cropped.Bounds().Dx(), cropped.Bounds().Dy()
	scale := math.Min(float64(logoMaxWidth)/float64(max(1, cw)), float64(logoMaxHeight)/float64(max(1, ch)))
	nw := max(1, int(math.Round(float64(cw)*scale)))
	nh := max(1, int(math.Round(float64(ch)*scale)))
	resized := ResizeRGBA(cropped, nw, nh)

	canvas := NewCanvas(Size, Size, bg)
	pasteX := (Size - nw) / 2
	pasteY := logoTop + (logoMaxHeight-nh)/2
	CompositeOver(canvas, resized, pasteX, pasteY, 1.0)

	// Build sheen foreground mask over full 480x480
	diff := make([]float32, Size*Size)
	var peak float32
	for y := 0; y < Size; y++ {
		for x := 0; x < Size; x++ {
			o := canvas.PixOffset(x, y)
			d := float32(max(
				absInt(int(canvas.Pix[o])-int(bg.R)),
				max(absInt(int(canvas.Pix[o+1])-int(bg.G)), absInt(int(canvas.Pix[o+2])-int(bg.B))),
			))
			diff[y*Size+x] = d
			if d > peak {
				peak = d
			}
		}
	}
	scaleNorm := float32(math.Max(80.0, float64(peak)*0.75))
	mask := make([]float32, Size*Size)
	var minPos, maxPos float32
	hasCovered := false
	for y := 0; y < Size; y++ {
		for x := 0; x < Size; x++ {
			idx := y*Size + x
			if diff[idx] > 18.0 {
				m := (diff[idx] - 18.0) / scaleNorm
				if m > 1.0 {
					m = 1.0
				}
				mask[idx] = m
				if m > 0.1 {
					pos := float32(x) + float32(y)*sheenSlant
					if !hasCovered {
						minPos, maxPos = pos, pos
						hasCovered = true
					} else {
						if pos < minPos {
							minPos = pos
						}
						if pos > maxPos {
							maxPos = pos
						}
					}
				}
			}
		}
	}
	sheenStart := float32(-sheenHalfWidth)
	sheenEnd := float32(Size*(1.0+sheenSlant) + sheenHalfWidth)
	if hasCovered {
		sheenStart = minPos - sheenHalfWidth
		sheenEnd = maxPos + sheenHalfWidth
	}

	// Render static circular double bezel
	baseWithBezel := CloneRGBA(canvas)
	for y := 0; y < Size; y++ {
		dy := float64(y) - (Center - 0.5)
		for x := 0; x < Size; x++ {
			dx := float64(x) - (Center - 0.5)
			r := math.Hypot(dx, dy)

			innerDist := math.Abs(r - bezelInnerRadius)
			if innerAlpha := clamp01(bezelInnerHalf + 0.65 - innerDist); innerAlpha > 0 {
				BlendPixel(baseWithBezel, x, y, ColorBezelInner, innerAlpha)
			}

			outerDist := math.Abs(r - bezelOuterRadius)
			outerCore := clamp01(bezelOuterHalf + 0.65 - outerDist)
			outerGlow := math.Pow(clamp01(1.0-math.Max(0, outerDist-bezelOuterHalf)/5.0), 2) * 0.28
			if outerAlpha := math.Max(outerCore, outerGlow); outerAlpha > 0 {
				BlendPixel(baseWithBezel, x, y, ColorBezelOuter, outerAlpha)
			}
		}
	}

	// Precompute slices for LogoBox & PanelBox
	lw, lh := LogoBox.Dx(), LogoBox.Dy()
	logoMask := make([]float32, lw*lh)
	logoSheenPos := make([]float32, lw*lh)
	for y := 0; y < lh; y++ {
		sy := LogoBox.Min.Y + y
		for x := 0; x < lw; x++ {
			sx := LogoBox.Min.X + x
			logoMask[y*lw+x] = mask[sy*Size+sx]
			logoSheenPos[y*lw+x] = float32(sx) + float32(sy)*sheenSlant
		}
	}

	pw, ph := PanelBox.Dx(), PanelBox.Dy()
	panelClip := make([]float32, pw*ph)
	for y := 0; y < ph; y++ {
		dy := float64(PanelBox.Min.Y+y) - (Center - 0.5)
		for x := 0; x < pw; x++ {
			dx := float64(PanelBox.Min.X+x) - (Center - 0.5)
			r := math.Hypot(dx, dy)
			panelClip[y*pw+x] = float32(clamp01((contentClipRadius - r) / 3.0))
		}
	}

	return &LogoDashboard{
		LogoPath:       logoPath,
		BGRGB:          bg,
		baseWithBezel:  baseWithBezel,
		logoBase:       CropRGBA(baseWithBezel, LogoBox),
		logoMask:       logoMask,
		logoSheenPos:   logoSheenPos,
		sheenStart:     sheenStart,
		sheenEnd:       sheenEnd,
		panelBase:      CropRGBA(baseWithBezel, PanelBox),
		panelClipAlpha: panelClip,
	}, nil
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (d *LogoDashboard) PanelKey(m metrics.SystemMetrics, slide string) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s",
		slide,
		FormatIntOpt(m.CPULoad),
		FormatIntOpt(m.GPULoad),
		FormatIntOpt(m.CPUTemp),
		FormatIntOpt(m.GPUTemp),
	)
}

func (d *LogoDashboard) slideAccent(m metrics.SystemMetrics, slide string) color.RGBA {
	switch slide {
	case "cpu":
		return LoadColor(m.CPULoad, ColorCPU, 70, 85)
	case "gpu":
		return LoadColor(m.GPULoad, ColorGPU, 75, 90)
	default:
		var peak *float64
		for _, t := range []*float64{m.CPUTemp, m.GPUTemp} {
			if t != nil && (peak == nil || *t > *peak) {
				peak = t
			}
		}
		if peak != nil && *peak >= 80.0 {
			return ColorHot
		}
		return ColorTemp
	}
}

func (d *LogoDashboard) RenderLogoRegion(sheenProgress *float64) (*image.RGBA, int, int) {
	if sheenProgress == nil {
		return CloneRGBA(d.logoBase), LogoBox.Min.X, LogoBox.Min.Y
	}
	t := float32(clamp01(*sheenProgress))
	center := d.sheenStart + (d.sheenEnd-d.sheenStart)*t
	lw, lh := LogoBox.Dx(), LogoBox.Dy()
	out := CloneRGBA(d.logoBase)
	for y := 0; y < lh; y++ {
		for x := 0; x < lw; x++ {
			idx := y*lw + x
			m := d.logoMask[idx]
			if m <= 0 {
				continue
			}
			dist := float32(math.Abs(float64(d.logoSheenPos[idx] - center)))
			intensity := float32(clamp01(1.0 - float64(dist)/sheenHalfWidth))
			if intensity <= 0 {
				continue
			}
			intensity = intensity * intensity * (3.0 - 2.0*intensity)
			add := float64(intensity * sheenHighlight * m)
			o := out.PixOffset(x, y)
			out.Pix[o] = clampByte(float64(out.Pix[o]) + add)
			out.Pix[o+1] = clampByte(float64(out.Pix[o+1]) + add)
			out.Pix[o+2] = clampByte(float64(out.Pix[o+2]) + add)
		}
	}
	return out, LogoBox.Min.X, LogoBox.Min.Y
}

func (d *LogoDashboard) renderPanelContent(m metrics.SystemMetrics, slide string) *image.RGBA {
	pw, ph := PanelBox.Dx(), PanelBox.Dy()
	panel := NewCanvas(pw, ph, d.BGRGB)
	accent := d.slideAccent(m, slide)
	cx := Center - float64(PanelBox.Min.X)
	oy := float64(PanelBox.Min.Y)

	switch slide {
	case "cpu":
		d.drawLoadContent(panel, cx, oy, "CPU LOAD", m.CPULoad, accent)
	case "gpu":
		d.drawLoadContent(panel, cx, oy, "GPU LOAD", m.GPULoad, accent)
	default:
		d.drawTempContent(panel, cx, oy, m.CPUTemp, m.GPUTemp, accent)
	}
	return panel
}

func (d *LogoDashboard) compositePanel(content *image.RGBA, accent color.RGBA) *image.RGBA {
	pw, ph := PanelBox.Dx(), PanelBox.Dy()
	out := CloneRGBA(d.panelBase)
	for y := 0; y < ph; y++ {
		for x := 0; x < pw; x++ {
			a := float64(d.panelClipAlpha[y*pw+x])
			if a <= 0.001 {
				continue
			}
			o := out.PixOffset(x, y)
			if a >= 0.999 {
				out.Pix[o] = content.Pix[o]
				out.Pix[o+1] = content.Pix[o+1]
				out.Pix[o+2] = content.Pix[o+2]
				out.Pix[o+3] = 255
			} else {
				inv := 1.0 - a
				out.Pix[o] = clampByte(float64(out.Pix[o])*inv + float64(content.Pix[o])*a)
				out.Pix[o+1] = clampByte(float64(out.Pix[o+1])*inv + float64(content.Pix[o+1])*a)
				out.Pix[o+2] = clampByte(float64(out.Pix[o+2])*inv + float64(content.Pix[o+2])*a)
				out.Pix[o+3] = 255
			}
		}
	}
	ox := float64(PanelBox.Min.X)
	oy := float64(PanelBox.Min.Y)
	y := float64(dividerY) - oy
	DrawRoundedRect(out, 92-ox, y, 388-ox, y+2, 1, &ColorDivider, nil, 0)
	DrawRoundedRect(out, 194-ox, y, 286-ox, y+2, 1, &accent, nil, 0)
	return out
}

func (d *LogoDashboard) RenderPanelRegion(m metrics.SystemMetrics, slide string) (*image.RGBA, int, int) {
	content := d.renderPanelContent(m, slide)
	return d.compositePanel(content, d.slideAccent(m, slide)), PanelBox.Min.X, PanelBox.Min.Y
}

func shiftHorizontal(src *image.RGBA, dx int, fill color.RGBA) *image.RGBA {
	if dx == 0 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	out := NewCanvas(w, h, fill)
	if absInt(dx) >= w {
		return out
	}
	for y := 0; y < h; y++ {
		if dx > 0 {
			so := src.PixOffset(0, y)
			do := out.PixOffset(dx, y)
			copy(out.Pix[do:do+(w-dx)*4], src.Pix[so:so+(w-dx)*4])
		} else {
			so := src.PixOffset(-dx, y)
			do := out.PixOffset(0, y)
			copy(out.Pix[do:do+(w+dx)*4], src.Pix[so:so+(w+dx)*4])
		}
	}
	return out
}

func (d *LogoDashboard) RenderTransitionRegion(m metrics.SystemMetrics, fromSlide, toSlide string, progress float64) (*image.RGBA, int, int) {
	t := clamp01(progress)
	if t <= 0 {
		return d.RenderPanelRegion(m, fromSlide)
	}
	if t >= 1 {
		return d.RenderPanelRegion(m, toSlide)
	}
	outT := math.Min(1.0, t/0.42)
	outEase := outT * outT
	inT := math.Max(0.0, (t-0.30)/0.70)
	inEase := 1.0 - math.Pow(1.0-inT, 3)

	shiftOut := -int(math.Round(slideShiftPx * outEase))
	shiftIn := int(math.Round(slideShiftPx * (1.0 - inEase)))
	alphaOut := 1.0 - outEase
	alphaIn := inEase

	pw, ph := PanelBox.Dx(), PanelBox.Dy()
	combined := NewCanvas(pw, ph, d.BGRGB)
	bgR, bgG, bgB := float64(d.BGRGB.R), float64(d.BGRGB.G), float64(d.BGRGB.B)

	var fromShifted, toShifted *image.RGBA
	if alphaOut > 0.01 {
		fromShifted = shiftHorizontal(d.renderPanelContent(m, fromSlide), shiftOut, d.BGRGB)
	}
	if alphaIn > 0.01 {
		toShifted = shiftHorizontal(d.renderPanelContent(m, toSlide), shiftIn, d.BGRGB)
	}

	for i := 0; i < len(combined.Pix); i += 4 {
		r, g, b := bgR, bgG, bgB
		if fromShifted != nil {
			r += (float64(fromShifted.Pix[i]) - bgR) * alphaOut
			g += (float64(fromShifted.Pix[i+1]) - bgG) * alphaOut
			b += (float64(fromShifted.Pix[i+2]) - bgB) * alphaOut
		}
		if toShifted != nil {
			r += (float64(toShifted.Pix[i]) - bgR) * alphaIn
			g += (float64(toShifted.Pix[i+1]) - bgG) * alphaIn
			b += (float64(toShifted.Pix[i+2]) - bgB) * alphaIn
		}
		combined.Pix[i] = clampByte(r)
		combined.Pix[i+1] = clampByte(g)
		combined.Pix[i+2] = clampByte(b)
		combined.Pix[i+3] = 255
	}

	accentEase := 1.0 - math.Pow(1.0-t, 3)
	accent := BlendRGB(d.slideAccent(m, fromSlide), d.slideAccent(m, toSlide), accentEase)
	return d.compositePanel(combined, accent), PanelBox.Min.X, PanelBox.Min.Y
}

func (d *LogoDashboard) Render(m metrics.SystemMetrics, slide string, sheenProgress *float64) *image.RGBA {
	if slide == "" {
		slide = "cpu"
	}
	canvas := CloneRGBA(d.baseWithBezel)
	if sheenProgress != nil {
		logoImg, lx, ly := d.RenderLogoRegion(sheenProgress)
		CompositeOver(canvas, logoImg, lx, ly, 1.0)
	}
	panelImg, px, py := d.RenderPanelRegion(m, slide)
	CompositeOver(canvas, panelImg, px, py, 1.0)
	return canvas
}

func (d *LogoDashboard) drawBadge(img *image.RGBA, text string, accent color.RGBA, cx, cy float64) {
	face := LoadFace(17, "mono_bold")
	tm := MeasureText(text, face)
	halfW := float64(tm.Width/2 + 16)
	halfH := 14.0
	fill := BlendRGB(d.BGRGB, ColorBadgeBG, 0.9)
	border := BlendRGB(d.BGRGB, accent, 0.55)
	DrawRoundedRect(img, cx-halfW, cy-halfH, cx+halfW, cy+halfH, halfH, &fill, &border, 1.0)
	DrawText(img, cx, cy, text, face, accent, "mm")
}

func (d *LogoDashboard) drawProgressBar(img *image.RGBA, x0, y0, w, h float64, frac *float64, col color.RGBA) {
	r := h / 2.0
	DrawRoundedRect(img, x0, y0, x0+w, y0+h, r, &ColorTrack, nil, 0)
	if frac == nil {
		return
	}
	clamped := clamp01(*frac)
	if clamped <= 0 {
		return
	}
	fw := math.Max(h, math.Round(w*clamped))
	DrawRoundedRect(img, x0, y0, x0+fw, y0+h, r, &col, nil, 0)
}

func (d *LogoDashboard) drawLoadContent(img *image.RGBA, cx, oy float64, label string, load *float64, accent color.RGBA) {
	d.drawBadge(img, label, accent, cx, 302-oy)
	DrawValueWithUnit(img, cx, 383-oy, FormatIntOpt(load), "%", 66, 34, ColorText, accent, 4)
	var frac *float64
	if load != nil {
		v := *load / 100.0
		frac = &v
	}
	d.drawProgressBar(img, math.Round(cx-118), 403-oy, 236, 10, frac, accent)
}

func (d *LogoDashboard) drawTempContent(img *image.RGBA, cx, oy float64, cpuTemp, gpuTemp *float64, accent color.RGBA) {
	d.drawBadge(img, "TEMPERATURE", accent, cx, 302-oy)
	labelFace := LoadFace(17, "mono_bold")
	midX := math.Round(cx)
	DrawRoundedRect(img, midX-1, 332-oy, midX+1, 412-oy, 1, &ColorDivider, nil, 0)

	cols := []struct {
		x     float64
		title string
		temp  *float64
	}{
		{cx - 82, "CPU", cpuTemp},
		{cx + 82, "GPU", gpuTemp},
	}
	for _, c := range cols {
		tc := TempColor(c.temp)
		DrawText(img, c.x, 339-oy, c.title, labelFace, ColorMuted, "mm")
		DrawValueWithUnit(img, c.x, 390-oy, FormatIntOpt(c.temp), "°C", 44, 21, ColorText, tc, 2)
		var frac *float64
		if c.temp != nil {
			v := tempProgress(c.temp)
			frac = &v
		}
		d.drawProgressBar(img, math.Round(c.x-48), 404-oy, 96, 8, frac, tc)
	}
}
