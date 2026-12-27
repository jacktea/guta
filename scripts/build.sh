#!/usr/bin/env bash
# Guta 一键编译打包脚本
#
#   ./scripts/build.sh                       # 构建前端 + 本机平台二进制，macOS 产出 Guta.app / .dmg
#   ./scripts/build.sh -p darwin/universal   # Intel + Apple Silicon 通用 app
#   ./scripts/build.sh -p linux/amd64,windows/amd64
#   ./scripts/build.sh --version 0.2.1 --test --clean
#
# 输出统一落在 build/（已在 .gitignore 中忽略）：
#   build/guta-<os>-<arch>/               每平台产物目录
#   build/Guta.app                        macOS 应用包（darwin 平台）
#   build/Guta-<version>-<arch>.dmg       macOS 磁盘映像（默认生成，可 --no-dmg 关闭）
#   build/guta-<version>-<os>-<arch>.*    其他平台的压缩包
#   build/SHA256SUMS                      所有产物的校验和
#   build/build-info.txt                  本次构建的版本/提交/工具链信息
set -Eeuo pipefail

APP_NAME="Guta"
EXEC_NAME="guta"
BUNDLE_ID_DEFAULT="io.github.jacktea.guta"
MAIN_ENTRY="./cmd/guta"
FRONTEND_DIR="frontend"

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
      --version VERSION   应用版本（默认: git describe 结果，回退 0.1.0）
      --bundle-id ID      macOS Bundle Identifier（默认: $BUNDLE_ID_DEFAULT）
      --icon PATH         应用图标 PNG（默认自动探测 resources/icon.png）
      --out DIR           输出目录（默认: build）
      --skip-frontend     跳过前端构建（复用已有 $FRONTEND_DIR/dist）
      --skip-install      跳过 pnpm install（node_modules 缺失时会失败）
      --no-dmg            不生成 macOS dmg
      --no-sign           跳过 macOS ad-hoc 签名
      --test              构建前执行 go vet + go test
      --clean             构建前删除输出目录
  -h, --help              显示本帮助

说明: 只交叉编译非 macOS 平台时不生成 .app/.dmg；--platform darwin/universal 需要 lipo（Xcode CLT）。
EOF
}

# ---------- 参数解析 ----------
PLATFORM_LIST=""
VERSION=""
BUNDLE_ID="$BUNDLE_ID_DEFAULT"
ICON=""
OUT_DIR="build"
SKIP_FRONTEND=0
SKIP_INSTALL=0
NO_DMG=0
NO_SIGN=0
RUN_TESTS=0
CLEAN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    -p|--platform)   PLATFORM_LIST="${2:-}"; shift 2 ;;
    --version)       VERSION="${2:-}"; shift 2 ;;
    --bundle-id)     BUNDLE_ID="${2:-}"; shift 2 ;;
    --icon)          ICON="${2:-}"; shift 2 ;;
    --out)           OUT_DIR="${2:-}"; shift 2 ;;
    --skip-frontend) SKIP_FRONTEND=1; shift ;;
    --skip-install)  SKIP_INSTALL=1; shift ;;
    --no-dmg)        NO_DMG=1; shift ;;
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

if [[ "$HOST_OS" == "darwin" ]]; then
  for tool in sips iconutil codesign; do
    command -v "$tool" >/dev/null 2>&1 || warn "缺少 macOS 工具 $tool（图标/签名步骤会降级）"
  done
fi

# ---------- 版本 ----------
GIT_COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
if [[ -z "$VERSION" ]]; then
  if tag="$(git -C "$REPO_ROOT" describe --tags --exact-match 2>/dev/null)"; then
    VERSION="${tag#v}"
  elif tag="$(git -C "$REPO_ROOT" describe --tags --abbrev=0 2>/dev/null)"; then
    VERSION="${tag#v}-${GIT_COMMIT}"
  else
    VERSION="0.1.0-${GIT_COMMIT}"
  fi
  if [[ -n "$(git -C "$REPO_ROOT" status --porcelain 2>/dev/null)" ]]; then
    VERSION="${VERSION}-dirty"
  fi
