package metrics

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultHWMON       = "/sys/class/hwmon"
	DefaultDRM         = "/sys/class/drm"
	DefaultProcStat    = "/proc/stat"
	DefaultProcMeminfo = "/proc/meminfo"
	DefaultProcCPUInfo = "/proc/cpuinfo"
	DefaultPowercap    = "/sys/class/powercap"
)

type CpuTimes struct {
	Total uint64
	Idle  uint64
}

type GpuMetrics struct {
	Name          *string
	TempC         *float64
	Utilization   *float64
	ClockMHz      *float64
	PowerW        *float64
	MemoryPercent *float64
}

// SystemMetrics matches the JSON field names of Python's SystemMetrics 1:1.
type SystemMetrics struct {
	CPUTemp       *float64 `json:"cpu_temp"`
	CPULoad       *float64 `json:"cpu_load"`
	GPUTemp       *float64 `json:"gpu_temp"`
	GPULoad       *float64 `json:"gpu_load"`
	GPUName       *string  `json:"gpu_name"`
	RAMPercent    *float64 `json:"ram_percent"`
	RAMUsedGB     *float64 `json:"ram_used_gb"`
	RAMTotalGB    *float64 `json:"ram_total_gb"`
	CPUPowerW     *float64 `json:"cpu_power_w"`
	GPUPowerW     *float64 `json:"gpu_power_w"`
	GPUClockMHz   *float64 `json:"gpu_clock_mhz"`
	GPUMemPercent *float64 `json:"gpu_mem_percent"`
	CPUClockMHz   *float64 `json:"cpu_clock_mhz"`
	PumpRPM       *int     `json:"pump_rpm"`
	DiskPercent   *float64 `json:"disk_percent"`
}

func fptr(v float64) *float64 { return &v }
func sptr(v string) *string   { return &v }
func iptr(v int) *int         { return &v }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type CpuPackagePower struct {
	Root     string
	zone     string
	maximum  int64
	hasPrev  bool
	prevTime time.Time
	prevVal  int64
}

func NewCpuPackagePower(root string) *CpuPackagePower {
	if root == "" {
		root = DefaultPowercap
	}
	return &CpuPackagePower{Root: root}
}

func (p *CpuPackagePower) Sample(now time.Time) *float64 {
	if p.zone == "" {
		zones, _ := filepath.Glob(filepath.Join(p.Root, "intel-rapl:*"))
		sort.Strings(zones)
		for _, z := range zones {
			if strings.Count(filepath.Base(z), ":") != 1 {
				continue
			}
			nameBytes, err := os.ReadFile(filepath.Join(z, "name"))
			if err != nil || !strings.HasPrefix(strings.TrimSpace(string(nameBytes)), "package-") {
				continue
			}
			maxBytes, err := os.ReadFile(filepath.Join(z, "max_energy_range_uj"))
			if err != nil {
				continue
			}
			maxVal, err := strconv.ParseInt(strings.TrimSpace(string(maxBytes)), 10, 64)
			if err != nil || maxVal <= 0 {
				continue
			}
			p.zone = z
			p.maximum = maxVal
			break
		}
	}
	if p.zone == "" || p.maximum <= 0 {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(p.zone, "energy_uj"))
	if err != nil {
		p.hasPrev = false
		return nil
	}
	energy, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		p.hasPrev = false
		return nil
	}
	if !p.hasPrev {
		p.hasPrev = true
		p.prevTime = now
		p.prevVal = energy
		return nil
	}
	elapsed := now.Sub(p.prevTime).Seconds()
	prevVal := p.prevVal
	p.prevTime = now
	p.prevVal = energy
	if elapsed <= 0 || elapsed > 60 {
		return nil
	}
	delta := (energy - prevVal) % p.maximum
	if delta < 0 {
		delta += p.maximum
	}
	watts := float64(delta) / elapsed / 1_000_000.0
	if watts > 1000 || math.IsNaN(watts) {
		return nil
	}
	return fptr(watts)
}

