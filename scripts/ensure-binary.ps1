# ensure-binary.ps1 — Verified fail-closed Windows PowerShell bootstrap for agent-hud.
# Order: (1) already exact-version in stable data dir, (2) bundled npm optionalDependencies,
# (3) compressed release archive (.zip) download with retries & backup mirrors + mandatory
#     fail-closed SHA-256 verification, (4) offline local `go build` fallback.
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
}

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = if ($env:AGENT_HUD_REPO_ROOT) { $env:AGENT_HUD_REPO_ROOT } else { Split-Path -Parent $ScriptDir }
$Version = if ($env:AGENT_HUD_VERSION) { $env:AGENT_HUD_VERSION } else { "2.0.2" }
$DataDir = if ($env:AGENT_HUD_DATA_DIR) { $env:AGENT_HUD_DATA_DIR } elseif ($env:XDG_DATA_HOME) { Join-Path $env:XDG_DATA_HOME "agent-hud" } else { Join-Path $env:LOCALAPPDATA "agent-hud\data" }
if ([string]::IsNullOrWhiteSpace($DataDir)) {
    throw "agent-hud: refusing to install binary — data directory is empty"
}
if ((Test-Path (Join-Path $DataDir ".git")) -or (Test-Path (Join-Path $DataDir "go.mod")) -or (Test-Path (Join-Path $DataDir "Makefile"))) {
    throw "agent-hud: refusing to install binary into repository checkout directory ($DataDir)"
}
$BinDir = Join-Path $DataDir "bin"
$TargetBin = Join-Path $BinDir "agent-hud.exe"
$LockFile = Join-Path $BinDir "agent-hud.lock"
$MetaFile = Join-Path $BinDir ".agent-hud-managed.json"
$DataFlockFile = Join-Path $DataDir "lifecycle-data.flock"
$BinFlockFile = Join-Path $BinDir "lifecycle-binary.flock"

$DefaultMirrors = "https://gh-proxy.com https://ghfast.top"
$Mirrors = if ($null -ne $env:AGENT_HUD_MIRRORS) { $env:AGENT_HUD_MIRRORS } else { $DefaultMirrors }
$MirrorFirst = ($env:AGENT_HUD_MIRROR_FIRST -eq "1")

function Get-NonNegInt([string]$Raw, [int]$Fallback) {
    $parsed = 0
    if (-not [string]::IsNullOrWhiteSpace($Raw) -and [int]::TryParse($Raw.Trim(), [ref]$parsed) -and $parsed -ge 0) {
        return $parsed
    }
    return $Fallback
}

$MaxTime = Get-NonNegInt $env:AGENT_HUD_MAX_TIME 60
$DownloadRetries = Get-NonNegInt $env:AGENT_HUD_DOWNLOAD_RETRIES 2
$RetryDelay = Get-NonNegInt $env:AGENT_HUD_RETRY_DELAY 2

$Arch = if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq [System.Runtime.InteropServices.Architecture]::Arm64) { "arm64" } else { "amd64" }
$NpmArch = if ($Arch -eq "amd64") { "x64" } else { "arm64" }

# Built-in release binary SHA-256 table (populated per tagged release by `bump-version.py --embed-checksums`).
$BuiltinChecksums = @{
    "1.0.0:windows:amd64" = "00f1ca39b50778f2e5c5225cc8a035f9ab982979db4213e5090981d014f3084b"
    "1.0.0:windows:arm64" = "670adab20abd4929445e81cfa53be21739b8f09a7dfffad5ad13a53c9835403a"
    "2.0.0:windows:amd64" = "5e40fd0d1696196ee15bb5abece54c917b7203cc9fabb9ab02da6fa55b1d9ac1"
    "2.0.0:windows:arm64" = "9e7ce91ff9cc9ee53fccd729dcf53b3dc5a0572d482ec0ce2fa027fecfab8b2b"
    "2.0.1:windows:amd64" = "94cd89126b22888cef5e71560803509ab1862b3572d991ec2ca86333ba679c17"
    "2.0.1:windows:arm64" = "5a0bb51ae1bcb474d2df83f89cd4e2d7ad3de15b5ba6c4b73c845672fe6ec79a"
    "2.0.2:windows:amd64" = "f843e02c171f3e8db1aadd0bd388e059303c9882d73682a4fb12b3ebe7b59ae5"
    "2.0.2:windows:arm64" = "d66dd484a844c0e07bffde745b1835c3dfc738d2ead726f2684c8501522a265f"
}
# Built-in release archive (.zip) SHA-256 table (populated per tagged release by `bump-version.py --embed-checksums`).
$BuiltinArchiveChecksums = @{
    "1.0.0:windows:amd64" = "85a24bb932954a7cf5bdc72b983a7d0dfdc24303cf278690f6af6cc5fca381d8"
    "1.0.0:windows:arm64" = "af8ca066bffec62398f68d2731aea7148e3f0c3d3b596cf556be055fb1c57819"
    "2.0.0:windows:amd64" = "3d4bbdbecf24f669e2dca7627080b91a87ddce63793c5b5f459eb867d66a67c9"
    "2.0.0:windows:arm64" = "cebeb0bc5e1c05312a85d0e86ef216880a21b220816821e5abdd6d0c001323c0"
    "2.0.1:windows:amd64" = "fb9661277158ea1cb3a0ee29ce4cc89f49456bd79d904eff66d7cfe3131d5041"
    "2.0.1:windows:arm64" = "adfae4db30ff609dd49315ae6c8f521bfe3a8f2c1cfd613171f9713d4931c53e"
    "2.0.2:windows:amd64" = "6ae40927794cc92fdd9b5892c9fbdde4c01e92fedae73f4624c0b196b80d8736"
    "2.0.2:windows:arm64" = "b036818990d96599937719348c4b45c7a4e3ab746ca6d51ceb7bf2a801af53bb"
}

