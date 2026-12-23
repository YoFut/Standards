#!/bin/sh
# YoFut Standards 安装脚本：从 GitHub Releases 校验并安装 yofut，可选配置用户 PATH。
set -eu

REPO_URL="${YOFUT_RELEASE_BASE:-https://github.com/YoFut/Standards}"
API_URL="${YOFUT_API_BASE:-https://api.github.com/repos/YoFut/Standards}"
VERSION="${YOFUT_VERSION:-}"
INSTALL_DIR="${YOFUT_INSTALL_DIR:-${HOME}/.local/bin}"
MODIFY_PATH=1

usage() {
	cat <<'EOF'
用法: install.sh [选项]

从 YoFut Standards GitHub Releases 下载并安装 yofut（Linux amd64）。

选项:
  --version <版本>       安装指定版本（如 0.6.3；CI 建议固定版本）
  --install-dir <目录>   安装目录（默认 ~/.local/bin）
  --no-modify-path       不修改 shell 配置文件中的 PATH
  --force                允许覆盖已存在的安装（默认即覆盖，保留兼容参数）
  -h, --help             显示帮助

环境变量:
  YOFUT_VERSION, YOFUT_INSTALL_DIR, YOFUT_NO_MODIFY_PATH=1,
  YOFUT_RELEASE_BASE（用于镜像/离线测试，默认 GitHub 仓库地址）
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version)
		[ $# -ge 2 ] || { echo "错误: --version 缺少值" >&2; exit 2; }
		VERSION="$2"
		shift 2
		;;
	--version=*)
		VERSION="${1#*=}"
		shift
		;;
	--install-dir)
		[ $# -ge 2 ] || { echo "错误: --install-dir 缺少值" >&2; exit 2; }
		INSTALL_DIR="$2"
		shift 2
		;;
	--install-dir=*)
		INSTALL_DIR="${1#*=}"
		shift
		;;
	--no-modify-path)
		MODIFY_PATH=0
		shift
		;;
	--force)
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "错误: 未知参数 $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

if [ "${YOFUT_NO_MODIFY_PATH:-}" = "1" ]; then
	MODIFY_PATH=0
fi

OS="$(uname -s 2>/dev/null || echo unknown)"
ARCH="$(uname -m 2>/dev/null || echo unknown)"
case "$OS" in
Linux) ;;
*)
	echo "错误: 当前脚本仅支持 Linux amd64；检测到系统 $OS（Windows 请使用 install.ps1 或 install-pwsh5.ps1）" >&2
	exit 2
	;;
esac
case "$ARCH" in
x86_64 | amd64) PLATFORM="linux_amd64" ;;
*)
	echo "错误: 当前仅提供 Linux amd64 产物；检测到架构 $ARCH" >&2
	exit 2
	;;
esac

HAS_CURL=0
HAS_WGET=0
if command -v curl >/dev/null 2>&1; then HAS_CURL=1; fi
if command -v wget >/dev/null 2>&1; then HAS_WGET=1; fi
if [ "$HAS_CURL" -eq 0 ] && [ "$HAS_WGET" -eq 0 ]; then
	echo "错误: 需要 curl 或 wget 下载发布包" >&2
	exit 2
fi

download_file() {
	url="$1"
	dest="$2"
	if [ "$HAS_CURL" -eq 1 ]; then
		curl -fsSL --retry 3 --connect-timeout 15 -H "User-Agent: yofut-installer" -o "$dest" "$url"
	else
		wget -q --tries=3 --timeout=15 --header="User-Agent: yofut-installer" -O "$dest" "$url"
	fi
}

fetch_text() {
	url="$1"
	if [ "$HAS_CURL" -eq 1 ]; then
		curl -fsSL --retry 3 --connect-timeout 15 -H "User-Agent: yofut-installer" "$url"
	else
		wget -q --tries=3 --timeout=15 --header="User-Agent: yofut-installer" -O - "$url"
	fi
}

resolve_latest_tag() {
	if [ "$HAS_CURL" -eq 1 ]; then
		effective="$(curl -fsSL --retry 2 --connect-timeout 15 -o /dev/null -w '%{url_effective}' "$REPO_URL/releases/latest")"
		tag="${effective##*/}"
		if [ -n "$tag" ] && [ "$tag" != "latest" ]; then
			echo "$tag"
			return 0
		fi
	fi
	json="$(fetch_text "$API_URL/releases/latest")"
	tag="$(printf '%s\n' "$json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
	if [ -z "$tag" ]; then
		echo "错误: 无法解析最新 Release 版本；请使用 --version 指定版本" >&2
		return 1
	fi
	echo "$tag"
}

if [ -z "$VERSION" ]; then
	LATEST_TAG="$(resolve_latest_tag)" || exit 2
	VERSION="${LATEST_TAG#v}"
else
	VERSION="${VERSION#v}"
fi
if [ -z "$VERSION" ]; then
	echo "错误: 版本号不能为空" >&2
	exit 2
