// =======================================
// @author : parkjunhong77@gmail.com
// @title : 멱등 설치, 중복 설치 방지, 레거시 마이그레이션 및 제거 단위 테스트
// @license : Apache License 2.0
// @since : 2026-12-28
// @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
// @installation :
// 1. `go test -race ./src/internal/setup/...`로 테스트를 실행하십시오.
// =======================================

package setup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupFreshInstallAndDuplicatePrevention(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	var ranCmds []string
	var stdout, stderr bytes.Buffer

	baseOpts := Options{
		BinPath:            "/usr/local/bin/ssh-clip-bridge",
		Port:               24891,
		HomeDir:            home,
		ConfigureSSHConfig: true,
		ConfigureService:   true,
		GOOS:               "linux",
		Stdout:             &stdout,
		Stderr:             &stderr,
		LookupEnv: func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return ""
		},
		IsGraphicalActive: func(context.Context) bool { return true },
		IsServiceActive:   func(context.Context, string) bool { return false },
		ProbeListener:     func(context.Context, string, int) bool { return false },
		RunCommand: func(_ context.Context, name string, args ...string) error {
			ranCmds = append(ranCmds, name+" "+strings.Join(args, " "))
			return nil
		},
	}

	// 1차 최초 설치
	res1, err := Setup(context.Background(), baseOpts)
	if err != nil {
		t.Fatalf("Setup 1st failed: %v", err)
	}
	if res1.Action != "installed" {
		t.Fatalf("res1.Action = %q, want installed", res1.Action)
	}

	sshCfgPath := filepath.Join(home, ".ssh", "config")
	cfgInfo, err := os.Stat(sshCfgPath)
	if err != nil || cfgInfo.Mode().Perm() != 0o600 {
		t.Fatalf("ssh config perm = %o (err=%v), want 0600", cfgInfo.Mode().Perm(), err)
	}
	rawCfg, err := os.ReadFile(sshCfgPath)
	if err != nil {
		t.Fatalf("read ssh config: %v", err)
	}
	if !strings.Contains(string(rawCfg), SSHConfigMarkerStart) || !strings.Contains(string(rawCfg), "RemoteForward 127.0.0.1:24891 127.0.0.1:24891") {
		t.Errorf("unexpected ssh config:\n%s", string(rawCfg))
	}

	unitPath := filepath.Join(home, ".config", "systemd", "user", ServiceName)
	rawUnit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if !strings.Contains(string(rawUnit), "ExecStart=/usr/local/bin/ssh-clip-bridge serve --port 24891") {
		t.Errorf("unexpected unit ExecStart:\n%s", string(rawUnit))
	}
	if !strings.Contains(string(rawUnit), "WantedBy=graphical-session.target") {
		t.Errorf("unit missing graphical-session.target:\n%s", string(rawUnit))
	}

	// 2차 재실행 (옵션 없음) -> 중복 설치 방지 (재설치 금지, 기존 유지)
	beforeCmdCount := len(ranCmds)
	stdout.Reset()
	res2, err := Setup(context.Background(), baseOpts)
	if err != nil {
		t.Fatalf("Setup 2nd failed: %v", err)
	}
	if res2.Action != "skipped_existing" {
		t.Fatalf("res2.Action = %q, want skipped_existing", res2.Action)
	}
	if len(ranCmds) != beforeCmdCount {
		t.Errorf("duplicate prevention should NOT invoke systemctl commands, got %v", ranCmds[beforeCmdCount:])
	}

	// 3차 --force 실행 -> 명시적 재구성 허용
	forceOpts := baseOpts
	forceOpts.Force = true
	res3, err := Setup(context.Background(), forceOpts)
	if err != nil {
		t.Fatalf("Setup --force failed: %v", err)
	}
	if res3.Action != "reconfigured" {
		t.Fatalf("res3.Action = %q, want reconfigured", res3.Action)
	}
}

