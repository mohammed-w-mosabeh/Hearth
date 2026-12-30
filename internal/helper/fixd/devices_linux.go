package fixd

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Hardware is Devices on the running system.
type Hardware struct {
	// Bus opens the system bus; default dbusx.SystemBus.
	Bus func(ctx context.Context) (dbusx.Bus, func(), error)
}

var nodeRE = lazyre.New(`^(video|event)[0-9]{1,4}$`)

func clock(id int32) time.Duration {
	var ts unix.Timespec
	_ = unix.ClockGettime(id, &ts)
	return time.Duration(ts.Nano())
}

// slept is how long the machine has been asleep since it started: the
// boot clock counts sleep, the monotonic one does not.
func slept() time.Duration { return clock(unix.CLOCK_BOOTTIME) - clock(unix.CLOCK_MONOTONIC) }

// Sleep suspends through logind, which asks nobody (the caller is root)
// but respects what inhibits sleep. The alarm is a timer of this process
// (CAP_WAKE_ALARM), so it goes when the process does; it repeats, in case
// the machine takes long to fall asleep and would miss the first one.
func (h Hardware) Sleep(ctx context.Context, wake time.Duration) (time.Duration, error) {
	fd, err := unix.TimerfdCreate(unix.CLOCK_BOOTTIME_ALARM, unix.TFD_CLOEXEC|unix.TFD_NONBLOCK)
	if err != nil {
		return 0, fmt.Errorf("alarm timer: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	every := unix.NsecToTimespec(int64(wake))
	if err := unix.TimerfdSettime(fd, 0, &unix.ItimerSpec{Interval: every, Value: every}, nil); err != nil {
		return 0, fmt.Errorf("alarm timer: %w", err)
	}
	open := h.Bus
	if open == nil {
		open = (&Live{}).bus
	}
	bus, done, err := open(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	before := slept()
	const login = "org.freedesktop.login1"
	// 1 is SD_LOGIND_ROOT_CHECK_INHIBITORS: without it root would sleep
	// through a program that asked to stay awake.
	if err := bus.Call(ctx, login, "/org/freedesktop/login1", login+".Manager.SuspendWithFlags", nil, uint64(1)); err != nil {
		if n := dbusx.ErrorName(err); n == "org.freedesktop.login1.OperationInProgress" || n == "org.freedesktop.DBus.Error.AccessDenied" ||
			n == "org.freedesktop.login1.BlockedByInhibitorLock" || n == "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired" {
			return 0, ErrInhibited
		}
		return 0, err
	}
	// The monotonic clock stands still during sleep, so this waits about
	// as long as it takes to fall asleep and to wake.
	const settle = 3 * time.Second
	end := clock(unix.CLOCK_MONOTONIC) + wake*3/2
	for clock(unix.CLOCK_MONOTONIC) < end {
		if d := slept() - before; d > time.Second {
			// Back. Devices and the log need a moment.
			return d, wait(ctx, settle)
		}
		if err := wait(ctx, 250*time.Millisecond); err != nil {
			return 0, err
		}
	}
	return 0, ErrNeverSlept
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// --- evdev ------------------------------------------------------------------

const inputEventSize = 24 // struct input_event on 64-bit: two longs, type, code, value

func (Hardware) Listen(ctx context.Context, names []string, fn func(string, InputEvent) bool) error {
	var fds []unix.PollFd
	defer func() {
		for _, f := range fds {
			_ = unix.Close(int(f.Fd))
		}
	}()
	var open []string
	var first error
	for _, n := range names {
		if !nodeRE.MatchString(n) {
			continue
		}
		fd, err := unix.Open("/dev/input/"+n, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			first = errors.Join(first, fmt.Errorf("%s: %w", n, err))
			continue
		}
		fds = append(fds, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN}) // #nosec G115 -- a file descriptor
		open = append(open, n)
	}
	if len(fds) == 0 && first != nil {
		return first
	}
	start := time.Now()
	buf := make([]byte, 64*inputEventSize)
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 200)
		if err != nil && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("poll: %w", err)
		}
		if n <= 0 {
			continue
		}
		for i := range fds {
			if fds[i].Revents == 0 {
				continue
			}
			got, err := unix.Read(int(fds[i].Fd), buf)
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil || got < inputEventSize {
				fds[i].Events = 0 // unplugged
				if fds[i].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
					return fmt.Errorf("%s went away", open[i])
				}
				continue
			}
			at := time.Since(start)
			for b := buf[:got]; len(b) >= inputEventSize; b = b[inputEventSize:] {
				// #nosec G115 -- the value is signed in the kernel's struct
				e := InputEvent{Type: binary.NativeEndian.Uint16(b[16:]), Code: binary.NativeEndian.Uint16(b[18:]),
					Value: int32(binary.NativeEndian.Uint32(b[20:])), At: at}
				if !fn(open[i], e) {
					return nil
				}
			}
		}
	}
	return nil
}

