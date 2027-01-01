#!/bin/sh
# Builds the connector for every platform of a release, where .goreleaser.yaml expects it.
set -eu
cd "$(dirname "$0")/../link"

build() {
	rustup target add "$2"
	cargo zigbuild --release --locked --target "$2${3:-}"
	mkdir -p "../link-programs/$1"
	cp "target/$2/release/ase-link" "../link-programs/$1/"
}

for platform in ${*:-linux_amd64 linux_arm64 darwin_amd64 darwin_arm64}; do
	case $platform in
	# The number is the oldest C library that the program runs with.
	linux_amd64) build "$platform" x86_64-unknown-linux-gnu .2.28 ;;
	linux_arm64) build "$platform" aarch64-unknown-linux-gnu .2.28 ;;
	darwin_amd64) build "$platform" x86_64-apple-darwin ;;
	darwin_arm64) build "$platform" aarch64-apple-darwin ;;
	*)
		echo "unknown platform: $platform" >&2
		exit 1
		;;
	esac
done
