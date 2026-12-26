package render

import (
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"sort"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	Size   = 480
	Center = 240.0
)

func RGB(r, g, b uint8) color.RGBA     { return color.RGBA{R: r, G: g, B: b, A: 255} }
func RGBA(r, g, b, a uint8) color.RGBA { return color.RGBA{R: r, G: g, B: b, A: a} }

func WithAlpha(c color.RGBA, opacity float64) color.RGBA {
	if opacity < 0 {
		opacity = 0
	} else if opacity > 1 {
		opacity = 1
	}
	a := uint8(math.Round(float64(c.A) * opacity))
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: a}
}

func BlendRGB(a, b color.RGBA, factor float64) color.RGBA {
	if factor < 0 {
		factor = 0
	} else if factor > 1 {
		factor = 1
	}
	return color.RGBA{
		R: uint8(math.Round(float64(a.R) + float64(int(b.R)-int(a.R))*factor)),
		G: uint8(math.Round(float64(a.G) + float64(int(b.G)-int(a.G))*factor)),
		B: uint8(math.Round(float64(a.B) + float64(int(b.B)-int(a.B))*factor)),
		A: 255,
	}
}

func NewCanvas(w, h int, bg color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	FillSolid(img, bg)
	return img
}

func CloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

func FillSolid(img *image.RGBA, c color.RGBA) {
	if c.R == 0 && c.G == 0 && c.B == 0 && c.A == 0 {
		clear(img.Pix)
		return
	}
	// Store premultiplied RGBA consistent with Go image.RGBA conventions.
	pr, pg, pb, pa := premul(c)
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = pr
		img.Pix[i+1] = pg
		img.Pix[i+2] = pb
		img.Pix[i+3] = pa
	}
}

func premul(c color.RGBA) (uint8, uint8, uint8, uint8) {
	if c.A == 255 {
		return c.R, c.G, c.B, 255
	}
	if c.A == 0 {
		return 0, 0, 0, 0
	}
	a := uint32(c.A)
	return uint8((uint32(c.R)*a + 127) / 255),
		uint8((uint32(c.G)*a + 127) / 255),
		uint8((uint32(c.B)*a + 127) / 255),
		c.A
}

// BlendPixel blends straight-alpha color c scaled by coverage [0,1] onto premultiplied img.RGBA.
func BlendPixel(img *image.RGBA, x, y int, c color.RGBA, cov float64) {
	if cov <= 0.002 || c.A == 0 {
		return
	}
	if x < img.Rect.Min.X || x >= img.Rect.Max.X || y < img.Rect.Min.Y || y >= img.Rect.Max.Y {
		return
	}
	if cov > 1.0 {
		cov = 1.0
	}
	sa := (float64(c.A) / 255.0) * cov
	off := img.PixOffset(x, y)
	if sa >= 0.998 {
		img.Pix[off] = c.R
		img.Pix[off+1] = c.G
		img.Pix[off+2] = c.B
		img.Pix[off+3] = 255
		return
	}
	inv := 1.0 - sa
	da := float64(img.Pix[off+3]) / 255.0
	outA := sa + da*inv
	if outA <= 0 {
		return
	}
	// dst pixels are premultiplied
	r := float64(c.R)*sa + float64(img.Pix[off])*inv
	g := float64(c.G)*sa + float64(img.Pix[off+1])*inv
	b := float64(c.B)*sa + float64(img.Pix[off+2])*inv
	img.Pix[off] = clampByte(r)
	img.Pix[off+1] = clampByte(g)
	img.Pix[off+2] = clampByte(b)
	img.Pix[off+3] = clampByte(outA * 255.0)
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// CompositeOver alpha-composites src onto dst at offset (ox, oy) with optional extra opacity.
func CompositeOver(dst, src *image.RGBA, ox, oy int, opacity float64) {
	if src == nil || opacity <= 0.001 {
		return
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	for sy := 0; sy < sh; sy++ {
		dy := oy + sy
		if dy < dst.Rect.Min.Y || dy >= dst.Rect.Max.Y {
			continue
		}
		for sx := 0; sx < sw; sx++ {
			dx := ox + sx
			if dx < dst.Rect.Min.X || dx >= dst.Rect.Max.X {
				continue
			}
			so := src.PixOffset(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
			a := src.Pix[so+3]
			if a == 0 {
				continue
			}
			// Un-premultiply src pixel for BlendPixel
			var r, g, b uint8
			if a == 255 {
				r, g, b = src.Pix[so], src.Pix[so+1], src.Pix[so+2]
			} else {
				fa := float64(a) / 255.0
				r = clampByte(float64(src.Pix[so]) / fa)
				g = clampByte(float64(src.Pix[so+1]) / fa)
				b = clampByte(float64(src.Pix[so+2]) / fa)
			}
			BlendPixel(dst, dx, dy, color.RGBA{R: r, G: g, B: b, A: a}, opacity)
		}
	}
}

// FillCircle draws an anti-aliased filled circle.
func FillCircle(img *image.RGBA, cx, cy, r float64, col color.RGBA) {
	if r <= 0 || col.A == 0 {
		return
	}
	minX := max(img.Rect.Min.X, int(math.Floor(cx-r-1)))
	maxX := min(img.Rect.Max.X-1, int(math.Ceil(cx+r+1)))
	minY := max(img.Rect.Min.Y, int(math.Floor(cy-r-1)))
	maxY := min(img.Rect.Max.Y-1, int(math.Ceil(cy+r+1)))
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy) - r
			if d < 0.75 {
				cov := 0.5 - d
				if cov > 0 {
					BlendPixel(img, x, y, col, cov)
				}
			}
		}
	}
}