$ExpectedBinSha = if ($env:AGENT_HUD_EXPECTED_SHA256) { $env:AGENT_HUD_EXPECTED_SHA256 } else { $BuiltinChecksums["${Version}:windows:${Arch}"] }
$ExpectedArchiveSha = if ($env:AGENT_HUD_EXPECTED_ARCHIVE_SHA256) { $env:AGENT_HUD_EXPECTED_ARCHIVE_SHA256 } else { $BuiltinArchiveChecksums["${Version}:windows:${Arch}"] }

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$TmpBin = Join-Path $BinDir ".agent-hud.tmp.$PID.exe"
$TmpMeta = Join-Path $BinDir ".agent-hud.meta.$PID"
$TmpDl = Join-Path $BinDir ".agent-hud.dl.$PID"
$script:DataFlockStream = $null
$script:BinFlockStream = $null
$script:PidLockHeld = $false

function Acquire-PublishLocks {
    $script:DataFlockStream = [System.IO.File]::Open($DataFlockFile, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::Read, [System.IO.FileShare]::Read)
    $script:BinFlockStream = [System.IO.File]::Open($BinFlockFile, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::Read, [System.IO.FileShare]::Read)
    for ($attempt = 1; $attempt -le 10; $attempt++) {
        try {
            $fs = [System.IO.File]::Open($LockFile, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
            try {
                $bytes = [System.Text.Encoding]::UTF8.GetBytes("pid=$PID`n")
                $fs.Write($bytes, 0, $bytes.Length)
            } finally {
                $fs.Dispose()
            }
            $script:PidLockHeld = $true
            return
        } catch {
            if (Test-Path -LiteralPath $LockFile) {
                try {
                    $item = Get-Item -LiteralPath $LockFile -ErrorAction Stop
                    if (-not ($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint)) {
                        $rawTok = ([System.IO.File]::ReadAllText($LockFile)).Trim()
                        $pidPart = ($rawTok -replace '^pid=', '').Split('-')[0]
                        $ownerPid = 0
                        if ([int]::TryParse($pidPart, [ref]$ownerPid) -and $ownerPid -gt 0) {
                            $alive = Get-Process -Id $ownerPid -ErrorAction SilentlyContinue
                            if ($null -eq $alive) {
                                $curTok = ([System.IO.File]::ReadAllText($LockFile)).Trim()
                                if ($curTok -eq $rawTok) {
                                    Remove-Item -LiteralPath $LockFile -Force -ErrorAction SilentlyContinue
                                    continue
                                }
                            }
                        }
                    }
                } catch {
                }
            }
            if ($attempt -lt 10) {
                Start-Sleep -Milliseconds 100
            }
        }
    }
    throw "agent-hud: another binary install/uninstall holds $LockFile"
}

function Publish-Binary([string]$SourceTmp) {
    Acquire-PublishLocks
    $finalSha = (Get-FileHash -Path $SourceTmp -Algorithm SHA256).Hash.ToLowerInvariant()
    $nowUnix = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    Move-Item -Force $SourceTmp $TargetBin
    $metaJson = "{`"schemaVersion`":1,`"binaryName`":`"agent-hud.exe`",`"sha256`":`"$finalSha`",`"installedAtUnix`":$nowUnix}`n"
    [System.IO.File]::WriteAllText($TmpMeta, $metaJson, (New-Object System.Text.UTF8Encoding($false)))
    Move-Item -Force $TmpMeta $MetaFile
}

function Test-Sha256Match([string]$FilePath, [string]$Expected, [string]$Label) {
    if ([string]::IsNullOrWhiteSpace($Expected)) {
        Remove-Item -Force -ErrorAction SilentlyContinue $FilePath
        return "missing"
    }
    $Actual = (Get-FileHash -Path $FilePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($Actual -ne $Expected.Trim().ToLowerInvariant()) {
        [Console]::Error.WriteLine("agent-hud: SHA-256 checksum mismatch for $Label (expected=$($Expected.Trim().ToLowerInvariant()) actual=$Actual)")
        Remove-Item -Force -ErrorAction SilentlyContinue $FilePath
        return "mismatch"
    }
    return "ok"
}

function Split-UrlList([string]$Raw) {
    if ([string]::IsNullOrWhiteSpace($Raw)) { return @() }
    return @($Raw -split '[,\s]+' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
}

function Expand-MirrorUrl([string]$Template, [string]$PrimaryUrl, [string]$Asset) {
    if ($Template.Contains("{url}") -or $Template.Contains("{asset}")) {
        return $Template.Replace("{url}", $PrimaryUrl).Replace("{version}", $Version).Replace("{asset}", $Asset).Replace("{os}", "windows").Replace("{arch}", $Arch)
    }
    return "$($Template.TrimEnd('/'))/$PrimaryUrl"
}

function Test-ArchiveUrl([string]$Url) {
    $clean = ($Url -split '[?#]', 2)[0].ToLowerInvariant()
    return $clean.EndsWith(".zip")
}

function Invoke-DownloadWithRetries([string]$Url, [string]$OutFile) {
    $maxAttempts = $DownloadRetries + 1
    for ($attempt = 1; $attempt -le $maxAttempts; $attempt++) {
        Remove-Item -Force -ErrorAction SilentlyContinue $OutFile
        try {
            Invoke-WebRequest -Uri $Url -OutFile $OutFile -TimeoutSec $MaxTime -UseBasicParsing
            if ((Test-Path $OutFile) -and (Get-Item $OutFile).Length -gt 0) {
                return $true
            }
        } catch {
            Remove-Item -Force -ErrorAction SilentlyContinue $OutFile
        }
        if ($attempt -lt $maxAttempts) {
            [Console]::Error.WriteLine("agent-hud: download attempt $attempt/$maxAttempts failed for $Url, retrying in ${RetryDelay}s...")
            if ($RetryDelay -gt 0) { Start-Sleep -Seconds $RetryDelay }
        }
    }
    return $false
}

function Invoke-VerifyAndStage([string]$Url, [string]$DlFile) {
    if (Test-ArchiveUrl $Url) {
        if ([string]::IsNullOrWhiteSpace($ExpectedArchiveSha) -and [string]::IsNullOrWhiteSpace($ExpectedBinSha)) {
            Remove-Item -Force -ErrorAction SilentlyContinue $DlFile
            [Console]::Error.WriteLine("agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${Version}/windows-${Arch}")
            return "missing"
        }
        if (-not [string]::IsNullOrWhiteSpace($ExpectedArchiveSha)) {
            $res = Test-Sha256Match $DlFile $ExpectedArchiveSha "archive ($Url)"
            if ($res -ne "ok") { return $res }
        }
        try {
            Add-Type -AssemblyName System.IO.Compression.FileSystem
            $zip = [System.IO.Compression.ZipFile]::OpenRead($DlFile)
            try {
                $entry = $zip.Entries | Where-Object { $_.FullName -eq "agent-hud.exe" -or $_.FullName -eq "./agent-hud.exe" -or $_.FullName -eq ".\agent-hud.exe" } | Select-Object -First 1
                if (-not $entry) {
                    [Console]::Error.WriteLine("agent-hud: archive from $Url missing agent-hud.exe")
                    return "mismatch"
                }
                [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $TmpBin, $true)
            } finally {
                $zip.Dispose()
            }
        } catch {
            [Console]::Error.WriteLine("agent-hud: failed to extract agent-hud.exe from archive $Url")
            Remove-Item -Force -ErrorAction SilentlyContinue $TmpBin
            return "mismatch"
        } finally {
            Remove-Item -Force -ErrorAction SilentlyContinue $DlFile
        }
        if (-not [string]::IsNullOrWhiteSpace($ExpectedBinSha)) {
            $res = Test-Sha256Match $TmpBin $ExpectedBinSha "extracted binary ($Url)"
            if ($res -ne "ok") { return $res }
        }
        return "ok"
    }

    if ([string]::IsNullOrWhiteSpace($ExpectedBinSha)) {
        Remove-Item -Force -ErrorAction SilentlyContinue $DlFile
        [Console]::Error.WriteLine("agent-hud: refusing unverified download — no expected SHA-256 checksum available for ${Version}/windows-${Arch}")
        return "missing"
    }
    $res = Test-Sha256Match $DlFile $ExpectedBinSha "binary ($Url)"
    if ($res -ne "ok") { return $res }
    Move-Item -Force $DlFile $TmpBin
    return "ok"
}

try {
    if ($env:AGENT_HUD_FORCE -ne "1" -and (Test-Path $TargetBin)) {
        $verOut = (& $TargetBin --version 2>$null | Out-String).Trim()
        if ($verOut -eq "agent-hud $Version") {
            Write-Output $TargetBin
            exit 0
        }
    }

    if (-not $env:AGENT_HUD_DOWNLOAD_URL -and -not $env:AGENT_HUD_DOWNLOAD_URLS) {
        $NpmCand = Join-Path $RepoRoot "node_modules\@agent-hud\win32-$NpmArch\bin\agent-hud.exe"
        if (Test-Path $NpmCand) {
            Copy-Item -Force $NpmCand $TmpBin
            if (-not [string]::IsNullOrWhiteSpace($ExpectedBinSha)) {
                $npmRes = Test-Sha256Match $TmpBin $ExpectedBinSha $NpmCand
                if ($npmRes -ne "ok") { throw "agent-hud: SHA-256 verification failed for $NpmCand" }
            }
            Publish-Binary $TmpBin
            Write-Output $TargetBin
            exit 0
        }
    }

    $CandidateUrls = @()
    if (-not [string]::IsNullOrWhiteSpace($env:AGENT_HUD_DOWNLOAD_URLS)) {
        $CandidateUrls = Split-UrlList $env:AGENT_HUD_DOWNLOAD_URLS
    } elseif (-not [string]::IsNullOrWhiteSpace($env:AGENT_HUD_DOWNLOAD_URL)) {
        $CandidateUrls = @($env:AGENT_HUD_DOWNLOAD_URL.Trim())
    } else {
        $Asset = "agent-hud-v$Version-windows-$Arch.zip"
        $PrimaryUrl = "https://github.com/FlameMida/agent-hud/releases/download/v$Version/$Asset"
        $MirrorUrls = @()
        $MirrorsLc = $Mirrors.Trim().ToLowerInvariant()
        if (-not [string]::IsNullOrWhiteSpace($Mirrors) -and $MirrorsLc -ne "none" -and $MirrorsLc -ne "off") {
            foreach ($m in (Split-UrlList $Mirrors)) {
                $MirrorUrls += (Expand-MirrorUrl $m $PrimaryUrl $Asset)
            }
        }
        if ($MirrorFirst -and $MirrorUrls.Count -gt 0) {
            $CandidateUrls = $MirrorUrls + @($PrimaryUrl)
        } elseif ($MirrorUrls.Count -gt 0) {
            $CandidateUrls = @($PrimaryUrl) + $MirrorUrls
        } else {
            $CandidateUrls = @($PrimaryUrl)
        }
    }

    $HadChecksumFailure = $false
    foreach ($Url in $CandidateUrls) {
        if (Invoke-DownloadWithRetries $Url $TmpDl) {
            $verRes = Invoke-VerifyAndStage $Url $TmpDl
            if ($verRes -eq "ok") {
                Publish-Binary $TmpBin
                Write-Output $TargetBin
                exit 0
            } elseif ($verRes -eq "missing") {
                throw "agent-hud: refusing unverified download — no expected SHA-256 checksum available"
            } else {
                $HadChecksumFailure = $true
            }
        } else {
            [Console]::Error.WriteLine("agent-hud: mirror/source unreachable ($Url), trying next fallback...")
        }
    }

    if ($HadChecksumFailure) {
        throw "agent-hud: refusing unverified binary after SHA-256 verification failure across candidate sources"
    }

    if ((Get-Command go -ErrorAction SilentlyContinue) -and (Test-Path (Join-Path $RepoRoot "go.mod"))) {
        Push-Location $RepoRoot
        try {
            $env:CGO_ENABLED = "0"
            & go build -trimpath -ldflags "-s -w -X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=$Version" -o $TmpBin ./cmd/agent-hud
            if ($LASTEXITCODE -ne 0) { throw "go build failed" }
        } finally {
            Pop-Location
        }
        Publish-Binary $TmpBin
        Write-Output $TargetBin
        exit 0
    }

    throw "agent-hud: failed to download from all candidate sources and local go build fallback unavailable"
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue $TmpBin, $TmpMeta, $TmpDl
    if ($script:PidLockHeld) {
        try {
            $cur = (Get-Content -Raw -ErrorAction SilentlyContinue $LockFile)
            if ($null -ne $cur -and $cur.Trim() -eq "pid=$PID") {
                Remove-Item -Force -ErrorAction SilentlyContinue $LockFile
            }
        } catch {
        }
        $script:PidLockHeld = $false
    }
    if ($null -ne $script:BinFlockStream) {
        $script:BinFlockStream.Dispose()
        $script:BinFlockStream = $null
    }
    if ($null -ne $script:DataFlockStream) {
        $script:DataFlockStream.Dispose()
        $script:DataFlockStream = $null
    }
}
