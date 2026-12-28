// =======================================
// @author : parkjunhong77@gmail.com
// @title : clipbridge 프로토콜, CLIPBOARD+PRIMARY 로컬 작성기, OSC 52, DA2 및 복사 오케스트레이션 단위 테스트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go test -race ./src/clipbridge/...`로 테스트를 실행하십시오.
// =======================================

package clipbridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestProtocolEncodeDecodeAndLimits(t *testing.T) {
	t.Parallel()

	sample := "sudo dnf update --advisory=RLSA-2026:115622\n한글 클립보드 테스트 ✦"
	frame, err := EncodeFrame(sample)
	if err != nil {
		t.Fatalf("EncodeFrame failed: %v", err)
	}
	got, err := ReadFrame(bytes.NewReader(frame))
	if err != nil || got != sample {
		t.Fatalf("ReadFrame = (%q, %v), want (%q, nil)", got, err, sample)
	}

	if _, err := EncodeFrame(""); !errors.Is(err, ErrEmptyPayload) {
		t.Errorf("EncodeFrame(empty) = %v, want ErrEmptyPayload", err)
	}

	big := strings.Repeat("a", MaxPayloadBytes+1)
	if _, err := EncodeFrame(big); !errors.Is(err, ErrPayloadTooBig) {
		t.Errorf("EncodeFrame(>2MiB) = %v, want ErrPayloadTooBig", err)
	}

	invalidUTF8 := string([]byte{0xff, 0xfe, 0xfd})
	if _, err := EncodeFrame(invalidUTF8); !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("EncodeFrame(invalid UTF-8) = %v, want ErrInvalidUTF8", err)
	}

	badMagic := append([]byte("WRONGMAG"), 0, 0, 0, 3, 'a', 'b', 'c')
	if _, err := ReadFrame(bytes.NewReader(badMagic)); !errors.Is(err, ErrInvalidMagic) {
		t.Errorf("ReadFrame(bad magic) = %v, want ErrInvalidMagic", err)
	}

	var zeroHdr [HeaderLen]byte
	copy(zeroHdr[:8], Magic)
	binary.BigEndian.PutUint32(zeroHdr[8:12], 0)
	if _, err := ReadFrame(bytes.NewReader(zeroHdr[:])); !errors.Is(err, ErrEmptyPayload) {
		t.Errorf("ReadFrame(len=0) = %v, want ErrEmptyPayload", err)
	}

	var bigHdr [HeaderLen]byte
	copy(bigHdr[:8], Magic)
	binary.BigEndian.PutUint32(bigHdr[8:12], uint32(MaxPayloadBytes+1))
	if _, err := ReadFrame(bytes.NewReader(bigHdr[:])); !errors.Is(err, ErrPayloadTooBig) {
		t.Errorf("ReadFrame(>2MiB) = %v, want ErrPayloadTooBig", err)
	}

	badUTF8Frame := make([]byte, HeaderLen+2)
	copy(badUTF8Frame[:8], Magic)
	binary.BigEndian.PutUint32(badUTF8Frame[8:12], 2)
	badUTF8Frame[12] = 0xff
	badUTF8Frame[13] = 0xfe
	if _, err := ReadFrame(bytes.NewReader(badUTF8Frame)); !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("ReadFrame(invalid UTF-8) = %v, want ErrInvalidUTF8", err)
	}
}

