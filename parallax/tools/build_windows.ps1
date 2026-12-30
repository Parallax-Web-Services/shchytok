#requires -Version 5.1
[CmdletBinding()]
param(
    [ValidateSet('CheckSource','Doctor','Fetch','Build')][string]$Action = 'Build',
    [ValidateRange(1,256)][int]$Jobs = 8,
    [string]$DepotTools,
    [string]$CompilerWrapper,
    [switch]$SkipSync
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
$source = Join-Path $root 'src'
$tools = if ($DepotTools) { [IO.Path]::GetFullPath($DepotTools) } else { Join-Path $root 'parallax\.cache\depot_tools' }
$output = Join-Path $source 'out\ParallaxWindows'
$manifest = Get-Content -LiteralPath (Join-Path $root 'parallax\upstream.json') -Raw | ConvertFrom-Json
$revision = $manifest.depot_tools.revision
$repo = 'https://chromium.googlesource.com/chromium/tools/depot_tools.git'

function Invoke-CheckedTool([string]$Tool, [string[]]$Arguments) {
    & $Tool @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Tool failed with exit code $LASTEXITCODE" }
}
function Read-SourceText([string]$Name) {
    return [IO.File]::ReadAllText((Join-Path $root $Name)).Replace("`r`n","`n")
}
function Write-PreservedFile([string]$Name, [string]$Value) {
    if (Test-Path -LiteralPath $Name) {
        if ([IO.File]::ReadAllText($Name).Replace("`r`n","`n") -cne $Value) {
            throw "Existing configuration differs at $Name. Use a fresh build directory."
        }
    } else { [IO.File]::WriteAllText($Name, $Value, [Text.UTF8Encoding]::new($false)) }
}

if ($revision -notmatch '^[0-9a-f]{40}$' -or $manifest.depot_tools.repository -cne $repo) { throw 'Invalid depot_tools pin.' }
$version = ConvertFrom-StringData (Read-SourceText 'src\chrome\VERSION')
$tag = @($version.MAJOR,$version.MINOR,$version.BUILD,$version.PATCH) -join '.'
if ($tag -ne $manifest.chromium.tag) { throw 'Chromium source and upstream manifest differ.' }
$brand = ConvertFrom-StringData (Read-SourceText 'src\chrome\app\theme\chromium\BRANDING')
if ($brand.COMPANY_FULLNAME -cne 'Parallax Web Services' -or $brand.PRODUCT_FULLNAME -cne 'Parallax') { throw 'Expected Parallax Chromium source.' }
$menu = Read-SourceText 'src\chrome\browser\ui\toolbar\app_menu_model.cc'
foreach ($id in 'IDC_PARALLAX_REMOTE_ACCESS','IDC_PARALLAX_REMOTE_SUPPORT') {
    if (!$menu.Contains($id)) { throw "Remote Desktop menu command missing: $id" }
}
$client = Read-SourceText '.gclient'
$targets = 'target_os = ["linux", "chromeos"]'
if (!$client.Contains($targets) -or !$client.Contains('target_os_only = True')) { throw 'Review changes to the Chromium checkout configuration.' }
$client = $client.Replace($targets,'target_os = ["win"]')
$preset = Read-SourceText 'parallax\config\windows.gn'
if ($CompilerWrapper) {
    $wrapper = Get-Item -LiteralPath $CompilerWrapper
    if ($wrapper.PSIsContainer -or $wrapper.FullName -notmatch '^[A-Za-z]:\\[A-Za-z0-9_.\\-]+\.exe$') {
        throw 'Provide an absolute, trusted compiler wrapper executable on a local drive without spaces.'
    }
    $preset += 'cc_wrapper = "' + $wrapper.FullName.Replace('\','/') + '"' + "`n"
}
Write-Output "Parallax Chromium $tag, Windows x64, depot_tools $revision"
if ($Action -eq 'CheckSource') { return }

$vswhere = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Microsoft Visual Studio\Installer\vswhere.exe'
$kit = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Windows Kits\10'
$problems = @()
if (Test-Path -LiteralPath $vswhere) {
    $vs = & $vswhere -latest -products '*' -version '[18.0,19.0)' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 Microsoft.VisualStudio.Component.VC.ATLMFC -property installationPath
}
if ($Action -ne 'Fetch') {
    if (!$vs) { $problems += 'Visual Studio 2026 C++ tools and MFC/ATL are required.' }
    if (!(Test-Path -LiteralPath (Join-Path $kit 'Include\10.0.28000.0\um\Windows.h')) -or
        !(Test-Path -LiteralPath (Join-Path $kit 'Lib\10.0.28000.0\um\x64\kernel32.lib'))) {
        $problems += 'Install Windows 11 SDK 10.0.28000.2270 or newer in the 28000 series.'
    }
    $debugger = Join-Path $kit 'Debuggers\x64\dbghelp.dll'
    $debugVersion = [version]'0.0'
    if (Test-Path -LiteralPath $debugger) {
        $info = (Get-Item -LiteralPath $debugger).VersionInfo
        $debugVersion = [version]::new($info.FileMajorPart,$info.FileMinorPart,$info.FileBuildPart,$info.FilePrivatePart)
    }
    if ($debugVersion -lt [version]'10.0.26100.3323') {
        $problems += 'Install Windows SDK Debugging Tools 10.0.26100.3323 or newer.'
    }
}
if ($tools -match '\s') { $problems += 'Use a depot_tools path without spaces.' }
if ($root -notmatch '^[A-Za-z]:\\[A-Za-z0-9_.\\-]+$') {
    $problems += 'Use a short local checkout path such as D:\px with no spaces.'
} elseif (!(Test-Path -LiteralPath $output) -and [IO.DriveInfo]::new([IO.Path]::GetPathRoot($root)).AvailableFreeSpace -lt 100GB) {
    $problems += 'A fresh Chromium build needs at least 100 GiB free.'
}
if ($problems) { throw ($problems -join [Environment]::NewLine) }
if ($Action -eq 'Doctor') { Write-Output "Using $vs"; return }

$settings = @{
    DEPOT_TOOLS_WIN_TOOLCHAIN='0'; DEPOT_TOOLS_UPDATE='0'; DEPOT_TOOLS_METRICS='0'
    DEPOT_TOOLS_COLLECT_METRICS='0'; GIT_TERMINAL_PROMPT='0'; GCM_INTERACTIVE='never'
    GCLIENT_FILE='.gclient-win'; vs2026_install=$vs; PATH="$tools;$env:PATH"
    GIT_CONFIG_COUNT='2'; GIT_CONFIG_KEY_0='core.autocrlf'; GIT_CONFIG_VALUE_0='false'
    GIT_CONFIG_KEY_1='core.longpaths'; GIT_CONFIG_VALUE_1='true'
}
$original = @{}
Push-Location $root
try {
    foreach ($key in $settings.Keys) {
        $original[$key] = [Environment]::GetEnvironmentVariable($key)
        [Environment]::SetEnvironmentVariable($key,$settings[$key])
    }
    Write-PreservedFile (Join-Path $root '.gclient-win') $client
    if (!(Test-Path -LiteralPath $tools)) {
        Invoke-CheckedTool git @('clone','--no-checkout','--depth=1',$repo,$tools)
        Invoke-CheckedTool git @('-C',$tools,'fetch','--depth=1','origin',$revision)
        Invoke-CheckedTool git @('-C',$tools,'checkout','--detach',$revision)
    }
    if ((Invoke-CheckedTool git @('-C',$tools,'remote','get-url','origin')) -cne $repo -or
        (Invoke-CheckedTool git @('-C',$tools,'rev-parse','HEAD')) -cne $revision -or
        (Invoke-CheckedTool git @('-C',$tools,'status','--porcelain','--untracked-files=no'))) {
        throw 'The cached depot_tools checkout differs from the pinned source. Preserve it and use a fresh build checkout.'
    }
    Invoke-CheckedTool (Join-Path $tools 'bootstrap\win_tools.bat') @()
    if (!$SkipSync -or $Action -eq 'Fetch') {
        Invoke-CheckedTool (Join-Path $tools 'gclient.bat') @('sync','--nohooks','--no-history')
        if ($Action -eq 'Fetch') { return }
        Invoke-CheckedTool (Join-Path $tools 'gclient.bat') @('runhooks')
    }
    Set-Location -LiteralPath $source
    [IO.Directory]::CreateDirectory($output) | Out-Null
    Write-PreservedFile (Join-Path $output 'args.gn') $preset
    # Siso regenerates an existing manifest when its declared inputs change.
    # Keep the full GN include check for a fresh tree or a dependency sync.
    if (!$SkipSync -or !(Test-Path -LiteralPath (Join-Path $output 'build.ninja') -PathType Leaf)) {
        Invoke-CheckedTool (Join-Path $tools 'gn.bat') @('gen','out/ParallaxWindows','--check')
    }
    # The pinned autoninja drops -j values above the number of logical CPUs.
    Invoke-CheckedTool (Join-Path $tools 'autoninja.bat') @('-C','out/ParallaxWindows',"-local_jobs=$Jobs",'chrome/installer/mini_installer:mini_installer_archive')
    # Use Chromium's own installer file list. Never run setup.exe.
    $archive = Join-Path $output 'chrome.7z'
    $package = Join-Path $output ('station-' + (Get-FileHash -LiteralPath $archive).Hash.Substring(0,16))
    $browser = Join-Path $package 'Chrome-bin'
    if (!(Test-Path -LiteralPath $package)) {
        Invoke-CheckedTool (Join-Path $source 'third_party\lzma_sdk\bin\host_platform\7za.exe') @('x',$archive,"-o$package")
    }
    $product = (Get-Item -LiteralPath (Join-Path $browser 'chrome.exe')).VersionInfo
    if ($product.CompanyName -cne $brand.COMPANY_FULLNAME -or $product.ProductName -cne $brand.PRODUCT_FULLNAME -or $product.ProductVersion -ne $tag) {
        throw 'The archive does not match the Parallax fork.'
    }
    foreach ($item in 'chrome.dll','chrome_elf.dll','icudtl.dat','resources.pak','Locales\en-US.pak') {
        if (!(Test-Path -LiteralPath (Join-Path $browser "$tag\$item") -PathType Leaf)) { throw "Missing $item from browser archive." }
    }
    Copy-Item -LiteralPath (Join-Path $source 'LICENSE') -Destination (Join-Path $browser 'LICENSE.chromium')
    Write-Output "Station browser directory: $browser"
} finally {
    Pop-Location
    foreach ($key in $original.Keys) { [Environment]::SetEnvironmentVariable($key,$original[$key]) }
}
