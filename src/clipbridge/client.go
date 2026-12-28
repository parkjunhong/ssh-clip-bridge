// =======================================
// @author : parkjunhong77@gmail.com
// @title : DOCKMON1 호환 Write-Only SSH 클립보드 브릿지 클라이언트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하십시오.
// =======================================

package clipbridge

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// BridgeOptions는 Write-Only SSH 클립보드 브릿지 연결 설정입니다.
// SocketPath가 지정되면 TCP 루프백(127.0.0.1:Port)보다 우선 시도합니다.
type BridgeOptions struct {
	Port       int    // 기본값: DefaultPort(24891), 0 이하이면 TCP 비활성화
	SocketPath string // 비어 있지 않으면 Unix 도메인 소켓을 최우선 시도
}

// SendToBridge는 Unix 도메인 소켓 -> 127.0.0.1:<port> 순으로 Write-Only DOCKMON1 브릿지에
// UTF-8 텍스트를 전송하고 응답("OK\n")을 검증하여 성공 여부를 반환합니다.
// connect 400ms / read 4.0s 타임아웃 계층을 준수합니다.
func SendToBridge(ctx context.Context, text, socketPath string, port int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	frame, err := EncodeFrame(text)
	if err != nil {
		return err
	}

	var lastErr error
	if sock := strings.TrimSpace(socketPath); sock != "" {
		if sendErr := sendFrameOverNetwork(ctx, "unix", sock, frame); sendErr == nil {
			return nil
		} else {
			lastErr = sendErr
		}
	}

	if port > 0 {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		if sendErr := sendFrameOverNetwork(ctx, "tcp", addr, frame); sendErr == nil {
			return nil
		} else {
			lastErr = sendErr
		}
	}

	if lastErr != nil {
		return lastErr
	}
	return ErrBridgeRejected
}

// ProbeBridge는 클립보드 데이터를 전송하지 않고 Unix 소켓 또는 127.0.0.1:<port> 리스너가
// 현재 연결 가능한지 빠르게 확인합니다.
func ProbeBridge(ctx context.Context, socketPath string, port int) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if sock := strings.TrimSpace(socketPath); sock != "" {
		if probeNetwork(ctx, "unix", sock) {
			return true
		}
	}
	if port > 0 {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		if probeNetwork(ctx, "tcp", addr) {
			return true
		}
	}
	return false
}

func probeNetwork(ctx context.Context, network, addr string) bool {
	dialer := &net.Dialer{Timeout: ClientConnectTimeout}
	connCtx, cancel := context.WithTimeout(ctx, ClientConnectTimeout)
	defer cancel()
	conn, err := dialer.DialContext(connCtx, network, addr)
	if err != nil {
		return false
	}
	if closeErr := conn.Close(); closeErr != nil {
		return true
	}
	return true
}

func sendFrameOverNetwork(ctx context.Context, network, addr string, frame []byte) error {
	dialer := &net.Dialer{Timeout: ClientConnectTimeout}
	connCtx, cancel := context.WithTimeout(ctx, ClientConnectTimeout)
	conn, err := dialer.DialContext(connCtx, network, addr)
	cancel()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			return
		}
	}()

	deadline := time.Now().Add(ClientReadTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if dlErr := conn.SetDeadline(deadline); dlErr != nil {
		return dlErr
	}
	if _, writeErr := conn.Write(frame); writeErr != nil {
		return writeErr
	}

	reader := bufio.NewReader(conn)
	resp, readErr := reader.ReadString('\n')
	if readErr != nil {
		return readErr
	}
	if resp != ResponseOK {
		return fmt.Errorf("%w: %s", ErrBridgeRejected, strings.TrimSpace(resp))
	}
	return nil
}
