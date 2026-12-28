// =======================================
// @author : parkjunhong77@gmail.com
// @title : ssh-clip-bridge Long Option 전용 CLI 인자 파서 및 서브커맨드 실행기
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

// Package cli는 ssh-clip-bridge CLI의 Long Option 전용 인자 파싱,
// 서브커맨드 라우팅(serve, setup, status, copy, uninstall) 및 표준 도움말·버전 출력을 제공합니다.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/parkjunhong/ssh-clip-bridge/src/clipbridge"
	"github.com/parkjunhong/ssh-clip-bridge/src/internal/daemon"
	"github.com/parkjunhong/ssh-clip-bridge/src/internal/setup"
	"github.com/parkjunhong/ssh-clip-bridge/src/internal/spinner"
)

// BuildInfo는 실행 바이너리의 버전·빌드일자·커밋 메타데이터입니다.
type BuildInfo struct {
	Version     string
	BuildDate   string
	Commit      string
	FileVersion string
}

// IOStreams는 CLI 입출력 스트림 및 실행 의존성 주입 구조체입니다.
type IOStreams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// ParsedArgs는 파싱된 서브커맨드와 Long Option 값입니다.
type ParsedArgs struct {
	Command     string // serve | setup | status | copy | uninstall | ""
	ShowHelp    bool
	ShowVersion bool

	Port        int
	PortSet     bool
	SocketPath  string
	BinPath     string
	Text        string
	TextSet     bool
	Force       bool
	Migrate     bool
	NoSystemd   bool
	NoSSHConfig bool
	JSONOutput  bool
	BridgeOnly  bool
	LocalOnly   bool
	Verbose     bool
}

