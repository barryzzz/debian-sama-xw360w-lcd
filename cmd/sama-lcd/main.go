package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/daemon"
	"sama-xw360w-lcd/internal/discovery"
	"sama-xw360w-lcd/internal/metrics"
	"sama-xw360w-lcd/internal/render"
	"sama-xw360w-lcd/internal/transport"
	"sama-xw360w-lcd/internal/tray"
	"sama-xw360w-lcd/internal/web"
)

const Version = "0.3.0-go"

type optFloat struct {
	set bool
	val float64
}

func (f *optFloat) String() string { return strconv.FormatFloat(f.val, 'f', -1, 64) }
func (f *optFloat) Set(s string) error {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	f.set = true
	f.val = v
	return nil
}

type optInt struct {
	set bool
	val int
}

func (i *optInt) String() string { return strconv.Itoa(i.val) }
func (i *optInt) Set(s string) error {
	v, err := strconv.Atoi(s)
	if err != nil {
		return err
	}
	i.set = true
	i.val = v
	return nil
}

func savePNG(img *image.RGBA, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	// Aggressive low-memory runtime tuning per subcommand.
	switch cmd {
	case "tray":
		runtime.GOMAXPROCS(1)
		debug.SetGCPercent(10)
		debug.SetMemoryLimit(4 << 20)
	case "run":
		runtime.GOMAXPROCS(1)
		debug.SetGCPercent(10)
		debug.SetMemoryLimit(5 << 20)
	default:
		runtime.GOMAXPROCS(2)
		debug.SetGCPercent(15)
		debug.SetMemoryLimit(10 << 20)
	}

	root := config.DetectProjectRoot()
	cfgPath := filepath.Join(root, "config.json")
	layoutsDir := filepath.Join(root, "user_data", "layouts")
	cfg := config.Load(cfgPath)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd {
	case "version", "--version", "-v":
		fmt.Printf("sama-lcd %s (Go core)\n", Version)
	case "detect":
		err = cmdDetect(root, cfg)
	case "styles":
		err = cmdStyles(layoutsDir, cfg)
	case "preview":
		err = cmdPreview(root, layoutsDir, cfg, args)
	case "probe":
		err = cmdProbe()
	case "show-once":
		err = cmdShowOnce(cfg, args)
	case "show-image":
		err = cmdShowImage(cfg, args)
	case "run":
		err = cmdRun(ctx, root, cfgPath, args)
	case "web":
		err = cmdWeb(ctx, root, cfg, args)
	case "tray":
		err = cmdTray(ctx, root, cfg, args)
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令：%s\n", cmd)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`sama-lcd (Go core) — 先马 SAMA XW360W 水冷圆屏核心服务与管理工具

用法：
  sama-lcd detect        只读核对 USB 身份、权限及 CPU/GPU/内存传感器
  sama-lcd styles        列出 3 套预置样式与已保存的自定义 DIY 布局
  sama-lcd preview       离线生成 480×480 PNG 预览，不写串口
  sama-lcd probe         向已核实设备发送一次 rev C HELLO
  sama-lcd show-once     在已核实屏幕上显示单帧 TEST
  sama-lcd show-image    在已核实屏幕上显示单张图片
  sama-lcd run           前台实时更新屏幕（支持 3 套预设、DIY 与配置热重载）
  sama-lcd web           启动本地 Web 管理后台与 DIY 编辑器服务
  sama-lcd tray          启动系统托盘显示服务
  sama-lcd version       显示版本信息`)
}

func cmdDetect(root string, cfg config.Config) error {
	wake := discovery.InspectWake()
	if dev, err := discovery.Inspect(); err == nil {
		fmt.Printf("link=%s target=%s usb=%s\n", dev.Link, dev.Target, dev.USBPath)
		fmt.Printf("readable=%v writable=%v\n", dev.Readable, dev.Writable)
	} else {
		fmt.Printf("display=sleeping (%v)\n", err)
	}
	if wake != nil {
		fmt.Printf("wake_link=%s target=%s readable=%v writable=%v\n", wake.Link, wake.Target, wake.Readable, wake.Writable)
	}
	gpu := metrics.ReadGPUMetrics("", "", "")
	cpuTemp := metrics.TctlCelsius("")
	ramPct, ramUsed, ramTotal := metrics.MemoryMetrics("")
	logoPath := config.ResolvePath(root, cfg.Logo)
	_, logoErr := os.Stat(logoPath)

	fmtVal := func(p *float64) string {
		if p == nil {
			return "None"
		}
		return fmt.Sprintf("%.1f", *p)
	}
	gpuName := "None"
	if gpu.Name != nil {
		gpuName = *gpu.Name
	}
	fmt.Printf("CPU_temp=%s°C cpu_stat_available=%v\n", fmtVal(cpuTemp), metrics.ReadCpuTimes("") != nil)
	fmt.Printf("GPU=%s temp=%s°C util=%s%%\n", gpuName, fmtVal(gpu.TempC), fmtVal(gpu.Utilization))
	if ramPct != nil {
		fmt.Printf("RAM=%.1f%% (%.1f/%.1f GiB)\n", *ramPct, *ramUsed, *ramTotal)
	}
	fmt.Printf("engine=go style=%s orientation=%s logo=%s (exists=%v)\n", cfg.Style, cfg.Orientation, logoPath, logoErr == nil)
	return nil
}

func cmdStyles(layoutsDir string, cfg config.Config) error {
	fmt.Println("=== 预置默认样式 (3) ===")
	for _, p := range render.Presets {
		mark := " "
		if cfg.Style == p.ID {
			mark = "*"
		}
		fmt.Printf("%s %-18s  %s — %s\n", mark, p.ID, p.Name, p.Description)
	}
	layouts := render.ListLayouts(layoutsDir)
	fmt.Println("\n=== 自定义 DIY 布局 ===")
	if len(layouts) == 0 {
		fmt.Println("  (暂无已保存的 DIY 布局，请在管理页面中创建)")
	}
	for _, item := range layouts {
		mark := " "
		if cfg.Style == "custom" && cfg.CustomLayout != nil && *cfg.CustomLayout == item.ID {
			mark = "*"
		}
		fmt.Printf("%s %-18s  %s (%d 个元素)\n", mark, item.ID, item.Name, len(item.Elements))
	}
	return nil
}

func cmdPreview(root, layoutsDir string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	output := fs.String("output", "preview.png", "输出 PNG 路径")
	style := fs.String("style", "", "样式 ID")
	customID := fs.String("custom-layout", "", "自定义 DIY 布局 ID")
	logoFlag := fs.String("logo", "", "Logo 图片路径")
	bgFlag := fs.String("background", "", "背景图路径")
	noLogo := fs.Bool("no-logo", false, "预览简洁画面")
	slide := fs.String("slide", "cpu", "轮播页 (cpu/gpu/temp/all)")
	var sheen, cpuLoad, gpuLoad, cpuTemp, gpuTemp optFloat
	fs.Var(&sheen, "sheen", "扫光位置 (0.0-1.0)")
	fs.Var(&cpuLoad, "cpu-load", "覆盖 CPU 使用率")
	fs.Var(&gpuLoad, "gpu-load", "覆盖 GPU 使用率")
	fs.Var(&cpuTemp, "cpu-temp", "覆盖 CPU 温度")
	fs.Var(&gpuTemp, "gpu-temp", "覆盖 GPU 温度")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedStyle := *style
	if resolvedStyle == "" {
		switch {
		case *noLogo || *bgFlag != "":
			resolvedStyle = "simple"
		case *logoFlag != "":
			resolvedStyle = "logo_carousel"
		default:
			resolvedStyle = cfg.Style
		}
	}

	s := metrics.NewSampler(time.Second)
	s.Prime()
	if !cpuLoad.set {
		time.Sleep(150 * time.Millisecond)
	}
	m := s.Sample(true)
	if cpuLoad.set {
		v := cpuLoad.val
		m.CPULoad = &v
	}
	if gpuLoad.set {
		v := gpuLoad.val
		m.GPULoad = &v
	}
	if cpuTemp.set {
		v := cpuTemp.val
		m.CPUTemp = &v
	}
	if gpuTemp.set {
		v := gpuTemp.val
		m.GPUTemp = &v
	}

	valOr := func(p *float64, d float64) float64 {
		if p == nil {
			return d
		}
		return *p
	}
	hist := map[string][]float64{
		"cpu_load":    {18, 22, 26, 35, 31, 44, 52, 41, 38, 29, valOr(m.CPULoad, 32)},
		"gpu_load":    {10, 14, 20, 38, 46, 58, 62, 54, 48, 42, valOr(m.GPULoad, 45)},
		"cpu_temp":    {40, 42, 43, 45, 44, 47, 49, 46, 45, 43, valOr(m.CPUTemp, 44)},
		"gpu_temp":    {34, 35, 36, 39, 41, 43, 44, 42, 40, 38, valOr(m.GPUTemp, 39)},
		"ram_percent": {42, 43, 43, 44, 45, 46, 45, 45, 44, 44, valOr(m.RAMPercent, 44)},
	}

	switch resolvedStyle {
	case "logo_carousel":
		logoPath := *logoFlag
		if logoPath == "" {
			logoPath = config.ResolvePath(root, cfg.Logo)
		}
		if logoPath == "" {
			logoPath = filepath.Join(root, "assets", "about-logo.png")
		}
		dash, err := render.NewLogoDashboard(logoPath)
		if err != nil {
			return err
		}
		var sheenPtr *float64
		if sheen.set {
			v := sheen.val
			sheenPtr = &v
		}
		if *slide == "all" {
			ext := filepath.Ext(*output)
			if ext == "" {
				ext = ".png"
			}
			stem := strings.TrimSuffix(*output, ext)
			for _, sl := range render.Slides {
				target := fmt.Sprintf("%s-%s%s", stem, sl, ext)
				if err := savePNG(dash.Render(m, sl, sheenPtr), target); err != nil {
					return err
				}
				fmt.Println(target)
			}
			return nil
		}
		if err := savePNG(dash.Render(m, *slide, sheenPtr), *output); err != nil {
			return err
		}
		fmt.Println(*output)
	case "dual_arc_cockpit":
		img := render.NewDualArcCockpitStyle().Render(m, hist, time.Now())
		if err := savePNG(img, *output); err != nil {
			return err
		}
		fmt.Println(*output)
	case "cyber_hud_grid":
		img := render.NewCyberHudGridStyle().Render(m, hist, time.Now())
		if err := savePNG(img, *output); err != nil {
			return err
		}
		fmt.Println(*output)
	case "custom":
		cid := *customID
		if cid == "" && cfg.CustomLayout != nil {
			cid = *cfg.CustomLayout
		}
		var lay *render.DIYLayout
		if cid != "" {
			lay, _ = render.LoadLayout(layoutsDir, cid)
		}
		if lay == nil {
			tpl := render.MakeTemplateLayout("starter")
			lay = &tpl
		}
		img := render.NewCustomLayoutRenderer(*lay, root).Render(m, hist, time.Now())
		if err := savePNG(img, *output); err != nil {
			return err
		}
		fmt.Println(*output)
	default:
		bgPath := *bgFlag
		if bgPath == "" {
			bgPath = config.ResolvePath(root, cfg.Background)
		}
		if err := savePNG(render.SimpleFrame(m.CPUTemp, m.CPULoad, bgPath, false), *output); err != nil {
			return err
		}
		fmt.Println(*output)
	}
	return nil
}

func cmdProbe() error {
	resp, rom, err := transport.Probe()
	if err != nil {
		return err
	}
	fmt.Printf("rev C HELLO: %q; ROM=%d; resolution 480x480\n", resp, rom)
	return nil
}

func cmdShowOnce(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("show-once", flag.ContinueOnError)
	orientStr := fs.String("orientation", cfg.Orientation, "屏幕方向")
	bright := fs.Int("brightness", cfg.Brightness, "背光亮度 0-100")
	if err := fs.Parse(args); err != nil {
		return err
	}
	orient, err := transport.ParseOrientation(*orientStr)
	if err != nil {
		return err
	}
	screen, err := transport.OpenScreen(orient, *bright)
	if err != nil {
		return err
	}
	defer screen.Close()
	fmt.Printf("rev C HELLO: %q\n", screen.Response)
	if err := screen.Show(render.SimpleFrame(nil, nil, "", true)); err != nil {
		return err
	}
	fmt.Println("单帧已发送；需目视确认方向、裁切、色彩")
	return nil
}

func cmdShowImage(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("show-image", flag.ContinueOnError)
	orientStr := fs.String("orientation", cfg.Orientation, "屏幕方向")
	bright := fs.Int("brightness", cfg.Brightness, "背光亮度 0-100")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("请提供图片路径")
	}
	img, err := render.LoadImageRGBA(fs.Arg(0))
	if err != nil {
		return err
	}
	if img.Bounds().Dx() != render.Size || img.Bounds().Dy() != render.Size {
		img = render.ResizeRGBA(img, render.Size, render.Size)
	}
	orient, err := transport.ParseOrientation(*orientStr)
	if err != nil {
		return err
	}
	screen, err := transport.OpenScreen(orient, *bright)
	if err != nil {
		return err
	}
	defer screen.Close()
	fmt.Printf("rev C HELLO: %q\n", screen.Response)
	if err := screen.Show(img); err != nil {
		return err
	}
	fmt.Println("图片已发送；需目视确认方向、裁切、色彩")
	return nil
}

func cmdRun(ctx context.Context, root, cfgPath string, args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	style := fs.String("style", "", "覆盖显示样式")
	custom := fs.String("custom-layout", "", "自定义 DIY 布局 ID")
	logo := fs.String("logo", "", "Logo 路径")
	bg := fs.String("background", "", "背景图路径")
	noLogo := fs.Bool("no-logo", false, "回退简洁模式")
	orient := fs.String("orientation", "", "屏幕方向")
	noSheen := fs.Bool("no-sheen", false, "关闭扫光动画")
	noHot := fs.Bool("no-hot-reload", false, "关闭 config.json 热重载")
	var bright optInt
	var sampleInt, slideSec, transSec, fps, sweep optFloat
	fs.Var(&bright, "brightness", "亮度 0-100")
	fs.Var(&sampleInt, "sample-interval", "采样刷新间隔（秒）")
	fs.Var(&slideSec, "slide-seconds", "轮播停留时长（秒）")
	fs.Var(&transSec, "transition-seconds", "切页动画时长（秒）")
	fs.Var(&fps, "fps", "动画帧率")
	fs.Var(&sweep, "sweep", "扫光时长（秒）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedStyle := *style
	if resolvedStyle == "" && *noLogo {
		resolvedStyle = "simple"
	}
	opts := daemon.Options{
		ProjectRoot:    root,
		ConfigPath:     cfgPath,
		HotReload:      !*noHot,
		StyleOverride:  resolvedStyle,
		CustomOverride: *custom,
		LogoOverride:   *logo,
		BgOverride:     *bg,
		OrientOverride: *orient,
		NoSheen:        *noSheen,
	}
	if bright.set {
		opts.BrightOverride = &bright.val
	}
	if sampleInt.set {
		opts.SampleOverride = &sampleInt.val
	}
	if slideSec.set {
		opts.SlideOverride = &slideSec.val
	}
	if transSec.set {
		opts.TransOverride = &transSec.val
	}
	if fps.set {
		opts.FPSOverride = &fps.val
	}
	if sweep.set {
		opts.SweepOverride = &sweep.val
	}
	return daemon.Run(ctx, opts)
}

func cmdWeb(ctx context.Context, root string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	host := fs.String("host", cfg.ManagerHost, "监听地址")
	port := fs.Int("port", cfg.ManagerPort, "监听端口")
	openWin := fs.Bool("open", false, "启动后自动打开管理页面")
	idleSec := fs.Int("idle-timeout", 0, "无请求自动退出秒数（0 表示常驻）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return web.Serve(ctx, root, *host, *port, *openWin, time.Duration(*idleSec)*time.Second)
}

func cmdTray(ctx context.Context, root string, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("tray", flag.ContinueOnError)
	host := fs.String("host", cfg.ManagerHost, "管理后台监听地址")
	port := fs.Int("port", cfg.ManagerPort, "管理后台监听端口")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return tray.Run(ctx, root, *host, *port)
}
