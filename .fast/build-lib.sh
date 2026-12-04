#!/usr/bin/env bash
# 在新机器 / CI 上重建已验证的 Rust 动态库。
# Go 侧的桥接代码会在运行期从 .fast/lib 或 $FAST_ANYTHING_LIB_DIR 找到它；
# 找不到就自动回退到原始 Go 实现，不会导致构建或运行失败。
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
port="$root/.fast/ports/traffic.maskIdentitySample"
out="$root/.fast/lib"
mkdir -p "$out"

cd "$port"
cargo build --release

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*|Windows_NT)
    src="target/release/fa_traffic_maskidentitysample.dll"
    dst="fa_traffic_maskidentitysample.dll"
    ;;
  Darwin)
    src="target/release/libfa_traffic_maskidentitysample.dylib"
    dst="fa_traffic_maskidentitysample.dylib"
    ;;
  *)
    src="target/release/libfa_traffic_maskidentitysample.so"
    dst="fa_traffic_maskidentitysample.so"
    ;;
esac

cp "$src" "$out/$dst"
echo "[fast-anything] $dst -> $out/$dst"
