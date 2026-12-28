// =======================================
// @author : parkjunhong77@gmail.com
// @title : 대화형 터미널(stderr TTY) 전용 실시간 진행 회전 스피너
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

// Package spinner는 장시간 또는 원격 통신 작업 시 stderr TTY 환경에서만
// 회전 스피너와 경과 시간을 실시간 표시하고 안전하게 종료하는 유틸리티를 제공합니다.
package spinner

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// StepSpinner는 대화형 터미널(stderr TTY) 환경에서 작업의 진행 상태와 경과 시간을 표시합니다.
type StepSpinner struct {
	label   string
	verbose bool
	isTTY   bool
	out     io.Writer
	startAt time.Time
	cancel  context.CancelFunc
	doneCh  chan struct{}
	once    sync.Once
}

// Start는 stderr TTY이며 verbose가 비활성인 경우 회전 스피너 고루틴을 시작합니다.
func Start(parentCtx context.Context, label string, verbose bool) *StepSpinner {
	return startWithOptions(parentCtx, label, verbose, isStderrTTY(), os.Stderr, 150*time.Millisecond)
}

func startWithOptions(parentCtx context.Context, label string, verbose, isTTY bool, out io.Writer, interval time.Duration) *StepSpinner {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if out == nil {
		out = io.Discard
	}
	if interval <= 0 {
		interval = 150 * time.Millisecond
	}
	sp := &StepSpinner{
		label:   label,
		verbose: verbose,
		isTTY:   isTTY,
		out:     out,
		startAt: time.Now(),
	}

	if !isTTY || verbose {
		return sp
	}

	ctx, cancel := context.WithCancel(parentCtx)
	sp.cancel = cancel
	sp.doneCh = make(chan struct{})

	go func() {
		defer close(sp.doneCh)
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		idx := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				elapsed := int(time.Since(sp.startAt).Seconds())
				fmt.Fprintf(sp.out, "\r\033[K  \033[36m%s\033[0m %s: \033[2m진행 중... (%ds)\033[0m",
					frames[idx%len(frames)], sp.label, elapsed)
				idx++
			}
		}
	}()

	return sp
}

// Stop은 스피너 고루틴을 안전하게 종료하고 성공 상태(✓)를 출력합니다.
func (sp *StepSpinner) Stop(resultText string) {
	sp.finish("✓", resultText, "완료")
}

// Fail은 스피너 고루틴을 안전하게 종료하고 실패 상태(✗)를 출력합니다.
func (sp *StepSpinner) Fail(resultText string) {
	sp.finish("✗", resultText, "실패")
}

func (sp *StepSpinner) finish(mark, resultText, fallback string) {
	if sp == nil {
		return
	}
	sp.once.Do(func() {
		if sp.cancel != nil {
			sp.cancel()
			<-sp.doneCh
		}
		if resultText == "" {
			resultText = fallback
		}
		if sp.isTTY && !sp.verbose {
			elapsed := int(time.Since(sp.startAt).Seconds())
			fmt.Fprintf(sp.out, "\r\033[K  %s %s: %s (%ds)\n", mark, sp.label, resultText, elapsed)
		}
	})
}

func isStderrTTY() bool {
	stat, err := os.Stderr.Stat()
	if err != nil {
		return false
	}
	return (stat.Mode() & os.ModeCharDevice) != 0
}
