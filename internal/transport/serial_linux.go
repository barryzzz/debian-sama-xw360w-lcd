//go:build linux

package transport

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type SerialPort interface {
	io.ReadWriteCloser
	FlushInput() error
	ReadExactTimeout(n int, timeout time.Duration) ([]byte, error)
	ReadUpToTimeout(n int, timeout time.Duration) ([]byte, error)
	Rdev() (uint64, error)
}

type LinuxSerial struct {
	fd int
}

func OpenLinuxSerial(path string) (*LinuxSerial, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if err := configureTermios(fd); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &LinuxSerial{fd: fd}, nil
}

func configureTermios(fd int) error {
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("tcgets failed: %w", err)
	}
	// Raw 115200 8N1 with hardware RTS/CTS flow control (matches pyserial rtscts=True).
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON | unix.IXOFF | unix.IXANY
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CBAUD
	t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL | unix.CRTSCTS | unix.B115200
	t.Ispeed = unix.B115200
	t.Ospeed = unix.B115200
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 10

	if err := unix.IoctlSetTermios(fd, unix.TCSETS, t); err != nil {
		return fmt.Errorf("tcsets failed: %w", err)
	}
	return nil
}

func (s *LinuxSerial) Close() error {
	if s.fd < 0 {
		return nil
	}
	fd := s.fd
	s.fd = -1
	return unix.Close(fd)
}

func (s *LinuxSerial) FlushInput() error {
	if s.fd < 0 {
		return errors.New("serial port closed")
	}
	return unix.IoctlSetInt(s.fd, unix.TCFLSH, unix.TCIFLUSH)
}

func (s *LinuxSerial) Rdev() (uint64, error) {
	if s.fd < 0 {
		return 0, errors.New("serial port closed")
	}
	var st unix.Stat_t
	if err := unix.Fstat(s.fd, &st); err != nil {
		return 0, err
	}
	return uint64(st.Rdev), nil
}

func (s *LinuxSerial) Write(p []byte) (int, error) {
	if s.fd < 0 {
		return 0, errors.New("serial port closed")
	}
	total := 0
	deadline := time.Now().Add(3 * time.Second)
	for total < len(p) {
		n, err := unix.Write(s.fd, p[total:])
		if n > 0 {
			total += n
		}
		if err == nil {
			continue
		}
		if err == syscall.EINTR {
			continue
		}
		if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
			rem := time.Until(deadline)
			if rem <= 0 {
				return total, fmt.Errorf("serial write timeout (%d/%d bytes)", total, len(p))
			}
			fds := []unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLOUT}}
			_, perr := unix.Poll(fds, int(rem.Milliseconds())+1)
			if perr != nil && perr != syscall.EINTR {
				return total, perr
			}
			continue
		}
		return total, err
	}
	return total, nil
}

func (s *LinuxSerial) Read(p []byte) (int, error) {
	data, err := s.ReadUpToTimeout(len(p), time.Second)
	copy(p, data)
	return len(data), err
}

func (s *LinuxSerial) ReadExactTimeout(n int, timeout time.Duration) ([]byte, error) {
	if s.fd < 0 {
		return nil, errors.New("serial port closed")
	}
	buf := make([]byte, 0, n)
	tmp := make([]byte, n)
	deadline := time.Now().Add(timeout)
	for len(buf) < n {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		fds := []unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLIN}}
		ready, err := unix.Poll(fds, int(rem.Milliseconds())+1)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return buf, err
		}
		if ready == 0 {
			break
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return buf, errors.New("serial device hung up")
		}
		got, err := unix.Read(s.fd, tmp[:n-len(buf)])
		if got > 0 {
			buf = append(buf, tmp[:got]...)
		}
		if err != nil && err != syscall.EAGAIN && err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			return buf, err
		}
	}
	return buf, nil
}

func (s *LinuxSerial) ReadUpToTimeout(n int, timeout time.Duration) ([]byte, error) {
	if s.fd < 0 {
		return nil, errors.New("serial port closed")
	}
	buf := make([]byte, n)
	deadline := time.Now().Add(timeout)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, nil
		}
		fds := []unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLIN}}
		ready, err := unix.Poll(fds, int(rem.Milliseconds())+1)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return nil, err
		}
		if ready == 0 {
			return nil, nil
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return nil, errors.New("serial device hung up")
		}
		got, err := unix.Read(s.fd, buf)
		if got > 0 {
			return buf[:got], nil
		}
		if err != nil && err != syscall.EAGAIN && err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			return nil, err
		}
	}
}
