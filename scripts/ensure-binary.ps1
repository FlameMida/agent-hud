# ensure-binary.ps1 — Verified Windows PowerShell bootstrap for agent-hud.
$ErrorActionPreference = "Stop"

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = if ($env:AGENT_HUD_REPO_ROOT) { $env:AGENT_HUD_REPO_ROOT } else { Split-Path -Parent $ScriptDir }
$Version = if ($env:AGENT_HUD_VERSION) { $env:AGENT_HUD_VERSION } else { "0.1.0" }
$DataDir = if ($env:AGENT_HUD_DATA_DIR) { $env:AGENT_HUD_DATA_DIR } else { Join-Path $env:LOCALAPPDATA "agent-hud\data" }
$BinDir = Join-Path $DataDir "bin"
$TargetBin = Join-Path $BinDir "agent-hud.exe"
$ExpectedSha = $env:AGENT_HUD_EXPECTED_SHA256

$Arch = if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq [System.Runtime.InteropServices.Architecture]::Arm64) { "arm64" } else { "amd64" }
$NpmArch = if ($Arch -eq "amd64") { "x64" } else { "arm64" }

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$TmpBin = Join-Path $BinDir ".agent-hud.tmp.$PID.exe"

function Verify-Sha256($FilePath, $Expected) {
    if ([string]::IsNullOrWhiteSpace($Expected)) { return }
    $Actual = (Get-FileHash -Path $FilePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($Actual -ne $Expected.ToLowerInvariant()) {
        Remove-Item -Force -ErrorAction SilentlyContinue $FilePath
        throw "agent-hud: SHA-256 checksum mismatch (expected=$Expected actual=$Actual)"
    }
}

try {
    if ($env:AGENT_HUD_FORCE -ne "1" -and (Test-Path $TargetBin)) {
        $verOut = & $TargetBin --version 2>$null
        if ($verOut -match [regex]::Escape($Version)) {
            Write-Output $TargetBin
            exit 0
        }
    }

    if (-not $env:AGENT_HUD_DOWNLOAD_URL) {
        $NpmCand = Join-Path $RepoRoot "node_modules\@agent-hud\win32-$NpmArch\bin\agent-hud.exe"
        if (Test-Path $NpmCand) {
            Copy-Item -Force $NpmCand $TmpBin
            Verify-Sha256 $TmpBin $ExpectedSha
            Move-Item -Force $TmpBin $TargetBin
            Write-Output $TargetBin
            exit 0
        }
    }

    $Url = if ($env:AGENT_HUD_DOWNLOAD_URL) { $env:AGENT_HUD_DOWNLOAD_URL } else { "https://github.com/maverick/agent-hud/releases/download/v$Version/agent-hud-windows-$Arch.exe" }
    $Downloaded = $false
    try {
        Invoke-WebRequest -Uri $Url -OutFile $TmpBin -TimeoutSec 30 -UseBasicParsing
        if (Test-Path $TmpBin) { $Downloaded = $true }
    } catch {
        Remove-Item -Force -ErrorAction SilentlyContinue $TmpBin
    }

    if ($Downloaded) {
        Verify-Sha256 $TmpBin $ExpectedSha
        Move-Item -Force $TmpBin $TargetBin
        Write-Output $TargetBin
        exit 0
    }

    if ((Get-Command go -ErrorAction SilentlyContinue) -and (Test-Path (Join-Path $RepoRoot "go.mod"))) {
        Push-Location $RepoRoot
        try {
            $env:CGO_ENABLED = "0"
            & go build -trimpath -ldflags "-s -w -X github.com/maverick/agent-hud/internal/adapter/inbound/cli.Version=$Version" -o $TmpBin ./cmd/agent-hud
            if ($LASTEXITCODE -ne 0) { throw "go build failed" }
        } finally {
            Pop-Location
        }
        Move-Item -Force $TmpBin $TargetBin
        Write-Output $TargetBin
        exit 0
    }

    throw "agent-hud: failed to download from $Url and local go build fallback unavailable"
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue $TmpBin
}