func TestLocalWriterClipboardAndPrimarySync(t *testing.T) {
	t.Parallel()

	type cmdCall struct {
		bin  string
		args []string
		data string
	}

	cases := []struct {
		name      string
		goos      string
		env       map[string]string
		bins      map[string]string
		wantCh    string
		wantCalls []string
	}{
		{
			name:   "Wayland wl-copy syncs CLIPBOARD and PRIMARY",
			goos:   "linux",
			env:    map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			bins:   map[string]string{"wl-copy": "/usr/bin/wl-copy"},
			wantCh: "wl-copy",
			wantCalls: []string{
				"/usr/bin/wl-copy",
				"/usr/bin/wl-copy --primary",
			},
		},
		{
			name:   "X11 xclip syncs CLIPBOARD and PRIMARY",
			goos:   "linux",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]string{"xclip": "/usr/bin/xclip"},
			wantCh: "xclip",
			wantCalls: []string{
				"/usr/bin/xclip -selection clipboard",
				"/usr/bin/xclip -selection primary",
			},
		},
		{
			name:   "X11 xsel syncs CLIPBOARD and PRIMARY",
			goos:   "linux",
			env:    map[string]string{"DISPLAY": ":0"},
			bins:   map[string]string{"xsel": "/usr/bin/xsel"},
			wantCh: "xsel",
			wantCalls: []string{
				"/usr/bin/xsel --clipboard --input",
				"/usr/bin/xsel --primary --input",
			},
		},
		{
			name:   "macOS pbcopy",
			goos:   "darwin",
			env:    map[string]string{},
			bins:   map[string]string{"pbcopy": "/usr/bin/pbcopy"},
			wantCh: "pbcopy",
			wantCalls: []string{
				"/usr/bin/pbcopy",
			},
		},
		{
			name:   "WSL clip.exe",
			goos:   "linux",
			env:    map[string]string{"WSL_DISTRO_NAME": "Ubuntu"},
			bins:   map[string]string{"clip.exe": "/mnt/c/Windows/System32/clip.exe"},
			wantCh: "clip.exe",
			wantCalls: []string{
				"/mnt/c/Windows/System32/clip.exe",
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls []cmdCall
			lw := &LocalWriter{
				goos: tc.goos,
				lookupEnv: func(k string) string {
					return tc.env[k]
				},
				lookPath: func(name string) (string, error) {
					if p, ok := tc.bins[name]; ok {
						return p, nil
					}
					return "", errors.New("not found")
				},
				runCmd: func(_ context.Context, bin string, args []string, stdin []byte) error {
					calls = append(calls, cmdCall{bin: bin, args: args, data: string(stdin)})
					return nil
				},
			}

			ch, err := lw.Write(context.Background(), "hello-primary")
			if err != nil {
				t.Fatalf("Write failed: %v", err)
			}
			if ch != tc.wantCh {
				t.Fatalf("channel = %q, want %q", ch, tc.wantCh)
			}
			if len(calls) != len(tc.wantCalls) {
				t.Fatalf("calls count = %d (%v), want %d (%v)", len(calls), calls, len(tc.wantCalls), tc.wantCalls)
			}
			for i, want := range tc.wantCalls {
				got := calls[i].bin
				if len(calls[i].args) > 0 {
					got += " " + strings.Join(calls[i].args, " ")
				}
				if got != want {
					t.Errorf("call[%d] = %q, want %q", i, got, want)
				}
				if calls[i].data != "hello-primary" {
					t.Errorf("call[%d] stdin = %q, want %q", i, calls[i].data, "hello-primary")
				}
			}
		})
	}
}

func TestLocalWriterSystemdRetryAndX11Fallback(t *testing.T) {
	t.Parallel()

	env := map[string]string{}
	refreshed := false
	x11Written := ""

	lw := &LocalWriter{
		allowX11:          true,
		allowSystemdRetry: true,
		goos:              "linux",
		lookupEnv: func(k string) string {
			return env[k]
		},
		lookPath: func(string) (string, error) {
			return "", errors.New("not found")
		},
		refreshEnv: func(context.Context) int {
			refreshed = true
			env["DISPLAY"] = ":0"
			return 1
		},
		x11SetText: func(text string) error {
			if env["DISPLAY"] == "" {
				return ErrX11Unavailable
			}
			x11Written = text
			return nil
		},
	}

	ch, err := lw.Write(context.Background(), "retry-text")
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if !refreshed {
		t.Errorf("expected systemd env refresh to be triggered on first failure")
	}
	if ch != "x11-xgb" || x11Written != "retry-text" {
		t.Errorf("got channel=%q text=%q, want x11-xgb / retry-text", ch, x11Written)
	}
}

func TestParseSystemdGUIEnvWhitelist(t *testing.T) {
	t.Parallel()

	raw := strings.Join([]string{
		"DISPLAY=:1",
		"SECRET_TOKEN=must-be-ignored",
		"WAYLAND_DISPLAY=wayland-0",
		"XAUTHORITY=/run/user/1000/gdm/Xauthority",
		"XDG_SESSION_TYPE=wayland",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"EMPTY_KEY=",
	}, "\n")
	got := ParseSystemdGUIEnv(raw)
	if len(got) != 5 {
		t.Fatalf("len(ParseSystemdGUIEnv) = %d (%v), want 5", len(got), got)
	}
	if _, exists := got["SECRET_TOKEN"]; exists {
		t.Errorf("SECRET_TOKEN should not be included in whitelist")
	}
	if got["DISPLAY"] != ":1" || got["WAYLAND_DISPLAY"] != "wayland-0" {
		t.Errorf("unexpected parsed env: %v", got)
	}
}

