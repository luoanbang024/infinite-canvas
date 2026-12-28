<#
.SYNOPSIS
    One-click local launcher for HN_AI_IC / Infinite Canvas (Go backend + Next.js web UI).
.DESCRIPTION
    Auto-discovers local Go and Bun toolchains without mutating global host environment
    variables or Windows ExecutionPolicy. Keeps runtime data, SQLite DB, and HN project
    workspaces cleanly outside the Git repository and protected audit/backup/continuity dirs.

    Usage:
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1 -BackendPort 8080 -FrontendPort 3000
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1 -DryRun
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1 -HealthCheckOnly -BackendPort 18081 -FrontendPort 13001
#>
[CmdletBinding()]
param(
    [ValidateRange(1024, 65535)]
    [int]$BackendPort = 8080,
    [ValidateRange(1024, 65535)]
    [int]$FrontendPort = 3000,
    [string]$ProjectsRoot = "",
    [string]$DataDir = "",
    [string]$GoPath = "",
    [string]$BunPath = "",
    [string]$FFmpegPath = "",
    [string]$GeminiCLIPath = "",
    [string]$GoModCache = "",
    [string]$GoBuildCache = "",
    [string]$GoogleProjectId = "",
    [ValidateSet("inline", "uri")]
    [string]$GoogleDeliveryMode = "inline",
    [string]$GoogleOutputBucket = "",
    [string]$GeminiApiKey = "",
    [switch]$BuildFrontend,
    [switch]$DryRun,
    [switch]$HealthCheckOnly
)

$ErrorActionPreference = "Stop"

if ($BackendPort -eq $FrontendPort) {
    throw "BackendPort and FrontendPort must differ (both set to $BackendPort)."
}

$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot "..\..")).Path
$workspaceRoot = (Resolve-Path -LiteralPath (Join-Path $repoRoot "..\..")).Path
$webDir = Join-Path $repoRoot "web"

if (-not $ProjectsRoot) {
    $ProjectsRoot = Join-Path $workspaceRoot "local-projects"
}
if (-not $DataDir) {
    $DataDir = Join-Path $workspaceRoot "local-data"
}

$ProjectsRoot = [System.IO.Path]::GetFullPath($ProjectsRoot)
$DataDir = [System.IO.Path]::GetFullPath($DataDir)

function Assert-SafeRuntimePath([string]$label, [string]$candidatePath, [string[]]$forbiddenPrefixes) {
    $norm = $candidatePath.TrimEnd('\', '/') + "\"
    foreach ($prefix in $forbiddenPrefixes) {
        $normPrefix = ([System.IO.Path]::GetFullPath($prefix)).TrimEnd('\', '/') + "\"
        if ($norm.StartsWith($normPrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            throw "$label ($candidatePath) must not be placed inside protected or repository directory: $prefix"
        }
    }
}

$forbiddenDirs = @(
    $repoRoot,
    (Join-Path $workspaceRoot "audit"),
    (Join-Path $workspaceRoot "backup"),
    (Join-Path $workspaceRoot "continuity")
)
Assert-SafeRuntimePath "ProjectsRoot" $ProjectsRoot $forbiddenDirs
Assert-SafeRuntimePath "DataDir" $DataDir $forbiddenDirs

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

function Resolve-OptionalTool([string]$explicit, [string]$cmdName, [string[]]$fallbacks) {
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
    return ""
}

$FFmpegExe = Resolve-OptionalTool $FFmpegPath "ffmpeg" @(
    (Join-Path $workspaceRoot "temp\toolchain\ffmpeg\bin\ffmpeg.exe"),
    "C:\ffmpeg6.0\bin\ffmpeg.exe",
    "C:\ffmpeg\bin\ffmpeg.exe"
)
$GeminiCLIExe = Resolve-OptionalTool $GeminiCLIPath "gemini" @(
    (Join-Path $workspaceRoot "temp\toolchain\gemini-cli\node_modules\.bin\gemini.exe"),
    (Join-Path $workspaceRoot "temp\toolchain\gemini-cli\node_modules\.bin\gemini.cmd")
)

if (-not $GoModCache) {
    $fallbackMod = Join-Path $workspaceRoot "temp\go-mod-cache"
    if (Test-Path -LiteralPath $fallbackMod) {
        $GoModCache = (Resolve-Path -LiteralPath $fallbackMod).Path
    }
}
if (-not $GoBuildCache) {
    $fallbackBuild = Join-Path $workspaceRoot "temp\go-build-cache"
    if (Test-Path -LiteralPath $fallbackBuild) {
        $GoBuildCache = (Resolve-Path -LiteralPath $fallbackBuild).Path
    }
}

$backendUrl = "http://127.0.0.1:$BackendPort"
$frontendUrl = "http://127.0.0.1:$FrontendPort"
$serverBinDir = Join-Path $workspaceRoot "temp\bin"
$serverBin = Join-Path $serverBinDir "infinite-canvas-server.exe"
$dbPath = Join-Path $DataDir "infinite-canvas.db"
$aiLogDir = Join-Path $DataDir "ai-logs"
$aiStudioKeyFile = Join-Path (Join-Path $DataDir "secrets") "aistudio_key.dpapi"

function Test-SafeKeystoreFile([string]$path) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        return $false
    }
    $parent = Split-Path -Parent $path
    foreach ($p in @($DataDir, $parent, $path)) {
        if (Test-Path -LiteralPath $p) {
            $item = Get-Item -LiteralPath $p -Force
            if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
                return $false
            }
        }
    }
    $fi = Get-Item -LiteralPath $path -Force
    return ($fi.Length -gt 0 -and $fi.Length -le 16384)
}

