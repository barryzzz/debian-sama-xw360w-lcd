package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"path/filepath"
	"runtime/debug"
	"time"

	"golang.org/x/sys/unix"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/discovery"
	"sama-xw360w-lcd/internal/metrics"
	"sama-xw360w-lcd/internal/render"
	"sama-xw360w-lcd/internal/transport"
)

const (
	HelloAttempts    = 10
	MinPartialPeriod = 40 * time.Millisecond
)

var errConfigReload = errors.New("config reloaded")

type Options struct {
	ProjectRoot    string
	ConfigPath     string
	HotReload      bool
	StyleOverride  string
	CustomOverride string
	LogoOverride   string
	BgOverride     string
	OrientOverride string
	BrightOverride *int
	SampleOverride *float64
	SlideOverride  *float64
	TransOverride  *float64
	FPSOverride    *float64
	SweepOverride  *float64
	NoSheen        bool
}

type configWatcher struct {
	configPath  string
	layoutsDir  string
	layoutPath  string
	configMtime int64
	layoutMtime int64
	lastCheck   time.Time
}

func newConfigWatcher(configPath, layoutsDir string, customLayout *string) *configWatcher {
	w := &configWatcher{configPath: configPath, layoutsDir: layoutsDir}
	w.setCustomLayout(customLayout)
	w.sync()
	return w
}

func (w *configWatcher) setCustomLayout(id *string) {
	if id != nil && *id != "" {
		w.layoutPath = render.LayoutFilePath(w.layoutsDir, *id)
	} else {
		w.layoutPath = ""
	}
	w.layoutMtime = config.FileMtime(w.layoutPath)
}

func (w *configWatcher) sync() {
	w.configMtime = config.FileMtime(w.configPath)
	w.layoutMtime = config.FileMtime(w.layoutPath)
}

func (w *configWatcher) hasChanged() bool {
	if w == nil || w.configPath == "" {
		return false
	}
	now := time.Now()
	if now.Sub(w.lastCheck) < 350*time.Millisecond {
		return false
	}
	w.lastCheck = now
	return config.FileMtime(w.configPath) != w.configMtime || config.FileMtime(w.layoutPath) != w.layoutMtime
}

func sleepGapSeconds() float64 {
	var boot, mono unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot); err != nil {
		return 0
	}
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &mono); err != nil {
		return 0
	}
	b := float64(boot.Sec) + float64(boot.Nsec)/1e9
	m := float64(mono.Sec) + float64(mono.Nsec)/1e9
	return b - m
}

