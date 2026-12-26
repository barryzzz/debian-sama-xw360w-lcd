package tray

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"sama-xw360w-lcd/internal/config"
	"sama-xw360w-lcd/internal/service"
	"sama-xw360w-lcd/internal/web"
)

const (
	sniObjectPath  = dbus.ObjectPath("/StatusNotifierItem")
	menuObjectPath = dbus.ObjectPath("/MenuBar")
	sniIface       = "org.kde.StatusNotifierItem"
	menuIface      = "com.canonical.dbusmenu"
	watcherBus     = "org.kde.StatusNotifierWatcher"
	watcherPath    = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface   = "org.kde.StatusNotifierWatcher"

	menuOpen          int32 = 1
	menuStyleLogo     int32 = 10
	menuStyleCockpit  int32 = 11
	menuStyleCyber    int32 = 12
	menuStyleCustom   int32 = 13
	menuSvcStart      int32 = 20
	menuSvcRestart    int32 = 21
	menuSvcStop       int32 = 22
	menuSvcAutostart  int32 = 23
	menuQuit          int32 = 99
)

// IconPixmap matches D-Bus signature (iiay) in ARGB32 network byte order.
type IconPixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

// ToolTip matches D-Bus signature (sa(iiay)ss).
type ToolTip struct {
	IconName    string
	IconPixmaps []IconPixmap
	Title       string
	Description string
}

// MenuLayout matches com.canonical.dbusmenu GetLayout signature (ia{sv}av).
type MenuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// MenuGroupProp matches com.canonical.dbusmenu GetGroupProperties item (ia{sv}).
type MenuGroupProp struct {
	ID    int32
	Props map[string]dbus.Variant
}

const sniIntrospectXML = `<node>
  <interface name="org.kde.StatusNotifierItem">
    <method name="ContextMenu"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="Activate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="SecondaryActivate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="Scroll"><arg name="delta" type="i" direction="in"/><arg name="orientation" type="s" direction="in"/></method>
    <signal name="NewTitle"/>
    <signal name="NewIcon"/>
    <signal name="NewAttentionIcon"/>
    <signal name="NewOverlayIcon"/>
    <signal name="NewToolTip"/>
    <signal name="NewStatus"><arg name="status" type="s"/></signal>
    <property name="Category" type="s" access="read"/>
    <property name="Id" type="s" access="read"/>
    <property name="Title" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="WindowId" type="i" access="read"/>
    <property name="IconName" type="s" access="read"/>
    <property name="IconPixmap" type="a(iiay)" access="read"/>
    <property name="OverlayIconName" type="s" access="read"/>
    <property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionIconName" type="s" access="read"/>
    <property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionMovieName" type="s" access="read"/>
    <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
    <property name="ItemIsMenu" type="b" access="read"/>
    <property name="Menu" type="o" access="read"/>
  </interface>` + introspect.IntrospectDataString + `</node>`

const menuIntrospectXML = `<node>
  <interface name="com.canonical.dbusmenu">
    <method name="GetLayout">
      <arg name="parentId" type="i" direction="in"/>
      <arg name="recursionDepth" type="i" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="revision" type="u" direction="out"/>
      <arg name="layout" type="(ia{sv}av)" direction="out"/>
    </method>
    <method name="GetGroupProperties">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="properties" type="a(ia{sv})" direction="out"/>
    </method>
    <method name="GetProperty">
      <arg name="id" type="i" direction="in"/>
      <arg name="name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="Event">
      <arg name="id" type="i" direction="in"/>
      <arg name="eventId" type="s" direction="in"/>
      <arg name="data" type="v" direction="in"/>
      <arg name="timestamp" type="u" direction="in"/>
    </method>
    <method name="EventGroup">
      <arg name="events" type="a(isvu)" direction="in"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <method name="AboutToShow">
      <arg name="id" type="i" direction="in"/>
      <arg name="needUpdate" type="b" direction="out"/>
    </method>
    <method name="AboutToShowGroup">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="updatesNeeded" type="ai" direction="out"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <signal name="ItemsPropertiesUpdated">
      <arg name="updatedProps" type="a(ia{sv})"/>
      <arg name="removedProps" type="a(ias)"/>
    </signal>
    <signal name="LayoutUpdated">
      <arg name="revision" type="u"/>
      <arg name="parent" type="i"/>
    </signal>
    <signal name="ItemActivationRequested">
      <arg name="id" type="i"/>
      <arg name="timestamp" type="u"/>
    </signal>
    <property name="Version" type="u" access="read"/>
    <property name="TextDirection" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="IconThemePath" type="as" access="read"/>
  </interface>` + introspect.IntrospectDataString + `</node>`

