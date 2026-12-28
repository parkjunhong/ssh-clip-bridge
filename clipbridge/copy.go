// =======================================
// @author : parkjunhong77@gmail.com
// @title : 통합 클립보드 복사 오케스트레이터(로컬 -> ssh-clip-bridge -> OSC 52) 및 오류 시 안내
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하십시오.
// =======================================

package clipbridge

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// CopyOptions는 클립보드 복사 채널 선택 및 외부 TUI/테스트 주입을 제어하는 옵션입니다.
type CopyOptions struct {
	Bridge        BridgeOptions // Write-Only SSH 브릿지 연결 설정
	AllowLocal    bool          // 로컬 OS CLI 및 순수 Go X11 시도 여부
	AllowLocalX11 bool          // 로컬 CLI 실패 시 순수 Go X11 오너 시도 여부
	AllowBridge   bool          // ssh-clip-bridge 전송 시도 여부
	AllowOSC52    bool          // 브릿지 미연결/실패 시 OSC 52 폴백 시도 여부
	LocalWriter   *LocalWriter  // 선택: 상주 로컬 작성기(미지정 시 내부 임시 생성)
	X11Owner      *X11Owner     // 선택: 상주 X11 오너(LocalWriter가 nil이고 AllowLocalX11=true일 때 사용)
	OSC52Writer   io.Writer     // 선택: OSC 52 출력 대상(nil이면 TTY 자동 출력)
	SetScreenClip func([]byte)  // 선택: tcell 등 TUI 프레임워크 보조 클립보드 훅
}

// CopyResult는 클립보드 복사 시도 결과, 실제 반영 확정 여부 및 브릿지 오류 안내를 담습니다.
type CopyResult struct {
	Method     string // pbcopy | wl-copy | xclip | xsel | clip.exe | x11-xgb | ssh-bridge | OSC52
	Verified   bool   // 로컬 도구, X11 서버 또는 ssh-bridge(OK 응답)로 반영이 확정된 경우 true
	VTEWarning bool   // Terminator/GNOME Terminal 등 VTE 계열 터미널이 감지된 경우 true
	BridgeErr  error  // SSH 브릿지 전송을 시도했으나 실패한 경우 원인 에러
	SetupHint  string // 브릿지 연결 오류 발생 시에만 채워지는 공용 ssh-clip-bridge 설치·설정 안내 문구
}

// DefaultCopyOptions는 표준 복사 우선순위(로컬 CLI/X11 -> ssh-clip-bridge:24891 -> OSC 52)를
// 모두 활성화한 기본 CopyOptions를 반환합니다.
func DefaultCopyOptions() CopyOptions {
	return CopyOptions{
		Bridge:        BridgeOptions{Port: DefaultPort},
		AllowLocal:    true,
		AllowLocalX11: true,
		AllowBridge:   true,
		AllowOSC52:    true,
	}
}

// IsRemoteSSHSession은 현재 프로세스가 원격 SSH 세션에서 실행 중인지 반환합니다.
func IsRemoteSSHSession() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

// SetupHintMessage는 원격 SSH 세션에서 ssh-clip-bridge 연결에 실패했을 때
// 사용자에게 표시할 표준 공용 브릿지 설치·구성 안내 메시지를 반환합니다.
func SetupHintMessage() string {
	return "로컬 PC에서 공용 SSH 클립보드 브릿지를 설치·구성하면 터미널 종류와 무관하게 즉시 복사할 수 있습니다:\n" +
		"  1) 설치: curl -fsSL https://github.com/parkjunhong/ssh-clip-bridge/releases/latest/download/install-ssh-clip-bridge.sh | bash\n" +
		"  2) 구성: ssh-clip-bridge setup (이미 실행 중이면 기존 상태 유지, 새 SSH 접속부터 적용)"
}

