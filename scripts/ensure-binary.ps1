# ensure-binary.ps1 — Verified fail-closed Windows PowerShell bootstrap for agent-hud.
# Order: (1) already verified managed exact/newer version in stable data dir (when no tx/lock/invalidated-gen),
# (2) bundled npm optionalDependencies,
# (3) compressed release archive (.zip) download with retries & backup mirrors + mandatory
#     fail-closed SHA-256 verification, (4) offline local `go build` fallback.
# Publish protocol: L1a (LockFileEx SH 0x1) -> L1b (LockFileEx SH 0x1) -> agent-hud-publish.flock (EX 0x3) ->
# CreateHardLinkW compat bin\agent-hud.lock -> 5-state 14-row tx recovery -> provenance-first ->
# SemVer anti-downgrade -> Windows rename-aside transactional publish with 16-hex publishGenId.
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
}

function Test-StrictWindowsAbsPath([string]$Raw, [string]$Label) {
    if ([string]::IsNullOrEmpty($Raw) -or [string]::IsNullOrWhiteSpace($Raw)) {
        throw "agent-hud: refusing to install binary - $Label is empty or whitespace-only"
    }
    foreach ($ch in $Raw.ToCharArray()) {
        $code = [int]$ch
        if ($code -lt 32 -or $code -eq 127) {
            throw "agent-hud: refusing to install binary - $Label contains control characters"
        }
    }
    if ($Raw -match '^[A-Za-z]:[\\/]') {
        return
    }
    if ($Raw -match '^[\\/]{2}([^\\/]+)[\\/]([^\\/]+)') {
        $hostSeg = $Matches[1]
        $shareSeg = $Matches[2]
        $badSeg = '[\*\?"<>\|:]'
        if ($hostSeg -ne '.' -and $hostSeg -ne '..' -and $shareSeg -ne '.' -and $shareSeg -ne '..' -and
            (-not ($hostSeg -match $badSeg)) -and (-not ($shareSeg -match $badSeg))) {
            return
        }
    }
    throw "agent-hud: refusing to install binary - $Label must be an absolute Windows path ($Raw)"
}

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = if ($env:AGENT_HUD_REPO_ROOT) { $env:AGENT_HUD_REPO_ROOT } else { Split-Path -Parent $ScriptDir }
$Version = if ($env:AGENT_HUD_VERSION) { $env:AGENT_HUD_VERSION } else { "2.3.0" }

if (-not [string]::IsNullOrEmpty($env:AGENT_HUD_DATA_DIR)) {
    Test-StrictWindowsAbsPath $env:AGENT_HUD_DATA_DIR "AGENT_HUD_DATA_DIR"
    $DataDir = $env:AGENT_HUD_DATA_DIR
} elseif (-not [string]::IsNullOrEmpty($env:XDG_DATA_HOME)) {
    Test-StrictWindowsAbsPath $env:XDG_DATA_HOME "XDG_DATA_HOME"
    $DataDir = Join-Path $env:XDG_DATA_HOME "agent-hud"
} else {
    if ([string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) {
        throw "agent-hud: refusing to install binary - LOCALAPPDATA is empty"
    }
    $DataDir = Join-Path $env:LOCALAPPDATA "agent-hud\data"
}

if ((Test-Path -LiteralPath (Join-Path $DataDir ".git")) -or (Test-Path -LiteralPath (Join-Path $DataDir "go.mod")) -or (Test-Path -LiteralPath (Join-Path $DataDir "Makefile"))) {
    throw "agent-hud: refusing to install binary into repository checkout directory ($DataDir)"
}

$BinDir = Join-Path $DataDir "bin"
$TargetName = "agent-hud.exe"
$TargetBin = Join-Path $BinDir $TargetName
$LockFile = Join-Path $BinDir "agent-hud.lock"
$MetaFile = Join-Path $BinDir ".agent-hud-managed.json"
$TxFile = Join-Path $BinDir ".agent-hud-publish-tx.json"
$InvFile = Join-Path $BinDir ".agent-hud-gen-invalidated.json"
$DataFlockFile = Join-Path $DataDir "lifecycle-data.flock"
$BinFlockFile = Join-Path $BinDir "lifecycle-binary.flock"
$PubFlockFile = Join-Path $BinDir "agent-hud-publish.flock"
$MaxInvBytes = 65536
$Utf8NoBom = New-Object System.Text.UTF8Encoding($false)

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
    "2.1.0:windows:amd64" = "0926e5a302acfeb4d4d5676eb3363639764e70362211bc6aba5534bda4cd565d"
    "2.1.0:windows:arm64" = "16df81d6621017132e4c913f1cf35c3420c94249ebbd4783f2bef87e4937153e"
    "2.2.0:windows:amd64" = "39d6348c5f8fdf3f07ed7d079b3173d715a88b5e9e1744bc33ca677272e3490d"
    "2.2.0:windows:arm64" = "6a6f31a7162befb6273e8bb04c6a91b8035a2e3d10759ae269f04d8ebb37065b"
    "2.3.0:windows:amd64" = "06dc05eee5e5efa71db0b1ddd185471433a6bdce94f0d2813e1d714838321a73"
    "2.3.0:windows:arm64" = "9fde14afba239d84ef31d35c3c609d20b39b157a33447176055da785e488ea6e"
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
    "2.1.0:windows:amd64" = "1b4a40c45d99cfd2bef12126b9f7dc45ca226161956f97d3b2a69962725ef44b"
    "2.1.0:windows:arm64" = "7dd6c141b6fb0bac5f0d7a31d55aa4e5ccb1530680bd8e88050d39487b771317"
    "2.2.0:windows:amd64" = "8ff02b469469f1f37f9495c8acccb20d8cd654e7ca27e06ecc54a29e6a8e02fe"
    "2.2.0:windows:arm64" = "778406c9a273cab67ab89a33fabc7dcc0e12a82e73e6f473cbd528d7229416d4"
    "2.3.0:windows:amd64" = "44191461cc98b1bde0c91305619b78e1be9dd45ff534ce10dfce6c77414b8f6f"
    "2.3.0:windows:arm64" = "9f17fac61f459036bea942c6a0e18194cf3ad00507da5d7160836f6eb6a3320e"
}

