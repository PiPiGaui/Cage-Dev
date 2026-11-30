//go:build darwin

package workbench

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Opt in with a trusted physical device and a running guest. The temporary
// forward uses a separate guest port so the workbench's live grant is untouched.
func TestDevPhysicalAndroidOverGuestSSH(t *testing.T) {
	serial := os.Getenv("CAGE_DEV_QA_PHYSICAL_SERIAL")
	if serial == "" {
		t.Skip("requires an explicitly selected USB Android device")
	}
	cfg, alias := os.Getenv("CAGE_DEV_QA_SSH_CONFIG"), os.Getenv("CAGE_DEV_QA_SSH_ALIAS")
	if cfg == "" || alias == "" || !usbSerialName.MatchString(serial) {
		t.Fatal("missing guest or invalid device selection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var selected usbTarget
	for _, candidate := range listMacUSB(ctx, false) {
		if candidate.Kind == "adb" && candidate.Serial == serial {
			selected = candidate
			break
		}
	}
	if selected.ID == "" {
		t.Fatal("selected physical device not available")
	}
	model, err := exec.CommandContext(ctx, "adb", "-t", strconv.FormatUint(selected.Transport, 10), "shell", "getprop", "ro.product.model").Output()
	if err != nil || strings.TrimSpace(string(model)) == "" {
		t.Fatal("could not read selected device model from Mac", err)
	}
	dir, err := os.MkdirTemp("/tmp", "cage-adb-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "adb.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveDeviceADB(ctx, conn, selected, dialHostADB)
		}
	}()
	ssh := []string{"-F", cfg, "-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "ControlMaster=no", "-o", "ExitOnForwardFailure=yes", "-T"}
	args := append(append([]string{}, ssh...), "-R", "127.0.0.1:23399:"+socket, alias, "--",
		"set -e; adb -H 127.0.0.1 -P 23399 devices; adb -H 127.0.0.1 -P 23399 -d shell getprop ro.product.model")
	raw, err := exec.CommandContext(ctx, "ssh", args...).CombinedOutput()
	fields := strings.Fields(string(raw))
	want := "List of devices attached " + serial + " device " + strings.TrimSpace(string(model))
	if err != nil || strings.Join(fields, " ") != want {
		t.Fatalf("guest list/model mismatch: %v, %q", err, raw)
	}
	// Probe the socket directly after ssh exits. Running adb again on a
	// closed port could start an unrelated daemon on Debian.
	check := append(ssh, alias, "--", `python3 -c 'import errno,socket; s=socket.socket(); s.settimeout(2); assert s.connect_ex(("127.0.0.1",23399))==errno.ECONNREFUSED'`)
	if raw, err = exec.CommandContext(ctx, "ssh", check...).CombinedOutput(); err != nil {
		t.Fatalf("temporary device port still accessible: %v, %q", err, raw)
	}
	t.Logf("guest enumerated one USB device, read model %s, and confirmed the port closed", strings.TrimSpace(string(model)))
}

// Only targets an explicitly identified disposable emulator and a synthetic serial
// loop. The production enumeration never offers either target for attachment.
func TestDevUSBOverActualGuestSSH(t *testing.T) {
	cfg := os.Getenv("CAGE_DEV_QA_SSH_CONFIG")
	if cfg == "" {
		t.Skip("requires running QA Debian and disposable Android emulator")
	}
	args := []string{"-F", cfg, "-o", "BatchMode=yes", "-o", "ControlPath=none", "-o", "ControlMaster=no", "-o", "ExitOnForwardFailure=yes", "-T"}
	alias := os.Getenv("CAGE_DEV_QA_SSH_ALIAS")
	if alias == "" {
		t.Fatal("missing guest alias")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sources := []string{"bridge.py", "pyserial.whl"}
	d, err := os.MkdirTemp("/tmp", "usbtest")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	for _, file := range sources {
		b, _ := serialFiles.ReadFile("usbserial/" + file)
		if err = os.WriteFile(filepath.Join(d, file), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"adb", "serial"} {
		l, err := net.Listen("unix", filepath.Join(d, kind))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				if kind == "adb" {
					go serveDeviceADB(ctx, c, usbTarget{Serial: "emulator-5586", Transport: 11, DevicePath: "qa"}, dialHostADB)
				} else {
					go func() {
						defer c.Close()
						p := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", "import sys;sys.path.insert(0,sys.argv[1]);import bridge;bridge.serve_device(bridge.serial.serial_for_url('loop://',baudrate=115200,timeout=.1))", d)
						p.Stdin = c
						p.Stdout = c
						p.WaitDelay = time.Second
						_ = p.Run()
					}()
				}
			}
		}()
		defer l.Close()
	}
	id, e := adbQuery(ctx, "host-transport-id:11:get-serialno")
	if e != nil || id != "emulator-5586" {
		t.Skip("disposable emulator not available with expected transport")
	}
	command := "set -e; adb -H 127.0.0.1 -P 23397 -s emulator-5586 shell getprop ro.product.cpu.abi; python3 -c \"import serial; s=serial.serial_for_url('rfc2217://127.0.0.1:23398', baudrate=115200, timeout=3);s.baudrate=57600;data=bytes([0,180,255,65]);s.write(data);assert s.read(4)==data;s.close();print('serial binary echo and baud-rate change passed')\""
	args = append(args, "-R", "127.0.0.1:23397:"+filepath.Join(d, "adb"), "-R", "127.0.0.1:23398:"+filepath.Join(d, "serial"), alias, "--", command)
	p := exec.CommandContext(ctx, "ssh", args...)
	p.Stdin = strings.NewReader("")
	raw, e := p.CombinedOutput()
	if e != nil || !strings.Contains(string(raw), "arm64-v8a") || !strings.Contains(string(raw), "baud-rate change passed") {
		t.Fatalf("SSH transport test %v: %s", e, string(raw))
	}
	_, _ = io.Discard.Write(raw)
}
