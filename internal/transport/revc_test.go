package transport

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"testing"
	"time"
)

type fakePort struct {
	writes    [][]byte
	readQueue [][]byte
	closed    bool
}

func (f *fakePort) Write(p []byte) (int, error) {
	cp := append([]byte(nil), p...)
	f.writes = append(f.writes, cp)
	return len(p), nil
}

func (f *fakePort) Read(p []byte) (int, error) {
	if len(f.readQueue) == 0 {
		return 0, nil
	}
	head := f.readQueue[0]
	f.readQueue = f.readQueue[1:]
	n := copy(p, head)
	return n, nil
}

func (f *fakePort) Close() error {
	f.closed = true
	return nil
}

func (f *fakePort) FlushInput() error { return nil }

func (f *fakePort) ReadExactTimeout(n int, _ time.Duration) ([]byte, error) {
	if len(f.readQueue) == 0 {
		return nil, nil
	}
	head := f.readQueue[0]
	f.readQueue = f.readQueue[1:]
	if len(head) > n {
		return head[:n], nil
	}
	return head, nil
}

func (f *fakePort) ReadUpToTimeout(n int, _ time.Duration) ([]byte, error) {
	return f.ReadExactTimeout(n, 0)
}

func (f *fakePort) Rdev() (uint64, error) { return 42, nil }

func TestProbeSerialDistinguishesEmptyAndInvalid(t *testing.T) {
	p := &fakePort{}
	if _, _, err := ProbeSerial(p, false); !errors.Is(err, ErrNoHelloResponse) {
		t.Fatalf("expected ErrNoHelloResponse, got %v", err)
	}

	p2 := &fakePort{readQueue: [][]byte{[]byte("unexpected_reply")}}
	_, _, err := ProbeSerial(p2, false)
	if !errors.Is(err, ErrProtocolMismatch) || errors.Is(err, ErrNoHelloResponse) {
		t.Fatalf("expected non-empty ErrProtocolMismatch, got %v", err)
	}

	p3 := &fakePort{readQueue: [][]byte{[]byte("chs_5inch.dev1_rom1.88\x00")}}
	resp, rom, err := ProbeSerial(p3, false)
	if err != nil {
		t.Fatalf("valid HELLO failed: %v", err)
	}
	if resp != "chs_5inch.dev1_rom1.88" || rom != 88 {
		t.Fatalf("unexpected resp=%q rom=%d", resp, rom)
	}
}

func TestScreenSessionInitOrderAndBrightnessClamp(t *testing.T) {
	p := &fakePort{readQueue: [][]byte{
		[]byte("chs_5inch.dev1_rom1.88"),
		[]byte("ok"),
	}}
	sess, err := NewScreenSession(p, OrientationPortrait, 150, false)
	if err != nil {
		t.Fatalf("NewScreenSession failed: %v", err)
	}
	defer sess.Close()
	if sess.Brightness != 100 {
		t.Fatalf("expected brightness clamped to 100, got %d", sess.Brightness)
	}
	// Writes: 0=HELLO, 1=STOP_VIDEO, 2=STOP_MEDIA, 3=SET_BRIGHTNESS, 4=OPTIONS
	if len(p.writes) != 5 {
		t.Fatalf("expected 5 init writes, got %d", len(p.writes))
	}
	if !bytes.HasPrefix(p.writes[1], cmdStopVideo) {
		t.Fatalf("write[1] should be STOP_VIDEO")
	}
	if !bytes.HasPrefix(p.writes[2], cmdStopMedia) {
		t.Fatalf("write[2] should be STOP_MEDIA")
	}
	if !bytes.HasPrefix(p.writes[3], cmdSetBrightness) || p.writes[3][len(cmdSetBrightness)] != 255 {
		t.Fatalf("write[3] should be SET_BRIGHTNESS=255")
	}
	if !bytes.HasPrefix(p.writes[4], cmdOptions) {
		t.Fatalf("write[4] should be OPTIONS")
	}
}

func TestRotateRGBAMatchesPillowCCW(t *testing.T) {
	// 2x3 image: top-right (1,0)=Red, bottom-left (0,2)=Blue
	src := image.NewRGBA(image.Rect(0, 0, 2, 3))
	src.SetRGBA(1, 0, color.RGBA{R: 255, A: 255})
	src.SetRGBA(0, 2, color.RGBA{B: 255, A: 255})

	// 90 deg CCW -> 3x2: (1,0) moves to (0,0); (0,2) moves to (2,1)
	r90 := RotateRGBA(src, 90)
	if r90.Bounds().Dx() != 3 || r90.Bounds().Dy() != 2 {
		t.Fatalf("unexpected r90 size: %v", r90.Bounds())
	}
	if r90.RGBAAt(0, 0).R != 255 {
		t.Fatalf("expected red at (0,0), got %v", r90.RGBAAt(0, 0))
	}
	if r90.RGBAAt(2, 1).B != 255 {
		t.Fatalf("expected blue at (2,1), got %v", r90.RGBAAt(2, 1))
	}

	// 270 deg CCW (90 CW) -> 3x2: (0,2) moves to (0,0); (1,0) moves to (2,1)
	r270 := RotateRGBA(src, 270)
	if r270.RGBAAt(0, 0).B != 255 || r270.RGBAAt(2, 1).R != 255 {
		t.Fatalf("r270 mismatch: (0,0)=%v (2,1)=%v", r270.RGBAAt(0, 0), r270.RGBAAt(2, 1))
	}
}

func TestEncodeUpdateRegionEndsWithTrailer(t *testing.T) {
	patch := image.NewRGBA(image.Rect(0, 0, 10, 8))
	imgPayload, header := EncodeUpdateRegion(patch, 100, 200, 3, OrientationPortrait)
	if !bytes.HasPrefix(header, cmdUpdateBitmap) || len(header) != 14 {
		t.Fatalf("bad UPDATE_BITMAP header: len=%d", len(header))
	}
	if !bytes.HasSuffix(imgPayload, []byte{0xef, 0x69}) {
		t.Fatalf("missing 0xef 0x69 trailer")
	}
}
