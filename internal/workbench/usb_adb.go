package workbench

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// This endpoint implements only a single physical device's ADB client protocol.
// The real Mac ADB daemon stays private, including pairing and port forwarding.
type usbTarget struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Serial     string `json:"-"`
	Transport  uint64 `json:"-"`
	DevicePath string `json:"-"`
}

var usbSerialName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func readADBFrame(r io.Reader) (string, error) {
	var header [4]byte
	if _, e := io.ReadFull(r, header[:]); e != nil {
		return "", e
	}
	n, e := strconv.ParseUint(string(header[:]), 16, 16)
	if e != nil || n == 0 {
		return "", fmt.Errorf("invalid ADB message size")
	}
	buf := make([]byte, int(n))
	_, e = io.ReadFull(r, buf)
	return string(buf), e
}
func writeADBFrame(w io.Writer, s string) error {
	_, e := fmt.Fprintf(w, "%04x%s", len(s), s)
	return e
}
func adbFail(w io.Writer, s string) { io.WriteString(w, "FAIL"); writeADBFrame(w, s) }
func adbStatus(r io.Reader) error {
	var res [4]byte
	_, e := io.ReadFull(r, res[:])
	if e != nil {
		return e
	}
	if string(res[:]) != "OKAY" {
		return fmt.Errorf("Mac ADB rejected this operation")
	}
	return nil
}
func dialHostADB(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, e := d.DialContext(ctx, "tcp4", "127.0.0.1:5037")
	if e == nil {
		c.SetDeadline(time.Now().Add(5 * time.Second))
	}
	return c, e
}
func adbQuery(ctx context.Context, service string) (string, error) {
	c, e := dialHostADB(ctx)
	if e != nil {
		return "", e
	}
	defer c.Close()
	if e = writeADBFrame(c, service); e != nil {
		return "", e
	}
	if e = adbStatus(c); e != nil {
		return "", e
	}
	// An empty device list is a valid zero-length frame.
	var hdr [4]byte
	if _, e = io.ReadFull(c, hdr[:]); e != nil {
		return "", e
	}
	n, e := strconv.ParseUint(string(hdr[:]), 16, 16)
	if e != nil {
		return "", e
	}
	buf := make([]byte, n)
	_, e = io.ReadFull(c, buf)
	return string(buf), e
}
func parseUSBPhones(list string) []usbTarget {
	var out []usbTarget
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "device" || !usbSerialName.MatchString(fields[0]) || strings.HasPrefix(fields[0], "emulator-") {
			continue
		}
		serial := fields[0]
		model := serial
		var transport uint64
		var usb string
		for _, f := range fields[2:] {
			if v, ok := strings.CutPrefix(f, "model:"); ok {
				model = v
			}
			if v, ok := strings.CutPrefix(f, "usb:"); ok {
				usb = v
			}
			if v, ok := strings.CutPrefix(f, "transport_id:"); ok {
				transport, _ = strconv.ParseUint(v, 10, 64)
			}
		}
		if usb != "" && transport > 0 {
			out = append(out, usbTarget{ID: fmt.Sprintf("adb-%d-%s", transport, serial), Label: model + " · " + serial, Kind: "adb", Serial: serial, Transport: transport, DevicePath: usb})
		}
	}
	return out
}
func limitedDeviceService(s string) bool {
	if strings.ContainsRune(s, '\x00') && !strings.HasPrefix(s, "abb_exec:") && !strings.HasPrefix(s, "abb:") {
		return false
	}
	for _, p := range []string{"shell:", "shell,v2:", "shell,v2,raw:", "shell,v2,TERM=", "exec:", "sync:", "abb_exec:", "abb:", "framebuffer:", "jdwp:", "track-jdwp", "reboot:"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
func serveDeviceADB(ctx context.Context, client net.Conn, d usbTarget, dial func(context.Context) (net.Conn, error)) {
	defer client.Close()
	stopClient := context.AfterFunc(ctx, func() { client.Close() })
	defer stopClient()
	client.SetDeadline(time.Now().Add(10 * time.Second))
	req, e := readADBFrame(client)
	if e != nil {
		return
	}
	query := func(value string) { io.WriteString(client, "OKAY"); writeADBFrame(client, value) }
	tid := strconv.FormatUint(d.Transport, 10)
	switch req {
	case "host:version":
		query("0029")
		return
	case "host:devices":
		query(d.Serial + "\tdevice\n")
		return
	case "host:devices-l":
		query(fmt.Sprintf("%s device usb:%s transport_id:%d\n", d.Serial, d.DevicePath, d.Transport))
		return
	}
	devicePrefix := "host-serial:" + d.Serial + ":"
	idPrefix := "host-transport-id:" + tid + ":"
	var verb string
	for _, prefix := range []string{devicePrefix, idPrefix, "host-usb:", "host:"} {
		if strings.HasPrefix(req, prefix) {
			verb = strings.TrimPrefix(req, prefix)
			break
		}
	}
	switch verb {
	case "features", "host-features":
		// Advertise only capabilities available through this bounded adapter.
		v, err := adbQuery(ctx, idPrefix+"features")
		if err != nil {
			adbFail(client, "device unavailable")
			return
		}
		allowed := map[string]bool{"shell_v2": true, "cmd": true, "abb": true, "abb_exec": true, "stat_v2": true, "ls_v2": true, "sendrecv_v2": true, "sendrecv_v2_brotli": true, "sendrecv_v2_lz4": true, "sendrecv_v2_zstd": true}
		var result []string
		for _, k := range strings.Split(strings.TrimSpace(v), ",") {
			if allowed[k] {
				result = append(result, k)
			}
		}
		query(strings.Join(result, ","))
		return
	case "get-state":
		query("device")
		return
	case "get-serialno":
		query(d.Serial)
		return
	case "get-devpath":
		query("usb:" + d.DevicePath)
		return
	}
	tport := false
	switch req {
	case "host:tport:any", "host:tport:usb", "host:tport:serial:" + d.Serial:
		tport = true
	case "host:transport-any", "host:transport-usb", "host:transport:" + d.Serial, "host:transport-id:" + tid:
	default:
		adbFail(client, "only the authorized USB device is available")
		return
	}
	upstream, e := dial(ctx)
	if e != nil {
		adbFail(client, "USB device disconnected")
		return
	}
	defer upstream.Close()
	stop := context.AfterFunc(ctx, func() { upstream.Close() })
	defer stop()
	if writeADBFrame(upstream, "host:transport-id:"+tid) != nil || adbStatus(upstream) != nil {
		adbFail(client, "USB device disconnected")
		return
	}
	io.WriteString(client, "OKAY")
	if tport {
		binary.Write(client, binary.LittleEndian, d.Transport)
	}
	req, e = readADBFrame(client)
	if e != nil {
		return
	}
	if !limitedDeviceService(req) {
		adbFail(client, "this operation is outside the device grant")
		return
	}
	if writeADBFrame(upstream, req) != nil || adbStatus(upstream) != nil {
		adbFail(client, "device service unavailable")
		return
	}
	io.WriteString(client, "OKAY")
	client.SetDeadline(time.Time{})
	upstream.SetDeadline(time.Time{})
	copied := make(chan struct{})
	go func() {
		io.Copy(upstream, client)
		if w, ok := upstream.(interface{ CloseWrite() error }); ok {
			w.CloseWrite()
		}
		close(copied)
	}()
	io.Copy(client, upstream)
	client.Close()
	upstream.Close()
	<-copied
}
