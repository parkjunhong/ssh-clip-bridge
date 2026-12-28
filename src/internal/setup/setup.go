// =======================================
// @author : parkjunhong77@gmail.com
// @title : 로컬 PC용 공용 SSH 클립보드 브릿지 멱등 설치기, 중복 설치 방지 및 레거시 마이그레이션
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.
// =======================================

// Package setup은 ~/.ssh/config(ControlMaster + Match !user git !exec + RemoteForward) 및
// Linux systemd --user / macOS LaunchAgent 브릿지 서비스의 멱등 구성, 중복 설치 방지,
// 레거시 dockmon-clipboard-bridge.service 마이그레이션, 상태 점검 및 제거 기능을 제공합니다.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/parkjunhong/ssh-clip-bridge/src/clipbridge"
)

// 서비스 유닛명, LaunchAgent 식별자 및 ~/.ssh/config 마커 블록 경계 상수입니다.
const (
	ServiceName              = "ssh-clip-bridge.service"
	LegacyDockmonServiceName = "dockmon-clipboard-bridge.service"

	LaunchAgentLabel    = "io.github.parkjunhong.ssh-clip-bridge"
	LaunchAgentFilename = "io.github.parkjunhong.ssh-clip-bridge.plist"

	SSHConfigMarkerStart     = "# >>> sciectl:tool:ssh-clip-bridge >>>"
	SSHConfigMarkerEnd       = "# <<< sciectl:tool:ssh-clip-bridge <<<"
	LegacyDockmonMarkerStart = "# >>> sciectl:tool:dockmon-ssh-clipboard >>>"
	LegacyDockmonMarkerEnd   = "# <<< sciectl:tool:dockmon-ssh-clipboard <<<"
)

// StatusReport는 현재 호스트의 ssh-clip-bridge 및 레거시 브릿지 설치·동작 진단 결과입니다.
type StatusReport struct {
	OS                     string   `json:"os"`
	Port                   int      `json:"port"`
	SocketPath             string   `json:"socket_path,omitempty"`
	InRemoteSSH            bool     `json:"in_remote_ssh"`
	HasGUIDisplay          bool     `json:"has_gui_display"`
	PublicServiceInstalled bool     `json:"public_service_installed"`
	PublicServiceActive    bool     `json:"public_service_active"`
	LegacyDockmonInstalled bool     `json:"legacy_dockmon_installed"`
	LegacyDockmonActive    bool     `json:"legacy_dockmon_active"`
	PortListening          bool     `json:"port_listening"`
	SocketListening        bool     `json:"socket_listening"`
	SSHConfigPublicBlock   bool     `json:"ssh_config_public_block"`
	SSHConfigLegacyBlock   bool     `json:"ssh_config_legacy_block"`
	LocalBackends          []string `json:"local_backends"`
	Ready                  bool     `json:"ready"`
}

// Options는 setup / status / uninstall 실행 시 환경·경로·명령 실행기를 주입할 수 있는 옵션입니다.
type Options struct {
	BinPath            string
	Port               int
	SocketPath         string
	HomeDir            string
	Force              bool
	Migrate            bool
	ConfigureSSHConfig bool
	ConfigureService   bool
	GOOS               string
	Stdout             io.Writer
	Stderr             io.Writer
	Verbose            bool

	LookupEnv         func(string) string
	IsGraphicalActive func(context.Context) bool
	IsServiceActive   func(ctx context.Context, unit string) bool
	ProbeListener     func(ctx context.Context, socketPath string, port int) bool
	RunCommand        func(ctx context.Context, name string, args ...string) error
}

// Result는 Setup 실행 결과 요약입니다.
type Result struct {
	Action        string // installed | migrated | reconfigured | skipped_existing | skipped_remote_ssh | skipped_no_gui
	Message       string
	SSHConfigPath string
	ServicePath   string
}

