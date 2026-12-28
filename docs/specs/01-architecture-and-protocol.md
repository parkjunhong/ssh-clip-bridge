# `ssh-clip-bridge` 아키텍처 및 프로토콜 명세

본 문서는 원격 SSH 세션에서 동작하는 CLI/TUI 도구(`dockmon`, `secaudit`, 향후 신규 도구들)가 OSC 52에 의존하지 않고 **단일 공용 Write-Only SSH 클립보드 브릿지 데몬**과 **공용 Go 클라이언트 라이브러리(`clipbridge`)**를 공유하기 위한 프로토콜, `CLIPBOARD`+`PRIMARY` 동시 동기화, 중복 설치 방지 및 마이그레이션 규격을 정의합니다.

---

## 1. 복사 채널 우선순위 (최선책 + 차선책)

```mermaid
flowchart LR
    A["복사 요청 (clipbridge.Copy)"] --> B{"로컬 세션 또는<br>DISPLAY/WAYLAND_DISPLAY?"}
    B -- "예" --> C["로컬 OS CLI / 순수 Go X11<br>(CLIPBOARD + PRIMARY 동시 기록)"]
    C -- "성공" --> DONE1["완료 (Verified=true)"]
    C -- "불가" --> D["최선책: ssh-clip-bridge<br>(Unix 소켓 -> 127.0.0.1:24891)"]
    B -- "아니오" --> D
    D -- "OK\\n" --> DONE2["완료: ssh-bridge (Verified=true)<br>무팝업 즉시 복사"]
    D -- "연결 오류/ERR" --> E["차선책: OSC 52 직접 전송<br>+ SetupHint 안내 생성"]
    E --> F{"DA2(61/65) 판별<br>& 팝업 정책"}
    F -- "지원 터미널" --> DONE3["완료: OSC52"]
    F -- "VTE < 0.78 또는 미상" --> G["호출자 TUI 드래그 복사 팝업<br>+ ssh-clip-bridge 설치 안내"]
```

---

## 2. Write-Only 바이너리 프로토콜 (`DOCKMON1` 100% 하위 호환)

- **보안 원칙**:
  - **쓰기 전용(Write-Only)**: 클립보드 읽기 명령을 일절 지원하지 않습니다.
  - **바인딩 제한**: TCP 리스너는 루프백(`127.0.0.1`, `::1`, `localhost`)만 허용하며 `0.0.0.0` 등 외부 인터페이스 바인딩을 원천 차단합니다. Unix 도메인 소켓은 부모 디렉토리 `0700`, 소켓 파일 `0600` 권한을 강제합니다.
- **프레임 구조**:
  ```text
  +------------------+--------------------+----------------------------+
  | Magic (8 bytes)  | Length (4 bytes)   | Payload (Length bytes)     |
  | "DOCKMON1"       | uint32 Big-Endian  | UTF-8 Text (1 .. 2 MiB)    |
  +------------------+--------------------+----------------------------+
  ```
- **응답**: 성공 `"OK\n"`, 규격 위반·쓰기 실패 `"ERR\n"`
- **기본 포트 및 타임아웃 계층**:
  - 기본 포트: `127.0.0.1:24891` (Unix 소켓 지정 시 TCP보다 우선 시도)
  - `ClientConnectTimeout = 400ms`
  - `ClientReadTimeout = 4s`
  - `ServerClientTimeout = 5s`

---

## 3. 로컬 OS 클립보드 백엔드 (`CLIPBOARD` + `PRIMARY` 동시 동기화)

| 환경 | 우선 백엔드 | 동기화 셀렉션 | 비고 |
| :--- | :--- | :--- | :--- |
| macOS | `pbcopy` | macOS Pasteboard | 원격 SSH 내부 실행 차단 |
| Linux Wayland | `wl-copy` + `wl-copy --primary` | `CLIPBOARD` + `PRIMARY` | `PRIMARY` 미지원 컴포지터 시 `CLIPBOARD` 성공 유지 |
| Linux X11 (`xclip`) | `xclip -selection clipboard` + `xclip -selection primary` | `CLIPBOARD` + `PRIMARY` | `stdout`/`stderr`를 `nil`로 유지해 포크 대기(Hang) 방지 |
| Linux X11 (`xsel`) | `xsel --clipboard --input` + `xsel --primary --input` | `CLIPBOARD` + `PRIMARY` | `Shift+Insert` 및 가운데 클릭 일관성 보장 |
| Linux X11 순수 Go | `xgb` (`X11Owner`) | `CLIPBOARD` + `xproto.AtomPrimary` | `CGO_ENABLED=0`, 외부 프로세스 0개, 확장 MIME 타깃 6종 지원 |
| WSL | `clip.exe` | Windows Clipboard | `WSL_DISTRO_NAME` / `WSL_INTEROP` 감지 시 활성화 |

### Linux `systemd --user` GUI 환경 동적 동기화
- 데몬 기동 직후 및 1차 클립보드 쓰기 실패 시 `systemctl --user show-environment`에서 화이트리스트 5종(`DISPLAY`, `WAYLAND_DISPLAY`, `XAUTHORITY`, `XDG_SESSION_TYPE`, `DBUS_SESSION_BUS_ADDRESS`)만 추출하여 프로세스 환경에 반영한 뒤 1회 재시도합니다.

---

## 4. 중복 설치 방지 및 레거시 마이그레이션 규격

1. **기본 `ssh-clip-bridge setup` (무변경 멱등 원칙)**:
   - `ssh-clip-bridge.service`(또는 macOS LaunchAgent), 레거시 `dockmon-clipboard-bridge.service`, 또는 `127.0.0.1:<port>` 리스너가 이미 설치·실행 중인 경우 **재설치하거나 기존 설정을 덮어쓰지 않고** 상태 안내만 출력한 뒤 종료 코드 `0`으로 종료합니다.
2. **레거시 전환 (`ssh-clip-bridge setup --migrate`)**:
   - `dockmon-clipboard-bridge.service`를 `disable --now` 및 유닛 파일 정리하고, `~/.ssh/config`의 `# >>> sciectl:tool:dockmon-ssh-clipboard >>>` 블록을 `# >>> sciectl:tool:ssh-clip-bridge >>>` 블록으로 치환한 뒤 공용 서비스를 기동합니다.
3. **강제 재구성 (`ssh-clip-bridge setup --force`)**:
   - 바이너리 경로·포트 변경 등 명시적 재구성이 필요할 때 기존 구성을 최신 설정으로 안전하게 갱신합니다.