function Read-EncryptedAIStudioKey([string]$path) {
    if (-not (Test-SafeKeystoreFile $path)) {
        return ""
    }
    $sec = $null
    $bstr = [IntPtr]::Zero
    try {
        $cipher = ([System.IO.File]::ReadAllText($path, [System.Text.Encoding]::ASCII)).Trim()
        if (-not $cipher) { return "" }
        $sec = ConvertTo-SecureString -String $cipher
        $bstr = [System.Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec)
        $plain = [System.Runtime.InteropServices.Marshal]::PtrToStringBSTR($bstr)
        if ($null -eq $plain) { return "" }
        return $plain.Trim()
    } catch {
        Write-Warning "Failed to decrypt local AI Studio keystore ($path); ignoring saved key."
        return ""
    } finally {
        if ($bstr -ne [IntPtr]::Zero) {
            [System.Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr)
        }
        if ($null -ne $sec) {
            $sec.Dispose()
        }
    }
}

$hasEncryptedAIStudioKey = Test-SafeKeystoreFile $aiStudioKeyFile

Write-Host "=== HN_AI_IC Local Launcher ==="
Write-Host "RepoRoot     : $repoRoot"
Write-Host "ProjectsRoot : $ProjectsRoot"
Write-Host "DataDir      : $DataDir"
Write-Host "Backend      : $backendUrl"
Write-Host "Frontend     : $frontendUrl/canvas"
Write-Host "Go           : $GoExe"
Write-Host "Bun          : $BunExe"
if ($FFmpegExe) {
    Write-Host "FFmpeg       : $FFmpegExe"
} else {
    Write-Host "FFmpeg       : not found (FCPXML/SRT still works; pass -FFmpegPath to enable rough/fine-cut MP4)"
}
if ($GeminiCLIExe) {
    Write-Host "GeminiCLI    : $GeminiCLIExe"
} else {
    Write-Host "GeminiCLI    : not found (web JSON import still works; install @google/gemini-cli to enable auto-breakdown)"
}
if ($GeminiApiKey -or $env:HN_GEMINI_API_KEY -or $env:GEMINI_API_KEY) {
    Write-Host "AIStudio     : configured (backend env only; never exposed to browser)"
} elseif ($hasEncryptedAIStudioKey) {
    Write-Host "AIStudio     : configured (local DPAPI keystore; backend env only; never exposed to browser)"
} else {
    Write-Host "AIStudio     : not configured (run tools\dev\set_aistudio_key.ps1 once or set HN_GEMINI_API_KEY)"
}
if ($GoogleProjectId) {
    Write-Host "GoogleMode   : configured (project=$GoogleProjectId, delivery=$GoogleDeliveryMode)"
} else {
    Write-Host "GoogleMode   : local-only (pass -GoogleProjectId to enable backend ADC cloud generation)"
}

if ($DryRun) {
    Write-Host "DRY_RUN_OK"
    exit 0
}

