// =======================================
// @author : parkjunhong77@gmail.com
// @title : CLI Long Option 전용 파서 및 서브커맨드 단위 테스트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go test -race ./src/internal/cli/...`로 테스트를 실행하십시오.
// =======================================

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestParseArgsLongOptionOnlyStrictness(t *testing.T) {
	t.Parallel()

	// 단축 옵션 전면 거부 검증
	shortCases := [][]string{
		{"-h"},
		{"-v"},
		{"serve", "-p", "24891"},
		{"setup", "-f"},
		{"status", "-j"},
		{"copy", "-t", "abc"},
	}
	for _, args := range shortCases {
		if _, err := ParseArgs(args); err == nil {
			t.Errorf("ParseArgs(%v) expected error for short option, got nil", args)
		}
	}

	// 정상 Long Option 파싱 검증
	p, err := ParseArgs([]string{"setup", "--port=25000", "--migrate", "--force", "--verbose"})
	if err != nil {
		t.Fatalf("ParseArgs(setup) failed: %v", err)
	}
	if p.Command != "setup" || p.Port != 25000 || !p.Migrate || !p.Force || !p.Verbose {
		t.Fatalf("unexpected parsed setup args: %+v", p)
	}

	// 서브커맨드 범위 위반 옵션 거부
	if _, err := ParseArgs([]string{"serve", "--migrate"}); err == nil {
		t.Errorf("expected error for --migrate on serve")
	}
	if _, err := ParseArgs([]string{"copy", "--bridge-only", "--local-only"}); err == nil {
		t.Errorf("expected error for mutually exclusive --bridge-only and --local-only")
	}
	if _, err := ParseArgs([]string{"serve", "--port", "99999"}); err == nil {
		t.Errorf("expected error for out-of-range port")
	}
}

func TestRunHelpAndVersion(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	info := BuildInfo{Version: "v0.1.0", BuildDate: "2026.12.28", Commit: "abc1234", FileVersion: "2026.12.28.1"}
	streams := IOStreams{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}

	if err := Run(context.Background(), []string{"--version"}, info, streams); err != nil {
		t.Fatalf("Run(--version) failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "ssh-clip-bridge v0.1.0") {
		t.Errorf("unexpected version output: %q", stdout.String())
	}

	stdout.Reset()
	if err := Run(context.Background(), []string{"--help"}, info, streams); err != nil {
		t.Fatalf("Run(--help) failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "Long Option 전용") {
		t.Errorf("unexpected help output: %q", stdout.String())
	}
}
