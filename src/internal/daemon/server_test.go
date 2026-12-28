// =======================================
// @author : parkjunhong77@gmail.com
// @title : Write-Only 클립보드 브릿지 데몬 서버 단위·통합 테스트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go test -race ./src/internal/daemon/...`로 테스트를 실행하십시오.
// =======================================

package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/parkjunhong/ssh-clip-bridge/src/clipbridge"
)

func TestDaemonTCPUnixRoundTripAndSecurity(t *testing.T) {
	t.Parallel()

	sockPath := filepath.Join(t.TempDir(), "bridge.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var received []string

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{
			TCPAddr:    "127.0.0.1:0",
			SocketPath: sockPath,
			Handler: func(_ context.Context, text string) error {
				mu.Lock()
				received = append(received, text)
				mu.Unlock()
				return nil
			},
			OnReady: func(tcpAddr, _ string) {
				readyCh <- tcpAddr
			},
		})
	}()

	var tcpAddr string
	select {
	case tcpAddr = <-readyCh:
	case err := <-errCh:
		t.Fatalf("daemon exited early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not become ready")
	}

	// 소켓 권한 0600 검증
	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("socket perm = %o, want 0600", perm)
	}

	// 1) Unix 소켓 왕복 전송
	if err := clipbridge.SendToBridge(ctx, "unix-한글-페이로드", sockPath, 0); err != nil {
		t.Fatalf("SendToBridge(unix) failed: %v", err)
	}

	// 2) 루프백 TCP 왕복 전송
	_, portStr, err := net.SplitHostPort(tcpAddr)
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("Atoi: %v", err)
	}
	if err := clipbridge.SendToBridge(ctx, "tcp-payload-123", "", port); err != nil {
		t.Fatalf("SendToBridge(tcp) failed: %v", err)
	}

	// 3) 0.0.0.0 바인딩 보안 차단 검증
	if err := Run(ctx, Options{TCPAddr: "0.0.0.0:24891"}); err == nil {
		t.Errorf("expected 0.0.0.0 binding to be rejected")
	}

	// 4) 핸들러 오류 시 ERR\n 반환 검증
	failCtx, failCancel := context.WithCancel(context.Background())
	defer failCancel()
	failReady := make(chan string, 1)
	go func() {
		if runErr := Run(failCtx, Options{
			TCPAddr: "127.0.0.1:0",
			Handler: func(context.Context, string) error {
				return errors.New("clipboard write failed")
			},
			OnReady: func(addr, _ string) {
				failReady <- addr
			},
		}); runErr != nil {
			return
		}
	}()
	failAddr := <-failReady
	_, failPortStr, err := net.SplitHostPort(failAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(fail): %v", err)
	}
	failPort, err := strconv.Atoi(failPortStr)
	if err != nil {
		t.Fatalf("Atoi(fail): %v", err)
	}
	if err := clipbridge.SendToBridge(ctx, "will-fail", "", failPort); !errors.Is(err, clipbridge.ErrBridgeRejected) {
		t.Errorf("expected ErrBridgeRejected, got %v", err)
	}
	failCancel()

	// 5) 컨텍스트 취소 후 정상 종료 및 Unix 소켓 파일 정리 검증
	cancel()
	select {
	case runErr := <-errCh:
		if runErr != nil {
			t.Fatalf("daemon returned error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not stop after cancel")
	}

	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Errorf("unix socket should be removed on shutdown, err=%v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 || received[0] != "unix-한글-페이로드" || received[1] != "tcp-payload-123" {
		t.Errorf("received = %v", received)
	}
}