func tempByLabel(node string, labels ...string) *float64 {
	matches, _ := filepath.Glob(filepath.Join(node, "temp*_label"))
	labelMap := make(map[string]string, len(matches))
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		labelMap[strings.TrimSpace(string(b))] = m
	}
	for _, wanted := range labels {
		lp, ok := labelMap[wanted]
		if !ok {
			continue
		}
		inputPath := strings.Replace(lp, "_label", "_input", 1)
		raw, err := os.ReadFile(inputPath)
		if err != nil {
			continue
		}
		milli, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			continue
		}
		return fptr(milli / 1000.0)
	}
	return nil
}

func maxTempInput(node string) *float64 {
	matches, _ := filepath.Glob(filepath.Join(node, "temp*_input"))
	sort.Strings(matches)
	var best float64
	found := false
	for _, m := range matches {
		raw, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		milli, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			continue
		}
		val := milli / 1000.0
		if !found || val > best {
			best = val
			found = true
		}
	}
	if !found {
		return nil
	}
	return fptr(best)
}

func TctlCelsius(hwmonRoot string) *float64 {
	if hwmonRoot == "" {
		hwmonRoot = DefaultHWMON
	}
	nodes, _ := filepath.Glob(filepath.Join(hwmonRoot, "hwmon*"))
	sort.Strings(nodes)
	var coretemp *float64
	for _, node := range nodes {
		nameBytes, err := os.ReadFile(filepath.Join(node, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nameBytes))
		if name == "k10temp" || name == "zenpower" {
			if v := tempByLabel(node, "Tctl", "Tdie"); v != nil {
				return v
			}
		} else if name == "coretemp" && coretemp == nil {
			if v := tempByLabel(node, "Package id 0"); v != nil {
				coretemp = v
			} else {
				coretemp = maxTempInput(node)
			}
		}
	}
	return coretemp
}

func CpuOptRPM(hwmonRoot string) *int {
	if hwmonRoot == "" {
		hwmonRoot = DefaultHWMON
	}
	nodes, _ := filepath.Glob(filepath.Join(hwmonRoot, "hwmon*"))
	sort.Strings(nodes)
	for _, node := range nodes {
		nameBytes, err := os.ReadFile(filepath.Join(node, "name"))
		if err != nil || strings.TrimSpace(string(nameBytes)) != "asusec" {
			continue
		}
		labels, _ := filepath.Glob(filepath.Join(node, "fan*_label"))
		for _, lp := range labels {
			lb, err := os.ReadFile(lp)
			if err != nil || strings.TrimSpace(string(lb)) != "CPU_Opt" {
				continue
			}
			inPath := strings.Replace(lp, "_label", "_input", 1)
			rb, err := os.ReadFile(inPath)
			if err != nil {
				continue
			}
			rpm, err := strconv.Atoi(strings.TrimSpace(string(rb)))
			if err == nil && rpm >= 0 {
				return iptr(rpm)
			}
		}
	}
	return nil
}

func ReadCpuTimes(procStat string) *CpuTimes {
	if procStat == "" {
		procStat = DefaultProcStat
	}
	data, err := os.ReadFile(procStat)
	if err != nil {
		return nil
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return nil
	}
	var vals [8]uint64
	var total uint64
	for i := 0; i < 8; i++ {
		v, err := strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return nil
		}
		vals[i] = v
		total += v
	}
	return &CpuTimes{Total: total, Idle: vals[3] + vals[4]}
}

func CpuPercent(before, after *CpuTimes) *float64 {
	if before == nil || after == nil || after.Total <= before.Total {
		return nil
	}
	dTotal := after.Total - before.Total
	if after.Idle < before.Idle {
		return nil
	}
	dIdle := after.Idle - before.Idle
	if dIdle > dTotal {
		return nil
	}
	pct := 100.0 * float64(dTotal-dIdle) / float64(dTotal)
	return fptr(clamp(pct, 0, 100))
}

func parseOptFloat(raw string) *float64 {
	s := strings.TrimSpace(raw)
	upper := strings.ToUpper(s)
	if s == "" || upper == "N/A" || upper == "[N/A]" || upper == "[NOT SUPPORTED]" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) {
		return nil
	}
	return fptr(v)
}

var (
	nvidiaPathOnce sync.Once
	nvidiaPath     string
)

func lookupNvidiaSMI() string {
	nvidiaPathOnce.Do(func() {
		if p, err := exec.LookPath("nvidia-smi"); err == nil {
			nvidiaPath = p
		}
	})
	return nvidiaPath
}