func TestOSC52AndDA2(t *testing.T) {
	t.Parallel()

	if got := FormatOSC52("hello", false, false); got != "\x1b]52;c;aGVsbG8=\x07" {
		t.Errorf("FormatOSC52(plain) = %q", got)
	}
	if got := FormatOSC52("hello", true, false); !strings.HasPrefix(got, "\x1bPtmux;\x1b") || !strings.HasSuffix(got, "\x1b\\") {
		t.Errorf("FormatOSC52(tmux) = %q", got)
	}
	if got := FormatOSC52("hello", false, true); !strings.HasPrefix(got, "\x1bP\x1b]52;c;") || !strings.HasSuffix(got, "\x1b\\") {
		t.Errorf("FormatOSC52(screen) = %q", got)
	}

	// 대용량 UTF-8 절단 시 유효한 UTF-8 유지 확인
	longKorean := strings.Repeat("가", MaxOSC52Bytes/2)
	seq := FormatOSC52(longKorean, false, false)
	if !utf8.ValidString(seq) {
		t.Errorf("FormatOSC52 produced invalid UTF-8 string")
	}

	boolPtr := func(b bool) *bool { return &b }
	da2Cases := []struct {
		raw  string
		want *bool
	}{
		{"\x1b[>61;7600;1c", boolPtr(false)},
		{"\x1b[>65;7600;1c", boolPtr(false)},
		{"\x1b[>61;7800;1c", boolPtr(true)},
		{"\x1b[>0;115;0c", boolPtr(true)},
		{"", nil},
		{"noise", nil},
	}
	for _, tc := range da2Cases {
		got := ParseDA2OSC52Support(tc.raw)
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("ParseDA2OSC52Support(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	if !ShouldOpenCopyPopup(OSC52PopupAuto, boolPtr(false)) {
		t.Errorf("auto + VTE<7800 should open popup")
	}
	if ShouldOpenCopyPopup(OSC52PopupAuto, boolPtr(true)) {
		t.Errorf("auto + supported should NOT open popup")
	}
	if ShouldOpenCopyPopup(OSC52PopupOff, boolPtr(false)) {
		t.Errorf("off should NOT open popup")
	}
	if !ShouldOpenCopyPopup(OSC52PopupOn, boolPtr(true)) {
		t.Errorf("on should open popup")
	}
}

func startMockTCPBridge(t *testing.T, reply string) (int, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	received := make(chan string, 1)
	go func() {
		defer func() {
			if closeErr := ln.Close(); closeErr != nil {
				return
			}
		}()
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() {
			if closeErr := conn.Close(); closeErr != nil {
				return
			}
		}()
		payload, readErr := ReadFrame(conn)
		if readErr == nil {
			received <- payload
		}
		if _, writeErr := conn.Write([]byte(reply)); writeErr != nil {
			return
		}
	}()
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("expected TCPAddr, got %T", ln.Addr())
	}
	return tcpAddr.Port, received
}

func TestCopyOrchestration_BridgeSuccessAndErrorFallbackHint(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "10.0.0.1 12345 10.0.0.2 22")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("VTE_VERSION", "7600")
	t.Setenv("TMUX", "")

	// 1) 브릿지 성공 시 Verified=true, SetupHint 비어있음, OSC52 미출력
	port, received := startMockTCPBridge(t, ResponseOK)
	var oscBuf bytes.Buffer
	opts := DefaultCopyOptions()
	opts.Bridge.Port = port
	opts.OSC52Writer = &oscBuf

	res, err := Copy(context.Background(), "hello-ssh-bridge", opts)
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}
	if res.Method != "ssh-bridge" || !res.Verified || res.SetupHint != "" || res.BridgeErr != nil {
		t.Fatalf("unexpected verified bridge result: %+v", res)
	}
	if oscBuf.Len() != 0 {
		t.Fatalf("expected no OSC52 output on bridge success, got %q", oscBuf.String())
	}
	select {
	case got := <-received:
		if got != "hello-ssh-bridge" {
			t.Fatalf("bridge received %q, want %q", got, "hello-ssh-bridge")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bridge payload")
	}

	// 2) 브릿지 오류(ERR) 시 SetupHint 채워지고 OSC52 폴백 실행
	errPort, _ := startMockTCPBridge(t, ResponseErr)
	oscBuf.Reset()
	opts.Bridge.Port = errPort
	res2, err2 := Copy(context.Background(), "fallback-text", opts)
	if err2 != nil {
		t.Fatalf("Copy fallback failed: %v", err2)
	}
	if res2.Method != "OSC52" || res2.Verified || !res2.VTEWarning || res2.BridgeErr == nil {
		t.Fatalf("unexpected fallback result: %+v", res2)
	}
	if !strings.Contains(res2.SetupHint, "ssh-clip-bridge") {
		t.Fatalf("expected SetupHint mentioning ssh-clip-bridge, got %q", res2.SetupHint)
	}
	if !strings.HasPrefix(oscBuf.String(), "\x1b]52;c;") {
		t.Fatalf("expected OSC52 fallback written, got %q", oscBuf.String())
	}
}

func TestProbeBridgeAndUnixSocketPriority(t *testing.T) {
	t.Parallel()

	sockPath := filepath.Join(t.TempDir(), "test.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("unix listen failed: %v", err)
	}
	defer func() {
		if closeErr := ln.Close(); closeErr != nil {
			return
		}
		if rmErr := os.Remove(sockPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return
		}
	}()

	if !ProbeBridge(context.Background(), sockPath, 0) {
		t.Fatalf("ProbeBridge(unix) = false, want true")
	}
	if ProbeBridge(context.Background(), filepath.Join(t.TempDir(), "missing.sock"), 0) {
		t.Fatalf("ProbeBridge(missing) = true, want false")
	}
}
