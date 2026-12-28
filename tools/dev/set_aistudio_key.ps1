<#
.SYNOPSIS
    Save, check, or clear the Google AI Studio API Key in a local Windows DPAPI encrypted file.
.DESCRIPTION
    Encrypts the API key with Windows DPAPI (tied to the current Windows user on this machine)
    and stores it strictly outside the Git repository under <DataDir>\secrets\aistudio_key.dpapi.
    Input is read with Read-Host -AsSecureString so the key is never echoed on screen or recorded
    in PowerShell command history.

    Usage:
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1 -Status
      powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1 -Clear
#>
[CmdletBinding()]
param(
    [string]$DataDir = "",
    [switch]$Status,
    [switch]$Clear
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot "..\..")).Path
$workspaceRoot = (Resolve-Path -LiteralPath (Join-Path $repoRoot "..\..")).Path

if (-not $DataDir) {
    $DataDir = Join-Path $workspaceRoot "local-data"
}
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
Assert-SafeRuntimePath "DataDir" $DataDir $forbiddenDirs

$secretsDir = Join-Path $DataDir "secrets"
$keyFile = Join-Path $secretsDir "aistudio_key.dpapi"

function Assert-NotReparsePoint([string]$path) {
    if (Test-Path -LiteralPath $path) {
        $item = Get-Item -LiteralPath $path -Force
        if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
            throw "Refusing to access symlink/reparse point: $path"
        }
    }
}

if ($Status) {
    Assert-NotReparsePoint $DataDir
    Assert-NotReparsePoint $secretsDir
    Assert-NotReparsePoint $keyFile
    if (Test-Path -LiteralPath $keyFile -PathType Leaf) {
        $len = (Get-Item -LiteralPath $keyFile -Force).Length
        if ($len -gt 0 -and $len -le 16384) {
            Write-Host "AIStudio Keystore : configured ($keyFile, Windows DPAPI encrypted)"
            exit 0
        }
    }
    Write-Host "AIStudio Keystore : not configured"
    exit 0
}

if ($Clear) {
    Assert-NotReparsePoint $DataDir
    Assert-NotReparsePoint $secretsDir
    Assert-NotReparsePoint $keyFile
    if (Test-Path -LiteralPath $keyFile -PathType Leaf) {
        Remove-Item -LiteralPath $keyFile -Force
        Write-Host "Cleared saved AI Studio API key: $keyFile"
    } else {
        Write-Host "No saved AI Studio API key found."
    }
    exit 0
}

Write-Host "=== HN_AI_IC AI Studio API Key Setup (Windows DPAPI) ==="
Write-Host "Target : $keyFile (outside Git repo; encrypted for current Windows user only)"
Write-Host ""

$secureInput = Read-Host -AsSecureString -Prompt "Paste your Google AI Studio API Key (hidden input, press Enter)"
if ($null -eq $secureInput -or $secureInput.Length -eq 0) {
    throw "Empty API key; nothing saved."
}

$bstr = [IntPtr]::Zero
$plain = ""
$cleanSecure = $null
try {
    $bstr = [System.Runtime.InteropServices.Marshal]::SecureStringToBSTR($secureInput)
    $plain = [System.Runtime.InteropServices.Marshal]::PtrToStringBSTR($bstr)
    if ($null -eq $plain) { $plain = "" }
    $plain = $plain.Trim()
    if ($plain.Length -ge 2 -and (($plain.StartsWith('"') -and $plain.EndsWith('"')) -or ($plain.StartsWith("'") -and $plain.EndsWith("'")))) {
        $plain = $plain.Substring(1, $plain.Length - 2).Trim()
    }
    if (-not $plain) {
        throw "Empty API key after trimming whitespace; nothing saved."
    }
    foreach ($ch in $plain.ToCharArray()) {
        $code = [int][char]$ch
        if ($code -lt 32 -or $code -eq 127) {
            throw "API key contains invalid control characters; nothing saved."
        }
    }

    $cleanSecure = New-Object System.Security.SecureString
    foreach ($ch in $plain.ToCharArray()) {
        $cleanSecure.AppendChar($ch)
    }
    $cleanSecure.MakeReadOnly()
    $encryptedHex = ConvertFrom-SecureString -SecureString $cleanSecure
} finally {
    $plain = ""
    if ($bstr -ne [IntPtr]::Zero) {
        [System.Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr)
    }
    if ($null -ne $cleanSecure) {
        $cleanSecure.Dispose()
    }
    $secureInput.Dispose()
}

Assert-NotReparsePoint $DataDir
New-Item -ItemType Directory -Force -Path $secretsDir | Out-Null
Assert-NotReparsePoint $secretsDir
Assert-NotReparsePoint $keyFile
if (Test-Path -LiteralPath $keyFile -PathType Container) {
    throw "Refusing to overwrite directory at keystore path: $keyFile"
}

$tmpFile = Join-Path $secretsDir (".tmp-aistudio-key-" + [System.Guid]::NewGuid().ToString("N") + ".dpapi")
try {
    [System.IO.File]::WriteAllText($tmpFile, $encryptedHex + "`n", [System.Text.Encoding]::ASCII)
    Move-Item -LiteralPath $tmpFile -Destination $keyFile -Force
} finally {
    if (Test-Path -LiteralPath $tmpFile) {
        Remove-Item -LiteralPath $tmpFile -Force -ErrorAction SilentlyContinue
    }
}

Write-Host ""
Write-Host "SAVED_OK: AI Studio API Key encrypted with Windows DPAPI and stored outside Git."
Write-Host "Next time, simply run: powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1"
Write-Host "To remove it anytime : powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1 -Clear"
