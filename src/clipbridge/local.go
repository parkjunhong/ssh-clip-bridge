// =======================================
// @author : parkjunhong77@gmail.com
// @title : 로컬 OS CLI(CLIPBOARD+PRIMARY 동시 동기화)·순수 Go X11 작성기 및 systemd 환경 동적 갱신
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하십시오.
// =======================================

package clipbridge

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// SystemdGUIEnvKeys는 `systemctl --user show-environment`에서 동기화할 화이트리스트 GUI 환경변수 5종입니다.
var SystemdGUIEnvKeys = []string{
	"DISPLAY",
	"WAYLAND_DISPLAY",
	"XAUTHORITY",
	"XDG_SESSION_TYPE",
	"DBUS_SESSION_BUS_ADDRESS",
}

// ParseSystemdGUIEnv는 `systemctl --user show-environment` 출력에서 화이트리스트 5개 키만 추출합니다.
func ParseSystemdGUIEnv(raw string) map[string]string {
	allowed := make(map[string]bool, len(SystemdGUIEnvKeys))
	for _, k := range SystemdGUIEnvKeys {
		allowed[k] = true
	}
	res := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := line[:idx]
		v := line[idx+1:]
		if allowed[k] && v != "" {
			res[k] = v
		}
	}
	return res
}

// RefreshGUIEnvFromSystemd는 Linux 환경에서 `systemctl --user show-environment`로부터
// 최신 GUI 디스플레이 환경변수 5종을 읽어 현재 프로세스 환경에 반영하고 갱신된 개수를 반환합니다.
func RefreshGUIEnvFromSystemd(ctx context.Context) int {
	if runtime.GOOS != "linux" {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return 0
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "systemctl", "--user", "show-environment").Output()
	if err != nil {
		return 0
	}
	kv := ParseSystemdGUIEnv(string(out))
	updated := 0
	for k, v := range kv {
		if os.Getenv(k) != v {
			if setErr := os.Setenv(k, v); setErr == nil {
				updated++
			}
		}
	}
	return updated
}

type localCLIBackend struct {
	label       string
	bin         string
	clipArgs    []string
	primaryArgs []string
}

// LocalWriter는 로컬 OS 클립보드 CLI(CLIPBOARD + PRIMARY 동시 기록) 우선 및
// Linux 순수 Go X11(xgb) 상주 백엔드를 조율합니다.
// 동일 인스턴스는 여러 고루틴에서 안전하게 Write를 호출할 수 있습니다.
type LocalWriter struct {
	x11               *X11Owner
	allowSystemdRetry bool
	allowX11          bool

	goos       string
	lookupEnv  func(string) string
	lookPath   func(string) (string, error)
	runCmd     func(ctx context.Context, bin string, args []string, stdin []byte) error
	refreshEnv func(ctx context.Context) int
	x11SetText func(text string) error
	x11CloseFn func()
}

// NewLocalWriter는 로컬 클립보드 작성기를 생성합니다.
// allowX11=true는 상주 브릿지 데몬이나 TUI처럼 X11 CLIPBOARD+PRIMARY 소유권을 유지할 수 있는 환경에서 사용합니다.
// allowSystemdRetry=true이면 1차 쓰기 실패 시 systemd --user GUI 환경을 갱신한 뒤 1회 재시도합니다.
func NewLocalWriter(allowX11, allowSystemdRetry bool) *LocalWriter {
	var owner *X11Owner
	if allowX11 {
		owner = NewX11Owner()
	}
	return &LocalWriter{
		x11:               owner,
		allowSystemdRetry: allowSystemdRetry,
		allowX11:          allowX11,
		goos:              runtime.GOOS,
		lookupEnv:         os.Getenv,
		lookPath:          exec.LookPath,
		runCmd:            defaultRunClipboardCmd,
		refreshEnv:        RefreshGUIEnvFromSystemd,
	}
}

