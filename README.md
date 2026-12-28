# ssh-clip-bridge

Write-only SSH clipboard bridge daemon & Go client for remote CLI/TUI tools — syncs `CLIPBOARD` & `PRIMARY` over SSH `RemoteForward` without relying on OSC 52.

원격 SSH 세션에서 실행되는 여러 CLI/TUI 도구(`dockmon`, `secaudit` 등)가 **단일 공용 Write-Only SSH 클립보드 브릿지 데몬**과 **공용 Go 클라이언트 라이브러리(`clipbridge`)**를 공유할 수 있도록 독립 분리·표준화한 프로젝트입니다.

---

## 주요 특징

- **OSC 52 비의존 무팝업 즉시 복사**: Terminator, GNOME Terminal(`libvte < 0.78`) 등 OSC 52 미지원 터미널에서도 SSH `RemoteForward`를 통해 로컬 클립보드에 즉시 기록합니다.
- **`CLIPBOARD` + `PRIMARY` 동시 동기화**: Linux 환경에서 `wl-copy`, `xclip`, `xsel`, 순수 Go X11(`xgb`) 백엔드 모두 `CLIPBOARD`(`Ctrl+V`/`Ctrl+Shift+V`)와 `PRIMARY`(`Shift+Insert`/마우스 가운데 클릭)를 동시에 기록합니다.
- **Write-Only 보안 설계**: 클립보드 읽기 기능을 제공하지 않으며, 루프백(`127.0.0.1`) 또는 `0600` Unix 도메인 소켓에만 바인딩합니다(`0.0.0.0` 차단).
- **100% 하위 호환 (`DOCKMON1` 프로토콜)**: 기존 `dockmon` / `secaudit`의 바이너리 프레임 규격과 기본 포트(`127.0.0.1:24891`)를 그대로 유지합니다.
- **중복 설치 방지 및 안전한 마이그레이션**: 이미 공용 서비스나 기존 `dockmon-clipboard-bridge.service`, 또는 `127.0.0.1:24891` 리스너가 실행 중이면 재설치하지 않고 기존 상태를 유지하며, `--migrate` / `--force` 지정 시에만 교체합니다.
- **단일 정적 바이너리 (`CGO_ENABLED=0`)**: 외부 런타임 의존성 없이 Linux/macOS(`amd64`/`arm64`) 정적 바이너리를 제공합니다.

---

## 설치

### 1. GitHub Releases 단독 설치 스크립트 (로컬 데스크톱 PC 권장)
```bash
curl -fsSL https://github.com/parkjunhong/ssh-clip-bridge/releases/latest/download/install-ssh-clip-bridge.sh | bash
```
이미 기존 `dockmon-clipboard-bridge.service`를 사용 중이라면 아래 명령으로 공용 브릿지(`CLIPBOARD`+`PRIMARY` 동시 지원)로 전환할 수 있습니다:
```bash
ssh-clip-bridge setup --migrate
```

### 2. 시스템 표준 자동완성 및 패키지 설치
`$HOME/bin/scriptctl` 또는 `/usr/local/bin/scriptctl` 도구를 통해 설치하십시오.

### 3. 소스에서 빌드
```bash
make build
./bin/ssh-clip-bridge --version
```

---

## CLI 사용법 (Long Option 전용)

모든 옵션은 `--option` 형태의 Long Option만 허용하며 단일 하이픈 단축 옵션(`-h`, `-p` 등)은 지원하지 않습니다.

| 서브커맨드 | 설명 |
| :--- | :--- |
| `serve` | Write-Only 클립보드 브릿지 데몬을 포그라운드로 실행 |
| `setup` | `~/.ssh/config`(`0600`) 및 사용자 데몬 서비스(`systemd --user` / macOS `LaunchAgent`) 멱등 구성 |
| `status` | 공용/레거시 서비스, 리스너, `~/.ssh/config`, 로컬 클립보드 백엔드 상태 진단 |
| `copy` | `stdin` 또는 `--text`를 표준 우선순위(로컬 → `ssh-clip-bridge` → OSC 52)로 복사 |
| `uninstall` | 공용 `ssh-clip-bridge` 서비스 및 `~/.ssh/config` 마커 블록 제거 |