// BuildSSHConfigBlock은 다중 탭 무경고 ControlMaster + Match !user git !exec RemoteForward 블록을 생성합니다.
func BuildSSHConfigBlock(port int) []string {
	if port <= 0 {
		port = clipbridge.DefaultPort
	}
	return []string{
		SSHConfigMarkerStart,
		"Match !user git !host github.com,*.github.com,gitlab.com,*.gitlab.com,bitbucket.org",
		"    ControlMaster auto",
		"    ControlPath ~/.ssh/cm-%C",
		"    ControlPersist 60s",
		`Match !user git !host github.com,*.github.com,gitlab.com,*.gitlab.com,bitbucket.org !exec "ssh -F /dev/null -O check -S ~/.ssh/cm-%C %h >/dev/null 2>&1"`,
		fmt.Sprintf("    RemoteForward 127.0.0.1:%d 127.0.0.1:%d", port, port),
		SSHConfigMarkerEnd,
	}
}

// MergeSSHConfigBlock은 기존 ~/.ssh/config 텍스트에 공용 ssh-clip-bridge 마커 블록을 멱등하게 삽입 또는 교체합니다.
// replaceLegacy가 true이면 기존 레거시 dockmon-ssh-clipboard 마커 블록도 함께 제거·치환하여 중복 RemoteForward를 방지합니다.
func MergeSSHConfigBlock(existing string, port int, replaceLegacy bool) string {
	block := BuildSSHConfigBlock(port)
	var lines []string
	if existing != "" {
		lines = strings.Split(strings.TrimRight(existing, "\n"), "\n")
	}

	out := make([]string, 0, len(lines)+len(block)+1)
	inPublic := false
	inLegacy := false
	inserted := false

	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if !inPublic && !inLegacy && s == SSHConfigMarkerStart {
			inPublic = true
			if !inserted {
				out = append(out, block...)
				inserted = true
			}
			continue
		}
		if inPublic {
			if s == SSHConfigMarkerEnd {
				inPublic = false
			}
			continue
		}
		if replaceLegacy && !inPublic && !inLegacy && s == LegacyDockmonMarkerStart {
			inLegacy = true
			if !inserted {
				out = append(out, block...)
				inserted = true
			}
			continue
		}
		if inLegacy {
			if s == LegacyDockmonMarkerEnd {
				inLegacy = false
			}
			continue
		}
		out = append(out, ln)
	}

	if !inserted {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, block...)
	}
	return strings.Join(out, "\n") + "\n"
}

// RemoveSSHConfigBlock은 ~/.ssh/config 텍스트에서 공용 ssh-clip-bridge 마커 블록을 제거합니다.
func RemoveSSHConfigBlock(existing string) (string, bool) {
	if existing == "" {
		return "", false
	}
	lines := strings.Split(strings.TrimRight(existing, "\n"), "\n")
	out := make([]string, 0, len(lines))
	inBlock := false
	removed := false
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if !inBlock && s == SSHConfigMarkerStart {
			inBlock = true
			removed = true
			continue
		}
		if inBlock {
			if s == SSHConfigMarkerEnd {
				inBlock = false
			}
			continue
		}
		out = append(out, ln)
	}
	if !removed {
		return existing, false
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return "", true
	}
	return strings.Join(out, "\n") + "\n", true
}

// BuildSystemdUserUnit은 graphical-session.target 활성 여부에 맞추어 systemd --user 유닛 본문을 생성합니다.
func BuildSystemdUserUnit(binPath string, port int, graphicalActive bool) string {
	if port <= 0 {
		port = clipbridge.DefaultPort
	}
	partOf := ""
	wanted := "default.target"
	if graphicalActive {
		partOf = "PartOf=graphical-session.target\n"
		wanted = "graphical-session.target"
	}
	execPath := binPath
	if strings.ContainsAny(execPath, " \t") {
		execPath = `"` + execPath + `"`
	}
	return fmt.Sprintf(
		"[Unit]\n"+
			"Description=ssh-clip-bridge Write-Only SSH Clipboard Bridge (Loopback)\n"+
			"%s"+
			"After=graphical-session.target\n\n"+
			"[Service]\n"+
			"Type=simple\n"+
			"ExecStart=%s serve --port %d\n"+
			"Restart=on-failure\n"+
			"RestartSec=2\n\n"+
			"[Install]\n"+
			"WantedBy=%s\n",
		partOf, execPath, port, wanted,
	)
}