// Copy는 표준 채널 우선순위에 따라 UTF-8 텍스트를 클립보드에 복사합니다.
//  1. 로컬 OS CLI(CLIPBOARD+PRIMARY) 및 순수 Go X11 (로컬 세션 또는 DISPLAY/WAYLAND_DISPLAY 포워딩 시)
//  2. 최선책: Write-Only ssh-clip-bridge (Unix 소켓 -> 127.0.0.1:<port>, OK 응답 시 Verified=true)
//  3. 차선책: 브릿지 오류 또는 미사용 시 표준 OSC 52 전송 (브릿지 오류 시 SetupHint 자동 채움)
func Copy(ctx context.Context, text string, opts CopyOptions) (CopyResult, error) {
	if text == "" {
		return CopyResult{}, ErrEmptyPayload
	}
	if ctx == nil {
		ctx = context.Background()
	}

	inSSH := IsRemoteSSHSession()
	hasDisplay := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""

	// 1) 로컬 세션이거나 SSH X11/Wayland 포워딩이 활성화된 경우 로컬 클립보드 직접 기록 우선 시도
	if opts.AllowLocal && (!inSSH || hasDisplay) {
		if ch, ok := tryLocalWithOptions(ctx, text, opts); ok {
			if opts.SetScreenClip != nil {
				opts.SetScreenClip([]byte(text))
			}
			return CopyResult{Method: ch, Verified: true}, nil
		}
	}

	// 2) 최선책: Write-Only ssh-clip-bridge (Unix 소켓 -> 127.0.0.1:<port>)
	var bridgeErr error
	if opts.AllowBridge && (opts.Bridge.Port > 0 || strings.TrimSpace(opts.Bridge.SocketPath) != "") {
		if err := SendToBridge(ctx, text, opts.Bridge.SocketPath, opts.Bridge.Port); err == nil {
			if opts.SetScreenClip != nil {
				opts.SetScreenClip([]byte(text))
			}
			return CopyResult{Method: "ssh-bridge", Verified: true}, nil
		} else {
			bridgeErr = err
		}
	}

	// 3) 오류 시 안내 + 차선책: 표준 OSC 52 직접 전송
	if opts.AllowOSC52 {
		var oscErr error
		if opts.OSC52Writer != nil {
			oscErr = WriteOSC52(opts.OSC52Writer, text)
		} else if !WriteOSC52TTY(text) {
			oscErr = ErrNoLocalClipboard
		}
		if oscErr == nil {
			if opts.SetScreenClip != nil {
				opts.SetScreenClip([]byte(text))
			}
			hint := ""
			if bridgeErr != nil {
				hint = SetupHintMessage()
			}
			return CopyResult{
				Method:     "OSC52",
				Verified:   false,
				VTEWarning: IsVTE(),
				BridgeErr:  bridgeErr,
				SetupHint:  hint,
			}, nil
		}
		if bridgeErr != nil {
			return CopyResult{
				VTEWarning: IsVTE(),
				BridgeErr:  bridgeErr,
				SetupHint:  SetupHintMessage(),
			}, fmt.Errorf("SSH 브릿지(%v) 및 OSC 52(%w) 복사에 모두 실패했습니다", bridgeErr, oscErr)
		}
		return CopyResult{VTEWarning: IsVTE()}, oscErr
	}

	if bridgeErr != nil {
		return CopyResult{
			VTEWarning: IsVTE(),
			BridgeErr:  bridgeErr,
			SetupHint:  SetupHintMessage(),
		}, bridgeErr
	}
	return CopyResult{VTEWarning: IsVTE()}, ErrNoLocalClipboard
}

func tryLocalWithOptions(ctx context.Context, text string, opts CopyOptions) (string, bool) {
	if opts.LocalWriter != nil {
		if ch, err := opts.LocalWriter.Write(ctx, text); err == nil {
			return ch, true
		}
		return "", false
	}

	// 임시 CLI 작성기 실행 (단발성 CLI 실행은 X11 상주 오너를 외부에서 전달받은 경우에만 사용)
	lw := NewLocalWriter(false, false)
	if ch, err := lw.Write(ctx, text); err == nil {
		return ch, true
	}
	if opts.AllowLocalX11 && opts.X11Owner != nil && os.Getenv("DISPLAY") != "" {
		if err := opts.X11Owner.SetText(text); err == nil {
			return "x11-xgb", true
		}
	}
	return "", false
}
