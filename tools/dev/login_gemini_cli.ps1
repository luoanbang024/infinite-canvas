<#
.SYNOPSIS
    One-click isolated Google AI Pro login helper for HN_AI_IC Gemini CLI profiles.
.DESCRIPTION
    Launches the workspace-isolated @google/gemini-cli with GEMINI_CLI_HOME pinned to
    local-data\gemini-profiles\<Profile> and strips API Key / Vertex AI env vars so
    login strictly binds your personal Google AI Pro subscription quota without touching
    Antigravity's ~/.gemini directory or global system environment variables.

    Usage:
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\login_gemini_cli.ps1 -Profile pro-1
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\login_gemini_cli.ps1 -Profile pro-2
#>
[CmdletBinding()]
param(
    [ValidateSet("default", "pro-1", "pro-2")]
    [string]$Profile = "pro-1",
    [string]$DataDir = "",
    [string]$ProxyUrl = ""
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot "..\..")).Path
$workspaceRoot = (Resolve-Path -LiteralPath (Join-Path $repoRoot "..\..")).Path
if (-not $DataDir) {
    $DataDir = Join-Path $workspaceRoot "local-data"
}
$profileHome = Join-Path (Join-Path $DataDir "gemini-profiles") $Profile
$bunDir = Join-Path $workspaceRoot "temp\toolchain\bun-windows-x64"
$geminiExe = Join-Path $workspaceRoot "temp\toolchain\gemini-cli\node_modules\.bin\gemini.exe"

if (-not (Test-Path -LiteralPath $geminiExe)) {
    throw "Isolated Gemini CLI not found at: $geminiExe"
}

New-Item -ItemType Directory -Force -Path $profileHome | Out-Null

# Strip API Key / Vertex AI vars in this process only so Gemini CLI uses Login with Google (Pro quota).
foreach ($v in @(
    "HN_GEMINI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_VERTEXAI",
    "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_PROJECT_ID", "GOOGLE_CLOUD_QUOTA_PROJECT",
    "GOOGLE_CLOUD_ACCESS_TOKEN", "GOOGLE_CLOUD_LOCATION", "GCLOUD_PROJECT",
    "GOOGLE_APPLICATION_CREDENTIALS", "GEMINI_CLI_USE_COMPUTE_ADC",
    "GEMINI_FORCE_ENCRYPTED_FILE_STORAGE", "GOOGLE_GEMINI_BASE_URL", "GOOGLE_VERTEX_BASE_URL"
)) {
    Remove-Item "Env:$v" -ErrorAction SilentlyContinue
}
$env:GEMINI_CLI_HOME = $profileHome
if (Test-Path -LiteralPath $bunDir) {
    $env:PATH = "$bunDir;$env:PATH"
}
if ($ProxyUrl) {
    $env:HTTP_PROXY = $ProxyUrl
    $env:HTTPS_PROXY = $ProxyUrl
} elseif (-not $env:HTTPS_PROXY -and -not $env:HTTP_PROXY) {
    $localProxy = Get-NetTCPConnection -LocalAddress 127.0.0.1 -LocalPort 7890 -State Listen -ErrorAction SilentlyContinue
    if ($localProxy) {
        $env:HTTP_PROXY = "http://127.0.0.1:7890"
        $env:HTTPS_PROXY = "http://127.0.0.1:7890"
    }
}

Write-Host "=== HN_AI_IC Gemini CLI Login ($Profile) ==="
Write-Host "ProfileHome : $profileHome"
Write-Host "Instructions: Select 'Login with Google' in Gemini CLI, complete browser auth with your Google AI Pro account, then type /quit to exit."
Write-Host ""
& $geminiExe
