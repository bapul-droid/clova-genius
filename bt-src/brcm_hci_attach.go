package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
	"unsafe"
)

// Linux arm64 / asm-generic termios and HCI UART ioctl constants.
const (
	ioctlTCGETS          = 0x5401
	ioctlTCSETS          = 0x5402
	ioctlTCFLSH          = 0x540B
	ioctlTIOCSETD        = 0x5423
	ioctlHCIUARTSETPROTO = 0x400455c8

	tcioFlush = 2
	nHCI      = 15
	protoH4   = 0

	cbaudMask = 0x100f
	b115200   = 0x1002
	b921600   = 0x1007
	b1500000  = 0x100a
	b2000000  = 0x100b
	b3000000  = 0x100d

	cs8     = 0x30
	cread   = 0x80
	clocal  = 0x800
	crtscts = 0x80000000

	vTime = 5
	vMin  = 6
)

// struct termios on Linux arm64 (asm-generic/termbits.h)
type linuxTermios struct {
	Iflag  uint32
	Oflag  uint32
	Cflag  uint32
	Lflag  uint32
	Line   uint8
	Cc     [19]uint8
	Ispeed uint32
	Ospeed uint32
}

func baudFlag(baud int) (uint32, error) {
	switch baud {
	case 115200:
		return b115200, nil
	case 921600:
		return b921600, nil
	case 1500000:
		return b1500000, nil
	case 2000000:
		return b2000000, nil
	case 3000000:
		return b3000000, nil
	default:
		return 0, fmt.Errorf("unsupported baudrate: %d", baud)
	}
}

func setSerial(fd uintptr, baud int, flowControl bool) error {
	bf, err := baudFlag(baud)
	if err != nil {
		return err
	}
	var t linuxTermios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlTCGETS, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fmt.Errorf("TCGETS: %w", errno)
	}
	t.Iflag = 0
	t.Oflag = 0
	t.Lflag = 0
	t.Cflag = cs8 | cread | clocal | (bf & cbaudMask)
	if flowControl {
		t.Cflag |= crtscts
	}
	t.Ispeed = bf
	t.Ospeed = bf
	t.Cc[vMin] = 1
	t.Cc[vTime] = 0
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlTCSETS, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fmt.Errorf("TCSETS(%d): %w", baud, errno)
	}
	syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlTCFLSH, uintptr(tcioFlush))
	return nil
}

func readExactTimeout(f *os.File, buf []byte, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	got := 0
	fd := int(f.Fd())
	for got < len(buf) {
		rem := time.Until(deadline)
		if rem <= 0 {
			return fmt.Errorf("read timeout (%d/%d bytes)", got, len(buf))
		}
		var rfds syscall.FdSet
		rfds.Bits[fd/64] |= 1 << (uint(fd) % 64)
		tv := syscall.NsecToTimeval(rem.Nanoseconds())
		n, err := syscall.Select(fd+1, &rfds, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("select timeout (%d/%d bytes)", got, len(buf))
		}
		r, err := f.Read(buf[got:])
		if err != nil {
			return err
		}
		if r == 0 {
			return io.EOF
		}
		got += r
	}
	return nil
}

func hciCmd(f *os.File, opcode uint16, params []byte, timeout time.Duration) ([]byte, error) {
	pkt := make([]byte, 4+len(params))
	pkt[0] = 0x01
	binary.LittleEndian.PutUint16(pkt[1:3], opcode)
	pkt[3] = byte(len(params))
	copy(pkt[4:], params)
	if _, err := f.Write(pkt); err != nil {
		return nil, fmt.Errorf("write opcode 0x%04x: %w", opcode, err)
	}

	deadline := time.Now().Add(timeout)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, fmt.Errorf("timeout waiting cmd complete for 0x%04x", opcode)
		}
		var hdr [3]byte
		if err := readExactTimeout(f, hdr[:], rem); err != nil {
			return nil, fmt.Errorf("read evt hdr for 0x%04x: %w", opcode, err)
		}
		if hdr[0] != 0x04 {
			return nil, fmt.Errorf("unexpected H4 pkt type 0x%02x (expect 0x04)", hdr[0])
		}
		evtCode := hdr[1]
		plen := int(hdr[2])
		payload := make([]byte, plen)
		if plen > 0 {
			if err := readExactTimeout(f, payload, time.Until(deadline)); err != nil {
				return nil, fmt.Errorf("read evt payload for 0x%04x: %w", opcode, err)
			}
		}
		// Command Complete (0x0E): [num_hci_cmd_pkts, op_lo, op_hi, status, ...]
		if evtCode == 0x0E && len(payload) >= 4 {
			rspOp := binary.LittleEndian.Uint16(payload[1:3])
			if rspOp == opcode {
				if payload[3] != 0x00 {
					return payload, fmt.Errorf("opcode 0x%04x failed status=0x%02x", opcode, payload[3])
				}
				return payload, nil
			}
		}
	}
}

func uploadHCD(f *os.File, path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if _, err := hciCmd(f, 0xFC2E, nil, 3*time.Second); err != nil {
		return 0, fmt.Errorf("Download_Minidriver: %w", err)
	}
	time.Sleep(50 * time.Millisecond)

	off := 0
	count := 0
	for off < len(data) {
		if off+3 > len(data) {
			return count, fmt.Errorf("truncated HCD header at %d", off)
		}
		op := binary.LittleEndian.Uint16(data[off : off+2])
		plen := int(data[off+2])
		off += 3
		if off+plen > len(data) {
			return count, fmt.Errorf("truncated HCD payload at %d", off)
		}
		if _, err := hciCmd(f, op, data[off:off+plen], 3*time.Second); err != nil {
			return count, fmt.Errorf("HCD rec #%d (op=0x%04x): %w", count, op, err)
		}
		off += plen
		count++
	}
	return count, nil
}