// BuildLaunchAgentPlist는 macOS 사용자 LaunchAgent plist 문서를 생성합니다.
func BuildLaunchAgentPlist(binPath string, port int) string {
	if port <= 0 {
		port = clipbridge.DefaultPort
	}
	escapedBin := xmlEscape(binPath)
	return fmt.Sprintf(
		`<?xml version="1.0" encoding="UTF-8"?>`+"\n"+
			`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">`+"\n"+
			`<plist version="1.0">`+"\n"+
			`<dict>`+"\n"+
			`  <key>Label</key>`+"\n"+
			`  <string>%s</string>`+"\n"+
			`  <key>ProgramArguments</key>`+"\n"+
			`  <array>`+"\n"+
			`    <string>%s</string>`+"\n"+
			`    <string>serve</string>`+"\n"+
			`    <string>--port</string>`+"\n"+
			`    <string>%d</string>`+"\n"+
			`  </array>`+"\n"+
			`  <key>RunAtLoad</key>`+"\n"+
			`  <true/>`+"\n"+
			`  <key>KeepAlive</key>`+"\n"+
			`  <true/>`+"\n"+
			`</dict>`+"\n"+
			`</plist>`+"\n",
		LaunchAgentLabel, escapedBin, port,
	)
}

func xmlEscape(s string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	).Replace(s)
}

// ProbeStatus는 현재 시스템의 공용·레거시 브릿지 서비스, 리스너, SSH 설정 및 로컬 백엔드 상태를 진단합니다.
func ProbeStatus(ctx context.Context, opts Options) (StatusReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	port := opts.Port
	if port <= 0 {
		port = clipbridge.DefaultPort
	}
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = os.Getenv
	}
	home, err := resolveHomeDir(opts.HomeDir)
	if err != nil {
		return StatusReport{}, err
	}

	inSSH := lookup("SSH_CONNECTION") != "" || lookup("SSH_TTY") != ""
	hasGUI := goos == "darwin" || lookup("DISPLAY") != "" || lookup("WAYLAND_DISPLAY") != ""

	probe := opts.ProbeListener
	if probe == nil {
		probe = clipbridge.ProbeBridge
	}
	portListening := probe(ctx, "", port)
	sockListening := false
	if strings.TrimSpace(opts.SocketPath) != "" {
		sockListening = probe(ctx, opts.SocketPath, 0)
	}

	isSvcActive := opts.IsServiceActive
	if isSvcActive == nil {
		isSvcActive = defaultIsServiceActive
	}

	pubInstalled := false
	pubActive := false
	legInstalled := false
	legActive := false

	if goos == "darwin" {
		plistPath := filepath.Join(home, "Library", "LaunchAgents", LaunchAgentFilename)
		if _, statErr := os.Stat(plistPath); statErr == nil {
			pubInstalled = true
		}
		pubActive = isSvcActive(ctx, LaunchAgentLabel)
	} else {
		unitDir := filepath.Join(home, ".config", "systemd", "user")
		if _, statErr := os.Stat(filepath.Join(unitDir, ServiceName)); statErr == nil {
			pubInstalled = true
		}
		if _, statErr := os.Stat(filepath.Join(unitDir, LegacyDockmonServiceName)); statErr == nil {
			legInstalled = true
		}
		pubActive = isSvcActive(ctx, ServiceName)
		legActive = isSvcActive(ctx, LegacyDockmonServiceName)
	}

	sshCfgPath := filepath.Join(home, ".ssh", "config")
	sshPubBlock := false
	sshLegBlock := false
	if raw, readErr := os.ReadFile(sshCfgPath); readErr == nil {
		text := string(raw)
		sshPubBlock = strings.Contains(text, SSHConfigMarkerStart)
		sshLegBlock = strings.Contains(text, LegacyDockmonMarkerStart)
	}

	lw := clipbridge.NewLocalWriter(true, false)
	backends := lw.AvailableBackends()

	return StatusReport{
		OS:                     goos,
		Port:                   port,
		SocketPath:             opts.SocketPath,
		InRemoteSSH:            inSSH,
		HasGUIDisplay:          hasGUI,
		PublicServiceInstalled: pubInstalled,
		PublicServiceActive:    pubActive,
		LegacyDockmonInstalled: legInstalled,
		LegacyDockmonActive:    legActive,
		PortListening:          portListening,
		SocketListening:        sockListening,
		SSHConfigPublicBlock:   sshPubBlock,
		SSHConfigLegacyBlock:   sshLegBlock,
		LocalBackends:          backends,
		Ready:                  portListening || sockListening || pubActive || legActive,
	}, nil
}

