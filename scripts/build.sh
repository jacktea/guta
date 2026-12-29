#!/usr/bin/env bash
# 谷塔一键编译打包脚本（基于 MyGo CLI，产出各平台可运行/可安装的发布包）
#
#   ./scripts/build.sh                       # 本机平台；macOS 产出 谷塔.app / dmg
#   ./scripts/build.sh -p darwin/universal   # Intel + Apple Silicon 通用 app
#   ./scripts/build.sh -p linux/amd64,windows/amd64
#   ./scripts/build.sh --version 0.0.1 --test --clean
#
# 输出统一落在 build/（已在 .gitignore 中忽略）：
#   build/darwin-arm64/谷塔.app            macOS 应用包（ad-hoc 签名，或由 mygo.json 配置签名）
#   build/darwin-arm64/guta-<version>-arm64.dmg   macOS 磁盘映像
#   build/windows-amd64/谷塔.exe           Windows 可执行文件（图标/版本信息/无控制台）
#   build/windows-amd64/guta-setup-<version>-amd64.exe  Windows NSIS 安装包（需要 makensis）
#   build/linux-amd64/guta                 Linux 可执行文件
#   build/linux-amd64/guta.desktop         桌面入口（含图标、菜单分类）
#   build/linux-amd64/guta_<version>_amd64.deb / .rpm / PKGBUILD / tar.gz / install.sh
#   build/SHA256SUMS / build/build-info.txt
set -Eeuo pipefail

APP_NAME="谷塔"
EXEC_NAME="guta"
MAIN_ENTRY="./cmd/guta"
FRONTEND_DIR="frontend"
MYGO_TOOL_VERSION="1.0.0-beta.14"

REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

# ---------- 输出小工具 ----------
if [[ -t 1 ]] && command -v tput >/dev/null 2>&1 && [[ "$(tput colors 2>/dev/null || echo 0)" -ge 8 ]]; then
  C_RESET="$(tput sgr0)"; C_BOLD="$(tput bold)"; C_DIM="$(tput dim)"
  C_BLUE="$(tput setaf 4)"; C_GREEN="$(tput setaf 2)"; C_YELLOW="$(tput setaf 3)"; C_RED="$(tput setaf 1)"
else
  C_RESET=""; C_BOLD=""; C_DIM=""; C_BLUE=""; C_GREEN=""; C_YELLOW=""; C_RED=""
fi

STEP_START=0
step() {
  STEP_START=$SECONDS
  printf '\n%s==>%s %s%s%s\n' "$C_BLUE" "$C_RESET" "$C_BOLD" "$*" "$C_RESET"
}
step_done() {
  printf '%s  ✓%s %s (%ss)\n' "$C_GREEN" "$C_RESET" "$*" "$((SECONDS - STEP_START))"
}
info() { printf '  %s•%s %s\n' "$C_DIM" "$C_RESET" "$*"; }
warn() { printf '%s  !%s %s\n' "$C_YELLOW" "$C_RESET" "$*"; }
die() { printf '%s  ✗ %s%s\n' "$C_RED" "$*" "$C_RESET" >&2; exit 1; }

usage() {
  cat <<EOF
${C_BOLD}用法${C_RESET}: ./scripts/build.sh [选项]

  -p, --platform LIST     目标平台，逗号分隔（默认: 本机）
                          darwin/arm64 | darwin/amd64 | darwin/universal |
                          linux/amd64 | linux/arm64 | windows/amd64 | windows/arm64
      --version VERSION   应用版本（默认: git describe 结果，回退 0.0.1）
      --out DIR           输出目录（默认: build）
      --skip-frontend     跳过前端构建（复用已有 $FRONTEND_DIR/dist）
      --skip-install      跳过 pnpm install（node_modules 缺失时会失败）
      --no-dmg            不生成 macOS dmg
      --no-installer      不生成 Windows NSIS 安装包（不探测/下载 NSIS）
      --no-sign           兼容旧参数；macOS 仍由 MyGo 做 ad-hoc 签名
      --test              构建前执行 go vet + go test
      --clean             构建前删除输出目录
  -h, --help              显示本帮助

说明: 使用 MyGo CLI（mygo.json）统一打包。Windows 需要 makensis 才能生成
      NSIS 安装包；没有时只生成 exe。Linux 需要 GTK 4.14+ 与 WebKitGTK 6.0。
EOF
}

# ---------- 参数解析 ----------
PLATFORM_LIST=""
VERSION=""
OUT_DIR="build"
SKIP_FRONTEND=0
SKIP_INSTALL=0
NO_DMG=0
NO_INSTALLER=0
NO_SIGN=0
RUN_TESTS=0
CLEAN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    -p|--platform)   PLATFORM_LIST="${2:-}"; shift 2 ;;
    --version)       VERSION="${2:-}"; shift 2 ;;
    --out)           OUT_DIR="${2:-}"; shift 2 ;;
    --skip-frontend) SKIP_FRONTEND=1; shift ;;
    --skip-install)  SKIP_INSTALL=1; shift ;;
    --no-dmg)        NO_DMG=1; shift ;;
    --no-installer)  NO_INSTALLER=1; shift ;;
    --no-sign)       NO_SIGN=1; shift ;;
    --test)          RUN_TESTS=1; shift ;;
    --clean)         CLEAN=1; shift ;;
    -h|--help)       usage; exit 0 ;;
    *)               usage >&2; die "未知参数: $1" ;;
  esac
