// =======================================
// @author : parkjunhong77@gmail.com
// @title : stderr TTY 스피너 단위 테스트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go test -race ./src/internal/spinner/...`로 테스트를 실행하십시오.
// =======================================

package spinner

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSpinnerTTYAndNonTTYBehavior(t *testing.T) {
	t.Parallel()

	// 1) TTY 활성 + verbose=false: 프레임 출력 및 Stop 안전 종료
	var ttyBuf syncBuffer
	sp := startWithOptions(context.Background(), "브릿지 확인", false, true, &ttyBuf, 10*time.Millisecond)
	time.Sleep(35 * time.Millisecond)
	sp.Stop("완료")
	// 중복 호출 안전성 검증
	sp.Stop("중복")

	out := ttyBuf.String()
	if !strings.Contains(out, "✓ 브릿지 확인: 완료") {
		t.Errorf("expected completion line, got %q", out)
	}

	// 2) 비-TTY: 출력 0바이트 (파이프 오염 방지)
	var pipeBuf syncBuffer
	spPipe := startWithOptions(context.Background(), "비대화형", false, false, &pipeBuf, 10*time.Millisecond)
	spPipe.Fail("오류")
	if pipeBuf.String() != "" {
		t.Errorf("expected empty output on non-TTY, got %q", pipeBuf.String())
	}

	// 3) verbose=true: 출력 0바이트 (디버그 로그 충돌 방지)
	var verbBuf syncBuffer
	spVerb := startWithOptions(context.Background(), "상세모드", true, true, &verbBuf, 10*time.Millisecond)
	spVerb.Stop("완료")
	if verbBuf.String() != "" {
		t.Errorf("expected empty output when verbose=true, got %q", verbBuf.String())
	}
}
