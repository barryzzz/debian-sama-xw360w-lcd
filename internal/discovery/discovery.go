package discovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	DeviceLink = "/dev/serial/by-id/usb-Android_Android_20080411-if00"
	WakeLink   = "/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00"
)

var (
	ExpectedDisplay = map[string]string{
		"idVendor":  "1d6b",
		"idProduct": "0121",
		"serial":    "20080411",
	}
	ExpectedWake = map[string]string{
		"idVendor":  "1a86",
		"idProduct": "ca21",
		"serial":    "ct21inch",
	}

	ErrDeviceMismatch    = errors.New("device identity mismatch")
	ErrDeviceUnavailable = errors.New("device temporarily unavailable")
)

type Device struct {
	Link     string
	Target   string
	USBPath  string
	Readable bool
	Writable bool
}

func inspectLink(link string, expected map[string]string) (*Device, error) {
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return nil, fmt.Errorf("%w: 指定设备链接不存在：%s", ErrDeviceUnavailable, link)
	}
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return nil, fmt.Errorf("%w: 目标设备暂不可用：%v", ErrDeviceUnavailable, err)
	}
	base := filepath.Base(target)
	if !strings.HasPrefix(base, "ttyACM") {
		return nil, fmt.Errorf("%w: 链接目标异常：%s", ErrDeviceMismatch, target)
	}

	sysTTY := filepath.Join("/sys/class/tty", base, "device")
	iface, err := filepath.EvalSymlinks(sysTTY)
	if err != nil {
		return nil, fmt.Errorf("%w: 无法从 sysfs 核实目标设备：%v", ErrDeviceMismatch, err)
	}

	ifaceNumBytes, err := os.ReadFile(filepath.Join(iface, "bInterfaceNumber"))
	if err != nil {
		return nil, fmt.Errorf("%w: 无法读取 bInterfaceNumber：%v", ErrDeviceMismatch, err)
	}
	if strings.ToLower(strings.TrimSpace(string(ifaceNumBytes))) != "00" {
		return nil, fmt.Errorf("%w: 目标不是 USB 接口 00", ErrDeviceMismatch)
	}

	driverPath, err := filepath.EvalSymlinks(filepath.Join(iface, "driver"))
	if err != nil {
		return nil, fmt.Errorf("%w: 无法读取驱动：%v", ErrDeviceMismatch, err)
	}
	if filepath.Base(driverPath) != "cdc_acm" {
		return nil, fmt.Errorf("%w: 驱动不匹配：%s", ErrDeviceMismatch, filepath.Base(driverPath))
	}

	usbDir := ""
	cur := filepath.Dir(iface)
	for cur != "/" && cur != "." {
		if _, err := os.Stat(filepath.Join(cur, "idVendor")); err == nil {
			usbDir = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if usbDir == "" {
		return nil, fmt.Errorf("%w: 无法从 sysfs 定位父级 USB 设备", ErrDeviceMismatch)
	}

	found := make(map[string]string, len(expected))
	for key, want := range expected {
		raw, err := os.ReadFile(filepath.Join(usbDir, key))
		if err != nil {
			return nil, fmt.Errorf("%w: 无法读取 USB 属性 %s：%v", ErrDeviceMismatch, key, err)
		}
		val := strings.ToLower(strings.TrimSpace(string(raw)))
		found[key] = val
		if val != want {
			return nil, fmt.Errorf("%w: USB 身份不匹配：%v", ErrDeviceMismatch, found)
		}
	}

	readable := unix.Access(target, unix.R_OK) == nil
	writable := unix.Access(target, unix.W_OK) == nil
	return &Device{
		Link:     link,
		Target:   target,
		USBPath:  usbDir,
		Readable: readable,
		Writable: writable,
	}, nil
}

// Inspect verifies and returns the SAMA XW360W display serial interface.
func Inspect() (*Device, error) {
	return inspectLink(DeviceLink, ExpectedDisplay)
}

// InspectWake returns the verified companion CT21INCH wake MCU if present.
func InspectWake() *Device {
	dev, err := inspectLink(WakeLink, ExpectedWake)
	if err != nil {
		return nil
	}
	return dev
}