// Write는 로컬 OS CLI(CLIPBOARD + PRIMARY 동시 동기화) -> 내장 X11(xgb) 순으로
// 클립보드에 UTF-8 텍스트를 기록하고 사용된 백엔드 이름을 반환합니다.
func (w *LocalWriter) Write(ctx context.Context, text string) (channel string, err error) {
	if text == "" {
		return "", ErrEmptyPayload
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ch, writeErr := w.writeOnce(ctx, text)
	if writeErr == nil {
		return ch, nil
	}
	if w.allowSystemdRetry {
		refresher := w.refreshEnv
		if refresher == nil {
			refresher = RefreshGUIEnvFromSystemd
		}
		refresher(ctx)
		if ch2, retryErr := w.writeOnce(ctx, text); retryErr == nil {
			return ch2, nil
		}
	}
	return "", writeErr
}

// AvailableBackends는 현재 환경에서 탐지된 로컬 클립보드 백엔드 이름 목록을 반환합니다.
func (w *LocalWriter) AvailableBackends() []string {
	cands := w.detectCLIBackends()
	names := make([]string, 0, len(cands)+1)
	for _, c := range cands {
		names = append(names, c.label)
	}
	lookup := w.getLookupEnv()
	goos := w.getGOOS()
	if w.allowX11 && goos == "linux" && lookup("DISPLAY") != "" {
		names = append(names, "x11-xgb")
	}
	return names
}

func (w *LocalWriter) detectCLIBackends() []localCLIBackend {
	goos := w.getGOOS()
	lookup := w.getLookupEnv()
	lookPath := w.getLookPath()
	inSSH := lookup("SSH_CONNECTION") != "" || lookup("SSH_TTY") != ""

	var cands []localCLIBackend
	if goos == "darwin" {
		if !inSSH {
			if p, err := lookPath("pbcopy"); err == nil && p != "" {
				cands = append(cands, localCLIBackend{label: "pbcopy", bin: p})
			}
		}
		return cands
	}

	if lookup("WAYLAND_DISPLAY") != "" {
		if p, err := lookPath("wl-copy"); err == nil && p != "" {
			cands = append(cands, localCLIBackend{
				label:       "wl-copy",
				bin:         p,
				clipArgs:    nil,
				primaryArgs: []string{"--primary"},
			})
		}
	}
	if lookup("DISPLAY") != "" {
		if p, err := lookPath("xclip"); err == nil && p != "" {
			cands = append(cands, localCLIBackend{
				label:       "xclip",
				bin:         p,
				clipArgs:    []string{"-selection", "clipboard"},
				primaryArgs: []string{"-selection", "primary"},
			})
		}
		if p, err := lookPath("xsel"); err == nil && p != "" {
			cands = append(cands, localCLIBackend{
				label:       "xsel",
				bin:         p,
				clipArgs:    []string{"--clipboard", "--input"},
				primaryArgs: []string{"--primary", "--input"},
			})
		}
	}
	if !inSSH && (lookup("WSL_DISTRO_NAME") != "" || lookup("WSL_INTEROP") != "") {
		if p, err := lookPath("clip.exe"); err == nil && p != "" {
			cands = append(cands, localCLIBackend{label: "clip.exe", bin: p})
		}
	}

	return cands
}

func (w *LocalWriter) writeOnce(ctx context.Context, text string) (string, error) {
	cands := w.detectCLIBackends()
	runner := w.runCmd
	if runner == nil {
		runner = defaultRunClipboardCmd
	}

	raw := []byte(text)
	for _, cand := range cands {
		if err := runner(ctx, cand.bin, cand.clipArgs, raw); err == nil {
			// Linux 터미널 Shift+Insert 및 마우스 가운데 클릭 일관성을 위해 PRIMARY 셀렉션도 동시 동기화합니다.
			if len(cand.primaryArgs) > 0 {
				if primaryErr := runner(ctx, cand.bin, cand.primaryArgs, raw); primaryErr != nil {
					// 컴포지터 미지원 등으로 PRIMARY 쓰기가 실패해도 CLIPBOARD 기록 성공은 유지합니다.
					return cand.label, nil
				}
			}
			return cand.label, nil
		}
	}

	if w.allowX11 {
		if w.x11SetText != nil {
			if err := w.x11SetText(text); err == nil {
				return "x11-xgb", nil
			}
		} else if w.x11 != nil {
			if err := w.x11.SetText(text); err == nil {
				return "x11-xgb", nil
			}
		}
	}

	return "", ErrNoLocalClipboard
}

// Close는 상주 X11 클립보드 오너 리소스를 안전하게 해제합니다.
func (w *LocalWriter) Close() {
	if w == nil {
		return
	}
	if w.x11CloseFn != nil {
		w.x11CloseFn()
		return
	}
	if w.x11 != nil {
		w.x11.Close()
	}
}

func (w *LocalWriter) getGOOS() string {
	if w.goos != "" {
		return w.goos
	}
	return runtime.GOOS
}

func (w *LocalWriter) getLookupEnv() func(string) string {
	if w.lookupEnv != nil {
		return w.lookupEnv
	}
	return os.Getenv
}

func (w *LocalWriter) getLookPath() func(string) (string, error) {
	if w.lookPath != nil {
		return w.lookPath
	}
	return exec.LookPath
}

func defaultRunClipboardCmd(ctx context.Context, bin string, args []string, stdin []byte) error {
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	// xclip/wl-copy 등이 백그라운드 포크 시 파이프 대기(Hang)를 유발하지 않도록 stdout/stderr를 nil(/dev/null)로 유지합니다.
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}