fi
VERSION="${VERSION#v}"
# CFBundleShortVersionString / CFBundleVersion 只接受数字与点号：取版本号前缀，其余作构建信息。
NUM_VERSION="$(printf '%s' "$VERSION" | sed -nE 's/^([0-9]+(\.[0-9]+)*).*/\1/p')"
[[ -n "$NUM_VERSION" ]] || NUM_VERSION="0.1.0"
info "版本 ${C_BOLD}$VERSION${C_RESET} (bundle $NUM_VERSION, commit $GIT_COMMIT)"

# ---------- 平台列表 ----------
if [[ -z "$PLATFORM_LIST" ]]; then
  PLATFORM_LIST="$HOST_OS/$HOST_ARCH"
fi
for platform in ${PLATFORM_LIST//,/ }; do
  case "$platform" in
    darwin/arm64|darwin/amd64|darwin/universal|linux/amd64|linux/arm64|windows/amd64|windows/arm64) ;;
    *) die "不支持的平台: $platform（见 --help）" ;;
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

# ---------- 图标 ----------
ICON_PATH=""
if [[ -n "$ICON" ]]; then
  [[ -f "$ICON" ]] || die "图标文件不存在: $ICON"
  ICON_PATH="$ICON"
elif [[ -f "resources/icon.png" ]]; then
  ICON_PATH="resources/icon.png"
elif [[ -f "$FRONTEND_DIR/public/icon.png" ]]; then
  ICON_PATH="$FRONTEND_DIR/public/icon.png"
fi
if [[ -n "$ICON_PATH" ]]; then
  info "应用图标: $ICON_PATH"
else
  warn "未找到 icons（resources/icon.png），打包时使用系统默认图标"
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

# ---------- 编译与打包 ----------
LDFLAGS="-s -w"
go_build_bin() { # $1=GOOS $2=GOARCH $3=输出路径
  local goos="$1" goarch="$2" out="$3"
  mkdir -p "$(dirname -- "$out")"
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
    go build -trimpath -buildvcs=true -ldflags "$LDFLAGS" -o "$out" "$MAIN_ENTRY"
}

make_icns() { # $1=源PNG $2=输出icns
  local src="$1" dst="$2"
  command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1 || return 1
  local iconset
  iconset="$(mktemp -d)/AppIcon.iconset"
  mkdir -p "$iconset"
  for size in 16 32 64 128 256 512; do
    sips -z "$size" "$size" "$src" --out "$iconset/icon_${size}x${size}.png" >/dev/null 2>&1
    local double=$((size * 2))
    sips -z "$double" "$double" "$src" --out "$iconset/icon_${size}x${size}@2x.png" >/dev/null 2>&1
  done
  iconutil -c icns "$iconset" -o "$dst" >/dev/null 2>&1 || return 1
  rm -rf "$(dirname -- "$iconset")"
  return 0
}

write_info_plist() { # $1=目标路径 $2=是否带图标(yes/no)
  local plist="$1" with_icon="$2"
  local icon_entry=""
  if [[ "$with_icon" == "yes" ]]; then
    icon_entry="	<key>CFBundleIconFile</key>
	<string>AppIcon</string>"
  fi
  cat >"$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>zh_CN</string>
	<key>CFBundleDisplayName</key>
	<string>${APP_NAME}</string>
	<key>CFBundleExecutable</key>
	<string>${EXEC_NAME}</string>
	<key>CFBundleIdentifier</key>
	<string>${BUNDLE_ID}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>${APP_NAME}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${NUM_VERSION}</string>
	<key>CFBundleVersion</key>
	<string>${NUM_VERSION}</string>
${icon_entry}
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.productivity</string>
	<key>LSMinimumSystemVersion</key>
	<string>12.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSPrincipalClass</key>
	<string>NSApplication</string>
	<key>NSHumanReadableCopyright</key>
	<string>Guta (谷塔) ${VERSION} · ${GIT_COMMIT}</string>
</dict>
</plist>
PLIST
}

ARTIFACTS=()
STAGE_DIRS=()
cleanup() {
  local dir
  for dir in ${STAGE_DIRS[@]+"${STAGE_DIRS[@]}"}; do
    if [[ -n "$dir" && -d "$dir" ]]; then rm -rf "$dir"; fi
  done
  return 0
}
trap cleanup EXIT