done

# ---------- 前置检查 ----------
step "环境检查"

HOST_OS="$(go env GOOS 2>/dev/null || uname -s | tr '[:upper:]' '[:lower:]')"
HOST_ARCH="$(go env GOARCH 2>/dev/null || uname -m)"

command -v go >/dev/null 2>&1 || die "未找到 go，请安装 Go 1.27.x"
GO_VERSION="$(go version | awk '{print $3}')"
info "go $GO_VERSION ($HOST_OS/$HOST_ARCH)"

if ! go tool mygo version >/dev/null 2>&1; then
  die "未找到 mygo 工具（go tool mygo）。请确认 go.mod 包含 tool github.com/egoist/mygo/cmd/mygo 并已下载依赖"
fi
MYGO_VERSION="$(go tool mygo version 2>/dev/null | awk '{print $2}')"
info "mygo ${MYGO_VERSION:-$MYGO_TOOL_VERSION}"

if [[ $SKIP_FRONTEND -eq 0 ]]; then
  command -v node >/dev/null 2>&1 || die "未找到 node，前端构建需要 Node.js"
  command -v pnpm >/dev/null 2>&1 || die "未找到 pnpm，请执行: npm i -g pnpm"
  NODE_VERSION="$(node -v)"
  PNPM_VERSION="$(pnpm -v)"
  info "node $NODE_VERSION / pnpm $PNPM_VERSION"
else
  NODE_VERSION="-"; PNPM_VERSION="-"
  info "前端构建已跳过（--skip-frontend）"
fi

# ---------- 版本 ----------
GIT_COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
if [[ -z "$VERSION" ]]; then
  if tag="$(git -C "$REPO_ROOT" describe --tags --exact-match 2>/dev/null)"; then
    VERSION="${tag#v}"
  elif tag="$(git -C "$REPO_ROOT" describe --tags --abbrev=0 2>/dev/null)"; then
    VERSION="${tag#v}-${GIT_COMMIT}"
  else
    VERSION="0.0.1-${GIT_COMMIT}"
  fi
  if [[ -n "$(git -C "$REPO_ROOT" status --porcelain 2>/dev/null)" ]]; then
    VERSION="${VERSION}-dirty"
  fi
fi
VERSION="${VERSION#v}"
info "版本 ${C_BOLD}$VERSION${C_RESET} (commit $GIT_COMMIT)"

# ---------- 平台列表 ----------
if [[ -z "$PLATFORM_LIST" ]]; then
  PLATFORM_LIST="$HOST_OS/$HOST_ARCH"
fi
for platform in ${PLATFORM_LIST//,/ }; do
  case "$platform" in
    darwin/arm64|darwin/amd64|darwin/universal|linux/amd64|linux/arm64|windows/amd64|windows/arm64) ;;
    *) die "不支持的平台: ${platform}（见 --help）" ;;
  esac
done
info "目标平台: ${PLATFORM_LIST}"

# ---------- 输出目录 ----------
if [[ $CLEAN -eq 1 && -d "$OUT_DIR" ]]; then
  info "清理 $OUT_DIR"
  rm -rf "$OUT_DIR"
fi
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd -- "$OUT_DIR" && pwd)"

if [[ $NO_SIGN -eq 1 ]]; then
  warn "--no-sign：MyGo 在 macOS 上默认执行 ad-hoc 签名，此参数不再跳过签名"