$ExpectedBinSha = if ($env:AGENT_HUD_EXPECTED_SHA256) { $env:AGENT_HUD_EXPECTED_SHA256 } else { $BuiltinChecksums["${Version}:windows:${Arch}"] }
$ExpectedArchiveSha = if ($env:AGENT_HUD_EXPECTED_ARCHIVE_SHA256) { $env:AGENT_HUD_EXPECTED_ARCHIVE_SHA256 } else { $BuiltinArchiveChecksums["${Version}:windows:${Arch}"] }

if (-not ([System.Management.Automation.PSTypeName]'AgentHudWin32').Type) {
Add-Type -TypeDefinition @"
using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Threading;
using Microsoft.Win32.SafeHandles;

public static class AgentHudWin32 {
    public const uint LOCKFILE_FAIL_IMMEDIATELY        = 0x00000001;
    public const uint LOCKFILE_EXCLUSIVE_LOCK          = 0x00000002;
    public const uint PROCESS_QUERY_LIMITED_INFORMATION = 0x00001000;
    public const uint STILL_ACTIVE                     = 259;
    public const int  ERROR_ACCESS_DENIED              = 5;
    public const int  ERROR_INVALID_PARAMETER          = 87;

    [StructLayout(LayoutKind.Sequential)]
    public struct BY_HANDLE_FILE_INFORMATION {
        public uint FileAttributes;
        public System.Runtime.InteropServices.ComTypes.FILETIME CreationTime;
        public System.Runtime.InteropServices.ComTypes.FILETIME LastAccessTime;
        public System.Runtime.InteropServices.ComTypes.FILETIME LastWriteTime;
        public uint VolumeSerialNumber;
        public uint FileSizeHigh;
        public uint FileSizeLow;
        public uint NumberOfLinks;
        public uint FileIndexHigh;
        public uint FileIndexLow;
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool LockFileEx(
        SafeFileHandle hFile,
        uint dwFlags,
        uint dwReserved,
        uint nNumberOfBytesToLockLow,
        uint nNumberOfBytesToLockHigh,
        ref NativeOverlapped lpOverlapped);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool UnlockFileEx(
        SafeFileHandle hFile,
        uint dwReserved,
        uint nNumberOfBytesToUnlockLow,
        uint nNumberOfBytesToUnlockHigh,
        ref NativeOverlapped lpOverlapped);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    public static extern bool CreateHardLinkW(
        string lpFileName,
        string lpExistingFileName,
        IntPtr lpSecurityAttributes);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool GetFileInformationByHandle(
        SafeFileHandle hFile,
        out BY_HANDLE_FILE_INFORMATION lpFileInformation);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern IntPtr OpenProcess(
        uint dwDesiredAccess,
        bool bInheritHandle,
        int dwProcessId);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool GetExitCodeProcess(
        IntPtr hProcess,
        out uint lpExitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool CloseHandle(IntPtr hObject);

    public static string ProbePidLiveness(int pid) {
        if (pid <= 0) return "dead";
        IntPtr h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid);
        if (h == IntPtr.Zero) {
            int err = Marshal.GetLastWin32Error();
            if (err == ERROR_INVALID_PARAMETER) return "dead";
            if (err == ERROR_ACCESS_DENIED) return "unknown";
            return "unknown";
        }
        try {
            uint code;
            if (!GetExitCodeProcess(h, out code)) return "unknown";
            return (code == STILL_ACTIVE) ? "alive" : "dead";
        } finally {
            CloseHandle(h);
        }
    }

    public static bool TryLockByte0(FileStream fs, bool exclusive) {
        NativeOverlapped ov = new NativeOverlapped();
        uint flags = LOCKFILE_FAIL_IMMEDIATELY | (exclusive ? LOCKFILE_EXCLUSIVE_LOCK : 0u);
        return LockFileEx(fs.SafeFileHandle, flags, 0, 1, 0, ref ov);
    }

    public static void UnlockByte0(FileStream fs) {
        if (fs == null) return;
        try {
            NativeOverlapped ov = new NativeOverlapped();
            UnlockFileEx(fs.SafeFileHandle, 0, 1, 0, ref ov);
        } catch {
        }
    }

    public static string GetFileIdentity(string path) {
        using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete)) {
            BY_HANDLE_FILE_INFORMATION info;
            if (!GetFileInformationByHandle(fs.SafeFileHandle, out info)) {
                return "";
            }
            return info.VolumeSerialNumber.ToString("x8") + ":" + info.FileIndexHigh.ToString("x8") + ":" + info.FileIndexLow.ToString("x8");
        }
    }

    public static int HardLink(string dst, string src) {
        if (CreateHardLinkW(dst, src, IntPtr.Zero)) {
            return 0;
        }
        return Marshal.GetLastWin32Error();
    }
}
"@ -ErrorAction Stop
}

function New-RandomHex([int]$ByteCount) {
    $bytes = New-Object byte[] $ByteCount
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $rng.GetBytes($bytes)
    } finally {
        $rng.Dispose()
    }
    return ([System.BitConverter]::ToString($bytes) -replace '-', '').ToLowerInvariant()
}

