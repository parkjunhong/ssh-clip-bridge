// =======================================
// @author : parkjunhong77@gmail.com
// @title : DOCKMON1 호환 Write-Only SSH 클립보드 브릿지 바이너리 프로토콜 코덱
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하거나 `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 바이너리를 설치하십시오.
// =======================================

// Package clipbridge는 원격 SSH CLI/TUI 도구를 위한 Write-Only SSH 클립보드 브릿지(DOCKMON1 호환)
// 프로토콜 코덱, 클라이언트, 로컬 OS CLI 및 순수 Go X11(xgb) CLIPBOARD+PRIMARY 동시 작성기,
// OSC 52 인코더 및 DA2(61/65) 자동 판별기를 제공합니다.
package clipbridge

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"
)

// FileVersion은 동일 패키지에 대한 당일 커밋 순번 기반 버전(YYYY.MM.DD.N)입니다.
const FileVersion = "2026.12.28.1"

// Write-Only 바이너리 프로토콜(DOCKMON1 100% 하위 호환) 및 타임아웃 계층 상수입니다.
const (
	DefaultPort     = 24891
	Magic           = "DOCKMON1"
	HeaderLen       = 12 // Magic(8B) + uint32 Big-Endian Length(4B)
	MaxPayloadBytes = 2 * 1024 * 1024
	ResponseOK      = "OK\n"
	ResponseErr     = "ERR\n"

	ClientConnectTimeout = 400 * time.Millisecond
	ClientReadTimeout    = 4 * time.Second
	ServerClientTimeout  = 5 * time.Second
)

// 프로토콜 및 로컬 클립보드 처리 중 반환되는 센티넬 에러입니다.
var (
	// ErrEmptyPayload는 복사할 텍스트 페이로드가 비어 있을 때 반환됩니다.
	ErrEmptyPayload = errors.New("클립보드 페이로드가 비어 있습니다")
	// ErrPayloadTooBig은 페이로드 크기가 2 MiB 상한을 초과할 때 반환됩니다.
	ErrPayloadTooBig = errors.New("클립보드 페이로드가 최대 허용 크기(2 MiB)를 초과했습니다")
	// ErrInvalidMagic은 프레임 헤더의 8바이트 매직이 DOCKMON1과 일치하지 않을 때 반환됩니다.
	ErrInvalidMagic = errors.New("유효하지 않은 DOCKMON1 프로토콜 매직 헤더입니다")
	// ErrInvalidUTF8은 페이로드가 유효한 UTF-8 바이트 시퀀스가 아닐 때 반환됩니다.
	ErrInvalidUTF8 = errors.New("유효하지 않은 UTF-8 텍스트 페이로드입니다")
	// ErrBridgeRejected는 브릿지 서버가 요청을 거부하거나 연결 대상이 없을 때 반환됩니다.
	ErrBridgeRejected = errors.New("클립보드 브릿지 서버가 요청을 거부했습니다")
	// ErrNoLocalClipboard는 사용 가능한 로컬 OS 클립보드 도구나 X11 디스플레이가 없을 때 반환됩니다.
	ErrNoLocalClipboard = errors.New("사용 가능한 로컬 OS 클립보드 도구 또는 X11 디스플레이가 없습니다")
)

// EncodeFrame은 UTF-8 텍스트를 DOCKMON1(8B Magic + 4B Big-Endian Length + Payload) 프레임으로 인코딩합니다.
// 텍스트가 비어 있으면 ErrEmptyPayload, 2 MiB를 초과하면 ErrPayloadTooBig, 유효하지 않은 UTF-8이면 ErrInvalidUTF8을 반환합니다.
func EncodeFrame(text string) ([]byte, error) {
	raw := []byte(text)
	if len(raw) == 0 {
		return nil, ErrEmptyPayload
	}
	if len(raw) > MaxPayloadBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrPayloadTooBig, len(raw))
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	frame := make([]byte, HeaderLen+len(raw))
	copy(frame[:8], Magic)
	binary.BigEndian.PutUint32(frame[8:12], uint32(len(raw)))
	copy(frame[12:], raw)
	return frame, nil
}

// ReadFrame은 r로부터 DOCKMON1 프레임 1개를 읽고 매직·크기(1..2 MiB)·UTF-8 정합성을 검증해 반환합니다.
func ReadFrame(r io.Reader) (string, error) {
	if r == nil {
		return "", errors.New("입력이 nil 입니다")
	}
	var hdr [HeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return "", fmt.Errorf("DOCKMON1 헤더 수신 실패: %w", err)
	}
	if !bytes.Equal(hdr[:8], []byte(Magic)) {
		return "", ErrInvalidMagic
	}
	length := binary.BigEndian.Uint32(hdr[8:12])
	if length == 0 {
		return "", ErrEmptyPayload
	}
	if int(length) > MaxPayloadBytes {
		return "", fmt.Errorf("%w: %d bytes", ErrPayloadTooBig, length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return "", fmt.Errorf("DOCKMON1 본문 수신 실패: %w", err)
	}
	if !utf8.Valid(payload) {
		return "", ErrInvalidUTF8
	}
	return string(payload), nil
}