| 옵션 | 대상 서브커맨드 | 기본값 | 설명 |
| :--- | :--- | :--- | :--- |
| `--port <PORT>` | `serve`, `setup`, `status`, `copy` | `24891` | 루프백 TCP 포트 (`serve`에서 `0`은 TCP 비활성) |
| `--socket <PATH>` | `serve`, `setup`, `status`, `copy` | `""` | `0600` Unix 도메인 소켓 경로 (TCP보다 우선 시도) |
| `--bin <PATH>` | `setup` | 현재 바이너리 | 서비스 `ExecStart` 바이너리 경로 직접 지정 |
| `--force` | `setup` | `false` | 기존 공용 브릿지 설치가 있어도 강제 재구성 |
| `--migrate` | `setup` | `false` | 레거시 `dockmon-clipboard-bridge.service` 및 SSH 블록을 공용 브릿지로 전환 |
| `--no-systemd` | `setup`, `uninstall` | `false` | 사용자 데몬 서비스(systemd/LaunchAgent) 구성 제외 |
| `--no-ssh-config` | `setup`, `uninstall` | `false` | `~/.ssh/config` 마커 블록 변경 제외 |
| `--json` | `status` | `false` | 상태 진단 결과를 JSON으로 출력 |
| `--text <TEXT>` | `copy` | `""` | `stdin` 대신 지정 텍스트 복사 |
| `--bridge-only` | `copy` | `false` | 로컬/OSC 52를 건너뛰고 브릿지로만 전송 |
| `--local-only` | `copy` | `false` | 브릿지/OSC 52를 건너뛰고 로컬 클립보드에만 기록 |
| `--verbose` | 전체 | `false` | 상세 진단 로그를 `stderr`로 출력 |
| `--version` | 전역 | - | 버전·빌드 메타데이터 출력 |
| `--help` | 전역 | - | 도움말 출력 |

### 사용 예시
```bash
# 로컬 데스크톱 PC 최초 구성 (이미 브릿지가 동작 중이면 기존 상태 유지)
ssh-clip-bridge setup

# 기존 dockmon 내장 브릿지에서 공용 ssh-clip-bridge로 안전 마이그레이션
ssh-clip-bridge setup --migrate

# 현재 상태 진단 (JSON)
ssh-clip-bridge status --json

# 원격 SSH 세션에서 브릿지 복사 테스트
printf 'hello clipboard\n' | ssh-clip-bridge copy --bridge-only
```

---

## Go 클라이언트 라이브러리 연동 (`clipbridge`)

```bash
go get github.com/parkjunhong/ssh-clip-bridge
```

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/parkjunhong/ssh-clip-bridge/src/clipbridge"
)

func main() {
	opts := clipbridge.DefaultCopyOptions()
	res, err := clipbridge.Copy(context.Background(), "복사할 텍스트", opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "복사 실패: %v\n", err)
		if res.SetupHint != "" {
			fmt.Fprintln(os.Stderr, res.SetupHint)
		}
		os.Exit(1)
	}
	fmt.Printf("복사 완료: method=%s, verified=%t\n", res.Method, res.Verified)
	if res.SetupHint != "" {
		// 브릿지 미연결로 OSC 52 폴백이 발생한 경우에만 설치·설정 안내 표시
		fmt.Fprintln(os.Stderr, res.SetupHint)
	}
}
```

---

## 개발 및 검증

```bash
make check          # go vet + go test -race
make build          # CGO_ENABLED=0 정적 바이너리 빌드
make verify-static  # Linux 정적 링크 검증
make bundle VERSION=v0.1.0 && make verify-bundle VERSION=v0.1.0
```

## 문서 및 라이선스

- 아키텍처 및 프로토콜 명세: [docs/specs/01-architecture-and-protocol.md](docs/specs/01-architecture-and-protocol.md)
- 라이선스: [LICENSE](LICENSE) (Apache License 2.0)
