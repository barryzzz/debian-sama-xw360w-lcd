package transport

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"sama-xw360w-lcd/internal/discovery"
)

const (
	DisplayWidth      = 480
	DisplayHeight     = 480
	WakeAttempts      = 10
	DefaultBrightness = 85
)

type Orientation int

const (
	OrientationPortrait         Orientation = 0
	OrientationReversePortrait  Orientation = 1
	OrientationLandscape        Orientation = 2
	OrientationReverseLandscape Orientation = 3
)

func ParseOrientation(name string) (Orientation, error) {
	switch name {
	case "", "portrait":
		return OrientationPortrait, nil
	case "landscape":
		return OrientationLandscape, nil
	case "reverse-portrait":
		return OrientationReversePortrait, nil
	case "reverse-landscape":
		return OrientationReverseLandscape, nil
	default:
		return OrientationPortrait, fmt.Errorf("未知方向：%s", name)
	}
}

var (
	ErrProtocolMismatch = errors.New("protocol mismatch")
	ErrNoHelloResponse  = fmt.Errorf("%w: empty HELLO response", ErrProtocolMismatch)
	ErrPermission       = errors.New("serial permission denied")

	helloRe = regexp.MustCompile(`^chs_[\w]+\.dev\d+_rom\d+\.(\d+)$`)

	cmdHello          = []byte{0x01, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0xc5, 0xd3}
	cmdOptions        = []byte{0x7d, 0xef, 0x69, 0x00, 0x00, 0x00, 0x05, 0x00, 0x00, 0x00, 0x2d}
	cmdSetBrightness  = []byte{0x7b, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00}
	cmdStopVideo      = []byte{0x79, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	cmdStopMedia      = []byte{0x96, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	cmdQueryStatus    = []byte{0xcf, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	cmdStartBitmap    = []byte{0x2c}
	cmdPreUpdate      = []byte{0x86, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	cmdUpdateBitmap   = []byte{0xcc, 0xef, 0x69, 0x00}
	cmdDisplay2Inch   = []byte{0xc8, 0xef, 0x69, 0x00, 0x0e, 0x10}
)

func ClampBrightness(level int) int {
	if level < 0 {
		return 0
	}
	if level > 100 {
		return 100
	}
	return level
}

func Pad250(data []byte, padByte byte) []byte {
	rem := len(data) % 250
	if rem == 0 && len(data) > 0 {
		return data
	}
	padLen := 250 - rem
	if len(data) == 0 {
		padLen = 250
	}
	out := make([]byte, len(data)+padLen)
	copy(out, data)
	if padByte != 0 {
		for i := len(data); i < len(out); i++ {
			out[i] = padByte
		}
	}
	return out
}

func chunkJoinZero249(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}
	chunks := (len(raw) + 248) / 249
	out := make([]byte, 0, len(raw)+chunks-1)
	for i := 0; i < len(raw); i += 249 {
		if i > 0 {
			out = append(out, 0x00)
		}
		end := i + 249
		if end > len(raw) {
			end = len(raw)
		}
		out = append(out, raw[i:end]...)
	}
	return out
}

// WakeIfSleeping pokes the verified CT21INCH companion MCU if display SoC is asleep.
func WakeIfSleeping(attempts int) (bool, error) {
	if _, err := discovery.Inspect(); err == nil {
		return true, nil
	} else if !errors.Is(err, discovery.ErrDeviceUnavailable) {
		return false, err
	}

	wake := discovery.InspectWake()
	if wake == nil {
		return false, nil
	}
	if !wake.Readable || !wake.Writable {
		return false, fmt.Errorf("%w: 屏幕处于休眠态，但无唤醒串口权限：%s -> %s", ErrPermission, wake.Link, wake.Target)
	}
	log.Printf("检测到水冷屏休眠唤醒口 %s，尝试唤醒屏幕…", wake.Target)
	if attempts < 1 {
		attempts = 1
	}
	for i := 0; i < attempts; i++ {
		if p, err := OpenLinuxSerial(wake.Link); err == nil {
			_ = p.Close()
		}
		time.Sleep(time.Second)
		if _, err := discovery.Inspect(); err == nil {
			time.Sleep(time.Second)
			return true, nil
		}
	}
	return false, nil
}

func targetRdev(path string) (uint64, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Rdev), nil
}

// SafeOpen validates the USB display interface, opens serial, and verifies rdev did not drift.
func SafeOpen() (*LinuxSerial, error) {
	dev, err := discovery.Inspect()
	if err != nil {
		if errors.Is(err, discovery.ErrDeviceUnavailable) {
			woke, werr := WakeIfSleeping(WakeAttempts)
			if werr != nil {
				return nil, werr
			}
			if !woke {
				return nil, err
			}
			dev, err = discovery.Inspect()
		}
		if err != nil {
			return nil, err
		}
	}
	if !dev.Readable || !dev.Writable {
		return nil, fmt.Errorf("%w: 无目标串口读写权限：%s -> %s", ErrPermission, discovery.DeviceLink, dev.Target)
	}

	port, err := OpenLinuxSerial(discovery.DeviceLink)
	if err != nil {
		return nil, err
	}
	reopened, err := discovery.Inspect()
	if err != nil {
		_ = port.Close()
		return nil, err
	}
	fdRdev, err1 := port.Rdev()
	wantRdev, err2 := targetRdev(dev.Target)
	if err1 != nil || err2 != nil || reopened.Target != dev.Target || fdRdev != wantRdev {
		_ = port.Close()
		return nil, fmt.Errorf("%w: 打开期间目标串口发生变化", discovery.ErrDeviceMismatch)
	}
	return port, nil
}

// ProbeSerial sends rev C HELLO once and strictly validates the response format and ROM range.
func ProbeSerial(port SerialPort, verifyDevice bool) (string, int, error) {
	_ = port.FlushInput()
	hello := Pad250(cmdHello, 0x00)
	n, err := port.Write(hello)
	if err != nil {
		return "", 0, err
	}
	if n != len(hello) {
		return "", 0, fmt.Errorf("%w: HELLO 只写入 %d/%d 字节", ErrProtocolMismatch, n, len(hello))
	}
	raw, err := port.ReadExactTimeout(23, time.Second)
	if err != nil {
		return "", 0, err
	}
	if verifyDevice {
		if _, derr := discovery.Inspect(); derr != nil {
			return "", 0, derr
		}
	}
	// Sanitize non-ASCII/control chars similarly to Python decode(ascii, errors='replace').strip()
	var cleaned strings.Builder
	for _, b := range raw {
		if b == 0 || b == '\r' || b == '\n' {
			continue
		}
		if b >= 0x20 && b <= 0x7e {
			cleaned.WriteByte(b)
		} else {
			cleaned.WriteByte('?')
		}
	}
	resp := strings.TrimSpace(cleaned.String())
	if resp == "" {
		return "", 0, fmt.Errorf("%w: 已确认的屏幕未应答 HELLO", ErrNoHelloResponse)
	}
	m := helloRe.FindStringSubmatch(resp)
	if m == nil {
		return "", 0, fmt.Errorf("%w: HELLO 应答不符合 rev C 格式：%q", ErrProtocolMismatch, resp)
	}
	rom, err := strconv.Atoi(m[1])
	if err != nil || rom < 80 || rom > 100 {
		return "", 0, fmt.Errorf("%w: ROM 版本异常：%d", ErrProtocolMismatch, rom)
	}
	return resp, rom, nil
}

func Probe() (string, int, error) {
	port, err := SafeOpen()
	if err != nil {
		return "", 0, err
	}
	defer port.Close()
	return ProbeSerial(port, true)
}

type ScreenSession struct {
	mu          sync.Mutex
	port        SerialPort
	verifyDev   bool
	Orientation Orientation
	Brightness  int
	Response    string
	ROMVersion  int
	updateCount uint32
	cmdBuf      []byte
	rawBuf      []byte
	txBuf       []byte
}

// OpenScreen opens a guarded Turing rev C display session, verifies HELLO, and wakes the backlight.
func OpenScreen(orientation Orientation, brightness int) (*ScreenSession, error) {
	port, err := SafeOpen()
	if err != nil {
		return nil, err
	}
	return NewScreenSession(port, orientation, brightness, true)
}

func NewScreenSession(port SerialPort, orientation Orientation, brightness int, verifyDevice bool) (*ScreenSession, error) {
	resp, rom, err := ProbeSerial(port, verifyDevice)
	if err != nil {
		_ = port.Close()
		return nil, err
	}
	s := &ScreenSession{
		port:        port,
		verifyDev:   verifyDevice,
		Orientation: orientation,
		Brightness:  ClampBrightness(brightness),
		Response:    resp,
		ROMVersion:  rom,
	}
	if err := s.WakeDisplay(); err != nil {
		_ = port.Close()
		return nil, err
	}
	return s, nil
}

func (s *ScreenSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.port == nil {
		return nil
	}
	err := s.port.Close()
	s.port = nil
	return err
}

func (s *ScreenSession) sendCommand(cmd []byte, payload []byte, padByte byte, readSize int) error {
	total := len(cmd) + len(payload)
	paddedLen := total
	if total == 0 {
		paddedLen = 250
	} else if rem := total % 250; rem != 0 {
		paddedLen = total + (250 - rem)
	}
	if cap(s.cmdBuf) < paddedLen {
		s.cmdBuf = make([]byte, paddedLen)
	}
	buf := s.cmdBuf[:paddedLen]
	n := copy(buf, cmd)
	n += copy(buf[n:], payload)
	for i := n; i < paddedLen; i++ {
		buf[i] = padByte
	}
	if _, err := s.port.Write(buf); err != nil {
		return err
	}
	if readSize > 0 {
		_, err := s.port.ReadUpToTimeout(readSize, 250*time.Millisecond)
		if err != nil {
			return err
		}
	}
	return nil
}

// sendPreEncoded writes an already 250-byte padded buffer directly without copying.
func (s *ScreenSession) sendPreEncoded(padded []byte, readSize int) error {
	if _, err := s.port.Write(padded); err != nil {
		return err
	}
	if readSize > 0 {
		_, err := s.port.ReadUpToTimeout(readSize, 250*time.Millisecond)
		if err != nil {
			return err
		}
	}
	return nil
}

// WakeDisplay executes ScreenOn -> SetBrightness -> SetOrientation in strict hardware-safe order.
func (s *ScreenSession) WakeDisplay() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wakeDisplayLocked()
}

func (s *ScreenSession) wakeDisplayLocked() error {
	// 1. ScreenOn(): STOP_VIDEO + STOP_MEDIA(read 1024)
	if err := s.sendCommand(cmdStopVideo, nil, 0x00, 0); err != nil {
		return err
	}
	if err := s.sendCommand(cmdStopMedia, nil, 0x00, 1024); err != nil {
		return err
	}
	// 2. SetBrightness(level)
	level := ClampBrightness(s.Brightness)
	s.Brightness = level
	converted := byte(int((float64(level) / 100.0) * 255.0))
	if err := s.sendCommand(cmdSetBrightness, []byte{converted}, 0x00, 0); err != nil {
		return err
	}
	// 3. SetOrientation(): OPTIONS + STARTMODE_DEFAULT, NULL, NO_FLIP, SleepInterval.OFF
	if err := s.sendCommand(cmdOptions, []byte{0x00, 0x00, 0x00, 0x00}, 0x00, 0); err != nil {
		return err
	}
	return nil
}

func (s *ScreenSession) verifyOpenDevice() error {
	if !s.verifyDev {
		return nil
	}
	dev, err := discovery.Inspect()
	if err != nil {
		return err
	}
	fdRdev, err := s.port.Rdev()
	if err != nil {
		return err
	}
	wantRdev, err := targetRdev(dev.Target)
	if err != nil {
		return err
	}
	if fdRdev != wantRdev {
		return fmt.Errorf("%w: 打开的串口与当前稳定链接不一致", discovery.ErrDeviceMismatch)
	}
	return nil
}

// RotateRGBA rotates img counter-clockwise by deg (0, 90, 180, 270), matching Pillow Image.rotate(deg, expand=True).
func RotateRGBA(src *image.RGBA, deg int) *image.RGBA {
	w := src.Bounds().Dx()
	h := src.Bounds().Dy()
	ox := src.Bounds().Min.X
	oy := src.Bounds().Min.Y

	switch deg {
	case 0:
		if ox == 0 && oy == 0 {
			return src
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			so := src.PixOffset(ox, oy+y)
			do := dst.PixOffset(0, y)
			copy(dst.Pix[do:do+w*4], src.Pix[so:so+w*4])
		}
		return dst
	case 90: // 90 deg CCW -> output is H x W
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for ny := 0; ny < w; ny++ {
			sx := ox + (w - 1 - ny)
			for nx := 0; nx < h; nx++ {
				sy := oy + nx
				so := src.PixOffset(sx, sy)
				do := dst.PixOffset(nx, ny)
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	case 270: // 270 deg CCW (90 deg CW) -> output is H x W
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for ny := 0; ny < w; ny++ {
			sx := ox + ny
			for nx := 0; nx < h; nx++ {
				sy := oy + (h - 1 - nx)
				so := src.PixOffset(sx, sy)
				do := dst.PixOffset(nx, ny)
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	case 180:
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for ny := 0; ny < h; ny++ {
			sy := oy + (h - 1 - ny)
			for nx := 0; nx < w; nx++ {
				sx := ox + (w - 1 - nx)
				so := src.PixOffset(sx, sy)
				do := dst.PixOffset(nx, ny)
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		return dst
	default:
		return src
	}
}

// EncodeFullFrameInto writes rotated BGRA + 249-byte 0x00 chunking + 250-byte padding directly into dst (zero allocs).
func EncodeFullFrameInto(dst []byte, img *image.RGBA, orient Orientation, pad250 bool) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	ox, oy := img.Bounds().Min.X, img.Bounds().Min.Y
	outW, outH := w, h
	if orient == OrientationPortrait || orient == OrientationReversePortrait {
		outW, outH = h, w
	}
	bgraLen := outW * outH * 4
	chunks := (bgraLen + 248) / 249
	framedLen := bgraLen + chunks - 1
	finalLen := framedLen
	if pad250 {
		if rem := framedLen % 250; rem != 0 {
			finalLen = framedLen + (250 - rem)
		}
	}
	if cap(dst) < finalLen {
		dst = make([]byte, finalLen)
	}
	out := dst[:finalLen]

	di := 0
	inChunk := 0
	writeByte := func(b byte) {
		if inChunk == 249 {
			out[di] = 0x00
			di++
			inChunk = 0
		}
		out[di] = b
		di++
		inChunk++
	}

	for ny := 0; ny < outH; ny++ {
		for nx := 0; nx < outW; nx++ {
			var sx, sy int
			switch orient {
			case OrientationPortrait: // 90 deg CCW
				sx = ox + (w - 1 - ny)
				sy = oy + nx
			case OrientationReversePortrait: // 270 deg CCW
				sx = ox + ny
				sy = oy + (h - 1 - nx)
			case OrientationReverseLandscape: // 180 deg
				sx = ox + (w - 1 - nx)
				sy = oy + (h - 1 - ny)
			default: // landscape (0 deg)
				sx = ox + nx
				sy = oy + ny
			}
			so := img.PixOffset(sx, sy)
			writeByte(img.Pix[so+2]) // B
			writeByte(img.Pix[so+1]) // G
			writeByte(img.Pix[so])   // R
			writeByte(img.Pix[so+3]) // A
		}
	}
	for i := di; i < finalLen; i++ {
		out[i] = 0x00
	}
	return out
}

func EncodeFullFrame(img *image.RGBA, orient Orientation) []byte {
	return EncodeFullFrameInto(nil, img, orient, false)
}

func EncodeUpdateRegionInto(rawDst, txDst []byte, img *image.RGBA, x, y int, count uint32, orient Orientation, pad250 bool) (imgPayload, headerPayload, newRaw, newTx []byte) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	ox, oy := img.Bounds().Min.X, img.Bounds().Min.Y
	rw, rh := w, h
	if orient == OrientationPortrait || orient == OrientationReversePortrait {
		rw, rh = h, w
	}

	x0, y0 := x, y
	switch orient {
	case OrientationPortrait:
		x0 = DisplayWidth - x - rh
	case OrientationReversePortrait:
		y0 = DisplayHeight - y - rw
	case OrientationReverseLandscape:
		y0 = DisplayWidth - x - rw
		x0 = DisplayHeight - y - rh
	case OrientationLandscape:
		x0 = y
		y0 = x
	}

	rawLen := rh * (5 + rw*3)
	if cap(rawDst) < rawLen {
		rawDst = make([]byte, rawLen)
	}
	raw := rawDst[:rawLen]

	ri := 0
	for row := 0; row < rh; row++ {
		addr := uint32((x0+row)*DisplayHeight + y0)
		raw[ri] = byte(addr >> 16)
		raw[ri+1] = byte(addr >> 8)
		raw[ri+2] = byte(addr)
		binary.BigEndian.PutUint16(raw[ri+3:ri+5], uint16(rw))
		ri += 5
		for col := 0; col < rw; col++ {
			var sx, sy int
			switch orient {
			case OrientationPortrait:
				sx = ox + (w - 1 - row)
				sy = oy + col
			case OrientationReversePortrait:
				sx = ox + row
				sy = oy + (h - 1 - col)
			case OrientationReverseLandscape:
				sx = ox + (w - 1 - col)
				sy = oy + (h - 1 - row)
			default:
				sx = ox + col
				sy = oy + row
			}
			so := img.PixOffset(sx, sy)
			raw[ri] = img.Pix[so+2]   // B
			raw[ri+1] = img.Pix[so+1] // G
			raw[ri+2] = img.Pix[so]   // R
			ri += 3
		}
	}

	imgSize := uint32(rawLen + 2)
	header := make([]byte, 14)
	copy(header, cmdUpdateBitmap)
	header[4] = byte(imgSize >> 16)
	header[5] = byte(imgSize >> 8)
	header[6] = byte(imgSize)
	binary.BigEndian.PutUint32(header[10:14], count)

	var framedLen int
	if rawLen > 250 {
		chunks := (rawLen + 248) / 249
		framedLen = rawLen + (chunks - 1) + 2
	} else {
		framedLen = rawLen + 2
	}
	finalLen := framedLen
	if pad250 {
		if rem := framedLen % 250; rem != 0 {
			finalLen = framedLen + (250 - rem)
		}
	}
	if cap(txDst) < finalLen {
		txDst = make([]byte, finalLen)
	}
	tx := txDst[:finalLen]
	ti := 0
	if rawLen > 250 {
		for i := 0; i < rawLen; i += 249 {
			if i > 0 {
				tx[ti] = 0x00
				ti++
			}
			end := i + 249
			if end > rawLen {
				end = rawLen
			}
			ti += copy(tx[ti:], raw[i:end])
		}
	} else {
		ti += copy(tx[ti:], raw)
	}
	tx[ti] = 0xef
	tx[ti+1] = 0x69
	ti += 2
	for i := ti; i < finalLen; i++ {
		tx[i] = 0x00
	}
	return tx, header, rawDst, txDst
}

func EncodeUpdateRegion(img *image.RGBA, x, y int, count uint32, orient Orientation) (imgPayload []byte, headerPayload []byte) {
	p, h, _, _ := EncodeUpdateRegionInto(nil, nil, img, x, y, count, orient, false)
	return p, h
}

// Show sends a full 480x480 frame to the display with zero steady-state heap allocations.
func (s *ScreenSession) Show(img *image.RGBA) error {
	if img == nil || img.Bounds().Dx() != DisplayWidth || img.Bounds().Dy() != DisplayHeight {
		return errors.New("当前候选协议仅允许 480×480 图像")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.verifyOpenDevice(); err != nil {
		return err
	}
	if err := s.sendCommand(cmdPreUpdate, nil, 0x00, 0); err != nil {
		return err
	}
	if err := s.sendCommand(cmdStartBitmap, nil, 0x2c, 0); err != nil {
		return err
	}
	var sizeBE [2]byte
	binary.BigEndian.PutUint16(sizeBE[:], uint16(DisplayWidth*DisplayWidth/64))
	if err := s.sendCommand(cmdDisplay2Inch, sizeBE[:], 0x00, 0); err != nil {
		return err
	}
	s.txBuf = EncodeFullFrameInto(s.txBuf, img, s.Orientation, true)
	if err := s.sendPreEncoded(s.txBuf, 1024); err != nil {
		return err
	}
	if err := s.sendCommand(cmdQueryStatus, nil, 0x00, 1024); err != nil {
		return err
	}
	s.updateCount = 0
	return nil
}

// ShowRegion performs a fast partial-region update (~55 ms over USB) using reusable buffers.
func (s *ScreenSession) ShowRegion(img *image.RGBA, x, y int) error {
	if img == nil {
		return errors.New("局部更新图像为空")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if x < 0 || y < 0 || w <= 0 || h <= 0 {
		return errors.New("局部更新区域坐标或尺寸非法")
	}
	if x+w > DisplayWidth || y+h > DisplayHeight {
		return errors.New("局部更新区域超出 480×480 范围")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.verifyOpenDevice(); err != nil {
		return err
	}
	var header []byte
	var payload []byte
	payload, header, s.rawBuf, s.txBuf = EncodeUpdateRegionInto(s.rawBuf, s.txBuf, img, x, y, s.updateCount, s.Orientation, true)
	if err := s.sendCommand(nil, header, 0x00, 0); err != nil {
		return err
	}
	if err := s.sendPreEncoded(payload, 0); err != nil {
		return err
	}
	if err := s.sendCommand(cmdQueryStatus, nil, 0x00, 1024); err != nil {
		return err
	}
	s.updateCount++
	return nil
}

// Ensure os import is used by tests/helpers if needed; keep clean.
var _ = os.ErrPermission
