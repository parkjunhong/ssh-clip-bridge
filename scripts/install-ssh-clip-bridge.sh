#!/usr/bin/env bash
# =======================================
# @author : parkjunhong77@gmail.com
# @title : install-ssh-clip-bridge.sh: ssh-clip-bridge GitHub Release 단독 설치 스크립트
# @license : Apache License 2.0
# @since : 2026-12-28
# @desc : support macOS 11.2.3, Ubuntu 18.04 or higher, RockyOS 8 or higher, Arch Linux, Alpine Linux
# @installation :
# 1. GitHub Releases에서 바이너리·자동완성·man 페이지를 SHA-256 검증 후 설치하고 멱등 setup을 수행합니다.
# =======================================
readonly RELEASE_VERSION="dev"
readonly GITHUB_REPO="parkjunhong/ssh-clip-bridge"

set -euo pipefail

TARGET_MODE="local"
INSTALL_VERSION="${RELEASE_VERSION}"
RUN_SETUP=1
SETUP_ARGS=()

print_help() {
  cat <<'EOF'
사용법: install-ssh-clip-bridge.sh [옵션]

GitHub Releases에서 현재 OS/아키텍처용 ssh-clip-bridge 정적 번들을 다운로드하고
SHA-256 무결성 검증 후 바이너리, Bash 자동완성 및 man 페이지를 설치합니다.
로컬 데스크톱 PC에서는 설치 후 `ssh-clip-bridge setup`을 자동 실행합니다(이미 브릿지가
실행 중이면 중복 설치하지 않고 기존 상태를 유지합니다).

옵션 (Long Option 전용):
  --target <local|global>  설치 범위 지정 (기본값: local -> ~/.local)
  --version <tag>          설치할 릴리스 태그 지정 (예: v1.0.0, 기본값: latest)
  --no-setup               바이너리·문서만 설치하고 setup 자동 실행을 건너뜀
  --migrate                setup 실행 시 기존 dockmon-clipboard-bridge.service에서 전환
  --force                  setup 실행 시 기존 구성을 강제 재구성
  --script-version         설치 스크립트 버전 출력
  --help                   도움말 출력
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --help)
      print_help
      exit 0
      ;;
    --script-version)
      printf "install-ssh-clip-bridge.sh %s\n" "$RELEASE_VERSION"
      exit 0
      ;;
    --target)
      if [[ $# -lt 2 ]]; then
        printf "[ERROR] --target 값이 필요합니다.\n" >&2
        exit 1
      fi
      TARGET_MODE="$2"
      shift 2
      ;;
    --target=*)
      TARGET_MODE="${1#*=}"
      shift
      ;;
    --version)
      if [[ $# -lt 2 ]]; then
        printf "[ERROR] --version 값이 필요합니다.\n" >&2
        exit 1
      fi
      INSTALL_VERSION="$2"
      shift 2
      ;;
    --version=*)
      INSTALL_VERSION="${1#*=}"
      shift
      ;;
    --no-setup)
      RUN_SETUP=0
      shift
      ;;
    --migrate)
      SETUP_ARGS+=(--migrate)
      shift
      ;;
    --force)
      SETUP_ARGS+=(--force)
      shift
      ;;
    *)
      printf "[ERROR] 알 수 없는 옵션입니다: %s (--help 참조)\n" "$1" >&2
      exit 1
      ;;
  esac
done

case "${TARGET_MODE}" in
  local)
    BIN_DIR="${HOME}/.local/bin"
    COMP_DIR="${HOME}/.local/share/bash-completion/completions"
    MAN_DIR="${HOME}/.local/share/man"
    ;;
  global)
    BIN_DIR="/usr/local/bin"
    COMP_DIR="/usr/share/bash-completion/completions"
    MAN_DIR="/usr/local/share/man"
    ;;
  *)
    printf "[ERROR] --target 값은 local 또는 global 이어야 합니다: %s\n" "${TARGET_MODE}" >&2
    exit 1
    ;;
esac

if ! command -v curl >/dev/null 2>&1; then
  printf "[ERROR] curl 명령이 필요합니다.\n" >&2
  exit 1
fi

detect_os() {
  case "$(uname -s)" in
    Linux) echo "linux" ;;
    Darwin) echo "darwin" ;;
    *)
      printf "[ERROR] 지원되지 않는 OS입니다: %s\n" "$(uname -s)" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *)
      printf "[ERROR] 지원되지 않는 아키텍처입니다: %s\n" "$(uname -m)" >&2
      exit 1
      ;;
  esac
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
ASSET="ssh-clip-bridge-${OS}-${ARCH}.tar.gz"

if [[ "${INSTALL_VERSION}" == "dev" || "${INSTALL_VERSION}" == "latest" ]]; then
  BASE_URL="https://github.com/${GITHUB_REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${GITHUB_REPO}/releases/download/${INSTALL_VERSION}"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

printf "[INFO] 다운로드 중: %s/%s\n" "${BASE_URL}" "${ASSET}"
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"
curl -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

printf "[INFO] SHA-256 무결성 검증 중...\n"
(
  cd "${TMP_DIR}"
  grep " ${ASSET}\$" SHA256SUMS > SHA256SUMS.target
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c SHA256SUMS.target
  else
    shasum -a 256 -c SHA256SUMS.target
  fi
)

mkdir -p "${TMP_DIR}/extract"
tar -xzf "${TMP_DIR}/${ASSET}" -C "${TMP_DIR}/extract"

mkdir -p "${BIN_DIR}" "${COMP_DIR}" "${MAN_DIR}/man1"
install -m 0755 "${TMP_DIR}/extract/ssh-clip-bridge" "${BIN_DIR}/ssh-clip-bridge"
install -m 0644 "${TMP_DIR}/extract/ssh-clip-bridge.completion" "${COMP_DIR}/ssh-clip-bridge"
install -m 0644 "${TMP_DIR}/extract/man/man1/ssh-clip-bridge.1" "${MAN_DIR}/man1/ssh-clip-bridge.1"

printf "[INFO] ssh-clip-bridge 설치 완료: %s/ssh-clip-bridge\n" "${BIN_DIR}"
"${BIN_DIR}/ssh-clip-bridge" --version || true

if [[ "${RUN_SETUP}" -eq 1 ]]; then
  "${BIN_DIR}/ssh-clip-bridge" setup --bin "${BIN_DIR}/ssh-clip-bridge" "${SETUP_ARGS[@]}"
fi