// Setup은 로컬 데스크톱 PC의 ~/.ssh/config(0600) 및 공용 브릿지 데몬 서비스를 멱등하게 구성합니다.
// 중복 설치 방지 규칙에 따라 이미 공용 서비스, 레거시 dockmon-clipboard-bridge.service 또는
// 대상 포트 리스너가 설치·실행 중인 경우 Force/Migrate가 지정되지 않으면 기존 상태를 유지합니다.
func Setup(ctx context.Context, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = os.Getenv
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	port := opts.Port
	if port <= 0 {
		port = clipbridge.DefaultPort
	}

	if lookup("SSH_CONNECTION") != "" || lookup("SSH_TTY") != "" {
		msg := "[INFO] 원격 SSH 세션입니다. 'ssh-clip-bridge setup'은 로컬 데스크톱 PC에서 실행해 주세요."
		fmt.Fprintln(stdout, msg)
		return Result{Action: "skipped_remote_ssh", Message: msg}, nil
	}
	if goos != "darwin" && lookup("DISPLAY") == "" && lookup("WAYLAND_DISPLAY") == "" {
		msg := "[INFO] GUI 디스플레이(DISPLAY/WAYLAND_DISPLAY)가 감지되지 않아 브릿지 설정을 건너뜁니다."
		fmt.Fprintln(stdout, msg)
		return Result{Action: "skipped_no_gui", Message: msg}, nil
	}

	home, err := resolveHomeDir(opts.HomeDir)
	if err != nil {
		return Result{}, err
	}

	// 0) 중복 설치 방지 사전 진단
	status, err := ProbeStatus(ctx, opts)
	if err != nil {
		return Result{}, err
	}

	if !opts.Force && !opts.Migrate {
		if status.PublicServiceActive || status.PublicServiceInstalled {
			msg := fmt.Sprintf(
				"[INFO] 공용 ssh-clip-bridge 서비스가 이미 설치·구성되어 있습니다(active=%t, port=%d). 기존 상태를 유지합니다. 강제 재구성: ssh-clip-bridge setup --force",
				status.PublicServiceActive, port,
			)
			fmt.Fprintln(stdout, msg)
			return Result{Action: "skipped_existing", Message: msg}, nil
		}
		if status.LegacyDockmonActive || status.LegacyDockmonInstalled {
			msg := fmt.Sprintf(
				"[INFO] 기존 %s 가 이미 설치·실행 중입니다(active=%t). 중복 설치를 방지하기 위해 기존 상태를 유지합니다. 공용 ssh-clip-bridge(CLIPBOARD+PRIMARY 동시 지원)로 전환하려면 'ssh-clip-bridge setup --migrate'를 실행해 주세요.",
				LegacyDockmonServiceName, status.LegacyDockmonActive,
			)
			fmt.Fprintln(stdout, msg)
			return Result{Action: "skipped_existing", Message: msg}, nil
		}
		if status.PortListening {
			msg := fmt.Sprintf(
				"[INFO] 127.0.0.1:%d 포트에 이미 브릿지 리스너가 실행 중입니다. 중복 설치를 방지하기 위해 기존 상태를 유지합니다. 강제 재구성은 --force 또는 다른 --port 옵션을 사용하세요.",
				port,
			)
			fmt.Fprintln(stdout, msg)
			return Result{Action: "skipped_existing", Message: msg}, nil
		}
	}

	binPath, err := resolveBinPath(opts.BinPath)
	if err != nil {
		return Result{}, err
	}

	runCmd := opts.RunCommand
	if runCmd == nil {
		runCmd = func(c context.Context, name string, args ...string) error {
			return exec.CommandContext(c, name, args...).Run()
		}
	}

	migratedLegacy := false
	// 1) --migrate 또는 --force 시 레거시 dockmon-clipboard-bridge.service 안전 비활성화·정리
	if goos != "darwin" && (opts.Migrate || opts.Force) && (status.LegacyDockmonInstalled || status.LegacyDockmonActive) {
		if disErr := runCmd(ctx, "systemctl", "--user", "disable", "--now", LegacyDockmonServiceName); disErr != nil {
			fmt.Fprintf(stderr, "[WARN] 기존 %s 중지·비활성화 중 경고: %v\n", LegacyDockmonServiceName, disErr)
		}
		legacyUnit := filepath.Join(home, ".config", "systemd", "user", LegacyDockmonServiceName)
		if rmErr := os.Remove(legacyUnit); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			fmt.Fprintf(stderr, "[WARN] 기존 레거시 유닛 제거 실패(%s): %v\n", legacyUnit, rmErr)
		}
		fmt.Fprintf(stdout, "[OK] 레거시 서비스(%s) 중지 및 마이그레이션 정리 완료\n", LegacyDockmonServiceName)
		migratedLegacy = true
	}

	res := Result{}

	// 2) ~/.ssh (0700) 및 ~/.ssh/config (0600 원자적 저장)
	if opts.ConfigureSSHConfig {
		sshDir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(sshDir, 0o700); err != nil {
			return Result{}, fmt.Errorf(".ssh 디렉토리 생성 실패: %w", err)
		}
		if chmodErr := os.Chmod(sshDir, 0o700); chmodErr != nil {
			fmt.Fprintf(stderr, "[WARN] %s 권한(0700) 설정 실패: %v\n", sshDir, chmodErr)
		}

		sshCfgPath := filepath.Join(sshDir, "config")
		existing := ""
		if raw, readErr := os.ReadFile(sshCfgPath); readErr == nil {
			existing = string(raw)
		}
		replaceLegacy := opts.Migrate || opts.Force || status.SSHConfigLegacyBlock
		merged := MergeSSHConfigBlock(existing, port, replaceLegacy)
		if err := atomicWriteFileMode(sshCfgPath, []byte(merged), 0o600); err != nil {
			return Result{}, fmt.Errorf("SSH config 저장 실패(%s): %w", sshCfgPath, err)
		}
		res.SSHConfigPath = sshCfgPath
		fmt.Fprintf(stdout, "[OK] SSH RemoteForward 설정 완료: %s (127.0.0.1:%d, 0600)\n", sshCfgPath, port)
	}

	// 3) OS별 사용자 데몬 서비스 구성
	if opts.ConfigureService {
		if goos == "darwin" {
			agentDir := filepath.Join(home, "Library", "LaunchAgents")
			if err := os.MkdirAll(agentDir, 0o755); err != nil {
				return Result{}, fmt.Errorf("LaunchAgents 디렉토리 생성 실패: %w", err)
			}
			plistPath := filepath.Join(agentDir, LaunchAgentFilename)
			plistBody := BuildLaunchAgentPlist(binPath, port)
			if err := atomicWriteFileMode(plistPath, []byte(plistBody), 0o644); err != nil {
				return Result{}, fmt.Errorf("LaunchAgent plist 저장 실패(%s): %w", plistPath, err)
			}
			res.ServicePath = plistPath
			if unloadErr := runCmd(ctx, "launchctl", "unload", plistPath); unloadErr != nil {
				// 최초 등록 시 미로드 상태는 정상
				if opts.Verbose {
					fmt.Fprintf(stderr, "[DEBUG] launchctl unload 생략: %v\n", unloadErr)
				}
			}
			if loadErr := runCmd(ctx, "launchctl", "load", "-w", plistPath); loadErr != nil {
				fmt.Fprintf(stderr, "[WARN] launchctl load 실패: %v (수동 실행: %s serve --port %d &)\n", loadErr, binPath, port)
			} else {
				fmt.Fprintf(stdout, "[OK] macOS LaunchAgent 활성화 완료: %s\n", plistPath)
			}
		} else {
			unitDir := filepath.Join(home, ".config", "systemd", "user")
			if err := os.MkdirAll(unitDir, 0o755); err != nil {
				return Result{}, fmt.Errorf("systemd --user 디렉토리 생성 실패: %w", err)
			}

			isGraphical := opts.IsGraphicalActive
			if isGraphical == nil {
				isGraphical = defaultIsGraphicalSessionActive
			}
			graphicalActive := isGraphical(ctx)
			wanted := "default.target"
			if graphicalActive {
				wanted = "graphical-session.target"
			}

			unitPath := filepath.Join(unitDir, ServiceName)
			unitBody := BuildSystemdUserUnit(binPath, port, graphicalActive)
			if err := atomicWriteFileMode(unitPath, []byte(unitBody), 0o644); err != nil {
				return Result{}, fmt.Errorf("systemd 유닛 저장 실패(%s): %w", unitPath, err)
			}
			res.ServicePath = unitPath
			fmt.Fprintf(stdout, "[OK] systemd --user 유닛 작성: %s (WantedBy=%s)\n", unitPath, wanted)

			// daemon-reload -> disable(구 심볼릭 링크 정리) -> enable -> restart 순서 엄수
			if err := runCmd(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
				fmt.Fprintf(stderr, "[WARN] systemctl --user daemon-reload 실패: %v\n", err)
			}
			if disErr := runCmd(ctx, "systemctl", "--user", "disable", ServiceName); disErr != nil {
				if opts.Verbose {
					fmt.Fprintf(stderr, "[DEBUG] 기존 링크 정리 생략: %v\n", disErr)
				}
			}
			enErr := runCmd(ctx, "systemctl", "--user", "enable", ServiceName)
			rsErr := runCmd(ctx, "systemctl", "--user", "restart", ServiceName)
			if enErr == nil && rsErr == nil {
				fmt.Fprintf(stdout, "[OK] %s 활성화 및 실행 완료\n", ServiceName)
			} else {
				fmt.Fprintf(
					stderr,
					"[WARN] systemctl --user 자동 기동에 실패했습니다. 수동 실행: %s serve --port %d &\n",
					binPath, port,
				)
			}
		}
	}

	fmt.Fprintln(stdout, "[INFO] 이미 열려 있던 SSH 세션은 새 SSH 접속부터 즉시 무팝업 원격 복사가 적용됩니다.")
	switch {
	case migratedLegacy:
		res.Action = "migrated"
		res.Message = "레거시 dockmon 브릿지에서 공용 ssh-clip-bridge로 마이그레이션 완료"
	case opts.Force && (status.PublicServiceInstalled || status.PublicServiceActive):
		res.Action = "reconfigured"
		res.Message = "공용 ssh-clip-bridge 강제 재구성 완료"
	default:
		res.Action = "installed"
		res.Message = "공용 ssh-clip-bridge 설치 및 구성 완료"
	}
	return res, nil
}