func TestSetupLegacyDockmonProtectionAndMigration(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatalf("mkdir unitDir: %v", err)
	}
	legacyUnit := filepath.Join(unitDir, LegacyDockmonServiceName)
	if err := os.WriteFile(legacyUnit, []byte("[Unit]\nDescription=Legacy\n"), 0o644); err != nil {
		t.Fatalf("write legacy unit: %v", err)
	}

	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatalf("mkdir sshDir: %v", err)
	}
	legacySSHCfg := strings.Join([]string{
		"Host prod-box",
		"    User admin",
		"",
		LegacyDockmonMarkerStart,
		"Match !user git !host github.com",
		"    RemoteForward 127.0.0.1:24891 127.0.0.1:24891",
		LegacyDockmonMarkerEnd,
		"",
	}, "\n")
	sshCfgPath := filepath.Join(sshDir, "config")
	if err := os.WriteFile(sshCfgPath, []byte(legacySSHCfg), 0o600); err != nil {
		t.Fatalf("write legacy ssh config: %v", err)
	}

	var ranCmds []string
	var stdout, stderr bytes.Buffer
	opts := Options{
		BinPath:            "/home/user/.local/bin/ssh-clip-bridge",
		Port:               24891,
		HomeDir:            home,
		ConfigureSSHConfig: true,
		ConfigureService:   true,
		GOOS:               "linux",
		Stdout:             &stdout,
		Stderr:             &stderr,
		LookupEnv: func(k string) string {
			if k == "WAYLAND_DISPLAY" {
				return "wayland-0"
			}
			return ""
		},
		IsGraphicalActive: func(context.Context) bool { return false },
		IsServiceActive: func(_ context.Context, unit string) bool {
			return unit == LegacyDockmonServiceName
		},
		ProbeListener: func(context.Context, string, int) bool { return true },
		RunCommand: func(_ context.Context, name string, args ...string) error {
			ranCmds = append(ranCmds, name+" "+strings.Join(args, " "))
			return nil
		},
	}

	// 1) 기본 setup -> 레거시 서비스 유지, --migrate 안내
	resSkip, err := Setup(context.Background(), opts)
	if err != nil {
		t.Fatalf("Setup(legacy skip) failed: %v", err)
	}
	if resSkip.Action != "skipped_existing" || !strings.Contains(resSkip.Message, "--migrate") {
		t.Fatalf("expected skipped_existing with --migrate hint, got %+v", resSkip)
	}
	if _, err := os.Stat(legacyUnit); err != nil {
		t.Fatalf("legacy unit must remain intact on default setup")
	}

	// 2) setup --migrate -> 레거시 중지/제거 + SSH 블록 교체 + 공용 서비스 활성화
	opts.Migrate = true
	resMig, err := Setup(context.Background(), opts)
	if err != nil {
		t.Fatalf("Setup(--migrate) failed: %v", err)
	}
	if resMig.Action != "migrated" {
		t.Fatalf("resMig.Action = %q, want migrated", resMig.Action)
	}
	if _, err := os.Stat(legacyUnit); !os.IsNotExist(err) {
		t.Errorf("legacy unit should be removed after migration")
	}
	if _, err := os.Stat(filepath.Join(unitDir, ServiceName)); err != nil {
		t.Errorf("public unit should exist after migration: %v", err)
	}

	rawCfg, err := os.ReadFile(sshCfgPath)
	if err != nil {
		t.Fatalf("read migrated ssh config: %v", err)
	}
	cfgText := string(rawCfg)
	if strings.Contains(cfgText, LegacyDockmonMarkerStart) {
		t.Errorf("legacy SSH marker should be replaced:\n%s", cfgText)
	}
	if strings.Count(cfgText, SSHConfigMarkerStart) != 1 || !strings.Contains(cfgText, "Host prod-box") {
		t.Errorf("migrated SSH config invalid:\n%s", cfgText)
	}
	if len(ranCmds) == 0 || !strings.Contains(ranCmds[0], "disable --now "+LegacyDockmonServiceName) {
		t.Errorf("expected legacy disable --now first, got %v", ranCmds)
	}

	// 3) Uninstall -> 공용 서비스 및 SSH 마커 제거, 사용자 설정 보존
	if err := Uninstall(context.Background(), opts); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(unitDir, ServiceName)); !os.IsNotExist(err) {
		t.Errorf("public unit should be removed after Uninstall")
	}
	afterUninstall, err := os.ReadFile(sshCfgPath)
	if err != nil {
		t.Fatalf("read ssh config after uninstall: %v", err)
	}
	if strings.Contains(string(afterUninstall), SSHConfigMarkerStart) || !strings.Contains(string(afterUninstall), "Host prod-box") {
		t.Errorf("unexpected ssh config after uninstall:\n%s", string(afterUninstall))
	}
}

func TestSetupExternalPortListenerDuplicatePrevention(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	var stdout bytes.Buffer
	res, err := Setup(context.Background(), Options{
		BinPath:            "/usr/local/bin/ssh-clip-bridge",
		Port:               24891,
		HomeDir:            home,
		ConfigureSSHConfig: true,
		ConfigureService:   true,
		GOOS:               "linux",
		Stdout:             &stdout,
		LookupEnv: func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return ""
		},
		IsServiceActive: func(context.Context, string) bool { return false },
		ProbeListener:   func(context.Context, string, int) bool { return true },
	})
	if err != nil {
		t.Fatalf("Setup failed: %v", err)
	}
	if res.Action != "skipped_existing" {
		t.Fatalf("res.Action = %q, want skipped_existing when port is already listening", res.Action)
	}
}

func TestSetupDarwinLaunchAgent(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	var cmds []string
	var stdout bytes.Buffer
	res, err := Setup(context.Background(), Options{
		BinPath:            "/opt/homebrew/bin/ssh-clip-bridge",
		Port:               24891,
		HomeDir:            home,
		ConfigureSSHConfig: true,
		ConfigureService:   true,
		GOOS:               "darwin",
		Stdout:             &stdout,
		LookupEnv:          func(string) string { return "" },
		IsServiceActive:    func(context.Context, string) bool { return false },
		ProbeListener:      func(context.Context, string, int) bool { return false },
		RunCommand: func(_ context.Context, name string, args ...string) error {
			cmds = append(cmds, name+" "+strings.Join(args, " "))
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Setup(darwin) failed: %v", err)
	}
	if res.Action != "installed" {
		t.Fatalf("res.Action = %q, want installed", res.Action)
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", LaunchAgentFilename)
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}
	if !strings.Contains(string(raw), LaunchAgentLabel) || !strings.Contains(string(raw), "<string>serve</string>") {
		t.Errorf("unexpected plist content:\n%s", string(raw))
	}
	if len(cmds) < 2 || !strings.Contains(cmds[1], "launchctl load -w") {
		t.Errorf("unexpected darwin launchctl commands: %v", cmds)
	}
}
