package render

import (
	"image"
	"image/color"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var fontCandidates = map[string][]string{
	// Prefer compact ~300KB TrueType fonts over 2.6MB NerdFont icon bundles to keep daemon RSS minimal.
	"mono_bold": {
		"/usr/share/fonts/liberation/LiberationMono-Bold.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf",
		"/usr/share/fonts/TTF/DejaVuSansMono-Bold.ttf",
		"/usr/share/fonts/Adwaita/AdwaitaMono-Bold.ttf",
		"/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Bold.ttf",
		"/usr/share/fonts/noto/NotoSans-Bold.ttf",
		"/usr/share/fonts/liberation/LiberationSans-Bold.ttf",
	},
	"mono": {
		"/usr/share/fonts/liberation/LiberationMono-Regular.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
		"/usr/share/fonts/TTF/DejaVuSansMono.ttf",
		"/usr/share/fonts/Adwaita/AdwaitaMono-Regular.ttf",
		"/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Regular.ttf",
		"/usr/share/fonts/noto/NotoSans-Regular.ttf",
		"/usr/share/fonts/liberation/LiberationSans-Regular.ttf",
	},
	"sans_bold": {
		"/usr/share/fonts/liberation/LiberationSans-Bold.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
		"/usr/share/fonts/TTF/DejaVuSans-Bold.ttf",
		"/usr/share/fonts/noto/NotoSans-Bold.ttf",
		"/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Bold.ttf",
	},
	"sans": {
		"/usr/share/fonts/liberation/LiberationSans-Regular.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		"/usr/share/fonts/TTF/DejaVuSans.ttf",
		"/usr/share/fonts/noto/NotoSans-Regular.ttf",
		"/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Regular.ttf",
	},
}

type faceKey struct {
	style string
	size  int
}

var (
	fontMu     sync.Mutex
	parsedFont = map[string]*opentype.Font{}
	faceCache  = map[faceKey]font.Face{}
)

func loadParsedFont(style string) *opentype.Font {
	if f, ok := parsedFont[style]; ok {
		return f
	}
	list, ok := fontCandidates[style]
	if !ok {
		list = fontCandidates["sans_bold"]
	}
	for _, p := range list {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		f, err := opentype.Parse(data)
		if err == nil {
			parsedFont[style] = f
			return f
		}
	}
	parsedFont[style] = nil
	return nil
}

// LoadFace returns a cached TrueType font.Face rendered at pixel-equivalent size (72 DPI).
func LoadFace(size int, style string) font.Face {
	if size < 6 {
		size = 6
	}
	fontMu.Lock()
	defer fontMu.Unlock()
	k := faceKey{style: style, size: size}
	if face, ok := faceCache[k]; ok {
		return face
	}
	ot := loadParsedFont(style)
	if ot == nil {
		return basicfont.Face7x13
	}
	face, err := opentype.NewFace(ot, &opentype.FaceOptions{
		Size:    float64(size),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return basicfont.Face7x13
	}
	faceCache[k] = face
	return face
}

type TextMetrics struct {
	MinX, MaxX int
	MinY, MaxY int
	Width      int
	Height     int
	Advance    int
}

func MeasureText(text string, face font.Face) TextMetrics {
	bounds, adv := font.BoundString(face, text)
	minX := bounds.Min.X.Floor()
	maxX := bounds.Max.X.Ceil()
	minY := bounds.Min.Y.Floor()
	maxY := bounds.Max.Y.Ceil()
	return TextMetrics{
		MinX:    minX,
		MaxX:    maxX,
		MinY:    minY,
		MaxY:    maxY,
		Width:   maxX - minX,
		Height:  maxY - minY,
		Advance: adv.Round(),
	}
}

// DrawText draws text at (x, y) using Pillow-compatible anchors: "mm", "lm", "rm", "ls", "la", "ma", "ra".
func DrawText(dst *image.RGBA, x, y float64, text string, face font.Face, col color.RGBA, anchor string) TextMetrics {
	if text == "" || col.A == 0 {
		return TextMetrics{}
	}
	tm := MeasureText(text, face)
	var dotX, dotY float64

	switch anchor {
	case "mm":
		dotX = x - float64(tm.MinX+tm.MaxX)/2.0
		dotY = y - float64(tm.MinY+tm.MaxY)/2.0
	case "lm":
		dotX = x - float64(tm.MinX)
		dotY = y - float64(tm.MinY+tm.MaxY)/2.0
	case "rm":
		dotX = x - float64(tm.MaxX)
		dotY = y - float64(tm.MinY+tm.MaxY)/2.0
	case "ls":
		dotX = x - float64(tm.MinX)
		dotY = y
	case "la":
		dotX = x - float64(tm.MinX)
		dotY = y - float64(tm.MinY)
	case "ma":
		dotX = x - float64(tm.MinX+tm.MaxX)/2.0
		dotY = y - float64(tm.MinY)
	case "ra":
		dotX = x - float64(tm.MaxX)
		dotY = y - float64(tm.MinY)
	default:
		dotX = x
		dotY = y
	}

	// Render glyph mask onto a small uniform-color source with straight-alpha compositing.
	src := image.NewUniform(color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A})
	d := &font.Drawer{
		Dst:  dst,
		Src:  src,
		Face: face,
		Dot:  fixed.P(int(dotX+0.5), int(dotY+0.5)),
	}
	d.DrawString(text)
	return tm
}

// DrawValueWithUnit renders a value and smaller unit aligned along a shared baseline.
func DrawValueWithUnit(
	dst *image.RGBA,
	cx, baselineY float64,
	valueText, unitText string,
	valueSize, unitSize int,
	valueColor, unitColor color.RGBA,
	gap int,
) {
	vf := LoadFace(valueSize, "mono_bold")
	uf := LoadFace(unitSize, "mono_bold")
	vm := MeasureText(valueText, vf)
	um := MeasureText(unitText, uf)
	totalW := vm.Width + gap + um.Width
	startX := cx - float64(totalW)/2.0
	DrawText(dst, startX, baselineY, valueText, vf, valueColor, "ls")
	DrawText(dst, startX+float64(vm.Width+gap), baselineY, unitText, uf, unitColor, "ls")
}
