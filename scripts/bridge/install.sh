#!/usr/bin/env sh
set -eu

VERSION="${GOTOCANVAS_BRIDGE_VERSION:-${YINGCE_BRIDGE_VERSION:-2.1.0}}"
BASE_URL="${GOTOCANVAS_BRIDGE_BASE_URL:-${YINGCE_BRIDGE_BASE_URL:-https://github.com/skyqingname/gotocc-canvas/releases/download/bridge-v${VERSION}}}"
INSTALL_DIR="${GOTOCANVAS_BRIDGE_INSTALL_DIR:-${YINGCE_BRIDGE_INSTALL_DIR:-$HOME/.local/bin}}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构: $ARCH" >&2; exit 1 ;;
esac

case "${OS}_${ARCH}" in
  linux_amd64|darwin_amd64|darwin_arm64) ;;
  *) echo "当前版本未提供 ${OS}_${ARCH} 安装包" >&2; exit 1 ;;
esac
ASSET="gotocanvas-bridge_${VERSION}_${OS}_${ARCH}.tar.gz"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "正在下载 ${ASSET} 与 SHA256SUMS ..."
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP}/${ASSET}"
curl -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP}/SHA256SUMS"

EXPECTED="$(grep " ${ASSET}\$" "${TMP}/SHA256SUMS" | awk '{print $1}' | head -n1)"
if [ -z "$EXPECTED" ]; then
  echo "SHA256SUMS 中未找到 ${ASSET}" >&2
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMP}/${ASSET}" | awk '{print $1}')"
else
  ACTUAL="$(shasum -a 256 "${TMP}/${ASSET}" | awk '{print $1}')"
fi
if [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "SHA256 校验失败: expected=${EXPECTED} actual=${ACTUAL}" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
tar -xzf "${TMP}/${ASSET}" -C "$TMP"
install -m 0755 "${TMP}/gotocanvas-bridge" "${INSTALL_DIR}/gotocanvas-bridge"
ln -sf "${INSTALL_DIR}/gotocanvas-bridge" "${INSTALL_DIR}/yc"
echo "安装完成: ${INSTALL_DIR}/gotocanvas-bridge"
echo "下一步: ${INSTALL_DIR}/gotocanvas-bridge login --server https://huabu.gotocc.xyz"