// --- V4L2 ---------------------------------------------------------------------

// Request numbers and struct sizes of videodev2.h on 64-bit machines.
const (
	vidiocQuerycap  = 0x80685600
	vidiocSFmt      = 0xc0d05605
	vidiocReqbufs   = 0xc0145608
	vidiocQuerybuf  = 0xc0585609
	vidiocQbuf      = 0xc058560f
	vidiocDqbuf     = 0xc0585611
	vidiocStreamon  = 0x40045612
	vidiocStreamoff = 0x40045613

	bufCapture = 1 // V4L2_BUF_TYPE_VIDEO_CAPTURE
	memoryMmap = 1
	fieldAny   = 0

	capVideoCapture = 0x1
	capDeviceCaps   = 0x80000000

	pixYUYV = 'Y' | 'U'<<8 | 'Y'<<16 | 'V'<<24
	pixMJPG = 'M' | 'J'<<8 | 'P'<<16 | 'G'<<24
	pixJPEG = 'J' | 'P'<<8 | 'E'<<16 | 'G'<<24
	pixNV12 = 'N' | 'V'<<8 | '1'<<16 | '2'<<24
	pixYU12 = 'Y' | 'U'<<8 | '1'<<16 | '2'<<24
)

// warmFrames lets the exposure settle before the picture that counts.
const warmFrames = 15

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		if e == unix.EINTR {
			continue
		}
		if e != 0 {
			return e
		}
		return nil
	}
}