func main() {
	dev := flag.String("dev", "/dev/ttyS1", "BT UART device")
	hcd := flag.String("hcd", "/etc/bluetooth/BCM4345C0.hcd", "Broadcom HCD firmware file")
	baud := flag.Int("baud", 921600, "Target UART baudrate (115200, 921600, 1500000, 2000000, 3000000)")
	rfkill := flag.String("rfkill", "/sys/class/rfkill/rfkill0/state", "rfkill state sysfs path")
	flow := flag.Bool("flow", true, "Enable hardware RTS/CTS flow control")
	probeOnly := flag.Bool("probe-only", false, "Only reset + load HCD + test baud + attach briefly then exit")
	flag.Parse()

	if *rfkill != "" {
		fmt.Printf("[BT-ATTACH] Resetting rfkill %s ...\n", *rfkill)
		_ = os.WriteFile(*rfkill, []byte("0\n"), 0644)
		time.Sleep(250 * time.Millisecond)
		if err := os.WriteFile(*rfkill, []byte("1\n"), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] WARN rfkill write 1: %v\n", err)
		}
		time.Sleep(350 * time.Millisecond)
	}

	f, err := os.OpenFile(*dev, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[BT-ATTACH] Open %s failed: %v\n", *dev, err)
		os.Exit(1)
	}
	defer f.Close()

	if err := setSerial(f.Fd(), 115200, *flow); err != nil {
		fmt.Fprintf(os.Stderr, "[BT-ATTACH] setSerial 115200 failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[BT-ATTACH] Sending initial HCI Reset on %s (115200, flow=%v) ...\n", *dev, *flow)
	var resetErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if _, resetErr = hciCmd(f, 0x0C03, nil, 2*time.Second); resetErr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if resetErr != nil {
		fmt.Fprintf(os.Stderr, "[BT-ATTACH] Initial HCI Reset failed: %v\n", resetErr)
		os.Exit(1)
	}
	fmt.Println("[BT-ATTACH] Initial HCI Reset OK!")

	if *hcd != "" {
		fmt.Printf("[BT-ATTACH] Uploading HCD %s ...\n", *hcd)
		t0 := time.Now()
		n, err := uploadHCD(f, *hcd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] HCD upload failed after %d records: %v\n", n, err)
			os.Exit(1)
		}
		fmt.Printf("[BT-ATTACH] HCD uploaded (%d records in %v), waiting chip boot ...\n", n, time.Since(t0).Round(time.Millisecond))
		time.Sleep(250 * time.Millisecond)
		syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlTCFLSH, uintptr(tcioFlush))
		if _, err := hciCmd(f, 0x0C03, nil, 3*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] Post-HCD HCI Reset failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("[BT-ATTACH] Post-HCD HCI Reset OK!")
	}

	if ver, err := hciCmd(f, 0x1001, nil, 2*time.Second); err == nil && len(ver) >= 12 {
		lmpSub := binary.LittleEndian.Uint16(ver[10:12])
		mfr := binary.LittleEndian.Uint16(ver[8:10])
		fmt.Printf("[BT-ATTACH] Chip Version: HCI=0x%02x Manufacturer=0x%04x LMP_Subver=0x%04x\n", ver[4], mfr, lmpSub)
	}
	if bd, err := hciCmd(f, 0x1009, nil, 2*time.Second); err == nil && len(bd) >= 10 {
		fmt.Printf("[BT-ATTACH] Chip BD_ADDR present (suffix :%02X:%02X)\n", bd[5], bd[4])
	}

	if *baud != 115200 {
		var p [6]byte
		binary.LittleEndian.PutUint32(p[2:6], uint32(*baud))
		fmt.Printf("[BT-ATTACH] Switching UART baudrate to %d ...\n", *baud)
		if _, err := hciCmd(f, 0xFC18, p[:], 2*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] Set baud %d failed: %v\n", *baud, err)
			os.Exit(1)
		}
		time.Sleep(50 * time.Millisecond)
		if err := setSerial(f.Fd(), *baud, *flow); err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] Host setSerial %d failed: %v\n", *baud, err)
			os.Exit(1)
		}
		time.Sleep(50 * time.Millisecond)
		if _, err := hciCmd(f, 0x0C03, nil, 2*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "[BT-ATTACH] Post-baud HCI Reset at %d failed: %v\n", *baud, err)
			os.Exit(1)
		}
		fmt.Printf("[BT-ATTACH] UART running cleanly at %d bps!\n", *baud)
	}

	ldisc := int32(nHCI)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlTIOCSETD, uintptr(unsafe.Pointer(&ldisc))); errno != 0 {
		fmt.Fprintf(os.Stderr, "[BT-ATTACH] TIOCSETD(N_HCI) failed: %v\n", errno)
		os.Exit(1)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlHCIUARTSETPROTO, uintptr(protoH4)); errno != 0 {
		fmt.Fprintf(os.Stderr, "[BT-ATTACH] HCIUARTSETPROTO(H4) failed: %v\n", errno)
		os.Exit(1)
	}
	fmt.Println("[BT-ATTACH] Kernel HCI UART H4 attached -> hci0 active!")

	if *probeOnly {
		time.Sleep(2 * time.Second)
		if entries, err := os.ReadDir("/sys/class/bluetooth"); err == nil {
			for _, e := range entries {
				fmt.Printf("[BT-ATTACH] Verified sysfs device: /sys/class/bluetooth/%s\n", e.Name())
			}
		}
		fmt.Println("[BT-ATTACH] Probe complete, detaching cleanly.")
		return
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	fmt.Println("[BT-ATTACH] Signal received, detaching hci0.")
}