// StrokeCircle draws an anti-aliased circular outline of given width centered at radius r.
func StrokeCircle(img *image.RGBA, cx, cy, r, width float64, col color.RGBA) {
	if r <= 0 || width <= 0 || col.A == 0 {
		return
	}
	half := width / 2.0
	outer := r + half + 1.5
	minX := max(img.Rect.Min.X, int(math.Floor(cx-outer)))
	maxX := min(img.Rect.Max.X-1, int(math.Ceil(cx+outer)))
	minY := max(img.Rect.Min.Y, int(math.Floor(cy-outer)))
	maxY := min(img.Rect.Max.Y-1, int(math.Ceil(cy+outer)))
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Abs(math.Hypot(dx, dy)-r) - half
			if d < 0.75 {
				cov := 0.5 - d
				if cov > 0 {
					BlendPixel(img, x, y, col, cov)
				}
			}
		}
	}
}

func roundedRectSDF(px, py, cx, cy, halfW, halfH, radius float64) float64 {
	qx := math.Abs(px-cx) - (halfW - radius)
	qy := math.Abs(py-cy) - (halfH - radius)
	ox := math.Max(qx, 0)
	oy := math.Max(qy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0) - radius
}

// DrawRoundedRect draws an anti-aliased rounded rectangle with optional fill and stroke.
func DrawRoundedRect(img *image.RGBA, x0, y0, x1, y1, radius float64, fill, stroke *color.RGBA, strokeWidth float64) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	w := x1 - x0
	h := y1 - y0
	if radius > w/2 {
		radius = w / 2
	}
	if radius > h/2 {
		radius = h / 2
	}
	if radius < 0 {
		radius = 0
	}
	cx := (x0 + x1) / 2.0
	cy := (y0 + y1) / 2.0
	hw := w / 2.0
	hh := h / 2.0
	pad := strokeWidth + 2.0

	minX := max(img.Rect.Min.X, int(math.Floor(x0-pad)))
	maxX := min(img.Rect.Max.X-1, int(math.Ceil(x1+pad)))
	minY := max(img.Rect.Min.Y, int(math.Floor(y0-pad)))
	maxY := min(img.Rect.Max.Y-1, int(math.Ceil(y1+pad)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			sdf := roundedRectSDF(px, py, cx, cy, hw, hh, radius)
			if fill != nil && fill.A > 0 && sdf < 0.75 {
				cov := 0.5 - sdf
				if cov > 0 {
					BlendPixel(img, x, y, *fill, cov)
				}
			}
			if stroke != nil && stroke.A > 0 && strokeWidth > 0 {
				// Inner-aligned stroke matching Pillow outline
				sd := math.Abs(sdf+strokeWidth/2.0) - strokeWidth/2.0
				if sd < 0.75 {
					cov := 0.5 - sd
					if cov > 0 {
						BlendPixel(img, x, y, *stroke, cov)
					}
				}
			}
		}
	}
}

// DrawLineAA draws an anti-aliased line segment with rounded endcaps.
func DrawLineAA(img *image.RGBA, x0, y0, x1, y1, width float64, col color.RGBA) {
	if width <= 0 || col.A == 0 {
		return
	}
	half := width / 2.0
	pad := half + 1.5
	minX := max(img.Rect.Min.X, int(math.Floor(math.Min(x0, x1)-pad)))
	maxX := min(img.Rect.Max.X-1, int(math.Ceil(math.Max(x0, x1)+pad)))
	minY := max(img.Rect.Min.Y, int(math.Floor(math.Min(y0, y1)-pad)))
	maxY := min(img.Rect.Max.Y-1, int(math.Ceil(math.Max(y0, y1)+pad)))

	vx := x1 - x0
	vy := y1 - y0
	lenSq := vx*vx + vy*vy

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			var t float64
			if lenSq > 1e-6 {
				t = ((px-x0)*vx + (py-y0)*vy) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			qx := x0 + t*vx
			qy := y0 + t*vy
			d := math.Hypot(px-qx, py-qy) - half
			if d < 0.75 {
				cov := 0.5 - d
				if cov > 0 {
					BlendPixel(img, x, y, col, cov)
				}
			}
		}
	}
}

