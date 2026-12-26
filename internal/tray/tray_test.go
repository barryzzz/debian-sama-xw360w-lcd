package tray

import "testing"

func TestBuildIconPixmaps(t *testing.T) {
	for _, status := range []string{"active", "stopped", "failed"} {
		pix := BuildIconPixmaps(status)
		if len(pix) != 2 {
			t.Fatalf("expected 2 icon sizes, got %d", len(pix))
		}
		if pix[0].Width != 32 || len(pix[0].Data) != 32*32*4 {
			t.Fatalf("bad 32x32 icon for %s", status)
		}
		if pix[1].Width != 64 || len(pix[1].Data) != 64*64*4 {
			t.Fatalf("bad 64x64 icon for %s", status)
		}
	}
}

func TestMenuLayoutStructure(t *testing.T) {
	s := New("/tmp", "127.0.0.1", 18360)
	rev, lay := s.buildMenuLayout()
	if rev != 1 || lay.ID != 0 || len(lay.Children) < 10 {
		t.Fatalf("unexpected menu layout: rev=%d children=%d", rev, len(lay.Children))
	}
}
