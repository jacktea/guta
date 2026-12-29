#!/usr/bin/env bash
# 汇总各平台构建产物，生成发布用资产清单、SHA256SUMS 与中文 Release 说明。
#
# 用法:
#   ./scripts/prepare-release.sh <version> <assets-root> [out-dir] [notes-file]
#
# <assets-root> 下应包含由 CI 下载的 macos/、windows/、linux/ 产物目录。
set -Eeuo pipefail

VERSION="${1:-}"
ASSETS_ROOT="${2:-}"
OUT_DIR="${3:-}"
NOTES_FILE="${4:-}"

if [[ -z "$VERSION" || -z "$ASSETS_ROOT" ]]; then
  echo "usage: $0 <version> <assets-root> [out-dir] [notes-file]" >&2
  exit 2
fi
VERSION="${VERSION#v}"
REPO="${GITHUB_REPOSITORY:-jacktea/guta}"
TAG="${RELEASE_TAG:-v${VERSION}}"
OUT_DIR="${OUT_DIR:-$ASSETS_ROOT/out}"
NOTES_FILE="${NOTES_FILE:-release-notes.md}"

[[ -d "$ASSETS_ROOT" ]] || { echo "assets root not found: $ASSETS_ROOT" >&2; exit 1; }
mkdir -p "$OUT_DIR"
find "$OUT_DIR" -maxdepth 1 -type f -delete

# 只收集面向用户的发布包，避免把内部文件、原始目录和重复脚本堆到 Release 页面。
copy_unique() {
  local src="$1" name
  name="$(basename "$src")"
  [[ -e "$OUT_DIR/$name" ]] || cp "$src" "$OUT_DIR/$name"
}

while IFS= read -r -d '' file; do
  copy_unique "$file"
done < <(
  find "$ASSETS_ROOT" -path "$OUT_DIR" -prune -o -type f \( \
    -name '*.dmg' -o \
    -name 'guta-setup-*.exe' -o \
    -name 'guta-*-windows-*.zip' -o \
    -name '*.deb' -o \
    -name '*.rpm' -o \
    -name 'guta-*-linux-*.tar.gz' \
  \) -print0
)

SHA_TOOL=sha256sum
command -v sha256sum >/dev/null 2>&1 || SHA_TOOL=shasum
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
  find . -maxdepth 1 -type f ! -name 'SHA256SUMS' -print0 \
    | LC_ALL=C sort -z \
    | while IFS= read -r -d '' rel; do
        rel="${rel#./}"
        hash_file "$rel"
      done
) >"$OUT_DIR/SHA256SUMS"

first_asset() {
  local pattern="$1" file
  for file in "$OUT_DIR"/$pattern; do
    if [[ -e "$file" ]]; then
      basename "$file"
      return 0
    fi
  done
  return 0
}

link_asset() {
  local name="$1"
  [[ -n "$name" ]] || return 0
  printf '[%s](https://github.com/%s/releases/download/%s/%s)' "$name" "$REPO" "$TAG" "$name"
}

join_links() {
  local out="" name link
  for name in "$@"; do
    [[ -n "$name" ]] || continue
    link="$(link_asset "$name")"
    [[ -n "$link" ]] || continue
    out="${out:+$out · }$link"
  done
  printf '%s' "$out"
}

extract_changelog() {
  local version="$1"
  [[ -f CHANGELOG.md ]] || return 0
  awk -v ver="$version" '
    BEGIN { found = 0 }
    $0 ~ "^##[[:space:]]+v?" ver "([[:space:]]|$)" { found = 1; next }
    found && /^##[[:space:]]/ { exit }
    found { print }
  ' CHANGELOG.md | sed -e '/./,$!d'
}

dmg="$(first_asset '*.dmg')"
win_amd64_setup="$(first_asset 'guta-setup-*-amd64.exe')"
win_arm64_setup="$(first_asset 'guta-setup-*-arm64.exe')"
win_amd64_zip="$(first_asset 'guta-*-windows-amd64.zip')"
win_arm64_zip="$(first_asset 'guta-*-windows-arm64.zip')"
linux_amd64_deb="$(first_asset 'guta_*_amd64.deb')"
linux_amd64_rpm="$(first_asset 'guta-*x86_64.rpm')"
linux_amd64_tar="$(first_asset 'guta-*-linux-amd64.tar.gz')"
linux_arm64_deb="$(first_asset 'guta_*_arm64.deb')"
linux_arm64_rpm="$(first_asset 'guta-*aarch64.rpm')"
linux_arm64_tar="$(first_asset 'guta-*-linux-arm64.tar.gz')"