var statusAccent = map[string][3]byte{
	"active":  {0x9E, 0xCE, 0x6A},
	"stopped": {0xE0, 0xAF, 0x68},
	"failed":  {0xF7, 0x76, 0x8E},
}

// RenderTrayIconARGB renders a crisp anti-aliased circular LCD badge in ARGB32 network byte order.
func RenderTrayIconARGB(size int, status string) []byte {
	accent, ok := statusAccent[status]
	if !ok {
		accent = statusAccent["stopped"]
	}
	bg := [3]byte{0x10, 0x1A, 0x24}
	cyan := [3]byte{0x7D, 0xCF, 0xFF}

	buf := make([]byte, size*size*4)
	cx := float64(size-1) / 2.0
	cy := float64(size-1) / 2.0
	outerR := float64(size) * 0.46
	ringInner := float64(size) * 0.34
	coreArcR := float64(size) * 0.22
	coreArcW := math.Max(1.5, float64(size)*0.08)

	for y := 0; y < size; y++ {
		dy := float64(y) - cy
		for x := 0; x < size; x++ {
			dx := float64(x) - cx
			dist := math.Hypot(dx, dy)
			if dist > outerR+1.0 {
				continue
			}
			cov := outerR + 0.5 - dist
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			var rgb [3]byte
			if dist >= ringInner {
				rgb = accent
			} else {
				rgb = bg
				ang := math.Mod(math.Atan2(dy, dx)*180.0/math.Pi+360.0, 360.0)
				if math.Abs(dist-coreArcR) <= coreArcW*0.55 && (ang >= 135.0 || ang <= 45.0) {
					rgb = cyan
				} else if dist <= float64(size)*0.09 {
					rgb = accent
				}
			}
			idx := (y*size + x) * 4
			buf[idx] = byte(math.Round(cov * 255))
			buf[idx+1] = rgb[0]
			buf[idx+2] = rgb[1]
			buf[idx+3] = rgb[2]
		}
	}
	return buf
}

func BuildIconPixmaps(status string) []IconPixmap {
	return []IconPixmap{
		{Width: 32, Height: 32, Data: RenderTrayIconARGB(32, status)},
		{Width: 64, Height: 64, Data: RenderTrayIconARGB(64, status)},
	}
}

type Service struct {
	projectRoot string
	configPath  string
	host        string
	port        int
	baseURL     string
	busName     string

	conn    *dbus.Conn
	sniProp *prop.Properties
	cancel  context.CancelFunc

	mu           sync.Mutex
	statusKey    string
	activeStyle  string
	lcdActive    bool
	lcdEnabled   bool
	tooltipBody  string
	iconPixmaps  []IconPixmap
	menuRevision uint32

	webMu   sync.Mutex
	webCmd  *exec.Cmd
	httpCli *http.Client
}

func New(projectRoot, host string, port int) *Service {
	s := &Service{
		projectRoot:  projectRoot,
		configPath:   filepath.Join(projectRoot, "config.json"),
		host:         host,
		port:         port,
		baseURL:      fmt.Sprintf("http://%s:%d", host, port),
		busName:      fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid()),
		statusKey:    "stopped",
		activeStyle:  "logo_carousel",
		tooltipBody:  "正在读取水冷屏状态…",
		iconPixmaps:  BuildIconPixmaps("stopped"),
		menuRevision: 1,
		httpCli:      &http.Client{Timeout: 500 * time.Millisecond},
	}
	return s
}

type sniMethods struct{ s *Service }

func (m sniMethods) ContextMenu(_, _ int32) *dbus.Error { return nil }
func (m sniMethods) Scroll(_ int32, _ string) *dbus.Error {
	return nil
}
func (m sniMethods) Activate(_, _ int32) *dbus.Error {
	log.Printf("[INFO] 托盘图标被点击，正在打开管理页面：%s", m.s.baseURL)
	go m.s.ensureWebAndOpen()
	return nil
}
func (m sniMethods) SecondaryActivate(x, y int32) *dbus.Error {
	return m.Activate(x, y)
}

type menuMethods struct{ s *Service }

func (m menuMethods) GetLayout(_ int32, _ int32, _ []string) (uint32, MenuLayout, *dbus.Error) {
	rev, layout := m.s.buildMenuLayout()
	return rev, layout, nil
}

