#!/bin/sh
# Builds the Go part of a phone app: build-mobile.sh android|ios
set -eu
cd "$(dirname "$0")/.."
go install golang.org/x/mobile/cmd/gomobile@latest golang.org/x/mobile/cmd/gobind@latest
PATH="$PATH:$(go env GOPATH)/bin"
# gomobile wants its library in go.mod, which nothing else needs
cp go.mod go.mod.bak && cp go.sum go.sum.bak
trap 'mv go.mod.bak go.mod; mv go.sum.bak go.sum' EXIT
go get golang.org/x/mobile/bind@latest
case "$1" in
android)
	export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$(ls -d "$ANDROID_HOME"/ndk/* | sort -V | tail -1)}"
	mkdir -p apps/android/app/libs
	gomobile bind -target=android -androidapi 26 -trimpath -ldflags="-s -w" -o apps/android/app/libs/mobile.aar ./mobile
	;;
ios) gomobile bind -target=ios -trimpath -ldflags="-s -w" -o apps/ios/Mobile.xcframework ./mobile ;;
*) echo "say android or ios" >&2; exit 1 ;;
esac