$prevEnv = @{}
$managedVars = @(
    "PATH", "GOTOOLCHAIN", "GOPROXY", "GOTELEMETRY", "GOMODCACHE", "GOCACHE",
    "NEXT_TELEMETRY_DISABLED", "PORT", "HN_PROJECTS_ROOT", "DATABASE_DSN", "AI_LOG_DIR",
    "GIN_MODE", "API_BASE_URL", "HN_GOOGLE_PROJECT_ID", "HN_GOOGLE_DELIVERY_MODE", "HN_GOOGLE_OUTPUT_BUCKET",
    "HN_GEMINI_CLI_PATH", "HN_GEMINI_PROFILES_ROOT", "HN_GEMINI_API_KEY", "GEMINI_API_KEY",
    "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"
)
foreach ($k in $managedVars) {
    $prevEnv[$k] = [System.Environment]::GetEnvironmentVariable($k, "Process")
}

$shimDir = $null
$backendProc = $null
$frontendProc = $null

function Stop-ChildTree([System.Diagnostics.Process]$proc) {
    if ($null -eq $proc) { return }
    try {
        if (-not $proc.HasExited) {
            & taskkill.exe /PID $proc.Id /T /F 2>$null | Out-Null
        }
    } catch {}
    try { $proc.Dispose() } catch {}
}

function Wait-HttpReady([string]$url, [System.Diagnostics.Process]$proc, [int]$timeoutSec) {
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    while ((Get-Date) -lt $deadline) {
        if ($proc.HasExited) {
            throw "Process exited prematurely (exit code $($proc.ExitCode)) while waiting for $url"
        }
        try {
            $req = [System.Net.HttpWebRequest]::Create($url)
            $req.Method = "GET"
            $req.Timeout = 2000
            $req.ReadWriteTimeout = 2000
            $req.Proxy = $null
            $req.AllowAutoRedirect = $false
            $resp = $req.GetResponse()
            try {
                $code = [int]$resp.StatusCode
                if ($code -ge 200 -and $code -lt 400) {
                    return
                }
            } finally {
                $resp.Close()
            }
        } catch {}
        Start-Sleep -Milliseconds 300
    }
    throw "Timed out after ${timeoutSec}s waiting for $url"
}

