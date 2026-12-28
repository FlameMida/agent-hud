# install.ps1 — Standalone Windows installer for agent-hud.
# Supports: -NoModifyPath / --no-modify-path, -Wire <host> / --wire <host> / --wire=<host> in any order.
param(
    [switch]$NoModifyPath,
    [string]$Wire = "",
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$RemainingArgs
)

$ErrorActionPreference = "Stop"

if ($null -ne $RemainingArgs -and $RemainingArgs.Count -gt 0) {
    for ($i = 0; $i -lt $RemainingArgs.Count; $i++) {
        $arg = $RemainingArgs[$i]
        if ($arg -eq "--no-modify-path" -or $arg -eq "-NoModifyPath") {
            $NoModifyPath = $true
        } elseif ($arg -eq "--wire" -or $arg -eq "-Wire") {
            if ($i + 1 -ge $RemainingArgs.Count -or [string]::IsNullOrWhiteSpace($RemainingArgs[$i + 1])) {
                [Console]::Error.WriteLine("agent-hud: --wire requires a host argument (e.g. claude, agy, codex, pi)")
                exit 2
            }
            $i++
            $Wire = $RemainingArgs[$i]
        } elseif ($arg.StartsWith("--wire=")) {
            $Wire = $arg.Substring(7)
            if ([string]::IsNullOrWhiteSpace($Wire)) {
                [Console]::Error.WriteLine("agent-hud: --wire requires a non-empty host argument")
                exit 2
            }
        } else {
            [Console]::Error.WriteLine("agent-hud: unknown option: $arg")
            [Console]::Error.WriteLine("Usage: install.ps1 [-NoModifyPath] [-Wire <host>]")
            exit 2
        }
    }
}

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$EnsureScript = Join-Path $ScriptDir "ensure-binary.ps1"

$BinLines = & $EnsureScript
if ($LASTEXITCODE -ne 0) {
    exit $LASTEXITCODE
}
$BinPath = ($BinLines | Select-Object -Last 1).ToString().Trim()
if ([string]::IsNullOrWhiteSpace($BinPath)) {
    throw "agent-hud: ensure-binary.ps1 did not output binary path"
}

Write-Output "agent-hud installed to: $BinPath"
& $BinPath --version
if ($LASTEXITCODE -ne 0) {
    exit $LASTEXITCODE
}

if ($NoModifyPath) {
    try {
        & $BinPath path install --no-modify-path | Out-Null
    } catch {
    }
} else {
    $pathExit = 0
    try {
        & $BinPath path install
        $pathExit = $LASTEXITCODE
    } catch {
        $pathExit = 1
    }
    if ($pathExit -ne 0) {
        [Console]::Error.WriteLine("agent-hud: warning - PATH setup did not complete cleanly; run '$BinPath path status' for details")
    }
}

if (-not [string]::IsNullOrWhiteSpace($Wire)) {
    & $BinPath wire --host $Wire
    if ($LASTEXITCODE -ne 0) {
        exit $LASTEXITCODE
    }
} else {
    Write-Output "Next steps:"
    Write-Output "  $BinPath preview --width 120"
    Write-Output "  $BinPath wire --host claude   # or: --host agy"
    Write-Output "  $BinPath path status"
    Write-Output "  $BinPath doctor"
}
