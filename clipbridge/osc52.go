// =======================================
// @author : parkjunhong77@gmail.com
// @title : 터미널 OSC 52 클립보드 이스케이프 인코더(tmux/screen 패스스루 대응)
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하십시오.
// =======================================

package clipbridge

import (
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// MaxOSC52Bytes는 OSC 52 이스케이프 시퀀스로 전송할 원문 바이트 상한(약 75 KB, Base64 100 KB 이내)입니다.
const MaxOSC52Bytes = 74994

// IsVTE는 현재 세션이 VTE 계열 터미널(Terminator, GNOME Terminal 등)인지 반환합니다.
func IsVTE() bool {
	return strings.TrimSpace(os.Getenv("VTE_VERSION")) != ""
}

// FormatOSC52는 UTF-8 텍스트를 표준 OSC 52 시퀀스로 인코딩합니다.
// inTmux 또는 inScreen이 참이면 각 멀티플렉서의 DCS 패스스루 시퀀스로 감싸 반환합니다.
func FormatOSC52(text string, inTmux, inScreen bool) string {
	raw := []byte(text)
	if len(raw) > MaxOSC52Bytes {
		raw = raw[len(raw)-MaxOSC52Bytes:]
		// UTF-8 멀티바이트 문자 중간 절단 방지
		for len(raw) > 0 && (raw[0]&0xC0) == 0x80 {
			raw = raw[1:]
		}
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	seq := "\x1b]52;c;" + b64 + "\x07"
	if inTmux {
		return "\x1bPtmux;\x1b" + seq + "\x1b\\"
	}
	if inScreen {
		return "\x1bP" + seq + "\x1b\\"
	}
	return seq
}

// WriteOSC52는 대상 Writer에 현재 터미널 환경(tmux/screen)에 맞는 OSC 52 시퀀스를 기록합니다.
func WriteOSC52(w io.Writer, text string) error {
	if w == nil {
		return errors.New("출력 대상이 nil 입니다")
	}
	if text == "" {
		return ErrEmptyPayload
	}
	inTmux := os.Getenv("TMUX") != ""
	inScreen := !inTmux && strings.HasPrefix(os.Getenv("TERM"), "screen")
	_, err := io.WriteString(w, FormatOSC52(text, inTmux, inScreen))
	return err
}

// WriteOSC52TTY는 현재 TTY(stdout 또는 /dev/tty)에 OSC 52 클립보드 시퀀스를 직접 기록합니다.
func WriteOSC52TTY(text string) bool {
	if text == "" {
		return false
	}
	if term.IsTerminal(int(os.Stdout.Fd())) {
		if err := WriteOSC52(os.Stdout, text); err == nil {
			return true
		}
	}
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	defer func() {
		if closeErr := tty.Close(); closeErr != nil {
			return
		}
	}()
	return WriteOSC52(tty, text) == nil
}
