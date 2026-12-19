<#
.SYNOPSIS
    Pragmatic, reproducible local verification script for HN_AI_IC / Infinite Canvas.
.DESCRIPTION
    Auto-discovers Go and Bun from PATH or workspace-local toolchain directories (without
    mutating global host environment variables) and runs:
      1. go mod verify
      2. Go root tests (with HN_R22_BUN & HN_R26_BUN activated for Go->Bun contract tests)
      3. Go comfy-bridge tests
      4. Frontend unit/wiring tests (bun test src)
      5. Frontend TypeScript check (next typegen + tsc --noEmit)
      6. Frontend production build (bun run build, optional via -SkipBuild)
#>
[CmdletBinding()]
param(
    [string]$GoPath = "",
    [string]$BunPath = "",
    [string]$GoModCache = "",
    [string]$GoBuildCache = "",
    [switch]$AllowDownload,
    [switch]$SkipBuild
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$workspaceRoot = (Resolve-Path (Join-Path $repoRoot "..\..")).Path
$webDir = Join-Path $repoRoot "web"
$bridgeDir = Join-Path $repoRoot "canvas-agent\native\comfy-bridge"

function Resolve-Tool([string]$explicit, [string]$cmdName, [string[]]$fallbacks) {
    if ($explicit) {
        if (-not (Test-Path -LiteralPath $explicit)) {
            throw "Specified $cmdName path not found: $explicit"
        }
        return (Resolve-Path -LiteralPath $explicit).Path
    }
    $found = Get-Command $cmdName -ErrorAction SilentlyContinue
    if ($found -and $found.Source) {
        return $found.Source
    }
    foreach ($candidate in $fallbacks) {
        if (Test-Path -LiteralPath $candidate) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    throw "Could not locate $cmdName on PATH or fallback toolchain locations. Pass -GoPath / -BunPath explicitly."
}

$GoExe = Resolve-Tool $GoPath "go" @(
    (Join-Path $workspaceRoot "temp\toolchain\go\bin\go.exe"),
    "C:\Program Files\Go\bin\go.exe"
)
$BunExe = Resolve-Tool $BunPath "bun" @(
    (Join-Path $workspaceRoot "temp\toolchain\bun-windows-x64\bun.exe"),
    (Join-Path $env:USERPROFILE ".bun\bin\bun.exe")
)

$goDir = Split-Path -Parent $GoExe
$bunDir = Split-Path -Parent $BunExe

if (-not $GoModCache) {
    $fallbackModCache = Join-Path $workspaceRoot "temp\go-mod-cache"
    if (Test-Path -LiteralPath $fallbackModCache) {
        $GoModCache = (Resolve-Path -LiteralPath $fallbackModCache).Path
    }
}
if (-not $GoBuildCache) {
    $fallbackBuildCache = Join-Path $workspaceRoot "temp\go-build-cache"
    if (Test-Path -LiteralPath $fallbackBuildCache) {
        $GoBuildCache = (Resolve-Path -LiteralPath $fallbackBuildCache).Path
    }
}

Write-Host "=== HN_AI_IC Local Verification ==="
Write-Host "RepoRoot   : $repoRoot"
Write-Host "Go         : $GoExe"
Write-Host "Bun        : $BunExe"
if ($GoModCache) { Write-Host "GoModCache : $GoModCache" }
if ($GoBuildCache) { Write-Host "GoBuild    : $GoBuildCache" }

$prevEnv = @{}
foreach ($k in @("PATH", "HN_R22_BUN", "HN_R26_BUN", "NEXT_TELEMETRY_DISABLED", "GOMODCACHE", "GOCACHE", "GOPROXY", "GOTOOLCHAIN", "GOTELEMETRY")) {
    $prevEnv[$k] = [System.Environment]::GetEnvironmentVariable($k, "Process")
}
$shimDir = $null

function Run-Step([string]$title, [string]$cwd, [scriptblock]$action) {
    Write-Host ""
    Write-Host ">>> [$title]"
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $prevEap = $ErrorActionPreference
    Push-Location -LiteralPath $cwd
    try {
        # In Windows PowerShell 5.1, $ErrorActionPreference = 'Stop' turns any stderr output
        # from native executables (e.g. bun test) into a terminating NativeCommandError when
        # stderr is redirected. Temporarily use 'Continue' and check $LASTEXITCODE explicitly.
        $ErrorActionPreference = "Continue"
        $global:LASTEXITCODE = 0
        & $action
        $exitCode = $LASTEXITCODE
        if ($exitCode -ne 0) {
            throw "Step '$title' failed with exit code $exitCode"
        }
    } finally {
        $ErrorActionPreference = $prevEap
        Pop-Location
    }
    $sw.Stop()
    Write-Host "<<< [$title] PASS ($([math]::Round($sw.Elapsed.TotalSeconds, 2))s)"
}

try {
    $env:PATH = "$bunDir;$goDir;$($prevEnv['PATH'])"
    $env:HN_R22_BUN = $BunExe
    $env:HN_R26_BUN = $BunExe
    $env:NEXT_TELEMETRY_DISABLED = "1"
    $env:GOTOOLCHAIN = "local"
    $env:GOTELEMETRY = "off"
    if ($GoModCache) {
        $env:GOMODCACHE = $GoModCache
        if (-not $AllowDownload) { $env:GOPROXY = "off" }
    }
    if ($GoBuildCache) {
        $env:GOCACHE = $GoBuildCache
    }

    Run-Step "1/6 Go mod verify" $repoRoot { & $GoExe mod verify }
    Run-Step "2/6 Go root tests (with Go->Bun contract tests)" $repoRoot { & $GoExe test ./... -count=1 -timeout=20m }
    Run-Step "3/6 Go comfy-bridge tests" $bridgeDir { & $GoExe test ./... -count=1 -timeout=10m }
    Run-Step "4/6 Frontend bun test" $webDir { & $BunExe --no-env-file test src }

    # Ensure a node executable is resolvable for Next.js CLI (next typegen / next build)
    # even when -SkipBuild is passed on hosts without node on PATH.
    $nodeFound = Get-Command "node" -ErrorAction SilentlyContinue
    if (-not $nodeFound) {
        $shimDir = Join-Path ([System.IO.Path]::GetTempPath()) ("hn-bun-node-shim-" + [Guid]::NewGuid().ToString("N"))
        New-Item -ItemType Directory -Force -Path $shimDir | Out-Null
        Copy-Item -LiteralPath $BunExe -Destination (Join-Path $shimDir "node.exe") -Force
        $env:PATH = "$shimDir;$env:PATH"
    }

    Run-Step "5/6 Frontend TypeScript check (next typegen + tsc)" $webDir {
        & $BunExe --no-env-file x --no-install next typegen
        if ($LASTEXITCODE -ne 0) { return }
        & $BunExe --no-env-file x --no-install tsc --noEmit --incremental false
    }

    if (-not $SkipBuild) {
        Run-Step "6/6 Frontend production build" $webDir { & $BunExe --no-env-file run build }
    } else {
        Write-Host ""
        Write-Host ">>> [6/6 Frontend production build] SKIPPED (-SkipBuild)"
    }

    Write-Host ""
    Write-Host "=== ALL VERIFICATION CHECKS PASSED ==="
} finally {
    foreach ($k in $prevEnv.Keys) {
        if ($null -eq $prevEnv[$k]) {
            Remove-Item ("Env:" + $k) -ErrorAction SilentlyContinue
        } else {
            Set-Item ("Env:" + $k) $prevEnv[$k]
        }
    }
    if ($shimDir -and (Test-Path -LiteralPath $shimDir)) {
        Remove-Item -LiteralPath $shimDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
