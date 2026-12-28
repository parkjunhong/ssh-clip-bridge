// =======================================
// @author : parkjunhong77@gmail.com
// @title : ssh-clip-bridge Write-Only SSH 클립보드 브릿지 데몬 및 클라이언트 CLI 진입점
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

// Package main은 ssh-clip-bridge CLI 진입점, OS 시그널 컨텍스트 관리 및 종료 코드 일원화를 제공합니다.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/parkjunhong/ssh-clip-bridge/src/internal/cli"
)

// FileVersion은 동일 파일에 대한 당일 커밋 순번 기반 버전(YYYY.MM.DD.N)입니다.
const FileVersion = "2026.12.28.1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	info := cli.BuildInfo{
		Version:     Version,
		BuildDate:   BuildDate,
		Commit:      Commit,
		FileVersion: FileVersion,
	}
	streams := cli.IOStreams{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	return cli.Run(ctx, args, info, streams)
}
