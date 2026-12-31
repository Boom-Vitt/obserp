#!/bin/sh
# Run from obserp with the Go version installed by the fast job.
set -eu

out=$1
mkdir -p "$out/windows-amd64" "$out/linux-amd64"
export CGO_ENABLED=0 GOARCH=amd64 GOAMD64=v1 GOTOOLCHAIN=local
export GOENV=off GOFLAGS='' GOWORK=off

# Match the Windows installer window and the headless and raster helper recipes.
echo 'Cross-building Obserp for windows/amd64'
export GOOS=windows
go build -tags 'desktop production' -ldflags '-H windowsgui' -o "$out/windows-amd64/obserp.exe" ./cmd/obserp
go build -trimpath -buildvcs=false -o "$out/windows-amd64/obserp-cli.exe" ./cmd/obserp-cli
go build -trimpath -buildvcs=false -o "$out/windows-amd64/obserpd.exe" ./cmd/obserpd
go build -mod=readonly -trimpath -buildvcs=false -o "$out/windows-amd64/obserp-image.exe" ./cmd/obserp-image

# The Linux daemon uses the slim bundle's CGO-disabled recipe. Linux GTK/WebKit
# desktop builds, runtime tests and installer checks are outside this step.
echo 'Cross-building Obserp for linux/amd64'
export GOOS=linux
go build -trimpath -buildvcs=false -o "$out/linux-amd64/obserp-cli" ./cmd/obserp-cli
go build -trimpath -buildvcs=false -o "$out/linux-amd64/obserpd" ./cmd/obserpd
go build -mod=readonly -trimpath -buildvcs=false -o "$out/linux-amd64/obserp-image" ./cmd/obserp-image