package_darwin_app() { # $1=平台目录名 $2..=每个架构的二进制路径
  local out_name="$1"; shift
  local outdir="$OUT_DIR/$out_name"
  local app="$OUT_DIR/$APP_NAME.app"
  local app_bin="$app/Contents/MacOS/$EXEC_NAME"
  local has_icon="no"

  rm -rf "$app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

  if [[ $# -gt 1 ]]; then
    command -v lipo >/dev/null 2>&1 || die "--platform darwin/universal 需要 lipo（安装 Xcode Command Line Tools）"
    lipo -create -output "$app_bin" "$@"
    info "lipo 合成 universal 二进制（$# 个架构）"
  else
    cp "$1" "$app_bin"
  fi
  chmod +x "$app_bin"

  if [[ -n "$ICON_PATH" ]] && make_icns "$ICON_PATH" "$app/Contents/Resources/AppIcon.icns"; then
    has_icon="yes"
  fi
  write_info_plist "$app/Contents/Info.plist" "$has_icon"

  if [[ $NO_SIGN -eq 0 ]] && command -v codesign >/dev/null 2>&1; then
    codesign --force --sign - --timestamp=none "$app" >/dev/null 2>&1 \
      || warn "ad-hoc 签名失败（应用仍可本机运行）"
    if codesign --verify --strict "$app" >/dev/null 2>&1; then
      info "已 ad-hoc 签名并通过 codesign --verify"
    fi
  else
    warn "跳过签名（--no-sign 或缺少 codesign）"
  fi

  ARTIFACTS+=("$app")

  if [[ $NO_DMG -eq 0 ]] && command -v hdiutil >/dev/null 2>&1; then
    local arch_suffix="arm64"
    case "$out_name" in
      *amd64*) arch_suffix="x64" ;;
      *universal*) arch_suffix="universal" ;;
    esac
    local dmg="$OUT_DIR/${APP_NAME}-${VERSION}-${arch_suffix}.dmg"
    local stage
    stage="$(mktemp -d)"; STAGE_DIRS+=("$stage")
    cp -R "$app" "$stage/"
    ln -s /Applications "$stage/Applications"
    rm -f "$dmg"
    hdiutil create -quiet -volname "$APP_NAME" -srcfolder "$stage" -ov -format UDZO "$dmg" >/dev/null \
      || die "hdiutil 生成 dmg 失败"
    ARTIFACTS+=("$dmg")
    info "dmg: $(basename -- "$dmg")"
  elif [[ $NO_DMG -eq 0 ]]; then
    warn "缺少 hdiutil，跳过 dmg"
  fi

  # 同时保留一个可直接执行的裸二进制，便于 `guta mcp` / CLI 使用
  if [[ "$app_bin" != "$outdir/$EXEC_NAME" ]]; then
    cp "$app_bin" "$outdir/$EXEC_NAME"
  fi
  ARTIFACTS+=("$outdir/$EXEC_NAME")
  info "app: $app"
}

package_other() { # $1=os $2=arch $3=二进制
  local goos="$1" goarch="$2" bin="$3"
  local outdir
  outdir="$(dirname -- "$bin")"
  if [[ "$goos" == "windows" ]]; then
    command -v zip >/dev/null 2>&1 || die "打包 windows 产物需要 zip"
    local pkg="guta-${VERSION}-${goos}-${goarch}.zip"
    (cd "$outdir" && zip -q -X "$pkg" "$(basename -- "$bin")")
    ARTIFACTS+=("$outdir/$pkg")
    info "zip: $pkg"
  else
    command -v tar >/dev/null 2>&1 || die "打包需要 tar"
    local pkg="guta-${VERSION}-${goos}-${goarch}.tar.gz"
    tar -czf "$outdir/$pkg" -C "$outdir" "$(basename -- "$bin")"
    ARTIFACTS+=("$outdir/$pkg")
    info "tar.gz: $pkg"
  fi
}

