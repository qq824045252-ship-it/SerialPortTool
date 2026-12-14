#Requires -Version 5.1
<#
.SYNOPSIS
    Downloads the pinned DuckDB C library used by the recording mirror.

.DESCRIPTION
    Fetches libduckdb-windows-<arch>.zip from the official DuckDB GitHub
    release and copies duckdb.dll next to the packaged application. The DLL is
    not part of this repository (it is ~34 MB and platform specific).

    The application remains usable without it: recordings keep writing JSONL
    and the recording panel shows a warning.

.PARAMETER Version
    DuckDB release to fetch. Defaults to the version the binding is tested
    against (1.4.5).

.PARAMETER Architecture
    amd64 (default) or arm64.

.PARAMETER Destination
    Directory for duckdb.dll. Defaults to build/windows-<arch>, the mygo build
    output next to SerialAssistant.exe.

.PARAMETER Force
    Download and replace an existing duckdb.dll.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts/fetch-duckdb.ps1

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts/fetch-duckdb.ps1 -Force -Destination C:\tools\duckdb
#>
[CmdletBinding()]
param(
    [string]$Version = "1.4.5",
    [ValidateSet("amd64", "arm64")]
    [string]$Architecture = "amd64",
    [string]$Destination = "",
    [switch]$Force
)

$ErrorActionPreference = "Stop"

# $PSScriptRoot is not populated while parameter defaults are evaluated.
$scriptDir = $PSScriptRoot
if (-not $scriptDir) {
    $scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
}
if (-not [System.IO.Path]::IsPathRooted($scriptDir)) {
    $scriptDir = (Resolve-Path -LiteralPath $scriptDir).Path
}
$repoRoot = Split-Path -Parent $scriptDir

if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64" -and $Architecture -eq "amd64" -and -not $PSBoundParameters.ContainsKey("Architecture")) {
    Write-Host "Detected ARM64 Windows; fetching the arm64 build. Use -Architecture amd64 to override."
    $Architecture = "arm64"
}
if ([string]::IsNullOrWhiteSpace($Destination)) {
    $folder = if ($Architecture -eq "arm64") { "build\windows-arm64" } else { "build\windows-amd64" }
    $Destination = Join-Path $repoRoot $folder
}

$target = Join-Path $Destination "duckdb.dll"
if ((Test-Path $target) -and -not $Force) {
    Write-Host "duckdb.dll already exists at $target"
    Write-Host "Pass -Force to download version $Version again."
    exit 0
}

$asset = "libduckdb-windows-$Architecture.zip"
$url = "https://github.com/duckdb/duckdb/releases/download/v$Version/$asset"
$work = Join-Path ([System.IO.Path]::GetTempPath()) "serialporttool-duckdb-$Version-$Architecture"
$zip = Join-Path $work $asset
$extract = Join-Path $work "extracted"

Write-Host "Downloading $url"
if (Test-Path $work) { Remove-Item -Recurse -Force $work }
New-Item -ItemType Directory -Force -Path $work | Out-Null
try {
    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip
    if (Test-Path $extract) { Remove-Item -Recurse -Force $extract }
    # Avoid Expand-Archive: some Windows PowerShell 5.1 installations ship a
    # version that calls a newer ExtractToDirectory overload and fails. The
    # two-argument ZipFile API is available everywhere PowerShell 5.1 runs.
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [System.IO.Compression.ZipFile]::ExtractToDirectory($zip, $extract)
    $dll = Join-Path $extract "duckdb.dll"
    if (-not (Test-Path $dll)) {
        throw "Archive did not contain duckdb.dll: $zip"
    }
    $size = (Get-Item $dll).Length
    if ($size -lt 10MB) {
        throw "duckdb.dll is unexpectedly small ($size bytes); the download may be an HTML error page."
    }
    New-Item -ItemType Directory -Force -Path $Destination | Out-Null
    Copy-Item -Path $dll -Destination $target -Force
    Write-Host ("Installed DuckDB {0} ({1:N1} MB) at {2}" -f $Version, ($size / 1MB), $target)
    Write-Host "Restart SerialAssistant to enable the DuckDB mirror."
}
finally {
    if (Test-Path $work) { Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue }
}