// Uninstall은 공용 ssh-clip-bridge 사용자 서비스 및 ~/.ssh/config 마커 블록을 안전하게 제거합니다.
func Uninstall(ctx context.Context, opts Options) error {
	if ctx == nil {
		ctx = context.Background()
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	home, err := resolveHomeDir(opts.HomeDir)
	if err != nil {
		return err
	}
	runCmd := opts.RunCommand
	if runCmd == nil {
		runCmd = func(c context.Context, name string, args ...string) error {
			return exec.CommandContext(c, name, args...).Run()
		}
	}

	if opts.ConfigureService {
		if goos == "darwin" {
			plistPath := filepath.Join(home, "Library", "LaunchAgents", LaunchAgentFilename)
			if unloadErr := runCmd(ctx, "launchctl", "unload", "-w", plistPath); unloadErr != nil {
				if opts.Verbose {
					fmt.Fprintf(stderr, "[DEBUG] launchctl unload 생략: %v\n", unloadErr)
				}
			}
			if rmErr := os.Remove(plistPath); rmErr == nil {
				fmt.Fprintf(stdout, "[OK] LaunchAgent 제거 완료: %s\n", plistPath)
			} else if !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("LaunchAgent 제거 실패(%s): %w", plistPath, rmErr)
			}
		} else {
			if disErr := runCmd(ctx, "systemctl", "--user", "disable", "--now", ServiceName); disErr != nil {
				if opts.Verbose {
					fmt.Fprintf(stderr, "[DEBUG] systemctl disable 생략: %v\n", disErr)
				}
			}
			unitPath := filepath.Join(home, ".config", "systemd", "user", ServiceName)
			if rmErr := os.Remove(unitPath); rmErr == nil {
				fmt.Fprintf(stdout, "[OK] systemd --user 유닛 제거 완료: %s\n", unitPath)
			} else if !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("systemd 유닛 제거 실패(%s): %w", unitPath, rmErr)
			}
			if reloadErr := runCmd(ctx, "systemctl", "--user", "daemon-reload"); reloadErr != nil {
				if opts.Verbose {
					fmt.Fprintf(stderr, "[DEBUG] systemctl daemon-reload 생략: %v\n", reloadErr)
				}
			}
		}
	}

	if opts.ConfigureSSHConfig {
		sshCfgPath := filepath.Join(home, ".ssh", "config")
		raw, readErr := os.ReadFile(sshCfgPath)
		if readErr == nil {
			updated, removed := RemoveSSHConfigBlock(string(raw))
			if removed {
				if err := atomicWriteFileMode(sshCfgPath, []byte(updated), 0o600); err != nil {
					return fmt.Errorf("SSH config 갱신 실패(%s): %w", sshCfgPath, err)
				}
				fmt.Fprintf(stdout, "[OK] SSH config 마커 블록 제거 완료: %s\n", sshCfgPath)
			} else {
				fmt.Fprintf(stdout, "[INFO] SSH config에 ssh-clip-bridge 마커 블록이 없습니다: %s\n", sshCfgPath)
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return fmt.Errorf("SSH config 읽기 실패(%s): %w", sshCfgPath, readErr)
		}
	}

	return nil
}

func resolveHomeDir(home string) (string, error) {
	if home != "" {
		return home, nil
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("홈 디렉토리 조회 실패: %w", err)
	}
	return dir, nil
}

func resolveBinPath(binPath string) (string, error) {
	if binPath != "" {
		return binPath, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("실행 파일 경로 조회 실패: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		return resolved, nil
	}
	return exe, nil
}

func defaultIsGraphicalSessionActive(ctx context.Context) bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", "graphical-session.target").Run() == nil
}

func defaultIsServiceActive(ctx context.Context, unit string) bool {
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("launchctl"); err != nil {
			return false
		}
		return exec.CommandContext(ctx, "launchctl", "list", unit).Run() == nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", unit).Run() == nil
}

func atomicWriteFileMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".ssh-clip-bridge-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			if rmErr := os.Remove(tmpPath); rmErr != nil {
				return
			}
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return err
		}
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return err
		}
		return err
	}
	if err := tmp.Sync(); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return err
		}
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}