try {
    New-Item -ItemType Directory -Force -Path $ProjectsRoot, $DataDir, $aiLogDir, $serverBinDir | Out-Null

    $shimDir = Join-Path ([System.IO.Path]::GetTempPath()) ("hn-launch-shim-" + [System.Guid]::NewGuid().ToString("N"))
    New-Item -ItemType Directory -Force -Path $shimDir | Out-Null
    Copy-Item -LiteralPath $BunExe -Destination (Join-Path $shimDir "node.exe") -Force

    $goDir = Split-Path -Parent $GoExe
    $bunDir = Split-Path -Parent $BunExe
    $pathPrefix = "$shimDir;$goDir;$bunDir"
    if ($FFmpegExe) {
        $ffmpegDir = Split-Path -Parent $FFmpegExe
        $pathPrefix = "$pathPrefix;$ffmpegDir"
    }
    $env:PATH = "$pathPrefix;$env:PATH"
    $env:GOTOOLCHAIN = "local"
    $env:GOTELEMETRY = "off"
    $env:NEXT_TELEMETRY_DISABLED = "1"
    if ($GoModCache) {
        $env:GOMODCACHE = $GoModCache
        $env:GOPROXY = "off"
    }
    if ($GoBuildCache) {
        $env:GOCACHE = $GoBuildCache
    }

    Write-Host ""
    Write-Host ">>> Building local Go backend binary..."
    Push-Location -LiteralPath $repoRoot
    try {
        $prevEap = $ErrorActionPreference
        $ErrorActionPreference = "Continue"
        $global:LASTEXITCODE = 0
        & $GoExe build -o $serverBin .
        $buildExit = $LASTEXITCODE
        $ErrorActionPreference = $prevEap
        if ($buildExit -ne 0) {
            throw "Go backend build failed with exit code $buildExit"
        }
    } finally {
        Pop-Location
    }

    $nextBuildId = Join-Path $webDir ".next\BUILD_ID"
    if ($BuildFrontend -or -not (Test-Path -LiteralPath $nextBuildId)) {
        Write-Host ">>> Building Next.js production bundle..."
        Push-Location -LiteralPath $webDir
        try {
            $prevEap = $ErrorActionPreference
            $ErrorActionPreference = "Continue"
            $global:LASTEXITCODE = 0
            & $BunExe run build
            $webBuildExit = $LASTEXITCODE
            $ErrorActionPreference = $prevEap
            if ($webBuildExit -ne 0) {
                throw "Next.js build failed with exit code $webBuildExit"
            }
        } finally {
            Pop-Location
        }
    }

    $env:PORT = "$BackendPort"
    $env:HN_PROJECTS_ROOT = $ProjectsRoot
    $env:DATABASE_DSN = $dbPath
    $env:AI_LOG_DIR = $aiLogDir
    $env:GIN_MODE = "release"
    $env:HN_GEMINI_PROFILES_ROOT = Join-Path $DataDir "gemini-profiles"
    if ($GeminiCLIExe) {
        $env:HN_GEMINI_CLI_PATH = $GeminiCLIExe
    }
    if ($GeminiApiKey) {
        $env:HN_GEMINI_API_KEY = $GeminiApiKey
    } elseif (-not $env:HN_GEMINI_API_KEY -and -not $env:GEMINI_API_KEY -and $hasEncryptedAIStudioKey) {
        $loadedAIStudioKey = Read-EncryptedAIStudioKey $aiStudioKeyFile
        if ($loadedAIStudioKey) {
            $env:HN_GEMINI_API_KEY = $loadedAIStudioKey
            $loadedAIStudioKey = ""
        }
    }
    if (-not $env:HTTPS_PROXY -and -not $env:HTTP_PROXY) {
        $localProxy = Get-NetTCPConnection -LocalPort 7890 -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($localProxy) {
            $env:HTTP_PROXY = "http://127.0.0.1:7890"
            $env:HTTPS_PROXY = "http://127.0.0.1:7890"
            if (-not $env:NO_PROXY) {
                $env:NO_PROXY = "127.0.0.1,localhost"
            }
            Write-Host "BackendProxy : http://127.0.0.1:7890 (auto-detected for Go backend only)"
        }
    }
    if ($GoogleProjectId) {
        $env:HN_GOOGLE_PROJECT_ID = $GoogleProjectId
        $env:HN_GOOGLE_DELIVERY_MODE = $GoogleDeliveryMode
        if ($GoogleOutputBucket) {
            $env:HN_GOOGLE_OUTPUT_BUCKET = $GoogleOutputBucket
        }
    }

    Write-Host ">>> Starting Go backend on $backendUrl ..."
    $backendProc = Start-Process -FilePath $serverBin -WorkingDirectory $DataDir -PassThru -NoNewWindow
    Wait-HttpReady "$backendUrl/api/health" $backendProc 25
    Write-Host "    Backend ready: $backendUrl/api/health"

    # Strip backend-only API keys and outbound proxy vars before launching Next.js
    # so the frontend process never sees secrets or routes loopback API calls via proxy.
    foreach ($backendOnlyVar in @("HN_GEMINI_API_KEY", "GEMINI_API_KEY", "HTTP_PROXY", "HTTPS_PROXY")) {
        [System.Environment]::SetEnvironmentVariable($backendOnlyVar, $null, "Process")
    }
    $env:NO_PROXY = "127.0.0.1,localhost"
    $env:API_BASE_URL = $backendUrl
    Write-Host ">>> Starting Next.js frontend on $frontendUrl ..."
    $frontendProc = Start-Process -FilePath $BunExe -ArgumentList @("run", "next", "start", "-H", "127.0.0.1", "-p", "$FrontendPort") -WorkingDirectory $webDir -PassThru -NoNewWindow
    Wait-HttpReady "$frontendUrl/canvas" $frontendProc 30
    Write-Host "    Frontend ready: $frontendUrl/canvas"

    if ($HealthCheckOnly) {
        Write-Host ""
        Write-Host "HEALTH_CHECK_OK backend=$backendUrl frontend=$frontendUrl/canvas"
        exit 0
    }

    Write-Host ""
    Write-Host "============================================================"
    Write-Host " Infinite Canvas Ready: $frontendUrl/canvas"
    Write-Host " Press Ctrl+C in this window to stop both local servers."
    Write-Host "============================================================"
    while (-not $backendProc.HasExited -and -not $frontendProc.HasExited) {
        Start-Sleep -Milliseconds 500
    }
    throw "A local server process exited unexpectedly (backendExited=$($backendProc.HasExited), frontendExited=$($frontendProc.HasExited))."
} finally {
    Stop-ChildTree $frontendProc
    Stop-ChildTree $backendProc
    if ($shimDir -and (Test-Path -LiteralPath $shimDir)) {
        Remove-Item -LiteralPath $shimDir -Recurse -Force -ErrorAction SilentlyContinue
    }
    foreach ($k in $managedVars) {
        [System.Environment]::SetEnvironmentVariable($k, $prevEnv[$k], "Process")
    }
}