for platform in ${PLATFORM_LIST//,/ }; do
  step "编译与打包 $platform"
  IFS='/' read -r goos goarch <<<"$platform"
  out_name="${goos}-${goarch}"
  outdir="$OUT_DIR/$out_name"
  mkdir -p "$outdir"

  if [[ "$goos" == "darwin" && "$goarch" == "universal" ]]; then
    for arch in arm64 amd64; do
      info "go build darwin/$arch"
      go_build_bin darwin "$arch" "$outdir/$EXEC_NAME-$arch"
    done
    package_darwin_app "$out_name" "$outdir/$EXEC_NAME-arm64" "$outdir/$EXEC_NAME-amd64"
    rm -f "$outdir/$EXEC_NAME-arm64" "$outdir/$EXEC_NAME-amd64"
  else
    bin_name="$EXEC_NAME"
    [[ "$goos" == "windows" ]] && bin_name="$EXEC_NAME.exe"
    info "go build ${goos}/${goarch}"
    go_build_bin "$goos" "$goarch" "$outdir/$bin_name"
    if [[ "$goos" == "darwin" ]]; then
      package_darwin_app "$out_name" "$outdir/$bin_name"
    else
      package_other "$goos" "$goarch" "$outdir/$bin_name"
    fi
  fi
  step_done "$platform 完成"
done

# ---------- 校验和与构建信息 ----------
step "生成校验和与构建信息"
SHA_TOOL=shasum
command -v shasum >/dev/null 2>&1 || SHA_TOOL=sha256sum
(
  cd "$OUT_DIR"
  for path in "${ARTIFACTS[@]}"; do
    rel="${path#"$OUT_DIR"/}"
    if [[ -f "$rel" ]]; then
      "$SHA_TOOL" -a 256 "$rel" 2>/dev/null || "$SHA_TOOL" "$rel"
    elif [[ -d "$rel" ]]; then
      printf 'app-bundle  %s\n' "$rel"
    fi
  done
) >"$OUT_DIR/SHA256SUMS"

cat >"$OUT_DIR/build-info.txt" <<INFO
app=${APP_NAME}
exec=${EXEC_NAME}
version=${VERSION}
bundle_version=${NUM_VERSION}
bundle_id=${BUNDLE_ID}
commit=${GIT_COMMIT}
platforms=${PLATFORM_LIST}
built_at=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
go=${GO_VERSION}
node=${NODE_VERSION}
pnpm=${PNPM_VERSION}
host=${HOST_OS}/${HOST_ARCH}
INFO
step_done "已写入 $OUT_DIR/SHA256SUMS 与 $OUT_DIR/build-info.txt"

# ---------- 汇总 ----------
printf '\n%s构建完成%s 版本 %s（commit %s）\n' "$C_BOLD" "$C_RESET" "$VERSION" "$GIT_COMMIT"
printf '输出目录: %s\n' "$OUT_DIR"
for path in "${ARTIFACTS[@]}"; do
  if [[ -d "$path" ]]; then
    printf '  %s（目录，%s）\n' "${path#"$OUT_DIR"/}" "$(du -sh "$path" | cut -f1)"
  else
    printf '  %s（%s）\n' "${path#"$OUT_DIR"/}" "$(du -h "$path" | cut -f1)"
  fi
done

FIRST_PLATFORM="${PLATFORM_LIST%%,*}"
FIRST_DIR="$OUT_DIR/${FIRST_PLATFORM//\//-}"
if [[ ! -d "$FIRST_DIR" ]]; then
  FIRST_DIR="$OUT_DIR/guta-$HOST_OS-$HOST_ARCH"
fi
if [[ "$HOST_OS" == "darwin" ]]; then
  cat <<HINT

${C_DIM}提示${C_RESET}
  • 运行应用包:  open "$OUT_DIR/$APP_NAME.app"
  • 直接跑 CLI:  "$FIRST_DIR/$EXEC_NAME" mcp
  • 若被 Gatekeeper 拦截:  xattr -dr com.apple.quarantine "$OUT_DIR/$APP_NAME.app"
  • 正式分发前请用开发者证书替换 ad-hoc 签名并公证（codesign --sign "Developer ID Application: ..."）。
HINT
fi