fi
if [[ "$PLATFORM_LIST" == *windows/* && $NO_INSTALLER -eq 0 ]] && ! command -v makensis >/dev/null 2>&1; then
  warn "未找到 makensis：将跳过 Windows NSIS 安装包（仅生成 谷塔.exe）；安装 NSIS 后重跑可生成安装包"
fi

# ---------- 前端 ----------
step "构建前端资源（$FRONTEND_DIR/dist，go:embed 嵌入二进制）"
if [[ $SKIP_FRONTEND -eq 1 ]]; then
  [[ -f "$FRONTEND_DIR/dist/index.html" ]] || die "缺少 $FRONTEND_DIR/dist/index.html，无法跳过前端构建"
  step_done "复用已有 $FRONTEND_DIR/dist"
else
  pushd "$FRONTEND_DIR" >/dev/null
  if [[ ! -d node_modules ]]; then
    [[ $SKIP_INSTALL -eq 0 ]] || die "node_modules 缺失且指定了 --skip-install"
    info "安装前端依赖（离线优先）"
    if ! pnpm install --offline --frozen-lockfile >/dev/null 2>&1; then
      warn "离线安装失败，改为联网安装"
      pnpm install --frozen-lockfile
    fi
  else
    info "前端依赖已存在，跳过 pnpm install"
  fi
  info "pnpm build"
  pnpm build
  popd >/dev/null
  [[ -f "$FRONTEND_DIR/dist/index.html" ]] || die "前端构建未产出 $FRONTEND_DIR/dist/index.html"
  step_done "前端构建完成"
fi

# ---------- 测试（可选） ----------
if [[ $RUN_TESTS -eq 1 ]]; then
  step "go vet + go test（CGO_ENABLED=0）"
  CGO_ENABLED=0 go vet ./...
  CGO_ENABLED=0 go test ./...
  step_done "检查通过"
fi

# ---------- 编译与打包（MyGo CLI） ----------
step "使用 MyGo CLI 编译并打包（${PLATFORM_LIST}）"
MYGO_ARGS=(
  build
  -skip-build-command
  -platform "$PLATFORM_LIST"
  -version "$VERSION"
  -o "$OUT_DIR"
)
[[ $NO_DMG -eq 1 ]] && MYGO_ARGS+=(-skip-dmg)
[[ $NO_INSTALLER -eq 1 ]] && MYGO_ARGS+=(-skip-installer)

CGO_ENABLED=0 go tool mygo "${MYGO_ARGS[@]}"

# Windows 没有 NSIS 时 MyGo 只产出 exe；额外打一个便携 zip 便于分发。
if [[ "$PLATFORM_LIST" == *windows/* ]]; then
  for win_dir in "$OUT_DIR"/windows-*; do
    [[ -d "$win_dir" ]] || continue
    win_arch="${win_dir##*-}"
    zip_path="$win_dir/guta-${VERSION}-windows-${win_arch}.zip"
    rm -f "$zip_path"
    if CGO_ENABLED=0 go run ./scripts/zipdir.go "$win_dir" "$zip_path"; then
      info "Windows 便携包: $(basename "$zip_path")"
    else
      warn "生成 Windows 便携包失败"
    fi
  done
fi
step_done "MyGo 打包完成"

# ---------- 校验和与构建信息 ----------
step "生成校验和与构建信息"
SHA_TOOL=shasum
command -v shasum >/dev/null 2>&1 || SHA_TOOL=sha256sum
hash_file() {
  local file="$1"
  if [[ "$SHA_TOOL" == "shasum" ]]; then
    shasum -a 256 "$file"
  else
    sha256sum "$file"
  fi
}
(
  cd "$OUT_DIR"
  find . -type f ! -name '.mygo-files' ! -name 'SHA256SUMS' ! -name 'build-info.txt' -print0 \
    | LC_ALL=C sort -z \
    | while IFS= read -r -d '' rel; do
        rel="${rel#./}"
        hash_file "$rel"
      done
) >"$OUT_DIR/SHA256SUMS"

cat >"$OUT_DIR/build-info.txt" <<INFO
app=${APP_NAME}
exec=${EXEC_NAME}
version=${VERSION}
commit=${GIT_COMMIT}
platforms=${PLATFORM_LIST}
built_at=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
go=${GO_VERSION}
mygo=${MYGO_VERSION:-$MYGO_TOOL_VERSION}
node=${NODE_VERSION}
pnpm=${PNPM_VERSION}
host=${HOST_OS}/${HOST_ARCH}
INFO
step_done "已写入 $OUT_DIR/SHA256SUMS 与 $OUT_DIR/build-info.txt"

# ---------- 汇总 ----------
printf '\n%s构建完成%s 版本 %s（commit %s）\n' "$C_BOLD" "$C_RESET" "$VERSION" "$GIT_COMMIT"
printf '输出目录: %s\n' "$OUT_DIR"
while IFS= read -r rel; do
  printf '  %s\n' "$rel"
done < <(cd "$OUT_DIR" && find . -type f ! -name '.mygo-files' ! -name 'SHA256SUMS' ! -name 'build-info.txt' | LC_ALL=C sort | sed 's|^\./||')

if [[ "$PLATFORM_LIST" == *windows/* && $NO_INSTALLER -eq 0 ]] && ! command -v makensis >/dev/null 2>&1; then
  cat <<HINT

${C_DIM}提示${C_RESET}
  • Windows 安装包需要 NSIS（macOS: brew install makensis；Debian/Ubuntu: apt install nsis），安装后重跑本脚本即可生成。
HINT
fi
if [[ "$PLATFORM_LIST" == *linux/* ]]; then
  cat <<HINT

${C_DIM}提示${C_RESET}
  • Linux 运行环境需要 GTK 4.14+ 与 WebKitGTK 6.0（例如 Ubuntu 24.04+、较新的 Fedora/Arch）。
  • 发布包包含 .deb / .rpm / PKGBUILD / tar.gz（含 install.sh）与 .desktop 桌面入口。
HINT
fi
if [[ "$PLATFORM_LIST" == *darwin/* ]]; then
  cat <<HINT

${C_DIM}提示${C_RESET}
  • 运行应用包:  open "$OUT_DIR/darwin-<arch>/谷塔.app"
  • 正式分发前请在 mygo.json 配置 Developer ID 签名与公证；当前为 ad-hoc 签名。
HINT
fi
