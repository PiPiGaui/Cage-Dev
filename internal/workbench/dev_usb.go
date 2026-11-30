package workbench

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed usbserial/bridge.py usbserial/pyserial.whl usbserial/LICENSE.txt
var serialFiles embed.FS

type usbLease struct {
	target usbTarget
	cancel context.CancelFunc
	done   chan struct{}
}
type devUSB struct {
	mu    sync.Mutex
	lease *usbLease
}

var ioSerialID = regexp.MustCompile(`<class IOSerialBSDClient, id (0x[0-9a-fA-F]+),`)
var ioCallout = regexp.MustCompile(`"IOCalloutDevice"\s*=\s*"(/dev/cu\.[^"/]+)"`)

func listMacUSB(ctx context.Context, startADB bool) []usbTarget {
	targets := []usbTarget{}
	list, e := adbQuery(ctx, "host:devices-l")
	if e != nil && startADB {
		home, _ := os.UserHomeDir()
		for _, bin := range []string{filepath.Join(home, "Library/Android/sdk/platform-tools/adb"), "/opt/homebrew/bin/adb", "/usr/local/bin/adb"} {
			if st, err := os.Stat(bin); err == nil && st.Mode().IsRegular() {
				cmd := exec.CommandContext(ctx, bin, "-H", "127.0.0.1", "-P", "5037", "start-server")
				cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
				_ = cmd.Run()
				break
			}
		}
		list, _ = adbQuery(ctx, "host:devices-l")
	}
	targets = append(targets, parseUSBPhones(list)...)
	raw, _ := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOUSBHostDevice", "-l", "-w0").Output()
	id := ""
	seen := map[string]bool{}
	for _, s := range strings.Split(string(raw), "\n") {
		if strings.Contains(s, "<class ") {
			id = ""
			if m := ioSerialID.FindStringSubmatch(s); len(m) > 0 {
				id = m[1]
			}
		}
		if id == "" {
			continue
		}
		m := ioCallout.FindStringSubmatch(s)
		if len(m) != 2 || seen[id] {
			continue
		}
		st, e := os.Lstat(m[1])
		if e != nil || st.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		seen[id] = true
		targets = append(targets, usbTarget{ID: "serial-" + id, Label: filepath.Base(m[1]), Kind: "serial", DevicePath: m[1]})
	}
	return targets
}
func (s *Server) stopUSB() {
	u := &s.devicesUSB
	u.mu.Lock()
	lease := u.lease
	u.mu.Unlock()
	if lease != nil {
		lease.cancel()
		<-lease.done
	}
}
func runSerialClient(ctx context.Context, c net.Conn, d usbTarget, script string) {
	defer c.Close()
	end := context.AfterFunc(ctx, func() { c.Close() })
	defer end()
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", script, d.DevicePath)
	cmd.Stdin = c
	cmd.Stdout = c
	cmd.WaitDelay = time.Second
	_ = cmd.Run()
}
func (s *Server) attachUSB(parent context.Context, d usbTarget, phone *phoneSlot) error {
	if runtime.GOOS != "darwin" {
		return errors.New("此版本只支持 Mac 作为 USB 主机")
	}
	epoch, _ := parent.Value(accountEpochKey{}).(context.Context)
	if epoch == nil || epoch.Err() != nil || parent.Err() != nil {
		return errors.New("请先解锁 Cage")
	}
	u := &s.devicesUSB
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.lease != nil {
		if u.lease.target.ID == d.ID {
			return nil
		}
		return errors.New("请先断开已授权的设备")
	}
	if !s.vmRunning() {
		return errors.New("请先启动 Debian")
	}
	dir, err := os.MkdirTemp("/tmp", "cage-device-")
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(epoch)
	cancel := stop
	if phone != nil {
		end := context.AfterFunc(phone.lifetime, stop)
		cancel = func() { end(); stop() }
	}
	socket := filepath.Join(dir, "bridge.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return err
	}
	deferCleanup := true
	defer func() {
		if deferCleanup {
			cancel()
			listener.Close()
			os.RemoveAll(dir)
		}
	}()
	port := 5037
	if d.Kind == "serial" {
		port = 18317
		for _, name := range []string{"bridge.py", "pyserial.whl", "LICENSE.txt"} {
			b, e := serialFiles.ReadFile("usbserial/" + name)
			if e != nil {
				return e
			}
			if e = os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
				return e
			}
		}
	}
	// The ready sentinel is printed by the remote shell only after sshd has
	// accepted the loopback-only reverse forward. Nothing edits guest routes.
	forward := "127.0.0.1:" + strconv.Itoa(port) + ":" + socket
	cmd := s.sshCommandWithForwarding(ctx, "-o", "ExitOnForwardFailure=yes", "-T", "-R", forward, s.sshTarget(), "--", "printf R; exec cat >/dev/null")
	input, e := cmd.StdinPipe()
	if e != nil {
		return e
	}
	output, e := cmd.StdoutPipe()
	if e != nil {
		input.Close()
		return e
	}
	cmd.WaitDelay = 2 * time.Second
	if e = cmd.Start(); e != nil {
		input.Close()
		return errors.New("无法启动设备通道")
	}
	ready := make(chan bool, 1)
	go func() { var b [1]byte; n, _ := output.Read(b[:]); ready <- n == 1 && b[0] == 'R' }()
	connected := false
	select {
	case connected = <-ready:
	case <-parent.Done():
	case <-time.After(8 * time.Second):
	}
	if !connected {
		input.Close()
		cancel()
		cmd.Wait()
		return fmt.Errorf("无法连接 Debian 的回环端口 %d，请确认端口可用", port)
	}
	lease := &usbLease{target: d, cancel: cancel, done: make(chan struct{})}
	u.lease = lease
	deferCleanup = false
	go func() { cmd.Wait(); cancel() }()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			items := listMacUSB(probe, false)
			stop()
			if !sameUSBTarget(items, d) {
				cancel()
				return
			}
		}
	}()
	go func() {
		if ctx.Err() == nil {
			doneListen := context.AfterFunc(ctx, func() { listener.Close(); input.Close() })
			var clients sync.WaitGroup
			limit := make(chan struct{}, 12)
			for {
				c, e := listener.Accept()
				if e != nil {
					break
				}
				select {
				case limit <- struct{}{}:
				default:
					c.Close()
					continue
				}
				clients.Add(1)
				go func() {
					defer clients.Done()
					defer func() { <-limit }()
					defer c.Close()
					probe, stop := context.WithTimeout(ctx, 3*time.Second)
					list := listMacUSB(probe, false)
					stop()
					if !sameUSBTarget(list, d) {
						cancel()
						return
					}
					if d.Kind == "adb" {
						serveDeviceADB(ctx, c, d, dialHostADB)
					} else {
						runSerialClient(ctx, c, d, filepath.Join(dir, "bridge.py"))
					}
				}()
			}
			cancel()
			clients.Wait()
			doneListen()
		}
		listener.Close()
		input.Close()
		os.RemoveAll(dir)
		u.mu.Lock()
		if u.lease == lease {
			u.lease = nil
		}
		u.mu.Unlock()
		close(lease.done)
	}()
	return nil
}
func sameUSBTarget(items []usbTarget, want usbTarget) bool {
	for _, t := range items {
		if t.ID == want.ID && t.Kind == want.Kind && t.Transport == want.Transport && t.DevicePath == want.DevicePath && t.Serial == want.Serial {
			return true
		}
	}
	return false
}
func (s *Server) handleUSB(w http.ResponseWriter, r *http.Request) {
	var owner *phoneSlot
	if strings.HasPrefix(r.URL.Path, "/api/mobile/cli/") {
		owner = s.pairedActionPhone(r)
		if owner == nil {
			http.Error(w, "配对已失效", http.StatusForbidden)
			return
		}
	} else if !s.hasTrustedView(r) {
		http.Error(w, "请在本机工作台操作", 403)
		return
	}
	var in struct{ Action, ID string }
	if !readJSON(w, r, &in) {
		return
	}
	if runtime.GOOS != "darwin" {
		http.Error(w, "当前版本支持 Mac USB 主机", 501)
		return
	}
	if in.Action == "detach" {
		s.stopUSB()
		jsonReply(w, map[string]bool{"detached": true})
		return
	}
	if in.Action != "list" && in.Action != "attach" {
		http.Error(w, "无效操作", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items := listMacUSB(ctx, true)
	if in.Action == "attach" {
		found := false
		for _, d := range items {
			if d.ID == in.ID {
				found = true
				if err := s.attachUSB(r.Context(), d, owner); err != nil {
					http.Error(w, err.Error(), 409)
					return
				}
				break
			}
		}
		if !found {
			http.Error(w, "设备已断开或身份已变化，请刷新", 409)
			return
		}
	}
	u := &s.devicesUSB
	u.mu.Lock()
	var active *usbTarget
	if u.lease != nil {
		d := u.lease.target
		active = &d
	}
	u.mu.Unlock()
	jsonReply(w, map[string]any{"devices": items, "active": active})
}