func (Hardware) Frame(ctx context.Context, node string) (image.Image, error) {
	if !nodeRE.MatchString(node) {
		return nil, errors.New("bad node")
	}
	fd, err := unix.Open("/dev/"+node, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	le := binary.NativeEndian

	var cp [104]byte
	if err := ioctl(fd, vidiocQuerycap, unsafe.Pointer(&cp)); err != nil { // #nosec G103 -- ioctl on a struct of the kernel's size
		return nil, fmt.Errorf("query: %w", err)
	}
	caps := le.Uint32(cp[84:])
	if caps&capDeviceCaps != 0 {
		caps = le.Uint32(cp[88:])
	}
	if caps&capVideoCapture == 0 {
		return nil, ErrNoFormat
	}

	var pix, w, h, stride uint32
	for _, want := range []uint32{pixYUYV, pixMJPG, pixNV12, pixYU12} {
		// struct v4l2_format: type, 4 bytes of padding, v4l2_pix_format.
		var f [26]uint64                                         // 208 bytes, aligned
		b := unsafe.Slice((*byte)(unsafe.Pointer(&f)), len(f)*8) // #nosec G103 -- the bytes of f
		le.PutUint32(b[0:], bufCapture)
		le.PutUint32(b[8:], 640)
		le.PutUint32(b[12:], 480)
		le.PutUint32(b[16:], want)
		le.PutUint32(b[20:], fieldAny)
		if err := ioctl(fd, vidiocSFmt, unsafe.Pointer(&f)); err != nil { // #nosec G103 -- as above
			if errors.Is(err, unix.EBUSY) {
				return nil, errors.New("another program is using it")
			}
			continue
		}
		if got := le.Uint32(b[16:]); got == want || want == pixMJPG && got == pixJPEG {
			pix, w, h, stride = want, le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint32(b[24:])
			break
		}
	}
	if pix == 0 || w == 0 || h == 0 || w > 8192 || h > 8192 {
		return nil, ErrNoFormat
	}

	var rb [5]uint32 // struct v4l2_requestbuffers
	rb[0], rb[1], rb[2] = 4, bufCapture, memoryMmap
	if err := ioctl(fd, vidiocReqbufs, unsafe.Pointer(&rb)); err != nil { // #nosec G103 -- as above
		if errors.Is(err, unix.EBUSY) {
			return nil, errors.New("another program is using it")
		}
		return nil, fmt.Errorf("buffers: %w", err)
	}
	bufs := make([][]byte, rb[0])
	defer func() {
		for _, b := range bufs {
			if b != nil {
				_ = unix.Munmap(b)
			}
		}
	}()
	// struct v4l2_buffer: index 0, type 4, bytesused 8, flags 12, field 16,
	// timestamp 24, timecode 40, sequence 56, memory 60, offset 64, length 72.
	type vbuf [11]uint64
	bytesOf := func(v *vbuf) []byte { return unsafe.Slice((*byte)(unsafe.Pointer(v)), len(v)*8) } // #nosec G103 -- the bytes of v
	for i := range bufs {
		var v vbuf
		b := bytesOf(&v)
		le.PutUint32(b[0:], uint32(i)) // #nosec G115 -- at most 32 buffers
		le.PutUint32(b[4:], bufCapture)
		le.PutUint32(b[60:], memoryMmap)
		if err := ioctl(fd, vidiocQuerybuf, unsafe.Pointer(&v)); err != nil { // #nosec G103 -- as above
			return nil, fmt.Errorf("buffers: %w", err)
		}
		m, err := unix.Mmap(fd, int64(le.Uint32(b[64:])), int(le.Uint32(b[72:])), unix.PROT_READ, unix.MAP_SHARED)
		if err != nil {
			return nil, fmt.Errorf("buffers: %w", err)
		}
		bufs[i] = m
		if err := ioctl(fd, vidiocQbuf, unsafe.Pointer(&v)); err != nil { // #nosec G103 -- as above
			return nil, fmt.Errorf("queue: %w", err)
		}
	}
	typ := uint32(bufCapture)
	if err := ioctl(fd, vidiocStreamon, unsafe.Pointer(&typ)); err != nil { // #nosec G103 -- as above
		return nil, fmt.Errorf("start: %w", err)
	}
	defer func() { _ = ioctl(fd, vidiocStreamoff, unsafe.Pointer(&typ)) }() // #nosec G103 -- as above

	var last error
	good := 0
	limit := time.Now().Add(10 * time.Second)
	for time.Now().Before(limit) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pf := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}} // #nosec G115 -- a file descriptor
		if n, err := unix.Poll(pf, 500); err != nil && !errors.Is(err, unix.EINTR) {
			return nil, fmt.Errorf("poll: %w", err)
		} else if n <= 0 {
			continue
		}
		var v vbuf
		b := bytesOf(&v)
		le.PutUint32(b[4:], bufCapture)
		le.PutUint32(b[60:], memoryMmap)
		if err := ioctl(fd, vidiocDqbuf, unsafe.Pointer(&v)); err != nil { // #nosec G103 -- as above
			if errors.Is(err, unix.EAGAIN) {
				continue
			}
			return nil, fmt.Errorf("picture: %w", err)
		}
		i, used := int(le.Uint32(b[0:])), int(le.Uint32(b[8:]))
		if i >= len(bufs) || used > len(bufs[i]) {
			return nil, errors.New("the driver answered nonsense")
		}
		if good++; good > warmFrames {
			img, err := decodeFrame(pix, int(w), int(h), int(stride), bufs[i][:used])
			if err == nil {
				return img, nil
			}
			last = err // a torn frame: try the next one
		}
		if err := ioctl(fd, vidiocQbuf, unsafe.Pointer(&v)); err != nil { // #nosec G103 -- as above
			return nil, fmt.Errorf("queue: %w", err)
		}
	}
	if last != nil {
		return nil, last
	}
	return nil, fmt.Errorf("no picture in 10 s: %w", os.ErrDeadlineExceeded)
}