func (m menuMethods) GetGroupProperties(ids []int32, _ []string) ([]MenuGroupProp, *dbus.Error) {
	spec := m.s.menuSpecMap()
	out := make([]MenuGroupProp, 0, len(ids))
	for _, id := range ids {
		if props, ok := spec[id]; ok {
			out = append(out, MenuGroupProp{ID: id, Props: props})
		}
	}
	return out, nil
}

func (m menuMethods) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	spec := m.s.menuSpecMap()
	if props, ok := spec[id]; ok {
		if v, exists := props[name]; exists {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m menuMethods) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID == "clicked" {
		m.s.handleMenuClick(id)
	}
	return nil
}

type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func (m menuMethods) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, ev := range events {
		if ev.EventID == "clicked" {
			m.s.handleMenuClick(ev.ID)
		}
	}
	return []int32{}, nil
}

func (m menuMethods) AboutToShow(_ int32) (bool, *dbus.Error) {
	return false, nil
}

func (m menuMethods) AboutToShowGroup(_ []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func (s *Service) menuItems() []struct {
	id    int32
	props map[string]dbus.Variant
} {
	s.mu.Lock()
	activeStyle := s.activeStyle
	lcdActive := s.lcdActive
	lcdEnabled := s.lcdEnabled
	s.mu.Unlock()

	radio := func(selected bool) int32 {
		if selected {
			return 1
		}
		return 0
	}

	return []struct {
		id    int32
		props map[string]dbus.Variant
	}{
		{menuOpen, map[string]dbus.Variant{
			"label": dbus.MakeVariant("打开管理页面"), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{2, map[string]dbus.Variant{"type": dbus.MakeVariant("separator"), "visible": dbus.MakeVariant(true)}},
		{menuStyleLogo, map[string]dbus.Variant{
			"label": dbus.MakeVariant("预设 1：品牌徽标轮播"), "toggle-type": dbus.MakeVariant("radio"),
			"toggle-state": dbus.MakeVariant(radio(activeStyle == "logo_carousel")), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{menuStyleCockpit, map[string]dbus.Variant{
			"label": dbus.MakeVariant("预设 2：双弧仪表驾驶舱"), "toggle-type": dbus.MakeVariant("radio"),
			"toggle-state": dbus.MakeVariant(radio(activeStyle == "dual_arc_cockpit")), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{menuStyleCyber, map[string]dbus.Variant{
			"label": dbus.MakeVariant("预设 3：赛博四象限矩阵"), "toggle-type": dbus.MakeVariant("radio"),
			"toggle-state": dbus.MakeVariant(radio(activeStyle == "cyber_hud_grid")), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{menuStyleCustom, map[string]dbus.Variant{
			"label": dbus.MakeVariant("自定义 DIY 样式"), "toggle-type": dbus.MakeVariant("radio"),
			"toggle-state": dbus.MakeVariant(radio(activeStyle == "custom")), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{3, map[string]dbus.Variant{"type": dbus.MakeVariant("separator"), "visible": dbus.MakeVariant(true)}},
		{menuSvcStart, map[string]dbus.Variant{
			"label": dbus.MakeVariant("启动水冷屏服务"), "enabled": dbus.MakeVariant(!lcdActive), "visible": dbus.MakeVariant(true),
		}},
		{menuSvcRestart, map[string]dbus.Variant{
			"label": dbus.MakeVariant("重启水冷屏服务"), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{menuSvcStop, map[string]dbus.Variant{
			"label": dbus.MakeVariant("停止水冷屏服务"), "enabled": dbus.MakeVariant(lcdActive), "visible": dbus.MakeVariant(true),
		}},
		{menuSvcAutostart, map[string]dbus.Variant{
			"label": dbus.MakeVariant("登录自动启动水冷屏"), "toggle-type": dbus.MakeVariant("checkmark"),
			"toggle-state": dbus.MakeVariant(radio(lcdEnabled)), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
		{4, map[string]dbus.Variant{"type": dbus.MakeVariant("separator"), "visible": dbus.MakeVariant(true)}},
		{menuQuit, map[string]dbus.Variant{
			"label": dbus.MakeVariant("退出托盘"), "enabled": dbus.MakeVariant(true), "visible": dbus.MakeVariant(true),
		}},
	}
}

func (s *Service) menuSpecMap() map[int32]map[string]dbus.Variant {
	items := s.menuItems()
	out := make(map[int32]map[string]dbus.Variant, len(items))
	for _, it := range items {
		out[it.id] = it.props
	}
	return out
}

func (s *Service) buildMenuLayout() (uint32, MenuLayout) {
	items := s.menuItems()
	children := make([]dbus.Variant, 0, len(items))
	for _, it := range items {
		children = append(children, dbus.MakeVariant(MenuLayout{
			ID:       it.id,
			Props:    it.props,
			Children: []dbus.Variant{},
		}))
	}
	s.mu.Lock()
	rev := s.menuRevision
	s.mu.Unlock()
	return rev, MenuLayout{
		ID:       0,
		Props:    map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")},
		Children: children,
	}
}

func (s *Service) handleMenuClick(id int32) {
	switch id {
	case menuOpen:
		go s.ensureWebAndOpen()
	case menuStyleLogo:
		go s.setStyle("logo_carousel")
	case menuStyleCockpit:
		go s.setStyle("dual_arc_cockpit")
	case menuStyleCyber:
		go s.setStyle("cyber_hud_grid")
	case menuStyleCustom:
		go s.setStyle("custom")
	case menuSvcStart:
		go s.controlLCD("start")
	case menuSvcRestart:
		go s.controlLCD("restart")
	case menuSvcStop:
		go s.controlLCD("stop")
	case menuSvcAutostart:
		s.mu.Lock()
		enabled := s.lcdEnabled
		s.mu.Unlock()
		if enabled {
			go s.controlLCD("disable")
		} else {
			go s.controlLCD("enable")
		}
	case menuQuit:
		if s.cancel != nil {
			s.cancel()
		}
	}
}

func (s *Service) setStyle(style string) {
	if _, err := config.Save(s.configPath, map[string]any{"style": style}, false); err != nil {
		log.Printf("[WARNING] 切换样式写入 config.json 失败：%v", err)
	}
	s.pollOnce()
}

func (s *Service) controlLCD(action string) {
	_, _ = service.Control(service.LCDService, action)
	s.pollOnce()
}

func (s *Service) webHealthy() bool {
	resp, err := s.httpCli.Get(s.baseURL + "/api/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *Service) ensureWebAndOpen() {
	if !s.webHealthy() {
		s.webMu.Lock()
		exe, err := os.Executable()
		if err != nil {
			exe = filepath.Join(s.projectRoot, "bin", "sama-lcd")
		}
		cmd := exec.Command(exe, "web", "--host", s.host, "--port", fmt.Sprintf("%d", s.port), "--idle-timeout", "30")
		cmd.Dir = s.projectRoot
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			log.Printf("[WARNING] 按需启动管理后台失败：%v", err)
			s.webMu.Unlock()
			return
		}
		s.webCmd = cmd
		go func(c *exec.Cmd) { _ = c.Wait() }(cmd)
		s.webMu.Unlock()

		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if s.webHealthy() {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	web.OpenManagerWindow(s.baseURL)
}

func (s *Service) stopManagedWeb() {
	s.webMu.Lock()
	cmd := s.webCmd
	s.webCmd = nil
	s.webMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
}

func (s *Service) registerWithWatcher() {
	if s.conn == nil {
		return
	}
	obj := s.conn.Object(watcherBus, watcherPath)
	if err := obj.Call(watcherIface+".RegisterStatusNotifierItem", 0, s.busName).Err; err != nil {
		log.Printf("[WARNING] 注册 StatusNotifierItem 暂未成功（等待状态栏就绪）：%v", err)
		return
	}
	log.Printf("[INFO] 已向 StatusNotifierWatcher 注册 Go 托盘图标：%s", s.busName)
}

func (s *Service) pollOnce() {
	cfg := config.Load(s.configPath)
	st, _ := service.GetStatus(service.LCDService)

	newStatus := "stopped"
	svcText := "未运行"
	if st.Active {
		newStatus = "active"
		svcText = "运行中"
	} else if st.ActiveState == "failed" {
		newStatus = "failed"
		svcText = "异常"
	}

	styleNames := map[string]string{
		"logo_carousel":    "品牌徽标轮播",
		"dual_arc_cockpit": "双弧仪表驾驶舱",
		"cyber_hud_grid":   "赛博四象限矩阵",
		"custom":           "自定义 DIY",
	}
	styleLabel := styleNames[cfg.Style]
	if styleLabel == "" {
		styleLabel = cfg.Style
	}
	newTip := fmt.Sprintf("状态：%s ｜ 样式：%s\n左键打开管理页面 · 右键快捷切样式/控服务", svcText, styleLabel)

	s.mu.Lock()
	iconChanged := newStatus != s.statusKey
	menuChanged := st.Active != s.lcdActive || st.Enabled != s.lcdEnabled || cfg.Style != s.activeStyle
	tipChanged := newTip != s.tooltipBody

	if iconChanged {
		s.statusKey = newStatus
		s.iconPixmaps = BuildIconPixmaps(newStatus)
	}
	s.lcdActive = st.Active
	s.lcdEnabled = st.Enabled
	s.activeStyle = cfg.Style
	s.tooltipBody = newTip
	if menuChanged {
		s.menuRevision++
	}
	rev := s.menuRevision
	pix := s.iconPixmaps
	s.mu.Unlock()

	if s.conn == nil {
		return
	}
	if iconChanged && s.sniProp != nil {
		s.sniProp.SetMust(sniIface, "IconPixmap", pix)
		_ = s.conn.Emit(sniObjectPath, sniIface+".NewIcon")
	}
	if tipChanged && s.sniProp != nil {
		s.sniProp.SetMust(sniIface, "ToolTip", ToolTip{
			IconName:    "",
			IconPixmaps: []IconPixmap{},
			Title:       "SAMA XW360W 水冷屏",
			Description: newTip,
		})
		_ = s.conn.Emit(sniObjectPath, sniIface+".NewToolTip")
	}
	if menuChanged {
		_ = s.conn.Emit(menuObjectPath, menuIface+".LayoutUpdated", rev, int32(0))
	}
}

func Run(ctx context.Context, projectRoot, host string, port int) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	s := New(projectRoot, host, port)
	s.cancel = cancel
	defer s.stopManagedWeb()

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("连接 Session D-Bus 失败：%w", err)
	}
	defer conn.Close()
	s.conn = conn

	reply, err := conn.RequestName(s.busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("申请 D-Bus 名称 %s 失败：%v", s.busName, err)
	}

	if err := conn.Export(sniMethods{s: s}, sniObjectPath, sniIface); err != nil {
		return err
	}
	if err := conn.Export(introspect.Introspectable(sniIntrospectXML), sniObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	sniPropsSpec := map[string]map[string]*prop.Prop{
		sniIface: {
			"Category":            {Value: "Hardware"},
			"Id":                  {Value: "sama-xw360w-lcd"},
			"Title":               {Value: "SAMA XW360W 水冷屏"},
			"Status":              {Value: "Active"},
			"WindowId":            {Value: int32(0)},
			"IconName":            {Value: ""},
			"IconPixmap":          {Value: s.iconPixmaps},
			"OverlayIconName":     {Value: ""},
			"OverlayIconPixmap":   {Value: []IconPixmap{}},
			"AttentionIconName":   {Value: ""},
			"AttentionIconPixmap": {Value: []IconPixmap{}},
			"AttentionMovieName":  {Value: ""},
			"ToolTip": {Value: ToolTip{
				IconName:    "",
				IconPixmaps: []IconPixmap{},
				Title:       "SAMA XW360W 水冷屏",
				Description: s.tooltipBody,
			}},
			"ItemIsMenu": {Value: false},
			"Menu":       {Value: menuObjectPath},
		},
	}
	sniProps, err := prop.Export(conn, sniObjectPath, sniPropsSpec)
	if err != nil {
		return err
	}
	s.sniProp = sniProps

	if err := conn.Export(menuMethods{s: s}, menuObjectPath, menuIface); err != nil {
		return err
	}
	if err := conn.Export(introspect.Introspectable(menuIntrospectXML), menuObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	menuPropsSpec := map[string]map[string]*prop.Prop{
		menuIface: {
			"Version":       {Value: uint32(3)},
			"TextDirection": {Value: "ltr"},
			"Status":        {Value: "normal"},
			"IconThemePath": {Value: []string{}},
		},
	}
	if _, err := prop.Export(conn, menuObjectPath, menuPropsSpec); err != nil {
		return err
	}

	// Re-register automatically whenever StatusNotifierWatcher restarts (e.g. Quickshell/Waybar reload).
	_ = conn.AddMatchSignal(
		dbus.WithMatchObjectPath("/org/freedesktop/DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherBus),
	)
	sigCh := make(chan *dbus.Signal, 8)
	conn.Signal(sigCh)

	s.pollOnce()
	s.registerWithWatcher()
	debug.FreeOSMemory()
	log.Printf("[INFO] SAMA XW360W Go 系统托盘服务已启动（按需管理地址：%s）", s.baseURL)

	ticker := time.NewTicker(6 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Printf("[INFO] Go 系统托盘服务已退出")
			return nil
		case sig := <-sigCh:
			if sig != nil && len(sig.Body) >= 3 {
				if newOwner, ok := sig.Body[2].(string); ok && newOwner != "" {
					s.registerWithWatcher()
				}
			}
		case <-ticker.C:
			s.pollOnce()
		}
	}
}
