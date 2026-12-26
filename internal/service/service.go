package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"sama-xw360w-lcd/internal/discovery"
)

const (
	LCDService  = "sama-xw360w-lcd.service"
	TrayService = "sama-xw360w-lcd-tray.service"
)

var (
	AllowedServices = []string{LCDService, TrayService}
	AllowedActions  = []string{"start", "stop", "restart", "enable", "disable"}
)

type Status struct {
	Unit          string  `json:"unit"`
	Installed     bool    `json:"installed"`
	Active        bool    `json:"active"`
	ActiveState   string  `json:"active_state"`
	SubState      string  `json:"sub_state"`
	Enabled       bool    `json:"enabled"`
	UnitFileState string  `json:"unit_file_state"`
	MainPID       *int    `json:"main_pid"`
	StartedAt     string  `json:"started_at"`
	Error         *string `json:"error"`
}

type ControlResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Status  Status `json:"status"`
}

type LogsResult struct {
	OK    bool     `json:"ok"`
	Lines []string `json:"lines"`
	Error *string  `json:"error"`
}

func allowed(list []string, val string) bool {
	for _, x := range list {
		if x == val {
			return true
		}
	}
	return false
}

func systemdUserDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "systemd", "user")
}

func runCmd(timeout time.Duration, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return outBuf.String(), errBuf.String(), ee.ExitCode(), nil
		}
		return outBuf.String(), errBuf.String(), -1, err
	}
	return outBuf.String(), errBuf.String(), 0, nil
}

