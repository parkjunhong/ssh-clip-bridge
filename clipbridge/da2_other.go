//go:build !unix

// =======================================
// @author : parkjunhong77@gmail.com
// @title : 비-Unix 환경용 DA2 TTY 응답 수신 폴백 스텁
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go get github.com/parkjunhong/ssh-clip-bridge`로 Go 모듈에 추가하십시오.
// =======================================

package clipbridge

import "time"

func readDA2FromFD(int, time.Duration) string {
	return ""
}