func fmtOpt(v *float64) string {
	if v == nil {
		return "--"
	}
	return fmt.Sprintf("%.1f", *v)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func loadEffectiveConfig(opts Options) config.Config {
	cfg := config.Load(opts.ConfigPath)
	if opts.StyleOverride != "" {
		cfg.Style = opts.StyleOverride
	}
	if opts.CustomOverride != "" {
		s := opts.CustomOverride
		cfg.CustomLayout = &s
	}
	if opts.LogoOverride != "" {
		s := opts.LogoOverride
		cfg.Logo = &s
	}
	if opts.BgOverride != "" {
		s := opts.BgOverride
		cfg.Background = &s
	}
	if opts.OrientOverride != "" {
		cfg.Orientation = opts.OrientOverride
	}
	if opts.BrightOverride != nil {
		cfg.Brightness = transport.ClampBrightness(*opts.BrightOverride)
	}
	if opts.SampleOverride != nil {
		cfg.SampleInterval = *opts.SampleOverride
	}
	if opts.SlideOverride != nil {
		cfg.SlideSeconds = *opts.SlideOverride
	}
	if opts.TransOverride != nil {
		cfg.TransitionSeconds = *opts.TransOverride
	}
	if opts.FPSOverride != nil {
		cfg.FPS = *opts.FPSOverride
	}
	if opts.SweepOverride != nil {
		cfg.Sweep = *opts.SweepOverride
	}
	if opts.NoSheen {
		cfg.Sheen = false
	}
	return cfg
}

func Run(ctx context.Context, opts Options) error {
	cfg := loadEffectiveConfig(opts)
	if cfg.StartupDelay > 0 {
		log.Printf("按启动配置等待 %.1f 秒后初始化屏幕…", cfg.StartupDelay)
		if !sleepCtx(ctx, time.Duration(cfg.StartupDelay*float64(time.Second))) {
			return nil
		}
	}

	layoutsDir := filepath.Join(opts.ProjectRoot, "user_data", "layouts")
	var watcher *configWatcher
	if opts.HotReload {
		watcher = newConfigWatcher(opts.ConfigPath, layoutsDir, cfg.CustomLayout)
	}

	sampler := metrics.NewSampler(time.Duration(cfg.SampleInterval * float64(time.Second)))
	sampler.Prime()
	unansweredHello := 0

	for ctx.Err() == nil {
		orient, err := transport.ParseOrientation(cfg.Orientation)
		if err != nil {
			orient = transport.OrientationPortrait
		}
		screen, err := transport.OpenScreen(orient, cfg.Brightness)
		if err != nil {
			switch {
			case errors.Is(err, transport.ErrNoHelloResponse):
				unansweredHello++
				if unansweredHello >= HelloAttempts {
					return fmt.Errorf("%w: 屏幕连续 %d 次未应答 HELLO", transport.ErrProtocolMismatch, HelloAttempts)
				}
				log.Printf("[WARNING] %v；2 秒后重试（%d/%d）", err, unansweredHello, HelloAttempts)
			case errors.Is(err, discovery.ErrDeviceUnavailable):
				log.Printf("[WARNING] 等待原屏幕设备恢复：%v", err)
			case errors.Is(err, discovery.ErrDeviceMismatch),
				errors.Is(err, transport.ErrProtocolMismatch),
				errors.Is(err, transport.ErrPermission):
				return err
			default:
				log.Printf("[WARNING] 串口暂时失联，2 秒后重新核对原设备：%v", err)
			}
			if !sleepCtx(ctx, 2*time.Second) {
				return nil
			}
			continue
		}

		unansweredHello = 0
		log.Printf("[INFO] 屏幕已连接：%s（Go 核心服务 · 当前样式：%s）", screen.Response, cfg.Style)

		sessionErr := func() error {
			defer screen.Close()
			for ctx.Err() == nil {
				var runErr error
				switch cfg.Style {
				case "logo_carousel":
					logoPath := config.ResolvePath(opts.ProjectRoot, cfg.Logo)
					if logoPath == "" {
						logoPath = filepath.Join(opts.ProjectRoot, "assets", "about-logo.png")
					}
					dash, derr := render.NewLogoDashboard(logoPath)
					if derr != nil {
						log.Printf("[WARNING] 加载 Logo 失败 (%v)，回退到双弧仪表", derr)
						runErr = runFullFrameStyle(ctx, screen, render.NewDualArcCockpitStyle(), sampler, "dual_arc_cockpit", cfg, watcher)
					} else {
						runErr = runLogoDashboard(ctx, screen, dash, sampler, cfg, watcher)
					}
				case "dual_arc_cockpit":
					runErr = runFullFrameStyle(ctx, screen, render.NewDualArcCockpitStyle(), sampler, cfg.Style, cfg, watcher)
				case "cyber_hud_grid":
					runErr = runFullFrameStyle(ctx, screen, render.NewCyberHudGridStyle(), sampler, cfg.Style, cfg, watcher)
				case "custom":
					var lay *render.DIYLayout
					if cfg.CustomLayout != nil {
						lay, _ = render.LoadLayout(layoutsDir, *cfg.CustomLayout)
					}
					if lay == nil {
						tpl := render.MakeTemplateLayout("starter")
						lay = &tpl
					}
					renderer := render.NewCustomLayoutRenderer(*lay, opts.ProjectRoot)
					runErr = runFullFrameStyle(ctx, screen, renderer, sampler, "custom", cfg, watcher)
				default:
					bgPath := config.ResolvePath(opts.ProjectRoot, cfg.Background)
					runErr = runSimpleLoop(ctx, screen, sampler, bgPath, cfg, watcher)
				}

				if errors.Is(runErr, errConfigReload) {
					cfg = loadEffectiveConfig(opts)
					if watcher != nil {
						watcher.setCustomLayout(cfg.CustomLayout)
						watcher.sync()
					}
					newOrient, _ := transport.ParseOrientation(cfg.Orientation)
					changed := false
					if screen.Brightness != cfg.Brightness {
						screen.Brightness = cfg.Brightness
						changed = true
					}
					if screen.Orientation != newOrient {
						screen.Orientation = newOrient
						changed = true
					}
					if changed {
						if werr := screen.WakeDisplay(); werr != nil {
							return werr
						}
					}
					log.Printf("[INFO] 检测到配置更新，已热重载：style=%s brightness=%d sample_interval=%.2fs fps=%.1f",
						cfg.Style, cfg.Brightness, cfg.SampleInterval, cfg.FPS)
					continue
				}
				return runErr
			}
			return nil
		}()

		if sessionErr == nil || ctx.Err() != nil {
			return nil
		}
		if errors.Is(sessionErr, discovery.ErrDeviceMismatch) || errors.Is(sessionErr, transport.ErrProtocolMismatch) || errors.Is(sessionErr, transport.ErrPermission) {
			return sessionErr
		}
		log.Printf("[WARNING] 串口会话中断，2 秒后重连：%v", sessionErr)
		if !sleepCtx(ctx, 2*time.Second) {
			return nil
		}
	}
	return nil
}

func runLogoDashboard(
	ctx context.Context,
	screen *transport.ScreenSession,
	dash *render.LogoDashboard,
	sampler *metrics.Sampler,
	cfg config.Config,
	watcher *configWatcher,
) error {
	slideDur := time.Duration(math.Max(1.0, cfg.SlideSeconds) * float64(time.Second))
	fps := math.Max(1.0, cfg.FPS)
	minPeriod := time.Duration(float64(time.Second) / fps)
	if minPeriod < MinPartialPeriod {
		minPeriod = MinPartialPeriod
	}
	sweepDur := time.Duration(0)
	if cfg.Sheen && cfg.Sweep > 0 {
		sweepDur = time.Duration(cfg.Sweep * float64(time.Second))
	}
	transDur := time.Duration(math.Max(0, cfg.TransitionSeconds) * float64(time.Second))
	sampler.SetInterval(time.Duration(math.Max(0.25, cfg.SampleInterval) * float64(time.Second)))

	curIdx := 0
	curSlide := render.Slides[curIdx]
	m := sampler.Sample(true)
	if err := screen.Show(dash.Render(m, curSlide, nil)); err != nil {
		return err
	}

	slideStarted := time.Now()
	lastLog := slideStarted
	lastSleepGap := sleepGapSeconds()
	lastKey := dash.PanelKey(m, curSlide)
	sheenPending := cfg.Sheen && sweepDur > 0

	log.Printf("[INFO] style=logo_carousel slide=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C)",
		curSlide, fmtOpt(m.CPULoad), fmtOpt(m.CPUTemp), fmtOpt(m.GPULoad), fmtOpt(m.GPUTemp))

	for ctx.Err() == nil {
		if watcher.hasChanged() {
			return errConfigReload
		}
		curGap := sleepGapSeconds()
		if cfg.WakeOnResume && curGap-lastSleepGap > 5.0 {
			log.Printf("[INFO] 检测到系统从休眠恢复，重新点亮屏幕并同步画面")
			lastSleepGap = curGap
			if err := screen.WakeDisplay(); err != nil {
				return err
			}
			m = sampler.Sample(true)
			if err := screen.Show(dash.Render(m, curSlide, nil)); err != nil {
				return err
			}
			slideStarted = time.Now()
			lastKey = dash.PanelKey(m, curSlide)
			sheenPending = cfg.Sheen && sweepDur > 0
			continue
		}
		lastSleepGap = curGap

		elapsed := time.Since(slideStarted)
		if elapsed >= slideDur {
			nextIdx := (curIdx + 1) % len(render.Slides)
			nextSlide := render.Slides[nextIdx]
			m = sampler.Sample(false)
			if transDur > 0 {
				tStart := time.Now()
				for ctx.Err() == nil {
					fStart := time.Now()
					prog := fStart.Sub(tStart).Seconds() / transDur.Seconds()
					if prog >= 1.0 {
						break
					}
					panel, px, py := dash.RenderTransitionRegion(m, curSlide, nextSlide, prog)
					if err := screen.ShowRegion(panel, px, py); err != nil {
						return err
					}
					if rem := minPeriod - time.Since(fStart); rem > 0 {
						if !sleepCtx(ctx, rem) {
							return nil
						}
					}
				}
			}
			settled, px, py := dash.RenderPanelRegion(m, nextSlide)
			if err := screen.ShowRegion(settled, px, py); err != nil {
				return err
			}
			curIdx = nextIdx
			curSlide = nextSlide
			slideStarted = time.Now()
			lastKey = dash.PanelKey(m, curSlide)
			sheenPending = cfg.Sheen && sweepDur > 0
			if time.Since(lastLog) >= 30*time.Second {
				log.Printf("[INFO] slide=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C)",
					curSlide, fmtOpt(m.CPULoad), fmtOpt(m.CPUTemp), fmtOpt(m.GPULoad), fmtOpt(m.GPUTemp))
				lastLog = time.Now()
			}
			continue
		}

		if sheenPending && elapsed >= 120*time.Millisecond {
			sStart := time.Now()
			for ctx.Err() == nil {
				fStart := time.Now()
				prog := fStart.Sub(sStart).Seconds() / sweepDur.Seconds()
				if prog >= 1.0 {
					break
				}
				logoImg, lx, ly := dash.RenderLogoRegion(&prog)
				if err := screen.ShowRegion(logoImg, lx, ly); err != nil {
					return err
				}
				if rem := minPeriod - time.Since(fStart); rem > 0 {
					if !sleepCtx(ctx, rem) {
						return nil
					}
				}
			}
			clean, lx, ly := dash.RenderLogoRegion(nil)
			if err := screen.ShowRegion(clean, lx, ly); err != nil {
				return err
			}
			sheenPending = false
			continue
		}

		m = sampler.Sample(false)
		key := dash.PanelKey(m, curSlide)
		if key != lastKey {
			panel, px, py := dash.RenderPanelRegion(m, curSlide)
			if err := screen.ShowRegion(panel, px, py); err != nil {
				return err
			}
			lastKey = key
		}

		rem := slideDur - time.Since(slideStarted)
		if rem > 150*time.Millisecond {
			rem = 150 * time.Millisecond
		}
		if !sleepCtx(ctx, rem) {
			return nil
		}
	}
	return nil
}

func runFullFrameStyle(
	ctx context.Context,
	screen *transport.ScreenSession,
	renderer render.FullFrameRenderer,
	sampler *metrics.Sampler,
	styleName string,
	cfg config.Config,
	watcher *configWatcher,
) error {
	interval := time.Duration(math.Max(0.25, cfg.SampleInterval) * float64(time.Second))
	sampler.SetInterval(interval)
	lastSleepGap := sleepGapSeconds()
	lastKey := ""
	var lastLog time.Time

	for ctx.Err() == nil {
		if watcher.hasChanged() {
			return errConfigReload
		}
		curGap := sleepGapSeconds()
		if cfg.WakeOnResume && curGap-lastSleepGap > 5.0 {
			log.Printf("[INFO] 检测到系统从休眠恢复，重新点亮屏幕并同步画面")
			lastSleepGap = curGap
			if err := screen.WakeDisplay(); err != nil {
				return err
			}
			lastKey = ""
			continue
		}
		lastSleepGap = curGap

		m := sampler.Sample(lastKey == "")
		now := time.Now()
		key := renderer.FrameKey(m, now)
		if key != lastKey {
			firstFrame := lastKey == ""
			img := renderer.Render(m, sampler.History(), now)
			if err := screen.Show(img); err != nil {
				return err
			}
			lastKey = key
			if firstFrame {
				debug.FreeOSMemory()
			}
			if time.Since(lastLog) >= 30*time.Second {
				log.Printf("[INFO] style=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C) RAM=%s%%",
					styleName, fmtOpt(m.CPULoad), fmtOpt(m.CPUTemp), fmtOpt(m.GPULoad), fmtOpt(m.GPUTemp), fmtOpt(m.RAMPercent))
				lastLog = time.Now()
			}
		}

		step := interval
		if step > 250*time.Millisecond {
			step = 250 * time.Millisecond
		}
		if !sleepCtx(ctx, step) {
			return nil
		}
	}
	return nil
}

func runSimpleLoop(
	ctx context.Context,
	screen *transport.ScreenSession,
	sampler *metrics.Sampler,
	bgPath string,
	cfg config.Config,
	watcher *configWatcher,
) error {
	interval := time.Duration(math.Max(0.25, cfg.SampleInterval) * float64(time.Second))
	sampler.SetInterval(interval)
	for ctx.Err() == nil {
		if watcher.hasChanged() {
			return errConfigReload
		}
		m := sampler.Sample(true)
		if err := screen.Show(render.SimpleFrame(m.CPUTemp, m.CPULoad, bgPath, false)); err != nil {
			return err
		}
		if !sleepCtx(ctx, interval) {
			return nil
		}
	}
	return nil
}