func GetStatus(unit string) (Status, error) {
	if !allowed(AllowedServices, unit) {
		return Status{}, fmt.Errorf("不支持的服务单元：%s", unit)
	}
	unitFile := filepath.Join(systemdUserDir(), unit)
	_, lerr := os.Lstat(unitFile)
	info := Status{
		Unit:          unit,
		Installed:     lerr == nil,
		ActiveState:   "unknown",
		SubState:      "unknown",
		UnitFileState: "unknown",
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		msg := "未检测到 systemctl"
		info.Error = &msg
		return info, nil
	}
	stdout, stderr, code, err := runCmd(
		5*time.Second,
		"systemctl", "--user", "show", unit, "--no-pager",
		"--property=LoadState,ActiveState,SubState,UnitFileState,MainPID,ActiveEnterTimestamp",
	)
	if err != nil {
		msg := err.Error()
		info.Error = &msg
		return info, nil
	}
	props := map[string]string{}
	for _, line := range strings.Split(stdout, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			props[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if props["LoadState"] == "loaded" {
		info.Installed = true
	}
	if v := props["ActiveState"]; v != "" {
		info.ActiveState = v
	} else {
		info.ActiveState = "inactive"
	}
	if v := props["SubState"]; v != "" {
		info.SubState = v
	} else {
		info.SubState = "dead"
	}
	info.Active = info.ActiveState == "active"
	if v := props["UnitFileState"]; v != "" {
		info.UnitFileState = v
	} else {
		info.UnitFileState = "disabled"
	}
	info.Enabled = info.UnitFileState == "enabled" || info.UnitFileState == "enabled-runtime" || info.UnitFileState == "static"
	if pid, perr := strconv.Atoi(props["MainPID"]); perr == nil && pid > 0 {
		info.MainPID = &pid
	}
	info.StartedAt = props["ActiveEnterTimestamp"]
	if code != 0 && strings.TrimSpace(stderr) != "" {
		msg := strings.TrimSpace(stderr)
		info.Error = &msg
	}
	return info, nil
}

func Control(unit, action string) (ControlResult, error) {
	if !allowed(AllowedServices, unit) {
		return ControlResult{}, fmt.Errorf("不支持的服务单元：%s", unit)
	}
	if !allowed(AllowedActions, action) {
		return ControlResult{}, fmt.Errorf("不支持的服务操作：%s", action)
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		st, _ := GetStatus(unit)
		return ControlResult{OK: false, Message: "系统未安装 systemctl", Status: st}, nil
	}
	stdout, stderr, code, err := runCmd(12*time.Second, "systemctl", "--user", action, unit)
	st, _ := GetStatus(unit)
	if err != nil {
		return ControlResult{OK: false, Message: err.Error(), Status: st}, nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = strings.TrimSpace(stdout)
	}
	if msg == "" {
		msg = fmt.Sprintf("%s 已执行 %s", unit, action)
	}
	return ControlResult{OK: code == 0, Message: msg, Status: st}, nil
}

func RenderUnitContent(unit, projectRoot string) (string, error) {
	root, err := filepath.Abs(projectRoot)
	if err != nil {
		root = projectRoot
	}
	switch unit {
	case LCDService:
		return fmt.Sprintf(`[Unit]
Description=SAMA XW360W LCD system monitor (Go core, presets & DIY dashboard)
After=graphical-session.target
PartOf=graphical-session.target

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=%s/run.sh run
KillSignal=SIGTERM
TimeoutStopSec=5

[Install]
WantedBy=graphical-session.target
`, root, root), nil
	case TrayService:
		return fmt.Sprintf(`[Unit]
Description=SAMA XW360W LCD system tray & management console
After=graphical-session.target
PartOf=graphical-session.target

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=%s/tray.sh
Restart=on-failure
RestartSec=3
KillSignal=SIGTERM
TimeoutStopSec=5

[Install]
WantedBy=graphical-session.target
`, root, root), nil
	default:
		return "", fmt.Errorf("不支持的服务单元：%s", unit)
	}
}

func InstallUserServices(projectRoot string) map[string]any {
	dir := systemdUserDir()
	_ = os.MkdirAll(dir, 0o755)
	written := []string{}
	for _, unit := range AllowedServices {
		content, err := RenderUnitContent(unit, projectRoot)
		if err != nil {
			continue
		}
		target := filepath.Join(dir, unit)
		if st, err := os.Lstat(target); err == nil && st.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(target)
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err == nil {
			written = append(written, target)
		}
	}
	reloaded := false
	msg := "服务文件已更新"
	if _, err := exec.LookPath("systemctl"); err == nil {
		_, stderr, code, rerr := runCmd(10*time.Second, "systemctl", "--user", "daemon-reload")
		if rerr != nil {
			msg = fmt.Sprintf("服务文件已写入，但 daemon-reload 异常：%v", rerr)
		} else if code != 0 && strings.TrimSpace(stderr) != "" {
			msg = fmt.Sprintf("服务文件已写入，但 daemon-reload 失败：%s", strings.TrimSpace(stderr))
		} else {
			reloaded = true
		}
	}
	statuses := map[string]Status{}
	for _, u := range AllowedServices {
		st, _ := GetStatus(u)
		statuses[u] = st
	}
	return map[string]any{
		"ok":       true,
		"reloaded": reloaded,
		"written":  written,
		"message":  msg,
		"services": statuses,
	}
}

func ReadLogs(unit string, lines int) (LogsResult, error) {
	if !allowed(AllowedServices, unit) {
		return LogsResult{}, fmt.Errorf("不支持的服务单元：%s", unit)
	}
	if lines < 10 {
		lines = 10
	} else if lines > 300 {
		lines = 300
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		msg := "未检测到 journalctl"
		return LogsResult{OK: false, Lines: []string{}, Error: &msg}, nil
	}
	stdout, stderr, code, err := runCmd(
		6*time.Second,
		"journalctl", "--user", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso",
	)
	if err != nil {
		msg := err.Error()
		return LogsResult{OK: false, Lines: []string{}, Error: &msg}, nil
	}
	var outLines []string
	if trimmed := strings.TrimRight(stdout, "\n"); trimmed != "" {
		outLines = strings.Split(trimmed, "\n")
	} else {
		outLines = []string{}
	}
	var errPtr *string
	if s := strings.TrimSpace(stderr); s != "" {
		errPtr = &s
	}
	return LogsResult{OK: code == 0, Lines: outLines, Error: errPtr}, nil
}

func InspectHardware() map[string]any {
	displayInfo := map[string]any{"connected": false, "detail": ""}
	dev, err := discovery.Inspect()
	if err == nil {
		perm := "权限不足"
		if dev.Readable && dev.Writable {
			perm = "可读写"
		}
		displayInfo = map[string]any{
			"connected": true,
			"link":      dev.Link,
			"target":    dev.Target,
			"readable":  dev.Readable,
			"writable":  dev.Writable,
			"detail":    fmt.Sprintf("%s (%s)", filepath.Base(dev.Target), perm),
		}
	} else {
		displayInfo = map[string]any{
			"connected": false,
			"sleeping":  errors.Is(err, discovery.ErrDeviceUnavailable),
			"detail":    err.Error(),
		}
	}

	wakeInfo := map[string]any{"present": false}
	if wake := discovery.InspectWake(); wake != nil {
		wakeInfo = map[string]any{
			"present":  true,
			"target":   wake.Target,
			"readable": wake.Readable,
			"writable": wake.Writable,
		}
	}
	return map[string]any{"display": displayInfo, "wake": wakeInfo}
}
