#!/usr/bin/env bash
set -euo pipefail

case "$1" in
    amd64) arch=x86_64; zig_sha256=473ec26806133cf4d1918caf1a410f8403a13d979726a9045b421b685031a982 ;;
    arm64) arch=aarch64; zig_sha256=ab64e3ea277f6fc5f3d723dcd95d9ce1ab282c8ed0f431b4de880d30df891e4f ;;
    *) printf 'Unsupported workspace image architecture: %s\n' "$1" >&2; exit 1 ;;
esac

zig_version=0.14.0
build_dir=/opt/codex-build
export TARGET="${arch}-unknown-linux-musl" RUNNER_TEMP="$build_dir" GITHUB_ENV="$build_dir/env"
mkdir -p "$build_dir/zig"
curl -fsSL --retry 3 "https://ziglang.org/download/${zig_version}/zig-linux-${arch}-${zig_version}.tar.xz" -o "$build_dir/zig.tar.xz"
echo "$zig_sha256  $build_dir/zig.tar.xz" | sha256sum -c -
tar -xJf "$build_dir/zig.tar.xz" --strip-components=1 -C "$build_dir/zig"
rm "$build_dir/zig.tar.xz"
export PATH="$build_dir/zig:$PATH"

rustup target add "$TARGET"
printf 'TARGET=%s\nAWS_LC_SYS_NO_JITTER_ENTROPY=1\n' "$TARGET" > "$GITHUB_ENV"
CODEX_MUSL_RELEASE_LINK_FLAGS=1 bash .github/scripts/install-musl-build-tools.sh

# Use the same verified V8 release pair as the pinned upstream npm build.
CODEX_REPO_ROOT="$PWD" PYTHONPATH="$PWD/scripts" python3 - "$TARGET" >> "$GITHUB_ENV" <<'PY'
import sys

from codex_package.targets import TARGET_SPECS
from codex_package.v8 import resolve_codex_v8_cargo_env

for name, value in resolve_codex_v8_cargo_env(TARGET_SPECS[sys.argv[1]]).items():
    print(f"{name}={value}")
PY