function Test-Hex16([string]$s) {
    return (-not [string]::IsNullOrEmpty($s)) -and ($s -cmatch '^[0-9a-f]{16}$')
}

function Test-Hex64([string]$s) {
    return (-not [string]::IsNullOrEmpty($s)) -and ($s -cmatch '^[0-9a-f]{64}$')
}

function Test-RegularNonSymlink([string]$Path) {
    try {
        $it = Get-Item -LiteralPath $Path -Force -ErrorAction Stop
    } catch [System.Management.Automation.ItemNotFoundException] {
        return "absent"
    } catch {
        return "invalid"
    }
    if (($it.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0 -or $it.PSIsContainer) {
        return "invalid"
    }
    return "regular"
}

function Get-RegularFileSha256([string]$Path) {
    $kind = Test-RegularNonSymlink $Path
    if ($kind -eq "absent") { return @{ Exists = $false; Sha = ""; Invalid = $false } }
    if ($kind -eq "invalid") { return @{ Exists = $true; Sha = ""; Invalid = $true } }
    $sha = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    return @{ Exists = $true; Sha = $sha; Invalid = $false }
}

function Write-AtomicFile([string]$Path, [string]$Content) {
    $tmp = Join-Path $BinDir (".agent-hud.atmp.$PID." + (New-RandomHex 4))
    [System.IO.File]::WriteAllText($tmp, $Content, $Utf8NoBom)
    try {
        Move-Item -LiteralPath $tmp -Destination $Path -Force
    } catch {
        Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        throw
    }
}

function Parse-StrictLockToken([string]$Raw) {
    if ([string]::IsNullOrEmpty($Raw)) { return @{ Ok = $false; Pid = 0; IsModern = $false } }
    if ($Raw -cmatch '^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n\z') {
        return @{ Ok = $true; Pid = [int]$Matches[1]; IsModern = $true }
    }
    if ($Raw -cmatch '^pid=([1-9][0-9]*)\r?\n\z') {
        return @{ Ok = $true; Pid = [int]$Matches[1]; IsModern = $false }
    }
    if ($Raw -cmatch '^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n\z') {
        return @{ Ok = $true; Pid = [int]$Matches[1]; IsModern = $false }
    }
    return @{ Ok = $false; Pid = 0; IsModern = $false }
}

function Test-LockUnchanged([string]$ExpectedId, [string]$ExpectedToken) {
    if ((Test-RegularNonSymlink $LockFile) -ne "regular") { return $false }
    try {
        $curId = [AgentHudWin32]::GetFileIdentity($LockFile)
        if ([string]::IsNullOrEmpty($curId) -or $curId -ne $ExpectedId) { return $false }
        $curTok = [System.IO.File]::ReadAllText($LockFile, $Utf8NoBom)
        return ($curTok -ceq $ExpectedToken)
    } catch {
        return $false
    }
}

function Get-InvalidatedGenSet {
    $kind = Test-RegularNonSymlink $InvFile
    if ($kind -eq "absent") { return @{} }
    if ($kind -eq "invalid") { throw "agent-hud: unrecoverable publish tx - .agent-hud-gen-invalidated.json is symlink or directory" }
    $rawBytes = [System.IO.File]::ReadAllBytes($InvFile)
    if ($rawBytes.Length -gt $MaxInvBytes) { throw "agent-hud: unrecoverable publish tx - .agent-hud-gen-invalidated.json exceeds 64 KiB" }
    $doc = $Utf8NoBom.GetString($rawBytes) | ConvertFrom-Json
    if ($null -eq $doc -or $doc.schemaVersion -ne 1 -or $null -eq $doc.invalidatedPublishGenIds -or (-not ($doc.invalidatedPublishGenIds -is [System.Array]))) {
        throw "agent-hud: unrecoverable publish tx - invalid .agent-hud-gen-invalidated.json schema"
    }
    $set = @{}
    foreach ($id in $doc.invalidatedPublishGenIds) {
        if (-not (Test-Hex16 ([string]$id))) {
            throw "agent-hud: unrecoverable publish tx - invalid publishGenId in .agent-hud-gen-invalidated.json"
        }
        $set[[string]$id] = $true
    }
    return $set
}

function Save-InvalidatedGens([string[]]$AddIds) {
    $set = Get-InvalidatedGenSet
    $changed = $false
    foreach ($id in $AddIds) {
        if ((Test-Hex16 $id) -and (-not $set.ContainsKey($id))) {
            $set[$id] = $true
            $changed = $true
        }
    }
    if (-not $changed -and $AddIds.Count -eq 0) { return }
    $sorted = @($set.Keys | Sort-Object)
    $arrJson = ($sorted | ForEach-Object { "`"$_`"" }) -join ","
    $json = "{`"schemaVersion`":1,`"invalidatedPublishGenIds`":[$arrJson]}`n"
    if ($Utf8NoBom.GetByteCount($json) -gt $MaxInvBytes) {
        throw "agent-hud: unrecoverable publish tx - .agent-hud-gen-invalidated.json exceeds 64 KiB capacity limit"
    }
    Write-AtomicFile $InvFile $json
}

function Collect-PublishGenIdsReadOnly {
    $seen = @{}
    $out = New-Object System.Collections.Generic.List[string]
    foreach ($p in @($MetaFile, $TxFile)) {
        if ((Test-RegularNonSymlink $p) -ne "regular") { continue }
        # Let file read / permission errors propagate fail-closed (never silently reclaim legacy lock on I/O failure).
        $rawText = [System.IO.File]::ReadAllText($p, $Utf8NoBom)
        try {
            $doc = $rawText | ConvertFrom-Json
            foreach ($k in @("publishGenId", "oldPublishGenId", "newPublishGenId")) {
                $val = [string]$doc.$k
                if ((Test-Hex16 $val) -and (-not $seen.ContainsKey($val))) {
                    $seen[$val] = $true
                    $out.Add($val)
                }
            }
        } catch {
        }
    }
    return $out.ToArray()
}

function Get-ManagedMeta {
    $kind = Test-RegularNonSymlink $MetaFile
    if ($kind -eq "absent") { return @{ Exists = $false; Meta = $null } }
    if ($kind -eq "invalid") { throw "agent-hud: unrecoverable publish tx - .agent-hud-managed.json is symlink or directory" }
    $m = ([System.IO.File]::ReadAllText($MetaFile, $Utf8NoBom)) | ConvertFrom-Json
    $pg = if ($null -ne $m.publishGenId) { [string]$m.publishGenId } else { "" }
    if ($null -eq $m -or $m.schemaVersion -ne 1 -or [string]::IsNullOrEmpty([string]$m.binaryName) -or (-not (Test-Hex64 ([string]$m.sha256))) -or ($pg -ne "" -and (-not (Test-Hex16 $pg)))) {
        throw "agent-hud: unrecoverable publish tx - invalid .agent-hud-managed.json schema"
    }
    return @{ Exists = $true; Meta = $m; PublishGenId = $pg }
}

function Write-ManagedMeta([string]$Sha, [string]$PubGen) {
    $nowUnix = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    $genPart = if (-not [string]::IsNullOrEmpty($PubGen)) { ",`"publishGenId`":`"$PubGen`"" } else { "" }
    $json = "{`"schemaVersion`":1,`"binaryName`":`"$TargetName`",`"sha256`":`"$Sha`",`"installedAtUnix`":$nowUnix$genPart}`n"
    Write-AtomicFile $MetaFile $json
}

function Write-PublishTx($TxObj) {
    $json = ($TxObj | ConvertTo-Json -Compress) + "`n"
    Write-AtomicFile $TxFile $json
}

function Remove-VerifiedTmp([string]$TmpName, [string]$ExpectedSha) {
    $p = Join-Path $BinDir $TmpName
    $info = Get-RegularFileSha256 $p
    if ($info.Invalid) { throw "agent-hud: unrecoverable publish tx - tmp is symlink or directory" }
    if (-not $info.Exists) { return }
    if ($info.Sha -ne $ExpectedSha) { throw "agent-hud: unrecoverable publish tx - tmp SHA mismatch before delete" }
    Remove-Item -LiteralPath $p -Force
}

function Compare-SemVer([string]$A, [string]$B) {
    if (-not ($A -match '^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$')) { return $null }
    $a1 = [int]$Matches[1]; $a2 = [int]$Matches[2]; $a3 = [int]$Matches[3]; $apre = if ($Matches[4]) { [string]$Matches[4] } else { "" }
    if (-not ($B -match '^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$')) { return $null }
    $b1 = [int]$Matches[1]; $b2 = [int]$Matches[2]; $b3 = [int]$Matches[3]; $bpre = if ($Matches[4]) { [string]$Matches[4] } else { "" }
    if ($a1 -ne $b1) { return ($a1.CompareTo($b1)) }
    if ($a2 -ne $b2) { return ($a2.CompareTo($b2)) }
    if ($a3 -ne $b3) { return ($a3.CompareTo($b3)) }
    if ($apre -ne "" -and $bpre -eq "") { return -1 }
    if ($apre -eq "" -and $bpre -ne "") { return 1 }
    return [string]::CompareOrdinal($apre, $bpre)
}

$script:DataFlockStream = $null
$script:BinFlockStream = $null
$script:PubFlockStream = $null
$script:HeldCompatToken = ""
$script:HeldCompatFileId = ""
$script:PidLockHeld = $false

function Release-PublishLocks {
    if ($script:PidLockHeld) {
        if (Test-LockUnchanged $script:HeldCompatFileId $script:HeldCompatToken) {
            Remove-Item -LiteralPath $LockFile -Force -ErrorAction SilentlyContinue
        }
        $script:PidLockHeld = $false
    }
    if ($null -ne $script:PubFlockStream) {
        [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
        $script:PubFlockStream.Dispose()
        $script:PubFlockStream = $null
    }
    if ($null -ne $script:BinFlockStream) {
        [AgentHudWin32]::UnlockByte0($script:BinFlockStream)
        $script:BinFlockStream.Dispose()
        $script:BinFlockStream = $null
    }
    if ($null -ne $script:DataFlockStream) {
        [AgentHudWin32]::UnlockByte0($script:DataFlockStream)
        $script:DataFlockStream.Dispose()
        $script:DataFlockStream = $null
    }
}

function Acquire-PublishLocks {
    New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

    # L1a SH (0x1 only — NO EXCLUSIVE!)
    $script:DataFlockStream = [System.IO.File]::Open($DataFlockFile, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::ReadWrite)
    if (-not [AgentHudWin32]::TryLockByte0($script:DataFlockStream, $false)) {
        throw "agent-hud: uninstall in progress (L1a locked)"
    }
    # L1b SH (0x1 only — NO EXCLUSIVE!)
    $script:BinFlockStream = [System.IO.File]::Open($BinFlockFile, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::ReadWrite)
    if (-not [AgentHudWin32]::TryLockByte0($script:BinFlockStream, $false)) {
        throw "agent-hud: uninstall in progress (L1b locked)"
    }

    $deadline = [DateTime]::UtcNow.AddSeconds(2)
    $lastErr = "another binary install/uninstall holds $LockFile"
    while ($true) {
        $script:PubFlockStream = [System.IO.File]::Open($PubFlockFile, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::ReadWrite)
        if (-not [AgentHudWin32]::TryLockByte0($script:PubFlockStream, $true)) {
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock held by another active process"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }

        $ms = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
        $tok = "pid=$PID-modern-$ms-" + (New-RandomHex 4) + "`n"
        $ltmp = Join-Path $BinDir (".agent-hud.lock.tmp.$PID." + (New-RandomHex 4))
        $tmpFs = [System.IO.File]::Open($ltmp, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
        try {
            $tb = $Utf8NoBom.GetBytes($tok)
            $tmpFs.Write($tb, 0, $tb.Length)
            $tmpFs.Flush($true)
        } finally {
            $tmpFs.Dispose()
        }
        $tmpId = [AgentHudWin32]::GetFileIdentity($ltmp)
        $linkRc = [AgentHudWin32]::HardLink($LockFile, $ltmp)
        if ($linkRc -eq 0) {
            $okKind = (Test-RegularNonSymlink $LockFile) -eq "regular"
            $linkId = if ($okKind) { [AgentHudWin32]::GetFileIdentity($LockFile) } else { "" }
            Remove-Item -LiteralPath $ltmp -Force -ErrorAction SilentlyContinue
            if (-not $okKind -or [string]::IsNullOrEmpty($linkId) -or $linkId -ne $tmpId) {
                throw "agent-hud: publish lock unverifiable after CreateHardLinkW"
            }
            $script:HeldCompatToken = $tok
            $script:HeldCompatFileId = $linkId
            $script:PidLockHeld = $true
            return
        }
        Remove-Item -LiteralPath $ltmp -Force -ErrorAction SilentlyContinue

        if (($linkRc -eq 50 -or $linkRc -eq 1) -and (-not (Test-Path -LiteralPath $LockFile))) {
            try {
                $efs = [System.IO.File]::Open($LockFile, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
                try {
                    $tb = $Utf8NoBom.GetBytes($tok)
                    $efs.Write($tb, 0, $tb.Length)
                    $efs.Flush($true)
                } finally {
                    $efs.Dispose()
                }
                $script:HeldCompatToken = $tok
                $script:HeldCompatFileId = [AgentHudWin32]::GetFileIdentity($LockFile)
                $script:PidLockHeld = $true
                return
            } catch {
            }
        }

        $lkind = Test-RegularNonSymlink $LockFile
        if ($lkind -eq "absent") {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 10
            continue
        }
        if ($lkind -eq "invalid") {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock is unverifiable (reparse point or directory)"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }

        $existId = [AgentHudWin32]::GetFileIdentity($LockFile)
        $existTok = [System.IO.File]::ReadAllText($LockFile, $Utf8NoBom)
        $parsed = Parse-StrictLockToken $existTok
        if (-not $parsed.Ok) {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock is unverifiable (empty or malformed token)"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }
        $pidState = [AgentHudWin32]::ProbePidLiveness($parsed.Pid)
        if ($pidState -eq "alive") {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "another binary install/uninstall holds $LockFile (pid=$($parsed.Pid))"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }
        if ($pidState -ne "dead") {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock is unverifiable (pid=$($parsed.Pid) liveness unknown)"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }

        if ($parsed.IsModern) {
            if (Test-LockUnchanged $existId $existTok) {
                try {
                    Remove-Item -LiteralPath $LockFile -Force -ErrorAction Stop
                } catch [System.Management.Automation.ItemNotFoundException] {
                } catch {
                    [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
                    $script:PubFlockStream.Dispose()
                    $script:PubFlockStream = $null
                    throw "agent-hud: failed to remove stale modern publish lock $LockFile`: $_"
                }
            }
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock contended during dead-lock reclaim"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }

        # Legacy dead lock: Step (a) collect + write .agent-hud-gen-invalidated.json
        $collected = Collect-PublishGenIdsReadOnly
        if (-not (Test-LockUnchanged $existId $existTok)) {
            [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
            $script:PubFlockStream.Dispose()
            $script:PubFlockStream = $null
            $lastErr = "publish lock replaced during legacy dead-lock reclaim"
            if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
            Start-Sleep -Milliseconds 20
            continue
        }
        if ($collected.Count -gt 0) {
            Save-InvalidatedGens $collected
        } else {
            Get-InvalidatedGenSet | Out-Null
        }
        # Step (b) legacy dead lock + tx coexistence (including dangling symlink) -> fail closed!
        if ((Test-RegularNonSymlink $TxFile) -ne "absent") {
            throw "agent-hud: unrecoverable publish tx - legacy dead lock coexists with .agent-hud-publish-tx.json"
        }
        # Step (c) tight-to-delete verify
        if (Test-LockUnchanged $existId $existTok) {
            try {
                Remove-Item -LiteralPath $LockFile -Force -ErrorAction Stop
            } catch [System.Management.Automation.ItemNotFoundException] {
            } catch {
                [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
                $script:PubFlockStream.Dispose()
                $script:PubFlockStream = $null
                throw "agent-hud: failed to remove stale legacy publish lock $LockFile`: $_"
            }
        }
        [AgentHudWin32]::UnlockByte0($script:PubFlockStream)
        $script:PubFlockStream.Dispose()
        $script:PubFlockStream = $null
        $lastErr = "publish lock contended during legacy dead-lock reclaim"
        if ([DateTime]::UtcNow -ge $deadline) { throw "agent-hud: $lastErr" }
        Start-Sleep -Milliseconds 20
    }
}

function Recover-InterruptedPublishTx {
    $invSet = Get-InvalidatedGenSet
    $txKind = Test-RegularNonSymlink $TxFile
    if ($txKind -eq "absent") { return $invSet }
    if ($txKind -eq "invalid") { throw "agent-hud: unrecoverable publish tx - tx is reparse point or directory" }

    $tx = ([System.IO.File]::ReadAllText($TxFile, $Utf8NoBom)) | ConvertFrom-Json
    $st = [string]$tx.state
    $txId = [string]$tx.txId
    $tname = [string]$tx.targetName
    $oname = if ($null -ne $tx.oldName) { [string]$tx.oldName } else { "" }
    $tmpname = [string]$tx.tmpName
    $osha = if ($null -ne $tx.oldSha256) { [string]$tx.oldSha256 } else { "" }
    $nsha = [string]$tx.newSha256
    $ogen = if ($null -ne $tx.oldPublishGenId) { [string]$tx.oldPublishGenId } else { "" }
    $ngen = [string]$tx.newPublishGenId

    if ($tx.schemaVersion -ne 1 -or (-not (Test-Hex16 $txId)) -or (-not (Test-Hex16 $ngen)) -or ($ogen -ne "" -and (-not (Test-Hex16 $ogen)))) {
        throw "agent-hud: unrecoverable publish tx - invalid tx metadata"
    }
    if (@("prepared", "old_moved", "new_activated", "provenance_committed", "rollback_pending") -notcontains $st) {
        throw "agent-hud: unrecoverable publish tx - unknown state $st"
    }
    if ($tname -ne $TargetName -or (-not ($tmpname -cmatch '^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$'))) {
        throw "agent-hud: unrecoverable publish tx - invalid filenames"
    }
    if ($osha -ne "") {
        if (-not ($oname -cmatch '^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$')) {
            throw "agent-hud: unrecoverable publish tx - invalid windows oldName"
        }
    } elseif ($oname -ne "") {
        throw "agent-hud: unrecoverable publish tx - oldName must be empty on fresh install"
    }
    if ((-not (Test-Hex64 $nsha)) -or ($osha -ne "" -and (-not (Test-Hex64 $osha)))) {
        throw "agent-hud: unrecoverable publish tx - invalid sha256"
    }
    if ($tname -eq $tmpname -or ($oname -ne "" -and ($oname -eq $tname -or $oname -eq $tmpname))) {
        throw "agent-hud: unrecoverable publish tx - filenames must be distinct"
    }
    if ($st -eq "old_moved" -and ($oname -eq "" -or $osha -eq "")) {
        throw "agent-hud: unrecoverable publish tx - old_moved missing oldName/oldSha256"
    }
    if (($ogen -ne "" -and $invSet.ContainsKey($ogen)) -or $invSet.ContainsKey($ngen)) {
        throw "agent-hud: unrecoverable publish tx - references invalidated publishGenId"
    }

    $tInfo = Get-RegularFileSha256 $TargetBin
    if ($tInfo.Invalid) { throw "agent-hud: unrecoverable publish tx - target invalid" }
    $oInfo = if ($oname -ne "") { Get-RegularFileSha256 (Join-Path $BinDir $oname) } else { @{ Exists = $false; Sha = ""; Invalid = $false } }
    if ($oInfo.Invalid) { throw "agent-hud: unrecoverable publish tx - old invalid" }
    $tmpInfo = Get-RegularFileSha256 (Join-Path $BinDir $tmpname)
    if ($tmpInfo.Invalid) { throw "agent-hud: unrecoverable publish tx - tmp invalid" }
    $mInfo = Get-ManagedMeta

    function Test-MetaMatches([string]$ws, [string]$wg) {
        return $mInfo.Exists -and ([string]$mInfo.Meta.binaryName -eq $TargetName) -and (([string]$mInfo.Meta.sha256).ToLowerInvariant() -eq $ws.ToLowerInvariant()) -and ($mInfo.PublishGenId -eq $wg)
    }
    $tmpOk = (-not $tmpInfo.Exists) -or ($tmpInfo.Sha -eq $nsha)
    $oldAbsent = ($oname -eq "") -or (-not $oInfo.Exists)
    $oldValidOrAbsent = ($oname -eq "") -or (-not $oInfo.Exists) -or ($oInfo.Sha -eq $osha)

    function Persist-Rollback {
        if ($tx.state -ne "rollback_pending") {
            $tx.state = "rollback_pending"
            Write-PublishTx $tx
        }
    }
    function Invoke-RollForward {
        if ($osha -eq "") {
            if ($mInfo.Exists -and (-not (Test-MetaMatches $nsha $ngen))) { throw "agent-hud: unrecoverable publish tx - fresh roll-forward meta mismatch" }
        } else {
            if ((-not (Test-MetaMatches $osha $ogen)) -and (-not (Test-MetaMatches $nsha $ngen))) { throw "agent-hud: unrecoverable publish tx - upgrade roll-forward meta mismatch" }
        }
        Write-ManagedMeta $nsha $ngen
        $tx.state = "provenance_committed"
        Write-PublishTx $tx
        Remove-Item -LiteralPath $TxFile -Force
    }

    $recovered = $false
    switch ($st) {
        "rollback_pending" {
            if ($osha -eq "" -and (-not $tInfo.Exists) -and $tmpOk) {
                if ($mInfo.Exists) { throw "agent-hud: unrecoverable publish tx - unexpected meta" }
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($oname -ne "" -and $osha -ne "" -and (-not $tInfo.Exists) -and $oInfo.Exists -and $oInfo.Sha -eq $osha -and $tmpOk) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Move-Item -LiteralPath (Join-Path $BinDir $oname) -Destination $TargetBin -Force
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($osha -ne "" -and $tInfo.Exists -and $tInfo.Sha -eq $osha -and $oldAbsent -and $tmpOk) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            }
        }
        "prepared" {
            if ($osha -ne "" -and $tInfo.Exists -and $tInfo.Sha -eq $osha -and $oldAbsent -and $tmpInfo.Exists -and $tmpInfo.Sha -eq $nsha) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                Remove-VerifiedTmp $tmpname $nsha
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($osha -eq "" -and (-not $tInfo.Exists) -and $tmpOk) {
                if ($mInfo.Exists) { throw "agent-hud: unrecoverable publish tx - unexpected meta" }
                Persist-Rollback
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($oname -ne "" -and $osha -ne "" -and (-not $tInfo.Exists) -and $oInfo.Exists -and $oInfo.Sha -eq $osha -and $tmpOk) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                Move-Item -LiteralPath (Join-Path $BinDir $oname) -Destination $TargetBin -Force
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($oname -eq "" -and $tInfo.Exists -and $tInfo.Sha -eq $nsha -and (-not $tmpInfo.Exists)) {
                Invoke-RollForward; $recovered = $true
            } elseif ($oname -ne "" -and $osha -ne "" -and $tInfo.Exists -and $tInfo.Sha -eq $osha -and (-not $oInfo.Exists) -and (-not $tmpInfo.Exists)) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            }
        }
        "old_moved" {
            if ((-not $tInfo.Exists) -and $oInfo.Exists -and $oInfo.Sha -eq $osha -and $tmpOk) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                Move-Item -LiteralPath (Join-Path $BinDir $oname) -Destination $TargetBin -Force
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            } elseif ($tInfo.Exists -and $tInfo.Sha -eq $nsha -and $oInfo.Exists -and $oInfo.Sha -eq $osha -and (-not $tmpInfo.Exists)) {
                Invoke-RollForward; $recovered = $true
            } elseif ($tInfo.Exists -and $tInfo.Sha -eq $osha -and (-not $oInfo.Exists) -and $tmpOk) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                if ($tmpInfo.Exists) { Remove-VerifiedTmp $tmpname $nsha }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            }
        }
        "new_activated" {
            if ($tInfo.Exists -and $tInfo.Sha -eq $nsha -and (-not $tmpInfo.Exists) -and $oldValidOrAbsent) {
                Invoke-RollForward; $recovered = $true
            } elseif ($oname -ne "" -and $osha -ne "" -and (-not $tInfo.Exists) -and $oInfo.Exists -and $oInfo.Sha -eq $osha -and (-not $tmpInfo.Exists)) {
                if (-not (Test-MetaMatches $osha $ogen)) { throw "agent-hud: unrecoverable publish tx - upgrade rollback meta mismatch" }
                Persist-Rollback
                Move-Item -LiteralPath (Join-Path $BinDir $oname) -Destination $TargetBin -Force
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            }
        }
        "provenance_committed" {
            if ($tInfo.Exists -and $tInfo.Sha -eq $nsha -and (-not $tmpInfo.Exists) -and $oldValidOrAbsent) {
                if (-not (Test-MetaMatches $nsha $ngen)) { throw "agent-hud: unrecoverable publish tx - provenance_committed meta mismatch" }
                Remove-Item -LiteralPath $TxFile -Force; $recovered = $true
            }
        }
    }
    if (-not $recovered) {
        throw "agent-hud: unrecoverable publish tx - disk state does not match any valid recovery row (state=$st)"
    }
    return $invSet
}

function Publish-Binary([string]$SourceTmp) {
    Acquire-PublishLocks
    $invSet = Recover-InterruptedPublishTx

    $newSha = (Get-FileHash -LiteralPath $SourceTmp -Algorithm SHA256).Hash.ToLowerInvariant()
    $tInfo = Get-RegularFileSha256 $TargetBin
    if ($tInfo.Invalid) { throw "agent-hud: unmanaged_binary - target is symlink or directory" }
    $mInfo = Get-ManagedMeta
    $oldSha = ""
    $oldPubGen = ""
    $danglingPubGen = ""

    if ($tInfo.Exists) {
        if ((-not $mInfo.Exists) -or ([string]$mInfo.Meta.binaryName -ne $TargetName) -or (([string]$mInfo.Meta.sha256).ToLowerInvariant() -ne $tInfo.Sha)) {
            throw "agent-hud: unmanaged_binary - refusing to execute or overwrite existing target without matching .agent-hud-managed.json"
        }
        $oldSha = $tInfo.Sha
        $oldPubGen = $mInfo.PublishGenId
        if ($env:AGENT_HUD_FORCE -ne "1") {
            try {
                $verOut = (& $TargetBin --version 2>$null | Out-String).Trim()
                if ($verOut -match 'agent-hud\s+(v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)(?:\s|$)') {
                    $cmp = Compare-SemVer $Matches[1] $Version
                    if ($null -ne $cmp -and ($cmp -gt 0 -or ($cmp -eq 0 -and $oldSha -eq $newSha))) {
                        Remove-Item -LiteralPath $SourceTmp -Force -ErrorAction SilentlyContinue
                        return
                    }
                }
            } catch {
            }
        }
        if ($oldPubGen -ne "" -and $invSet.ContainsKey($oldPubGen)) {
            Write-ManagedMeta $oldSha ""
            $oldPubGen = ""
        }
    } else {
        if ($mInfo.Exists) {
            if ([string]$mInfo.Meta.binaryName -ne $TargetName) {
                throw "agent-hud: unrecoverable publish tx - dangling provenance binaryName mismatch"
            }
            $danglingPubGen = $mInfo.PublishGenId
            Remove-Item -LiteralPath $MetaFile -Force
        }
    }

    $newPubGen = ""
    for ($i = 0; $i -lt 16; $i++) {
        $cand = New-RandomHex 8
        if ((-not $invSet.ContainsKey($cand)) -and $cand -ne $oldPubGen -and $cand -ne $danglingPubGen) {
            $newPubGen = $cand
            break
        }
    }
    if ($newPubGen -eq "") { throw "agent-hud: failed to generate unique publishGenId" }
    $txId = New-RandomHex 8
    $nowSec = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    $r4 = New-RandomHex 2
    $updName = ".agent-hud.upd.$nowSec.$PID.$r4.exe"
    $updPath = Join-Path $BinDir $updName
    $oldName = if ($oldSha -ne "") { ".agent-hud.old.$nowSec.$PID.$r4.exe" } else { "" }

    Move-Item -LiteralPath $SourceTmp -Destination $updPath -Force
    $uInfo = Get-RegularFileSha256 $updPath
    if ((-not $uInfo.Exists) -or $uInfo.Sha -ne $newSha) {
        Remove-Item -LiteralPath $updPath -Force -ErrorAction SilentlyContinue
        throw "agent-hud: staged sibling binary SHA-256 verification failed"
    }

    $tx = [ordered]@{
        schemaVersion   = 1
        txId            = $txId
        pid             = $PID
        state           = "prepared"
        targetName      = $TargetName
        oldName         = $oldName
        tmpName         = $updName
        oldSha256       = $oldSha
        newSha256       = $newSha
        oldPublishGenId = $oldPubGen
        newPublishGenId = $newPubGen
        newVersion      = $Version
        createdAtUnix   = $nowSec
    }
    Write-PublishTx $tx

    if ($oldName -ne "") {
        $oldPath = Join-Path $BinDir $oldName
        try {
            Move-Item -LiteralPath $TargetBin -Destination $oldPath -Force
        } catch {
            $tx.state = "rollback_pending"
            Write-PublishTx $tx
            Remove-VerifiedTmp $updName $newSha
            Remove-Item -LiteralPath $TxFile -Force -ErrorAction SilentlyContinue
            throw
        }
        $tx.state = "old_moved"
        Write-PublishTx $tx
        try {
            Move-Item -LiteralPath $updPath -Destination $TargetBin -Force
        } catch {
            $tx.state = "rollback_pending"
            Write-PublishTx $tx
            try {
                Move-Item -LiteralPath $oldPath -Destination $TargetBin -Force
                Remove-VerifiedTmp $updName $newSha
                Remove-Item -LiteralPath $TxFile -Force -ErrorAction SilentlyContinue
            } catch {
            }
            throw
        }
    } else {
        try {
            Move-Item -LiteralPath $updPath -Destination $TargetBin -Force
        } catch {
            $tx.state = "rollback_pending"
            Write-PublishTx $tx
            Remove-VerifiedTmp $updName $newSha
            Remove-Item -LiteralPath $TxFile -Force -ErrorAction SilentlyContinue
            throw
        }
    }

    $tx.state = "new_activated"
    Write-PublishTx $tx
    Write-ManagedMeta $newSha $newPubGen
    $tx.state = "provenance_committed"
    Write-PublishTx $tx
    Remove-Item -LiteralPath $TxFile -Force
}

function Test-FastPathUpToDate {
    if ($env:AGENT_HUD_FORCE -eq "1") { return $false }
    if ((Test-Path -LiteralPath $TxFile) -or (Test-Path -LiteralPath $LockFile) -or (Test-Path -LiteralPath $InvFile)) { return $false }
    $tInfo = Get-RegularFileSha256 $TargetBin
    if ((-not $tInfo.Exists) -or $tInfo.Invalid) { return $false }
    try {
        $mInfo = Get-ManagedMeta
        if ((-not $mInfo.Exists) -or ([string]$mInfo.Meta.binaryName -ne $TargetName) -or (([string]$mInfo.Meta.sha256).ToLowerInvariant() -ne $tInfo.Sha)) {
            return $false
        }
        $verOut = (& $TargetBin --version 2>$null | Out-String).Trim()
        if ($verOut -match 'agent-hud\s+(v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)(?:\s|$)') {
            $cmp = Compare-SemVer $Matches[1] $Version
            return ($null -ne $cmp -and $cmp -ge 0)
        }
    } catch {
    }
    return $false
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
            [Console]::Error.WriteLine("agent-hud: refusing unverified download - no expected SHA-256 checksum available for ${Version}/windows-${Arch}")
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
        [Console]::Error.WriteLine("agent-hud: refusing unverified download - no expected SHA-256 checksum available for ${Version}/windows-${Arch}")
        return "missing"
    }
    $res = Test-Sha256Match $DlFile $ExpectedBinSha "binary ($Url)"
    if ($res -ne "ok") { return $res }
    Move-Item -Force $DlFile $TmpBin
    return "ok"
}

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$TmpBin = Join-Path $BinDir ".agent-hud.tmp.$PID.exe"
$TmpDl = Join-Path $BinDir ".agent-hud.dl.$PID"

try {
    if (Test-FastPathUpToDate) {
        Write-Output $TargetBin
        exit 0
    }

    if (-not $env:AGENT_HUD_DOWNLOAD_URL -and -not $env:AGENT_HUD_DOWNLOAD_URLS) {
        $NpmCand = Join-Path $RepoRoot "node_modules\@agent-hud\win32-$NpmArch\bin\agent-hud.exe"
        if (Test-Path -LiteralPath $NpmCand) {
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
                throw "agent-hud: refusing unverified download - no expected SHA-256 checksum available"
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
    Remove-Item -Force -ErrorAction SilentlyContinue $TmpBin, $TmpDl
    Release-PublishLocks
}