// DrawArcWithCaps draws a clockwise arc from startDeg to endDeg (0°=3 o'clock, matching Pillow) with rounded endcaps.
func DrawArcWithCaps(img *image.RGBA, cx, cy, outerRadius, thickness, startDeg, endDeg float64, col color.RGBA) {
	sweep := endDeg - startDeg
	if sweep < 0.4 || thickness <= 0 || col.A == 0 {
		return
	}
	if sweep >= 360.0 {
		StrokeCircle(img, cx, cy, outerRadius-thickness/2.0, thickness, col)
		return
	}
	midR := outerRadius - thickness/2.0
	half := thickness / 2.0
	normStart := math.Mod(math.Mod(startDeg, 360.0)+360.0, 360.0)

	startRad := startDeg * math.Pi / 180.0
	endRad := endDeg * math.Pi / 180.0
	sx := cx + midR*math.Cos(startRad)
	sy := cy + midR*math.Sin(startRad)
	ex := cx + midR*math.Cos(endRad)
	ey := cy + midR*math.Sin(endRad)

	pad := outerRadius + 2.0
	minX := max(img.Rect.Min.X, int(math.Floor(cx-pad)))
	maxX := min(img.Rect.Max.X-1, int(math.Ceil(cx+pad)))
	minY := max(img.Rect.Min.Y, int(math.Floor(cy-pad)))
	maxY := min(img.Rect.Max.Y-1, int(math.Ceil(cy+pad)))

	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			r := math.Hypot(dx, dy)
			if r < midR-half-1.5 || r > midR+half+1.5 {
				continue
			}
			ang := math.Atan2(dy, dx) * 180.0 / math.Pi
			if ang < 0 {
				ang += 360.0
			}
			rel := math.Mod(ang-normStart+360.0, 360.0)
			var sdf float64
			if rel <= sweep {
				sdf = math.Abs(r-midR) - half
			} else {
				d1 := math.Hypot(float64(x)+0.5-sx, float64(y)+0.5-sy) - half
				d2 := math.Hypot(float64(x)+0.5-ex, float64(y)+0.5-ey) - half
				sdf = math.Min(d1, d2)
			}
			if sdf < 0.75 {
				cov := 0.5 - sdf
				if cov > 0 {
					BlendPixel(img, x, y, col, cov)
				}
			}
		}
	}
}

type Point struct {
	X, Y float64
}

// FillPolygon fills a simple polygon using scanline intersection.
func FillPolygon(img *image.RGBA, pts []Point, col color.RGBA) {
	if len(pts) < 3 || col.A == 0 {
		return
	}
	minY, maxY := pts[0].Y, pts[0].Y
	for _, p := range pts[1:] {
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	yStart := max(img.Rect.Min.Y, int(math.Floor(minY)))
	yEnd := min(img.Rect.Max.Y-1, int(math.Ceil(maxY)))

	var xs []float64
	for y := yStart; y <= yEnd; y++ {
		yf := float64(y) + 0.5
		xs = xs[:0]
		n := len(pts)
		for i := 0; i < n; i++ {
			p1 := pts[i]
			p2 := pts[(i+1)%n]
			if (p1.Y <= yf && p2.Y > yf) || (p2.Y <= yf && p1.Y > yf) {
				ix := p1.X + (yf-p1.Y)*(p2.X-p1.X)/(p2.Y-p1.Y)
				xs = append(xs, ix)
			}
		}
		sort.Float64s(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			x0 := max(img.Rect.Min.X, int(math.Ceil(xs[i])))
			x1 := min(img.Rect.Max.X-1, int(math.Floor(xs[i+1])))
			for x := x0; x <= x1; x++ {
				BlendPixel(img, x, y, col, 1.0)
			}
		}
	}
}

func DrawPolyline(img *image.RGBA, pts []Point, width float64, col color.RGBA) {
	for i := 0; i+1 < len(pts); i++ {
		DrawLineAA(img, pts[i].X, pts[i].Y, pts[i+1].X, pts[i+1].Y, width, col)
	}
}

func ToRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Rect.Min.X == 0 && r.Rect.Min.Y == 0 {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	xdraw.Copy(dst, image.Point{}, src, b, xdraw.Src, nil)
	return dst
}

func LoadImageRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return ToRGBA(img), nil
}

func ResizeRGBA(src *image.RGBA, w, h int) *image.RGBA {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if src.Bounds().Dx() == w && src.Bounds().Dy() == h && src.Rect.Min.X == 0 && src.Rect.Min.Y == 0 {
		return CloneRGBA(src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func CropRGBA(src *image.RGBA, rect image.Rectangle) *image.RGBA {
	r := rect.Intersect(src.Bounds())
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	xdraw.Copy(dst, image.Point{}, src, r, xdraw.Src, nil)
	return dst
}

func ParseHexColor(raw string, def color.RGBA) color.RGBA {
	s := raw
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) < 6 {
		return def
	}
	r, ok1 := parseHexByte(s[0], s[1])
	g, ok2 := parseHexByte(s[2], s[3])
	b, ok3 := parseHexByte(s[4], s[5])
	if !ok1 || !ok2 || !ok3 {
		return def
	}
	return color.RGBA{R: r, G: g, B: b, A: 255}
}

func parseHexByte(hi, lo byte) (uint8, bool) {
	a, ok1 := hexVal(hi)
	b, ok2 := hexVal(lo)
	return (a << 4) | b, ok1 && ok2
}

func hexVal(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}