func nvidiaGPU(binary string) *GpuMetrics {
	exe := binary
	if exe == "" {
		exe = lookupNvidiaSMI()
		if exe == "" {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		exe,
		"--query-gpu=name,temperature.gpu,utilization.gpu,clocks.gr,power.draw,memory.used,memory.total",
		"--format=csv,noheader,nounits",
	)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return nil
	}
	parts := strings.Split(lines[0], ",")
	if len(parts) < 7 {
		return nil
	}
	gm := &GpuMetrics{
		TempC:    parseOptFloat(parts[1]),
		ClockMHz: parseOptFloat(parts[3]),
		PowerW:   parseOptFloat(parts[4]),
	}
	if name := strings.TrimSpace(parts[0]); name != "" {
		gm.Name = sptr(name)
	}
	if u := parseOptFloat(parts[2]); u != nil {
		gm.Utilization = fptr(clamp(*u, 0, 100))
	}
	memUsed := parseOptFloat(parts[5])
	memTotal := parseOptFloat(parts[6])
	if memUsed != nil && memTotal != nil && *memTotal > 0 {
		gm.MemoryPercent = fptr(clamp(100.0*(*memUsed)/(*memTotal), 0, 100))
	}
	return gm
}

func sysfsGPU(drmRoot, hwmonRoot string) *GpuMetrics {
	if drmRoot == "" {
		drmRoot = DefaultDRM
	}
	if hwmonRoot == "" {
		hwmonRoot = DefaultHWMON
	}
	var util *float64
	cards, _ := filepath.Glob(filepath.Join(drmRoot, "card[0-9]*"))
	sort.Strings(cards)
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(card, "device", "gpu_busy_percent"))
		if err != nil {
			continue
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil {
			util = fptr(clamp(v, 0, 100))
			break
		}
	}

	var tempC *float64
	var driverName *string
	nodes, _ := filepath.Glob(filepath.Join(hwmonRoot, "hwmon*"))
	sort.Strings(nodes)
	for _, node := range nodes {
		nb, err := os.ReadFile(filepath.Join(node, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nb))
		switch name {
		case "amdgpu", "radeon", "nouveau", "xe", "i915":
			t := tempByLabel(node, "edge", "junction", "temp1")
			if t == nil {
				t = maxTempInput(node)
			}
			if t != nil {
				tempC = t
				driverName = sptr(name)
			}
		}
		if tempC != nil {
			break
		}
	}
	if util == nil && tempC == nil {
		return nil
	}
	return &GpuMetrics{Name: driverName, TempC: tempC, Utilization: util}
}

func ReadGPUMetrics(drmRoot, hwmonRoot, nvidiaBin string) GpuMetrics {
	if nv := nvidiaGPU(nvidiaBin); nv != nil {
		return *nv
	}
	if sf := sysfsGPU(drmRoot, hwmonRoot); sf != nil {
		return *sf
	}
	return GpuMetrics{}
}

func MemoryMetrics(procMeminfo string) (pct, usedGB, totalGB *float64) {
	if procMeminfo == "" {
		procMeminfo = DefaultProcMeminfo
	}
	data, err := os.ReadFile(procMeminfo)
	if err != nil {
		return nil, nil, nil
	}
	fields := make(map[string]int64)
	for _, line := range strings.Split(string(data), "\n") {
		k, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		parts := strings.Fields(rest)
		if len(parts) == 0 {
			continue
		}
		if v, err := strconv.ParseInt(parts[0], 10, 64); err == nil {
			fields[k] = v
		}
	}
	totalKB, ok1 := fields["MemTotal"]
	availKB, ok2 := fields["MemAvailable"]
	if !ok1 || !ok2 || totalKB <= 0 {
		return nil, nil, nil
	}
	usedKB := totalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	p := clamp(100.0*float64(usedKB)/float64(totalKB), 0, 100)
	gib := 1024.0 * 1024.0
	return fptr(p), fptr(float64(usedKB) / gib), fptr(float64(totalKB) / gib)
}

