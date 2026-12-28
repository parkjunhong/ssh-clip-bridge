// =======================================
// @author : parkjunhong77@gmail.com
// @title : Write-Only 루프백 TCP·0600 Unix 소켓 클립보드 브릿지 데몬 서버
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

// Package daemon은 DOCKMON1 호환 Write-Only SSH 클립보드 브릿지 데몬 서버를 제공합니다.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parkjunhong/ssh-clip-bridge/src/clipbridge"
)

// Options는 Write-Only 클립보드 브릿지 데몬 실행 옵션입니다.
type Options struct {
	TCPPort    int                                          // 0이면 TCP 비활성, 양수면 127.0.0.1:<port> 바인딩
	TCPAddr    string                                       // 테스트용 루프백 주소 지정(예: "127.0.0.1:0"); 비어 있으면 TCPPort 사용
	SocketPath string                                       // 비어 있으면 Unix 소켓 비활성
	Handler    func(ctx context.Context, text string) error // nil이면 기본 LocalWriter(CLIPBOARD+PRIMARY+xgb+systemd 갱신) 사용
	LogWriter  io.Writer
	Verbose    bool
	OnReady    func(tcpAddr, sockPath string)
}

// Run은 루프백 TCP(127.0.0.1) 및 0600 Unix 도메인 소켓에서 Write-Only DOCKMON1 프레임 요청을 수신하여
// 로컬 클립보드(CLIPBOARD + PRIMARY)에 기록하며, ctx 취소 시 모든 리스너·고루틴·소켓 파일을 안전하게 정리합니다.
func Run(ctx context.Context, opts Options) error {
	if ctx == nil {
		ctx = context.Background()
	}
	logOut := opts.LogWriter
	if logOut == nil {
		logOut = io.Discard
	}

	var local *clipbridge.LocalWriter
	handler := opts.Handler
	if handler == nil {
		clipbridge.RefreshGUIEnvFromSystemd(ctx)
		local = clipbridge.NewLocalWriter(true, true)
		defer local.Close()
		handler = func(hctx context.Context, text string) error {
			ch, err := local.Write(hctx, text)
			if err != nil {
				if opts.Verbose {
					fmt.Fprintf(logOut, "[WARN] 로컬 클립보드 쓰기 실패: %v\n", err)
				}
				return err
			}
			if opts.Verbose {
				fmt.Fprintf(logOut, "[INFO] 클립보드 동기화 완료 (channel=%s, bytes=%d)\n", ch, len(text))
			}
			return nil
		}
	}

	var listeners []net.Listener
	boundTCP := ""
	boundSock := ""

	cleanup := func() {
		for _, ln := range listeners {
			if closeErr := ln.Close(); closeErr != nil {
				continue
			}
		}
		if boundSock != "" {
			if rmErr := os.Remove(boundSock); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				fmt.Fprintf(logOut, "[WARN] 소켓 파일 정리 실패(%s): %v\n", boundSock, rmErr)
			}
		}
	}

	// 1) TCP 루프백 바인딩 (0.0.0.0 등 비-루프백 바인딩 절대 금지)
	tcpTarget := strings.TrimSpace(opts.TCPAddr)
	if tcpTarget == "" && opts.TCPPort > 0 {
		tcpTarget = fmt.Sprintf("127.0.0.1:%d", opts.TCPPort)
	}
	if tcpTarget != "" {
		host, _, splitErr := net.SplitHostPort(tcpTarget)
		if splitErr != nil || !isLoopbackHost(host) {
			return fmt.Errorf("보안상 루프백 주소(127.0.0.1)에만 바인딩할 수 있습니다: %s", tcpTarget)
		}
		ln, err := net.Listen("tcp", tcpTarget)
		if err != nil {
			cleanup()
			return fmt.Errorf("클립보드 브릿지 TCP 바인딩 실패(%s): %w", tcpTarget, err)
		}
		listeners = append(listeners, ln)
		boundTCP = ln.Addr().String()
	}

	// 2) Unix 도메인 소켓 바인딩 (부모 디렉토리 0700, 소켓 파일 0600)
	sockPath := strings.TrimSpace(opts.SocketPath)
	if sockPath != "" {
		parent := filepath.Dir(sockPath)
		if err := os.MkdirAll(parent, 0o700); err != nil {
			cleanup()
			return fmt.Errorf("소켓 디렉토리 생성 실패(%s): %w", parent, err)
		}
		if chmodErr := os.Chmod(parent, 0o700); chmodErr != nil {
			fmt.Fprintf(logOut, "[WARN] 소켓 디렉토리 권한(0700) 설정 실패: %v\n", chmodErr)
		}
		if rmErr := os.Remove(sockPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			cleanup()
			return fmt.Errorf("기존 소켓 파일 제거 실패(%s): %w", sockPath, rmErr)
		}
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			cleanup()
			return fmt.Errorf("클립보드 브릿지 Unix 소켓 바인딩 실패(%s): %w", sockPath, err)
		}
		if err := os.Chmod(sockPath, 0o600); err != nil {
			if closeErr := ln.Close(); closeErr != nil {
				fmt.Fprintf(logOut, "[WARN] 소켓 리스너 닫기 실패: %v\n", closeErr)
			}
			cleanup()
			return fmt.Errorf("Unix 소켓 권한(0600) 설정 실패: %w", err)
		}
		listeners = append(listeners, ln)
		boundSock = sockPath
	}

	if len(listeners) == 0 {
		return errors.New("클립보드 브릿지에 활성화된 TCP 포트 또는 Unix 소켓이 없습니다")
	}

	fmt.Fprintf(logOut, "ssh-clip-bridge listening (tcp=%s, unix=%s)\n", boundTCP, boundSock)
	if opts.OnReady != nil {
		opts.OnReady(boundTCP, boundSock)
	}

	var wg sync.WaitGroup
	var stopOnce sync.Once
	stopListeners := func() {
		stopOnce.Do(func() {
			for _, ln := range listeners {
				if closeErr := ln.Close(); closeErr != nil {
					continue
				}
			}
		})
	}

	// 컨텍스트 취소 감시 -> 리스너 즉시 닫아 Accept 해제
	doneCtx := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stopListeners()
		case <-doneCtx:
		}
	}()

	for _, ln := range listeners {
		ln := ln
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				conn, err := ln.Accept()
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
						return
					}
					continue
				}
				wg.Add(1)
				go func(c net.Conn) {
					defer wg.Done()
					handleConn(ctx, c, handler)
				}(conn)
			}
		}()
	}

	<-ctx.Done()
	close(doneCtx)
	stopListeners()
	wg.Wait()

	if boundSock != "" {
		if rmErr := os.Remove(boundSock); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			fmt.Fprintf(logOut, "[WARN] 종료 시 소켓 파일 제거 실패(%s): %v\n", boundSock, rmErr)
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func handleConn(ctx context.Context, conn net.Conn, handler func(context.Context, string) error) {
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			return
		}
	}()

	if err := conn.SetDeadline(time.Now().Add(clipbridge.ServerClientTimeout)); err != nil {
		return
	}

	text, err := clipbridge.ReadFrame(conn)
	if err != nil {
		writeResp(conn, clipbridge.ResponseErr)
		return
	}

	hctx, cancel := context.WithTimeout(ctx, clipbridge.ServerClientTimeout)
	defer cancel()
	if err := handler(hctx, text); err != nil {
		writeResp(conn, clipbridge.ResponseErr)
		return
	}
	writeResp(conn, clipbridge.ResponseOK)
}

func writeResp(conn net.Conn, resp string) {
	if _, err := io.WriteString(conn, resp); err != nil {
		return
	}
}
