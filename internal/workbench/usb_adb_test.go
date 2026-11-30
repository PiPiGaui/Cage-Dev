package workbench

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestADBOnlyGrantedPhysicalDevice(t *testing.T) {
	d := parseUSBPhones("ANDROID1 device usb:1-4 model:Pixel transport_id:42\n192.0.2.1:5555 device transport_id:13\nemulator-5586 device transport_id:11\nANDROID2 unauthorized usb:2-1 transport_id:12\n")
	if len(d) != 1 || d[0].Transport != 42 {
		t.Fatal("USB discovery")
	}
	for _, request := range []string{"host:connect:other", "host:kill", "host:transport:ANDROID2", "host:transport-id:12", "host:tport:serial:ANDROID2", "host-serial:ANDROID2:get-state"} {
		a, b := net.Pipe()
		go serveDeviceADB(context.Background(), a, d[0], func(context.Context) (net.Conn, error) { return nil, fmt.Errorf("unexpected dial") })
		writeADBFrame(b, request)
		var v [4]byte
		io.ReadFull(b, v[:])
		if string(v[:]) != "FAIL" {
			t.Fatal(request)
		}
		b.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	up, daemon := net.Pipe()
	defer daemon.Close()
	go serveDeviceADB(ctx, a, d[0], func(context.Context) (net.Conn, error) { return up, nil })
	verified := make(chan string, 2)
	go func() {
		service, _ := readADBFrame(daemon)
		verified <- service
		io.WriteString(daemon, "OKAY")
		req, _ := readADBFrame(daemon)
		verified <- req
		io.WriteString(daemon, "OKAYhello")
		daemon.Close()
	}()
	writeADBFrame(b, "host:tport:any")
	if e := adbStatus(b); e != nil {
		t.Fatal(e)
	}
	var id uint64
	binary.Read(b, binary.LittleEndian, &id)
	if id != 42 {
		t.Fatal(id)
	}
	writeADBFrame(b, "shell:echo hello")
	if e := adbStatus(b); e != nil {
		t.Fatal(e)
	}
	var content bytes.Buffer
	io.Copy(&content, b)
	if content.String() != "hello" || <-verified != "host:transport-id:42" || <-verified != "shell:echo hello" {
		t.Fatal("wrong target or payload")
	}
}
func TestScopedADBWithQAEmulator(t *testing.T) {
	v := os.Getenv("CAGE_USB_QA_EMULATOR_ID")
	if v == "" {
		t.Skip("requires a disposable emulator")
	}
	tid, e := strconv.ParseUint(v, 10, 64)
	if e != nil || tid == 0 {
		t.Fatal("invalid QA id")
	}
	serial := "emulator-5586"
	state, e := adbQuery(context.Background(), "host-transport-id:"+v+":get-serialno")
	if e != nil || state != serial {
		t.Fatal("not our disposable emulator")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	d := usbTarget{ID: "test", Kind: "adb", Serial: serial, Transport: tid, DevicePath: "qa"}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go serveDeviceADB(ctx, c, d, dialHostADB)
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	args := []string{"-H", "127.0.0.1", "-P", strconv.Itoa(port), "-s", serial, "shell", "getprop", "ro.product.cpu.abi"}
	out, e := exec.CommandContext(ctx, "adb", args...).CombinedOutput()
	if e != nil || strings.TrimSpace(string(out)) != "arm64-v8a" {
		t.Fatalf("%v %q", e, string(out))
	}
}
