#!/usr/bin/env bash
# 编译管理台单页应用：src/admin_app.jsx（JSX 源）→ static/admin_app.js（预编译，随二进制内置）。
# 只在改动管理台前端时需要执行；产物已提交，运行/构建 Go 二进制不依赖 Node。
set -euo pipefail
cd "$(dirname "$0")/../relay/internal/admin"

WORK_DIR="${TMPDIR:-/tmp}/wpbot-admin-build"
mkdir -p "$WORK_DIR"
cd "$WORK_DIR"
[ -f package.json ] || npm init -y >/dev/null 2>&1
export HOME="${WORK_DIR}/home"
mkdir -p "$HOME"
npm install --cache="${WORK_DIR}/cache" --no-audit --no-fund @babel/core@7 @babel/preset-react@7 >/dev/null

node -e "
const babel = require('@babel/core');
const fs = require('fs');
const src = fs.readFileSync('$OLDPWD/src/admin_app.jsx', 'utf8');
const out = babel.transformSync(src, { presets: [['@babel/preset-react']], compact: false, filename: 'admin_app.jsx' });
fs.writeFileSync('$OLDPWD/static/admin_app.js', out.code);
console.log('built static/admin_app.js', out.code.length, 'bytes');
"