// ParseArgs는 Long Option 전용 규칙으로 CLI 인자를 파싱합니다.
// 단일 하이픈 Short Option(-h, -p 등)은 엄격하게 오류로 거부합니다.
func ParseArgs(args []string) (ParsedArgs, error) {
	parsed := ParsedArgs{
		Port: clipbridge.DefaultPort,
	}

	if len(args) == 0 {
		parsed.ShowHelp = true
		return parsed, nil
	}

	startIdx := 0
	first := args[0]
	switch first {
	case "serve", "setup", "status", "copy", "uninstall":
		parsed.Command = first
		startIdx = 1
	case "--help":
		parsed.ShowHelp = true
		return parsed, nil
	case "--version":
		parsed.ShowVersion = true
		return parsed, nil
	default:
		if strings.HasPrefix(first, "-") {
			if err := validateLongOptionPrefix(first); err != nil {
				return parsed, err
			}
			return parsed, fmt.Errorf("알 수 없는 옵션입니다: %s (--help 참조)", first)
		}
		return parsed, fmt.Errorf("알 수 없는 서브커맨드입니다: %s (--help 참조)", first)
	}

	for i := startIdx; i < len(args); i++ {
		raw := args[i]
		if err := validateLongOptionPrefix(raw); err != nil {
			return parsed, err
		}
		if !strings.HasPrefix(raw, "--") {
			return parsed, fmt.Errorf("예상하지 못한 위치 인자입니다: %s (--help 참조)", raw)
		}

		name := raw
		val := ""
		hasInlineVal := false
		if eqIdx := strings.IndexByte(raw, '='); eqIdx >= 0 {
			name = raw[:eqIdx]
			val = raw[eqIdx+1:]
			hasInlineVal = true
		}

		nextValue := func(optName string) (string, error) {
			if hasInlineVal {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s 옵션에는 값이 필요합니다", optName)
			}
			i++
			return args[i], nil
		}

		switch name {
		case "--help":
			parsed.ShowHelp = true
		case "--version":
			parsed.ShowVersion = true
		case "--verbose":
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.Verbose = true
		case "--port":
			v, err := nextValue("--port")
			if err != nil {
				return parsed, err
			}
			p, convErr := strconv.Atoi(v)
			if convErr != nil || p < 0 || p > 65535 {
				return parsed, fmt.Errorf("유효하지 않은 --port 값입니다(0..65535): %s", v)
			}
			parsed.Port = p
			parsed.PortSet = true
		case "--socket":
			v, err := nextValue("--socket")
			if err != nil {
				return parsed, err
			}
			parsed.SocketPath = v
		case "--bin":
			if parsed.Command != "setup" {
				return parsed, fmt.Errorf("--bin 옵션은 setup 서브커맨드에서만 사용할 수 있습니다")
			}
			v, err := nextValue("--bin")
			if err != nil {
				return parsed, err
			}
			parsed.BinPath = v
		case "--force":
			if parsed.Command != "setup" {
				return parsed, fmt.Errorf("--force 옵션은 setup 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.Force = true
		case "--migrate":
			if parsed.Command != "setup" {
				return parsed, fmt.Errorf("--migrate 옵션은 setup 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.Migrate = true
		case "--no-systemd":
			if parsed.Command != "setup" && parsed.Command != "uninstall" {
				return parsed, fmt.Errorf("--no-systemd 옵션은 setup/uninstall 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.NoSystemd = true
		case "--no-ssh-config":
			if parsed.Command != "setup" && parsed.Command != "uninstall" {
				return parsed, fmt.Errorf("--no-ssh-config 옵션은 setup/uninstall 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.NoSSHConfig = true
		case "--json":
			if parsed.Command != "status" {
				return parsed, fmt.Errorf("--json 옵션은 status 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.JSONOutput = true
		case "--text":
			if parsed.Command != "copy" {
				return parsed, fmt.Errorf("--text 옵션은 copy 서브커맨드에서만 사용할 수 있습니다")
			}
			v, err := nextValue("--text")
			if err != nil {
				return parsed, err
			}
			parsed.Text = v
			parsed.TextSet = true
		case "--bridge-only":
			if parsed.Command != "copy" {
				return parsed, fmt.Errorf("--bridge-only 옵션은 copy 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.BridgeOnly = true
		case "--local-only":
			if parsed.Command != "copy" {
				return parsed, fmt.Errorf("--local-only 옵션은 copy 서브커맨드에서만 사용할 수 있습니다")
			}
			if hasInlineVal {
				return parsed, fmt.Errorf("%s 옵션은 값을 받지 않습니다", name)
			}
			parsed.LocalOnly = true
		default:
			return parsed, fmt.Errorf("알 수 없는 옵션입니다: %s (--help 참조)", raw)
		}
	}

	if parsed.BridgeOnly && parsed.LocalOnly {
		return parsed, errors.New("--bridge-only 와 --local-only 옵션은 함께 사용할 수 없습니다")
	}

	return parsed, nil
}

func validateLongOptionPrefix(arg string) error {
	if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") {
		return fmt.Errorf("단축 옵션(%s)은 지원하지 않습니다. Long Option(--help 등)만 사용하십시오", arg)
	}
	return nil
}

// Run은 파싱된 CLI 인자에 따라 ssh-clip-bridge 서브커맨드를 실행합니다.
func Run(ctx context.Context, args []string, info BuildInfo, ioStreams IOStreams) error {
	if ctx == nil {
		ctx = context.Background()
	}
	parsed, err := ParseArgs(args)
	if err != nil {
		return err
	}
	if parsed.ShowHelp {
		PrintHelp(ioStreams.Stdout)
		return nil
	}
	if parsed.ShowVersion {
		fmt.Fprintf(ioStreams.Stdout, "ssh-clip-bridge %s (build=%s, commit=%s, file=%s)\n",
			info.Version, info.BuildDate, info.Commit, info.FileVersion)
		return nil
	}

	switch parsed.Command {
	case "serve":
		return daemon.Run(ctx, daemon.Options{
			TCPPort:    parsed.Port,
			SocketPath: parsed.SocketPath,
			LogWriter:  ioStreams.Stderr,
			Verbose:    parsed.Verbose,
		})
	case "setup":
		sp := spinner.Start(ctx, "SSH 클립보드 브릿지 구성", parsed.Verbose)
		res, setupErr := setup.Setup(ctx, setup.Options{
			BinPath:            parsed.BinPath,
			Port:               parsed.Port,
			SocketPath:         parsed.SocketPath,
			Force:              parsed.Force,
			Migrate:            parsed.Migrate,
			ConfigureSSHConfig: !parsed.NoSSHConfig,
			ConfigureService:   !parsed.NoSystemd,
			Stdout:             ioStreams.Stdout,
			Stderr:             ioStreams.Stderr,
			Verbose:            parsed.Verbose,
		})
		if setupErr != nil {
			sp.Fail("오류")
			return setupErr
		}
		sp.Stop(res.Action)
		return nil
	case "status":
		sp := spinner.Start(ctx, "SSH 클립보드 브릿지 상태 점검", parsed.Verbose || parsed.JSONOutput)
		report, statusErr := setup.ProbeStatus(ctx, setup.Options{
			Port:       parsed.Port,
			SocketPath: parsed.SocketPath,
		})
		if statusErr != nil {
			sp.Fail("오류")
			return statusErr
		}
		sp.Stop("완료")
		if parsed.JSONOutput {
			enc := json.NewEncoder(ioStreams.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(report)
		}
		printStatusText(ioStreams.Stdout, report)
		return nil
	case "copy":
		return runCopy(ctx, parsed, ioStreams)
	case "uninstall":
		sp := spinner.Start(ctx, "SSH 클립보드 브릿지 제거", parsed.Verbose)
		unErr := setup.Uninstall(ctx, setup.Options{
			ConfigureSSHConfig: !parsed.NoSSHConfig,
			ConfigureService:   !parsed.NoSystemd,
			Stdout:             ioStreams.Stdout,
			Stderr:             ioStreams.Stderr,
			Verbose:            parsed.Verbose,
		})
		if unErr != nil {
			sp.Fail("오류")
			return unErr
		}
		sp.Stop("완료")
		return nil
	default:
		PrintHelp(ioStreams.Stdout)
		return nil
	}
}

func runCopy(ctx context.Context, parsed ParsedArgs, ioStreams IOStreams) error {
	text := parsed.Text
	if !parsed.TextSet {
		raw, err := io.ReadAll(io.LimitReader(ioStreams.Stdin, clipbridge.MaxPayloadBytes+1))
		if err != nil {
			return fmt.Errorf("표준 입력 읽기 실패: %w", err)
		}
		if len(raw) > clipbridge.MaxPayloadBytes {
			return fmt.Errorf("%w: %d bytes 이상", clipbridge.ErrPayloadTooBig, len(raw))
		}
		text = string(raw)
	}
	if text == "" {
		return clipbridge.ErrEmptyPayload
	}

	opts := clipbridge.DefaultCopyOptions()
	opts.Bridge.Port = parsed.Port
	opts.Bridge.SocketPath = parsed.SocketPath
	if parsed.BridgeOnly {
		opts.AllowLocal = false
		opts.AllowLocalX11 = false
		opts.AllowBridge = true
		opts.AllowOSC52 = false
	} else if parsed.LocalOnly {
		opts.AllowLocal = true
		opts.AllowLocalX11 = false
		opts.AllowBridge = false
		opts.AllowOSC52 = false
	}

	sp := spinner.Start(ctx, "클립보드 복사 전송", parsed.Verbose)
	res, err := clipbridge.Copy(ctx, text, opts)
	if err != nil {
		sp.Fail("실패")
		if res.SetupHint != "" {
			fmt.Fprintf(ioStreams.Stderr, "\n%s\n", res.SetupHint)
		}
		return err
	}
	sp.Stop(res.Method)

	if parsed.Verbose {
		fmt.Fprintf(ioStreams.Stderr, "[INFO] 복사 완료 (method=%s, verified=%t, bytes=%d)\n", res.Method, res.Verified, len(text))
	}
	if res.SetupHint != "" {
		fmt.Fprintf(ioStreams.Stderr, "[WARN] SSH 브릿지 연결 실패(%v)로 %s 폴백을 사용했습니다.\n%s\n", res.BridgeErr, res.Method, res.SetupHint)
	}
	return nil
}

func printStatusText(w io.Writer, r setup.StatusReport) {
	fmt.Fprintf(w, "ssh-clip-bridge 상태 진단\n")
	fmt.Fprintf(w, "  OS                      : %s\n", r.OS)
	fmt.Fprintf(w, "  대상 포트               : 127.0.0.1:%d (listening=%t)\n", r.Port, r.PortListening)
	if r.SocketPath != "" {
		fmt.Fprintf(w, "  Unix 소켓               : %s (listening=%t)\n", r.SocketPath, r.SocketListening)
	}
	fmt.Fprintf(w, "  세션 환경               : remote_ssh=%t, gui_display=%t\n", r.InRemoteSSH, r.HasGUIDisplay)
	fmt.Fprintf(w, "  공용 서비스             : installed=%t, active=%t\n", r.PublicServiceInstalled, r.PublicServiceActive)
	fmt.Fprintf(w, "  레거시 dockmon 서비스   : installed=%t, active=%t\n", r.LegacyDockmonInstalled, r.LegacyDockmonActive)
	fmt.Fprintf(w, "  ~/.ssh/config 블록      : public=%t, legacy_dockmon=%t\n", r.SSHConfigPublicBlock, r.SSHConfigLegacyBlock)
	backends := "없음"
	if len(r.LocalBackends) > 0 {
		backends = strings.Join(r.LocalBackends, ", ")
	}
	fmt.Fprintf(w, "  로컬 클립보드 백엔드    : %s\n", backends)
	fmt.Fprintf(w, "  브릿지 준비 상태        : %t\n", r.Ready)
}

// PrintHelp는 Long Option 전용 사용법 및 서브커맨드 설명을 출력합니다.
func PrintHelp(w io.Writer) {
	fmt.Fprint(w, `사용법: ssh-clip-bridge <서브커맨드> [옵션]

원격 SSH CLI/TUI 도구(dockmon, secaudit 등)를 위한 공용 Write-Only SSH 클립보드
브릿지 데몬(CLIPBOARD + PRIMARY 동시 동기화) 및 클라이언트 CLI입니다.

서브커맨드:
  serve       Write-Only 클립보드 브릿지 데몬을 포그라운드로 실행합니다.
  setup       로컬 PC의 ~/.ssh/config 및 사용자 데몬 서비스를 멱등 구성합니다.
              (이미 설치·실행 중인 경우 기존 상태를 유지하며 중복 설치를 방지합니다.)
  status      공용/레거시 서비스, 리스너, SSH 설정 및 로컬 클립보드 백엔드 상태를 점검합니다.
  copy        표준 입력(stdin) 또는 --text 값을 표준 우선순위로 클립보드에 복사합니다.
  uninstall   공용 ssh-clip-bridge 서비스 및 ~/.ssh/config 마커 블록을 제거합니다.

옵션 (Long Option 전용, 단일 하이픈 단축 옵션 미지원):
  --port <PORT>        루프백 TCP 포트 (기본값: 24891, serve에서 0 지정 시 TCP 비활성)
  --socket <PATH>      Unix 도메인 소켓 경로 (0600 권한, 지정 시 TCP보다 우선)
  --bin <PATH>         [setup] 서비스 ExecStart에 등록할 바이너리 경로 직접 지정
  --force              [setup] 이미 설치된 공용 브릿지가 있어도 강제 재구성
  --migrate            [setup] 기존 dockmon-clipboard-bridge.service 및 레거시 SSH 블록을
                       공용 ssh-clip-bridge로 안전하게 전환
  --no-systemd         [setup|uninstall] 사용자 데몬 서비스(systemd/LaunchAgent) 구성 제외
  --no-ssh-config      [setup|uninstall] ~/.ssh/config RemoteForward 마커 블록 변경 제외
  --json               [status] 진단 결과를 JSON 형식으로 출력
  --text <TEXT>        [copy] stdin 대신 지정한 텍스트를 복사
  --bridge-only        [copy] 로컬/OSC 52를 건너뛰고 ssh-clip-bridge로만 전송
  --local-only         [copy] 브릿지/OSC 52를 건너뛰고 로컬 클립보드에만 기록
  --verbose            상세 진단 로그를 표준 에러(stderr)로 출력
  --version            버전 및 빌드 정보 출력
  --help               도움말 출력

예시:
  ssh-clip-bridge setup
  ssh-clip-bridge setup --migrate
  ssh-clip-bridge status --json
  ssh-clip-bridge serve --port 24891
  printf 'hello' | ssh-clip-bridge copy --bridge-only
`)
}
