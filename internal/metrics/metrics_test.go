package metrics

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCpuPercentAndMemoryMetrics(t *testing.T) {
	tmp := t.TempDir()
	statPath := filepath.Join(tmp, "stat")
	_ = os.WriteFile(statPath, []byte("cpu  100 0 100 800 0 0 0 0 999 0\n"), 0o644)
	t1 := ReadCpuTimes(statPath)
	_ = os.WriteFile(statPath, []byte("cpu  150 0 150 900 0 0 0 0 999 0\n"), 0o644)
	t2 := ReadCpuTimes(statPath)
	pct := CpuPercent(t1, t2)
	if pct == nil || math.Abs(*pct-50.0) > 0.01 {
		t.Fatalf("expected 50%% cpu, got %v", pct)
	}

	memPath := filepath.Join(tmp, "meminfo")
	_ = os.WriteFile(memPath, []byte("MemTotal:       32768000 kB\nMemAvailable:   16384000 kB\n"), 0o644)
	mp, used, total := MemoryMetrics(memPath)
	if mp == nil || math.Abs(*mp-50.0) > 0.01 || used == nil || total == nil || *total < 30.0 {
		t.Fatalf("unexpected mem metrics: pct=%v used=%v total=%v", mp, used, total)
	}
}

func TestHwmonTctlCoretempAndRAPL(t *testing.T) {
	tmp := t.TempDir()
	hw0 := filepath.Join(tmp, "hwmon0")
	_ = os.MkdirAll(hw0, 0o755)
	_ = os.WriteFile(filepath.Join(hw0, "name"), []byte("coretemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "temp1_label"), []byte("Package id 0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "temp1_input"), []byte("47500\n"), 0o644)

	temp := TctlCelsius(tmp)
	if temp == nil || math.Abs(*temp-47.5) > 0.01 {
		t.Fatalf("expected 47.5C coretemp, got %v", temp)
	}

	// AMD k10temp takes precedence over Intel coretemp
	hw1 := filepath.Join(tmp, "hwmon1")
	_ = os.MkdirAll(hw1, 0o755)
	_ = os.WriteFile(filepath.Join(hw1, "name"), []byte("k10temp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw1, "temp1_label"), []byte("Tctl\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw1, "temp1_input"), []byte("52250\n"), 0o644)
	temp2 := TctlCelsius(tmp)
	if temp2 == nil || math.Abs(*temp2-52.25) > 0.01 {
		t.Fatalf("expected 52.25C k10temp, got %v", temp2)
	}

	// RAPL power wraparound
	raplRoot := filepath.Join(tmp, "powercap")
	zone := filepath.Join(raplRoot, "intel-rapl:0")
	_ = os.MkdirAll(zone, 0o755)
	_ = os.WriteFile(filepath.Join(zone, "name"), []byte("package-0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(zone, "max_energy_range_uj"), []byte("100000000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(zone, "energy_uj"), []byte("90000000\n"), 0o644)
	pwr := NewCpuPackagePower(raplRoot)
	now := time.Now()
	if pwr.Sample(now) != nil {
		t.Fatalf("first RAPL sample should be nil")
	}
	_ = os.WriteFile(filepath.Join(zone, "energy_uj"), []byte("35000000\n"), 0o644)
	w := pwr.Sample(now.Add(time.Second))
	if w == nil || math.Abs(*w-45.0) > 0.1 {
		t.Fatalf("expected 45W across wrap, got %v", w)
	}
}
