#!/usr/bin/env bash
# 构建可上传到 WordPress 后台的插件 zip（排除测试）。
#
# 用法：bash scripts/build-plugin-zip.sh
# 输出：dist/wpbot-assistant-<version>.zip
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLUGIN_DIR="${ROOT}/wp-plugin/wpbot-assistant"
OUT_DIR="${ROOT}/dist"

VERSION="$(sed -n 's/^ \* Version: //p' "${PLUGIN_DIR}/wpbot-assistant.php" | head -n1 | tr -d '[:space:]')"
if [[ -z "${VERSION}" ]]; then
  echo "无法从插件 header 读取 Version" >&2
  exit 1
fi

mkdir -p "${OUT_DIR}"
ZIP_PATH="${OUT_DIR}/wpbot-assistant-${VERSION}.zip"
rm -f "${ZIP_PATH}"

STAGE="$(mktemp -d)"
trap 'rm -rf "${STAGE}"' EXIT
mkdir -p "${STAGE}/wpbot-assistant"
cp "${PLUGIN_DIR}/wpbot-assistant.php" "${PLUGIN_DIR}/uninstall.php" "${PLUGIN_DIR}/readme.txt" "${STAGE}/wpbot-assistant/"
cp -R "${PLUGIN_DIR}/includes" "${STAGE}/wpbot-assistant/includes"

if command -v zip >/dev/null 2>&1; then
  ( cd "${STAGE}" && zip -qr "${ZIP_PATH}" wpbot-assistant )
else
  python3 - "${STAGE}" "${ZIP_PATH}" <<'PY'
import os, sys, zipfile
stage, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as archive:
    for root, _, files in os.walk(stage):
        for name in files:
            path = os.path.join(root, name)
            archive.write(path, os.path.relpath(path, stage))
PY
fi

echo "${ZIP_PATH}"
