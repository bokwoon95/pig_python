#!/bin/sh
Where-Object "\"<#" 2>/dev/null

# One file, two interpreters: sh exits before PowerShell's section below.
# Windows: .\build.ps1; macOS/Linux: sh ./build.ps1 (or ./build.ps1).
set -eu
if [ "$#" -ne 0 ]; then printf '%s\n' 'Usage: sh ./build.ps1' >&2; exit 1; fi
root=$(CDPATH= cd -P "$(dirname "$0")" && pwd)
for command in pig go; do
    if ! command -v "$command" >/dev/null 2>&1; then
        printf '%s\n' "$command is required on PATH." >&2
        exit 1
    fi
done
cd "$root/src"
printf '%s\n' '[build] Resolving PiG SDK: pig reload --sdk-path'
sdk=$(pig reload --sdk-path)
sdk=$(printf '%s' "$sdk" | tr -d '\r')
if [ -z "$sdk" ]; then printf '%s\n' 'Cannot resolve PiG SDK.' >&2; exit 1; fi
mkdir -p ../.build
cp go.mod ../.build/go.mod
go mod edit -modfile=../.build/go.mod "-replace=github.com/Pi-in-Go/PiG/extensions/sdk=$sdk"
printf '%s\n' '[build] Running tests: go test -mod=mod -modfile=../.build/go.mod ./...'
go test -mod=mod -modfile=../.build/go.mod ./...
printf '%s\n' '[build] Running vet: go vet -mod=mod -modfile=../.build/go.mod ./...'
go vet -mod=mod -modfile=../.build/go.mod ./...
target=$(go env GOOS)
target=$(printf '%s' "$target" | tr -d '\r')
output=../pig_python
if [ "$target" = windows ]; then output=$output.exe; fi
staged=../.build/pig_python.next
if [ "$target" = windows ]; then staged=$staged.exe; fi
printf '%s\n' "[build] Compiling: go build -mod=mod -modfile=../.build/go.mod -trimpath -ldflags='-s -w -buildid=' -o $staged ."
go build -mod=mod -modfile=../.build/go.mod -trimpath -ldflags='-s -w -buildid=' -o "$staged" .
previous=
if [ "$target" = windows ] && [ -e "$output" ]; then
    previous="../.build/pig_python.previous-$(date +%Y%m%d-%H%M%S)-$$.exe"
    printf '%s\n' "[build] Preserving loaded executable: $previous"
    mv "$output" "$previous"
fi
printf '%s\n' "[build] Publishing: $staged -> $output"
if ! mv -f "$staged" "$output"; then
    if [ -n "$previous" ] && [ ! -e "$output" ]; then mv "$previous" "$output"; fi
    exit 1
fi
printf '%s\n' "Built: $root/${output#../}"
exit 0 #>

$ErrorActionPreference = 'Stop'
if ($args.Count -ne 0) { throw 'Usage: ./build.ps1' }
foreach ($command in @('pig', 'go')) {
    if (!(Get-Command $command -ErrorAction SilentlyContinue)) { throw "$command is required on PATH." }
}
Push-Location (Join-Path $PSScriptRoot 'src')
try {
    Write-Host '[build] Resolving PiG SDK: pig reload --sdk-path'
    $sdk = (& pig reload --sdk-path | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or !$sdk) { throw 'Cannot resolve PiG SDK' }
    New-Item -ItemType Directory -Force ../.build | Out-Null
    Copy-Item go.mod ../.build/go.mod
    & go mod edit '-modfile=../.build/go.mod' "-replace=github.com/Pi-in-Go/PiG/extensions/sdk=$sdk"
    if ($LASTEXITCODE -ne 0) { throw 'Cannot prepare build modfile' }
    Write-Host '[build] Running tests: go test -mod=mod -modfile=../.build/go.mod ./...'
    & go test '-mod=mod' '-modfile=../.build/go.mod' ./...
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
    Write-Host '[build] Running vet: go vet -mod=mod -modfile=../.build/go.mod ./...'
    & go vet '-mod=mod' '-modfile=../.build/go.mod' ./...
    if ($LASTEXITCODE -ne 0) { throw 'Vet failed' }
    $target = (& go env GOOS | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or !$target) { throw 'Cannot determine Go target OS' }
    $output = '../pig_python'
    if ($target -eq 'windows') { $output += '.exe' }
    $staged = '../.build/pig_python.next'
    if ($target -eq 'windows') { $staged += '.exe' }
    Write-Host "[build] Compiling: go build -mod=mod -modfile=../.build/go.mod -trimpath -ldflags='-s -w -buildid=' -o $staged ."
    & go build '-mod=mod' '-modfile=../.build/go.mod' -trimpath '-ldflags=-s -w -buildid=' -o $staged .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
    # Windows may lock a loaded image against overwrite, but permit renaming it.
    $previous = $null
    if ($target -eq 'windows' -and (Test-Path -LiteralPath $output)) {
        $previous = "../.build/pig_python.previous-$([Guid]::NewGuid()).exe"
        Write-Host "[build] Preserving loaded executable: $previous"
        Move-Item -LiteralPath $output -Destination $previous
    }
    Write-Host "[build] Publishing: $staged -> $output"
    try {
        Move-Item -LiteralPath $staged -Destination $output -Force
    } catch {
        if ($previous -and !(Test-Path -LiteralPath $output)) {
            Move-Item -LiteralPath $previous -Destination $output
        }
        throw
    }
    Write-Host "Built: $([System.IO.Path]::GetFullPath((Join-Path (Get-Location).Path $output)))"
} finally {
    Pop-Location
}