fi
TAG="v${VERSION}"
ASSET="yofut_${VERSION}_${PLATFORM}.tar.gz"
BASE_URL="${REPO_URL}/releases/download/${TAG}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/yofut-install.XXXXXX")"
cleanup() {
	rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

echo "正在下载 yofut ${VERSION}（${PLATFORM}）..."
download_file "${BASE_URL}/${ASSET}" "${TMP_DIR}/${ASSET}" || {
	echo "错误: 下载发布包失败: ${BASE_URL}/${ASSET}" >&2
	exit 2
}
download_file "${BASE_URL}/SHA256SUMS" "${TMP_DIR}/SHA256SUMS" || {
	echo "错误: 下载 SHA256SUMS 失败" >&2
	exit 2
}

WANT_SUM="$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1; exit }' "${TMP_DIR}/SHA256SUMS")"
if [ -z "$WANT_SUM" ]; then
	echo "错误: SHA256SUMS 中未找到 ${ASSET} 的校验值" >&2
	exit 2
fi
if command -v sha256sum >/dev/null 2>&1; then
	GOT_SUM="$(sha256sum "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
	GOT_SUM="$(shasum -a 256 "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
else
	echo "错误: 需要 sha256sum 或 shasum 校验发布包" >&2
	exit 2
fi
WANT_SUM="$(printf '%s' "$WANT_SUM" | tr '[:upper:]' '[:lower:]')"
GOT_SUM="$(printf '%s' "$GOT_SUM" | tr '[:upper:]' '[:lower:]')"
if [ "$WANT_SUM" != "$GOT_SUM" ]; then
	echo "错误: 发布包 SHA-256 校验失败（期望 $WANT_SUM，实际 $GOT_SUM）" >&2
	exit 2
fi
echo "SHA-256 校验通过"

tar -tzf "${TMP_DIR}/${ASSET}" >"${TMP_DIR}/entries.txt" || {
	echo "错误: 无法读取发布包目录" >&2
	exit 2
}
if grep -Eq '(^/|(^|/)\.\.(/|$))' "${TMP_DIR}/entries.txt"; then
	echo "错误: 发布包包含不安全的绝对路径或 .. 路径" >&2
	exit 2
fi
mkdir -p "${TMP_DIR}/extract"
tar -xzf "${TMP_DIR}/${ASSET}" -C "${TMP_DIR}/extract" || {
	echo "错误: 解压发布包失败" >&2
	exit 2
}
BIN_SRC="${TMP_DIR}/extract/yofut"
if [ ! -f "$BIN_SRC" ]; then
	echo "错误: 发布包中未找到 yofut 可执行文件" >&2
	exit 2
fi

if [ -z "$INSTALL_DIR" ]; then
	echo "错误: 安装目录不能为空" >&2
	exit 2
fi
mkdir -p "$INSTALL_DIR" || {
	echo "错误: 无法创建安装目录 $INSTALL_DIR" >&2
	exit 2
}
TARGET="${INSTALL_DIR}/yofut"
TMP_TARGET="${INSTALL_DIR}/.yofut.tmp.$$"
cp "$BIN_SRC" "$TMP_TARGET"
chmod 755 "$TMP_TARGET"
mv -f "$TMP_TARGET" "$TARGET" || {
	rm -f "$TMP_TARGET"
	echo "错误: 无法写入 $TARGET" >&2
	exit 2
}
if [ "$MODIFY_PATH" -eq 1 ]; then
	SHELL_NAME="$(basename "${SHELL:-sh}")"
	case "$SHELL_NAME" in
	fish)
		FISH_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d"
		mkdir -p "$FISH_DIR"
		RC_FILE="${FISH_DIR}/yofut.fish"
		LINE="fish_add_path -g '${INSTALL_DIR}'"
		START="# >>> yofut installer >>>"
		END="# <<< yofut installer <<<"
		;;
	zsh)
		RC_FILE="${HOME}/.zshrc"
		LINE="export PATH=\"${INSTALL_DIR}:\$PATH\""
		START="# >>> yofut installer >>>"
		END="# <<< yofut installer <<<"
		;;
	*)
		RC_FILE="${HOME}/.bashrc"
		LINE="export PATH=\"${INSTALL_DIR}:\$PATH\""
		START="# >>> yofut installer >>>"
		END="# <<< yofut installer <<<"
		;;
	esac
	touch "$RC_FILE" 2>/dev/null || true
	if [ -f "$RC_FILE" ]; then
		CLEAN="${TMP_DIR}/rc.clean"
		awk -v start="$START" -v end="$END" '
			$0 == start { skip = 1; next }
			$0 == end { skip = 0; next }
			!skip { print }
		' "$RC_FILE" >"$CLEAN"
		{
			cat "$CLEAN"
			[ -s "$CLEAN" ] && echo ""
			echo "$START"
			echo "$LINE"
			echo "$END"
		} >"${TMP_DIR}/rc.new"
		cat "${TMP_DIR}/rc.new" >"$RC_FILE"
		echo "已更新 PATH 配置: $RC_FILE"
		if [ "${PATH#*$INSTALL_DIR}" = "$PATH" ]; then
			echo "请重新打开终端，或执行: . \"$RC_FILE\""
		fi
	else
		echo "警告: 无法写入 $RC_FILE，未自动配置 PATH；请手动将 $INSTALL_DIR 加入 PATH" >&2
	fi
fi

if "$TARGET" version >/dev/null 2>&1; then
	echo "已安装 yofut ${VERSION} 到 ${TARGET}"
else
	echo "警告: yofut 已复制到 ${TARGET}，但执行 version 检查失败" >&2
fi
if [ "$MODIFY_PATH" -eq 0 ]; then
	echo "未修改 PATH；请将 ${INSTALL_DIR} 加入 PATH 后运行 yofut"
fi