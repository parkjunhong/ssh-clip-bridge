// =======================================
// @author : parkjunhong77@gmail.com
// @title : ssh-clip-bridge 빌드 버전 및 커밋 메타데이터
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

package main

// 빌드 시 -ldflags -X 로 주입되는 릴리스 메타데이터입니다.
var (
	Version   = "dev"
	BuildDate = "2026.12.28"
	Commit    = "unknown"
)