func CpuClockMHz(procCPUInfo string) *float64 {
	if procCPUInfo == "" {
		procCPUInfo = DefaultProcCPUInfo
	}
	data, err := os.ReadFile(procCPUInfo)
	if err != nil {
		return nil
	}
	var sum float64
	var count int
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "cpu MHz") {
			if _, rest, ok := strings.Cut(line, ":"); ok {
				if v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64); err == nil {
					sum += v
					count++
				}
			}
		}
	}
	if count == 0 {
		return nil
	}
	return fptr(sum / float64(count))
}

func DiskUsagePercent(mount string) *float64 {
	if mount == "" {
		mount = "/"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(mount, &st); err != nil || st.Blocks == 0 {
		return nil
	}
	used := st.Blocks - st.Bfree
	pct := clamp(100.0*float64(used)/float64(st.Blocks), 0, 100)
	return fptr(pct)
}

// Sampler rate-limits telemetry reads and maintains rolling history for sparklines.
type Sampler struct {
	mu           sync.Mutex
	interval     time.Duration
	hwmonRoot    string
	procStat     string
	drmRoot      string
	historyLen   int
	prevCPU      *CpuTimes
	powerSampler *CpuPackagePower
	lastSampled  time.Time
	cached       SystemMetrics
	history      map[string][]float64
}

func NewSampler(interval time.Duration) *Sampler {
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	return &Sampler{
		interval:     interval,
		hwmonRoot:    DefaultHWMON,
		procStat:     DefaultProcStat,
		drmRoot:      DefaultDRM,
		historyLen:   64,
		powerSampler: NewCpuPackagePower(DefaultPowercap),
		history: map[string][]float64{
			"cpu_load":    {},
			"gpu_load":    {},
			"cpu_temp":    {},
			"gpu_temp":    {},
			"ram_percent": {},
		},
	}
}

func (s *Sampler) SetInterval(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d < 200*time.Millisecond {
		d = 200 * time.Millisecond
	}
	s.interval = d
}

func (s *Sampler) Prime() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prevCPU = ReadCpuTimes(s.procStat)
	s.powerSampler.Sample(time.Now())
}

func (s *Sampler) appendHistory(key string, val *float64) {
	if val == nil {
		return
	}
	arr := append(s.history[key], *val)
	if len(arr) > s.historyLen {
		arr = arr[len(arr)-s.historyLen:]
	}
	s.history[key] = arr
}

func (s *Sampler) Sample(force bool) SystemMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if !force && !s.lastSampled.IsZero() && now.Sub(s.lastSampled) < s.interval {
		return s.cached
	}

	curCPU := ReadCpuTimes(s.procStat)
	load := CpuPercent(s.prevCPU, curCPU)
	if curCPU != nil {
		s.prevCPU = curCPU
	}
	cpuTemp := TctlCelsius(s.hwmonRoot)
	gpu := ReadGPUMetrics(s.drmRoot, s.hwmonRoot, "")
	ramPct, ramUsed, ramTotal := MemoryMetrics(DefaultProcMeminfo)
	cpuPwr := s.powerSampler.Sample(now)
	clkMHz := CpuClockMHz(DefaultProcCPUInfo)
	pump := CpuOptRPM(s.hwmonRoot)
	diskPct := DiskUsagePercent("/")

	s.cached = SystemMetrics{
		CPUTemp:       cpuTemp,
		CPULoad:       load,
		GPUTemp:       gpu.TempC,
		GPULoad:       gpu.Utilization,
		GPUName:       gpu.Name,
		RAMPercent:    ramPct,
		RAMUsedGB:     ramUsed,
		RAMTotalGB:    ramTotal,
		CPUPowerW:     cpuPwr,
		GPUPowerW:     gpu.PowerW,
		GPUClockMHz:   gpu.ClockMHz,
		GPUMemPercent: gpu.MemoryPercent,
		CPUClockMHz:   clkMHz,
		PumpRPM:       pump,
		DiskPercent:   diskPct,
	}
	s.appendHistory("cpu_load", load)
	s.appendHistory("gpu_load", gpu.Utilization)
	s.appendHistory("cpu_temp", cpuTemp)
	s.appendHistory("gpu_temp", gpu.TempC)
	s.appendHistory("ram_percent", ramPct)
	s.lastSampled = now
	return s.cached
}

func (s *Sampler) History() map[string][]float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]float64, len(s.history))
	for k, v := range s.history {
		cp := make([]float64, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}