macos_links="$(join_links "$dmg")"
win_amd64_links="$(join_links "$win_amd64_setup" "$win_amd64_zip")"
win_arm64_links="$(join_links "$win_arm64_setup" "$win_arm64_zip")"
linux_amd64_links="$(join_links "$linux_amd64_deb" "$linux_amd64_rpm" "$linux_amd64_tar")"
linux_arm64_links="$(join_links "$linux_arm64_deb" "$linux_arm64_rpm" "$linux_arm64_tar")"

changelog="$(extract_changelog "$VERSION" || true)"
if [[ -z "$changelog" && -d .git ]]; then
  prev="$(git describe --tags --abbrev=0 "${TAG}^" 2>/dev/null || true)"
  if [[ -n "$prev" ]]; then
    changelog="$(git log --pretty=format:'- %s (%h)' "${prev}..${TAG}" 2>/dev/null || true)"
  else
    changelog="$(git log --pretty=format:'- %s (%h)' -n 20 "${TAG}" 2>/dev/null || true)"
  fi
fi

{
  cat <<EOF
<p align="center">
  <img src="https://raw.githubusercontent.com/${REPO}/main/resources/logo-zh.png" width="360" alt="谷塔">
</p>

<h1 align="center">谷塔 ${TAG}</h1>

<p align="center">本地优先的知识库与富文本编辑器 · 纯 Go + WebView 桌面应用</p>

## 下载

| 平台 | 架构 | 安装包 |
| :--- | :--- | :--- |
EOF

  [[ -n "$macos_links" ]] && printf '| macOS 13+ | Universal（Apple Silicon / Intel） | %s |\n' "$macos_links"
  [[ -n "$win_amd64_links" ]] && printf '| Windows 10/11 | x64 | %s |\n' "$win_amd64_links"
  [[ -n "$win_arm64_links" ]] && printf '| Windows 10/11 | ARM64 | %s |\n' "$win_arm64_links"
  [[ -n "$linux_amd64_links" ]] && printf '| Linux | x86_64 | %s |\n' "$linux_amd64_links"
  [[ -n "$linux_arm64_links" ]] && printf '| Linux | ARM64 | %s |\n' "$linux_arm64_links"

  cat <<'EOF'

## 更新内容

EOF
  if [[ -n "$changelog" ]]; then
    printf '%s\n' "$changelog"
  else
    printf '%s\n' "- 版本 ${VERSION} 发布。"
  fi

  cat <<EOF

## 安装说明

- **macOS**：打开 \`.dmg\`，将「谷塔」拖入「应用程序」。当前构建为 ad-hoc 签名；首次打开若被 Gatekeeper 拦截，请右键「打开」，或执行：
  \`\`\`bash
  xattr -dr com.apple.quarantine /Applications/谷塔.app
  \`\`\`
- **Windows**：运行安装包，或解压便携版 zip 后运行 \`谷塔.exe\`；需要 WebView2 Runtime（Windows 10/11 通常已自带）。
- **Linux**：安装 \`.deb\` / \`.rpm\`，或解压 \`tar.gz\` 后运行 \`guta\`；需要 GTK 4.14+、WebKitGTK 6.0 与 libsecret / Secret Service。
- **文件校验**：下载后可使用 \`SHA256SUMS\` 校验文件完整性。

## 相关链接

- [项目主页](https://github.com/${REPO})
- [使用说明](https://github.com/${REPO}#readme)
- [问题反馈](https://github.com/${REPO}/issues)
EOF
} >"$NOTES_FILE"

echo "Prepared $(find "$OUT_DIR" -maxdepth 1 -type f | wc -l | tr -d ' ') release assets in $OUT_DIR"
echo "Release notes written to $NOTES_FILE"
