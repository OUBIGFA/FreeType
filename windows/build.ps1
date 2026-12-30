<#
.SYNOPSIS
  Build a FreeType test installer, release candidate or approved release tag.

.DESCRIPTION
  Runs the tests, builds the Rust server and TSF DLLs (x64 and x86), the mygo
  settings/tray app and its NSIS installer, then writes
    output/release/FreeType-<latest>-Setup.exe
    output/release/FreeType-<latest>-Setup.exe.sha256
    output/release/FreeType-<latest>-Sources.tar.xz
    output/release/FreeType-<latest>-Sources.tar.xz.sha256
    output/release/build-info.json
  and moves any previous-version fixed test artifacts in output/release to the
  Recycle Bin so no stale versions remain.

  Toolchains are taken from .local/toolchains when present (Rust via rustup,
  Go 1.27.4). Dictionary data must already be in .local/data (see
  docs/WINDOWS.md). Nothing is installed or registered on this machine.

.PARAMETER SkipTests
  Build without running the test suites (not allowed with ReleaseTag).

.PARAMETER Version
  Optional explicit product version. When omitted without ReleaseTag, the fixed
  test build resolves the latest project release version from git tags, writes
  output/release/FreeType-<version>-Setup.exe, and replaces older versions.
  Explicit versions without ReleaseTag write output/candidates/<version>.

.PARAMETER ReleaseTag
  Build an existing matching tag from a clean checkout into output/releases/<version>.
  This does not create tags, publish a release or install the application.
#>
[CmdletBinding()]
param(
    [ValidatePattern('^$|^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$')]
    [string]$Version = '',
    [string]$ReleaseTag = '',
    [switch]$SkipTests
)

$OutputEncoding = [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$env:PYTHONUTF8 = '1'
$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
Set-Location $Root

function Resolve-LatestProjectVersion([string]$FallbackConfigPath) {
    # Match FreeType release tags (freetype-X.Y.Z or bare X.Y.Z) and ignore
    # dictionary tags (freetype-data-*) or legacy tags (v*).
    $TagOutput = @(& git tag --list 'freetype-*' '[0-9]*.[0-9]*.[0-9]*' 2>$null)
    $Best = $null
    $BestParts = @(-1, -1, -1)
    foreach ($Tag in $TagOutput) {
        $Trimmed = $Tag.Trim()
        if ($Trimmed -match '^(?:freetype-)?(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$') {
            $Parts = @([int]$Matches[1], [int]$Matches[2], [int]$Matches[3])
            if (@($Parts | Where-Object { $_ -gt 65535 }).Count -gt 0) { continue }
            $IsNewer = ($Parts[0] -gt $BestParts[0]) -or
                ($Parts[0] -eq $BestParts[0] -and $Parts[1] -gt $BestParts[1]) -or
                ($Parts[0] -eq $BestParts[0] -and $Parts[1] -eq $BestParts[1] -and $Parts[2] -gt $BestParts[2])
            if ($IsNewer) {
                $Best = "$($Parts[0]).$($Parts[1]).$($Parts[2])"
                $BestParts = $Parts
            }
        }
    }
    if ($Best) { return $Best }
    $Fallback = (Get-Content -Raw -Encoding UTF8 $FallbackConfigPath | ConvertFrom-Json).version
    if ($Fallback) { return $Fallback }
    throw 'Cannot resolve the latest FreeType version from git tags or windows/app/mygo.json'
}

$AppDir = Join-Path $Root 'windows\app'
$SourceAppDir = $AppDir
$SourceAppVersion = (Get-Content -Raw -Encoding UTF8 (Join-Path $SourceAppDir 'mygo.json') | ConvertFrom-Json).version
$BuildKind = 'fixed-test'
$Release = Join-Path $Root 'output\release'
if ($ReleaseTag) {
    $BuildKind = 'release'
    if (-not $Version) { $Version = $ReleaseTag -replace '^freetype-', '' }
    $Release = Join-Path $Root "output\releases\$Version"
} elseif ([string]::IsNullOrWhiteSpace($Version)) {
    $BuildKind = 'fixed-test'
    $Version = Resolve-LatestProjectVersion (Join-Path $SourceAppDir 'mygo.json')
    $Release = Join-Path $Root 'output\release'
} else {
    $BuildKind = 'candidate'
    $Release = Join-Path $Root "output\candidates\$Version"
}

if (@($Version.Split('.') | Where-Object { [int]$_ -gt 65535 }).Count -gt 0) {
    throw 'Each Windows version component must be between 0 and 65535'
}
if ($ReleaseTag -and ($ReleaseTag -notin @($Version, "freetype-$Version") -or $Version -eq '0.0.1' -or $SkipTests)) {
    throw 'ReleaseTag must match a non-test Version, and release builds must run all tests'
}
$Identifier = 'io.github.oubigfa.freetype'
$MygoVersion = 'v1.0.0-beta.19.0.20261230030745-48719f141990'
$SelfUpdateVersion = 'v1.7.1'
$BuildNumber = Get-Date -Format 'yyyyMMddHHmmss'
$Resources = Join-Path $AppDir 'resources'
$Data = Join-Path $Root '.local\data'
$Installer = Join-Path $Release "FreeType-$Version-Setup.exe"
$Scratch = Join-Path $Root "_temp\build-$BuildNumber"
$SourceBundleName = "FreeType-$Version-Sources.tar.xz"
$SourceBundle = Join-Path $Scratch $SourceBundleName

function Step($text) { Write-Host "==> $text" -ForegroundColor Cyan }

function Invoke-Native {
    param([string]$File, [string[]]$Arguments, [string]$Where = $Root)
    Push-Location $Where
    try {
        & $File @Arguments
        if ($LASTEXITCODE -ne 0) { throw "$File $($Arguments -join ' ') failed with exit code $LASTEXITCODE" }
    } finally {
        Pop-Location
    }
}

function Compile-Lexicon([string]$Executable, [string]$Source, [string]$Target) {
    # Windows PowerShell can split paths containing spaces when invoking a GUI-subsystem
    # executable with &, so pass quoted arguments through an explicit process object.
    $Arguments = @('--compile-lexicon', ('"{0}"' -f $Source), ('"{0}"' -f $Target))
    $Process = Start-Process -FilePath $Executable -ArgumentList $Arguments -Wait -PassThru -NoNewWindow
    if ($Process.ExitCode -ne 0) {
        throw "$Executable --compile-lexicon failed with exit code $($Process.ExitCode)"
    }
    if (-not (Test-Path -LiteralPath $Target -PathType Leaf)) {
        throw "Lexicon compiler exited successfully but did not create $Target"
    }
}

function Write-Utf8([string]$Path, [string]$Text) {
    [IO.File]::WriteAllText($Path, $Text, (New-Object Text.UTF8Encoding $false))
}

function Sha256([string]$Path) { (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant() }

function Find-NsisCompiler {
    # Follow the pinned mygo selection so the tests and record use the actual compiler.
    $Command = Get-Command makensis -CommandType Application -ErrorAction SilentlyContinue
    if ($Command) { return $Command.Source }
    $Candidates = @(
        (Join-Path ${env:ProgramFiles(x86)} 'NSIS\makensis.exe'),
        (Join-Path $env:ProgramFiles 'NSIS\makensis.exe'),
        (Join-Path $env:LOCALAPPDATA 'mygo\nsis-3.13\Bin\makensis.exe'),
        (Join-Path $env:LOCALAPPDATA 'mygo\nsis-3.13\makensis.exe')
    )
    foreach ($Candidate in $Candidates) {
        if (Test-Path -LiteralPath $Candidate -PathType Leaf) { return $Candidate }
    }
    throw 'Cannot locate the NSIS compiler used by mygo'
}

function Recycle-GeneratedDirectory([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    $Resolved = (Resolve-Path -LiteralPath $Path).Path
    $Allowed = @($Resources, (Join-Path $AppDir 'build'), $Scratch)
    if ($Allowed -notcontains $Resolved -or ((Get-Item -LiteralPath $Resolved).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Not a generated directory owned by this build: $Resolved"
    }
    Add-Type -AssemblyName Microsoft.VisualBasic
    [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory(
        $Resolved,
        [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs,
        [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin,
        [Microsoft.VisualBasic.FileIO.UICancelOption]::ThrowException)
}

function Recycle-StaleFixedTestArtifacts([string]$Directory, [string]$CurrentVersion) {
    if (-not (Test-Path -LiteralPath $Directory -PathType Container)) { return }
    $Resolved = (Resolve-Path -LiteralPath $Directory).Path
    $ExpectedDir = (Resolve-Path -LiteralPath (Join-Path $Root 'output\release')).Path
    if ($Resolved -ne $ExpectedDir -or ((Get-Item -LiteralPath $Resolved).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Refusing to clean stale artifacts outside output\release: $Resolved"
    }
    $Keep = @(
        "FreeType-$CurrentVersion-Setup.exe",
        "FreeType-$CurrentVersion-Setup.exe.sha256",
        "FreeType-$CurrentVersion-Sources.tar.xz",
        "FreeType-$CurrentVersion-Sources.tar.xz.sha256"
    )
    Add-Type -AssemblyName Microsoft.VisualBasic
    foreach ($Item in @(Get-ChildItem -LiteralPath $Resolved -File)) {
        if ($Item.Name -match '^FreeType-.+-(Setup\.exe(\.sha256)?|Sources\.tar\.xz(\.sha256)?)$' -and ($Keep -notcontains $Item.Name)) {
            [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile(
                $Item.FullName,
                [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs,
                [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin,
                [Microsoft.VisualBasic.FileIO.UICancelOption]::ThrowException)
        }
    }
}

# Project-local toolchains (not tracked by Git).
$Toolchains = Join-Path $Root '.local\toolchains'
if (Test-Path (Join-Path $Toolchains 'cargo\bin\cargo.exe')) {
    $env:RUSTUP_HOME = Join-Path $Toolchains 'rustup'
    $env:CARGO_HOME = Join-Path $Toolchains 'cargo'
    $env:PATH = (Join-Path $Toolchains 'cargo\bin') + ';' + $env:PATH
}
$LocalGo = Join-Path $Toolchains 'go1.27.4'
if (Test-Path (Join-Path $LocalGo 'bin\go.exe')) {
    $env:GOROOT = $LocalGo
    $env:PATH = (Join-Path $LocalGo 'bin') + ';' + $env:PATH
    $env:GOPATH = Join-Path $Root '.local\gopath'
}
$env:GOTOOLCHAIN = 'local'
$env:GOFLAGS = '-modcacherw -mod=readonly'

Step 'Checking inputs'
if ($ReleaseTag) {
    $TagCommit = Invoke-Native git @('rev-parse', '--verify', "refs/tags/$ReleaseTag^{commit}")
    $CurrentCommit = Invoke-Native git @('rev-parse', 'HEAD')
    if ($TagCommit -ne $CurrentCommit -or (Invoke-Native git @('status', '--porcelain', '--untracked-files=all'))) {
        throw 'Release builds require a clean checkout of the exact approved tag'
    }
}
Invoke-Native python @('-X', 'utf8', 'tools/check_repo.py')
foreach ($name in 'lexicon.tsv', 'words.lm', 'english.txt', 'LICENSE', 'SOURCE.txt', 'VERSION', 'MANIFEST.json', 'WANXIANG-LICENSE-SCOPE.md', 'WANXIANG-NOTICE.md') {
    if (-not (Test-Path (Join-Path $Data $name))) {
        throw "Missing .local\data\$name. Run python -X utf8 tools/make_default_data.py first (docs/WINDOWS.md)."
    }
}
Invoke-Native python @('-X', 'utf8', 'tools/make_default_data.py', '--check')
Invoke-Native python @('-X', 'utf8', 'tools/prepare_neural_model.py')
Invoke-Native python @('-X', 'utf8', 'tools/make_input_tools.py', '--check')
Invoke-Native python @('-X', 'utf8', 'tools/prepare_dictionary_converter.py')
$GoVersion = (& go version)
if ($GoVersion -notmatch '^go version go1\.27\.4 windows/amd64$') { throw "Go 1.27.4 windows/amd64 is required, found: $GoVersion" }
$GoMod = Get-Content -Raw (Join-Path $AppDir 'go.mod')
if ($GoMod -cnotmatch "(?m)^\s*github\.com/egoist/mygo\s+$([regex]::Escape($MygoVersion))\s*$") { throw "windows/app/go.mod must pin mygo $MygoVersion" }
if ($GoMod -notmatch "github.com/creativeprojects/go-selfupdate $([regex]::Escape($SelfUpdateVersion))") { throw "windows/app/go.mod must pin go-selfupdate $SelfUpdateVersion" }

New-Item -ItemType Directory -Force -Path $Scratch | Out-Null
$env:TEMP = $Scratch
$env:TMP = $Scratch
$env:FREETYPE_TEST_TEMP = $Scratch
$ConverterResources = Join-Path $Scratch 'converter-resources'
New-Item -ItemType Directory -Force -Path (Join-Path $ConverterResources 'bin') | Out-Null
Copy-Item -LiteralPath (Join-Path $Root '.local/build/dictionary-converter') -Destination (Join-Path $ConverterResources 'bin') -Recurse
$env:FREETYPE_TEST_CONVERTER_RESOURCES = $ConverterResources
$Source = Invoke-Native python @('-X', 'utf8', 'tools/capture_build_source.py', '--index', (Join-Path $Scratch 'source-before.index')) | ConvertFrom-Json
$SourceTree = $Source.tree
$Head = $Source.baseCommit

if ($Version -ne $SourceAppVersion) {
    Step "Preparing isolated app configuration for $Version"
    $AppDir = Join-Path $Scratch 'app'
    foreach ($Tracked in (Invoke-Native git @('-c', 'core.quotepath=false', 'ls-files', '--cached', '--others', '--exclude-standard', '--', 'windows/app'))) {
        $SourceFile = Join-Path $Root $Tracked
        if (-not (Test-Path -LiteralPath $SourceFile -PathType Leaf)) { continue }
        $Relative = $Tracked.Substring('windows/app/'.Length)
        $Destination = Join-Path $AppDir $Relative
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Destination) | Out-Null
        Copy-Item -LiteralPath $SourceFile -Destination $Destination
    }
    # Production view tests read the brand originals relative to the isolated app.
    $TestAssets = Join-Path $Scratch 'assets'
    New-Item -ItemType Directory -Force -Path $TestAssets | Out-Null
    foreach ($Asset in 'freetype-logo.png', 'freetype-white-logo.png') {
        Copy-Item -LiteralPath (Join-Path $Root "windows/assets/$Asset") -Destination (Join-Path $TestAssets $Asset)
    }
    $ProtocolFixtures = Join-Path $Scratch 'protocol\tests\fixtures'
    New-Item -ItemType Directory -Force -Path $ProtocolFixtures | Out-Null
    Copy-Item -LiteralPath (Join-Path $Root 'windows/protocol/tests/fixtures/config-default.json') -Destination (Join-Path $ProtocolFixtures 'config-default.json')
    $ConfigPath = Join-Path $AppDir 'mygo.json'
    $Config = Get-Content -Raw -Encoding UTF8 $ConfigPath | ConvertFrom-Json
    $Config.version = $Version
    Write-Utf8 $ConfigPath (($Config | ConvertTo-Json -Depth 8) + "`n")
    $IncludePath = Join-Path $AppDir 'installer.nsh'
    Write-Utf8 $IncludePath ("!define FREETYPE_VERSION $Version`n" + (Get-Content -Raw -Encoding UTF8 $IncludePath))
    $Resources = Join-Path $AppDir 'resources'
}
$env:FREETYPE_BUILD_VERSION = $Version
$env:FREETYPE_BUILD_APP = $AppDir

# Install the target before either its runtime tests or a test-free package build.
Invoke-Native rustup @('target', 'add', 'i686-pc-windows-msvc')

if (-not $SkipTests) {
    Step 'Checking source formatting'
    # 统一格式让并行修改的差异只含实际改动；格式不符时先运行 cargo fmt --all 与 gofmt -w。
    Invoke-Native cargo @('fmt', '--all', '--check')
    $Unformatted = @(& gofmt -l $AppDir)
    if ($LASTEXITCODE -ne 0 -or $Unformatted.Count -gt 0) { throw "gofmt reports unformatted files: $($Unformatted -join ', ')" }
    Step 'Running tests'
    Invoke-Native python @('-X', 'utf8', '-m', 'unittest', 'discover', '-s', 'tests/repository', '-v')
    Invoke-Native python @('-X', 'utf8', '-m', 'unittest', 'discover', '-s', 'tests/data', '-v')
    $env:FREETYPE_TEST_NNLM = (Join-Path $Data 'nnlm.bin')
    $env:FREETYPE_TEST_INPUT_TOOLS = $Data
    Invoke-Native cargo @('test', '--locked', '-p', 'wowtype-core', '--no-default-features')
    Invoke-Native cargo @('test', '--locked', '-p', 'freetype-protocol', '-p', 'freetype-server', '-p', 'freetype-tsf')
    # Exercise real TSF editing, UI-less hosts and DLL loading at both bitnesses.
    Invoke-Native cargo @('test', '--locked', '-p', 'freetype-tsf', '--target', 'i686-pc-windows-msvc')
    Invoke-Native go @('vet', './...') $AppDir
    Invoke-Native go @('test', './...') $AppDir
}

Step 'Building Rust components'
Invoke-Native python @('-X', 'utf8', 'tools/build_enhancement.py')
# 发布二进制装到别人的电脑上：把依赖源码和仓库的本机路径换成固定名称，不在 panic 信息里留下构建机目录。
# 编码形式用 0x1F 分隔，路径含空格也不会被拆开；它会取代 .cargo/config.toml 的 rustflags，所以同时带上静态 C 运行库。
# 只用于发布构建，日常 cargo test 的缓存不受影响。Cargo 正式支持 profile.trim-paths 后可改用它。
$CargoHome = if ($env:CARGO_HOME) { $env:CARGO_HOME } else { Join-Path $env:USERPROFILE '.cargo' }
$env:CARGO_ENCODED_RUSTFLAGS = @(
    '-Ctarget-feature=+crt-static',
    "--remap-path-prefix=$CargoHome=/cargo",
    "--remap-path-prefix=$Root=/freetype"
) -join [char]0x1F
Invoke-Native cargo @('build', '--locked', '--release', '-p', 'freetype-server', '-p', 'freetype-tsf')
Invoke-Native cargo @('build', '--locked', '--release', '-p', 'freetype-tsf', '--target', 'i686-pc-windows-msvc')
Remove-Item Env:CARGO_ENCODED_RUSTFLAGS

Step 'Staging app resources'
Recycle-GeneratedDirectory $Resources
$Bin = Join-Path $Resources 'windows-amd64\bin'
New-Item -ItemType Directory -Force -Path (Join-Path $Bin 'x86'), (Join-Path $Resources 'icons'), (Join-Path $Resources 'data') | Out-Null
$Icons = Join-Path $Root "_temp\build-$BuildNumber\icons"
Invoke-Native python @('-X', 'utf8', 'windows\tools\make_icons.py', 'windows\assets\freetype-logo.png', $Icons)
Copy-Item (Join-Path $Icons 'icon.png') (Join-Path $Resources 'icon.png')
Copy-Item (Join-Path $Icons 'tray.png'), (Join-Path $Icons 'tray-16.png'), (Join-Path $Icons 'logo.png'), (Join-Path $Icons 'freetype.ico') (Join-Path $Resources 'icons')
Copy-Item (Join-Path $Icons 'freetype.ico') $Bin
$WhiteIcons = Join-Path $Icons 'white'
Invoke-Native python @('-X', 'utf8', 'windows\tools\make_icons.py', 'windows\assets\freetype-white-logo.png', $WhiteIcons)
Copy-Item -LiteralPath $WhiteIcons -Destination (Join-Path $Resources 'icons') -Recurse
Copy-Item 'target\release\FreeTypeServer.exe', 'target\release\freetype_tsf.dll' $Bin
Copy-Item '.local\build\enhancement\FreeTypeEnhancement.dll' $Bin
Copy-Item 'target\i686-pc-windows-msvc\release\freetype_tsf.dll' (Join-Path $Bin 'x86')
Copy-Item -LiteralPath (Join-Path $Root '.local/build/dictionary-converter') -Destination $Bin -Recurse
foreach ($name in 'words.lm', 'english.txt', 'LICENSE', 'SOURCE.txt', 'VERSION', 'MANIFEST.json', 'WANXIANG-LICENSE-SCOPE.md', 'WANXIANG-NOTICE.md') {
    Copy-Item (Join-Path $Data $name) (Join-Path $Resources 'data')
}
Copy-Item (Join-Path $Data 'nnlm.bin'), 'third_party\manifests\neural-model.json', 'core\data\s2t.tsv' (Join-Path $Resources 'data')
Copy-Item 'third_party\manifests\optional-enhancement.json' (Join-Path $Resources 'data')
foreach ($name in 'english-lookup.ftd', 'english-spelling.ftd', 'radical-lookup.ftd', 'INPUT-TOOLS.json') {
    Copy-Item -LiteralPath (Join-Path $Data $name) -Destination (Join-Path $Resources 'data')
}
# Record the packaged inputs without modifying the upstream binary models.
$StagedData = Join-Path $Resources 'data'
Compile-Lexicon (Join-Path $Bin 'FreeTypeServer.exe') (Join-Path $Data 'lexicon.tsv') (Join-Path $StagedData 'lexicon.ftd')
$DefaultDataVersion = (Get-Content -Raw (Join-Path $Data 'VERSION')).Trim()
$NeuralDataVersion = (Get-Content -Raw (Join-Path $StagedData 'neural-model.json') | ConvertFrom-Json).version
$DataVersions = [ordered]@{ 'lexicon.ftd' = $DefaultDataVersion; 'english.txt' = $DefaultDataVersion;
    'words.lm' = '2026.11.09'; 'nnlm.bin' = $NeuralDataVersion; 's2t.tsv' = '1.4.1' }
$InputToolsVersion = (Get-Content -LiteralPath (Join-Path $Data 'INPUT-TOOLS.json') -Raw -Encoding UTF8 | ConvertFrom-Json).version
foreach ($name in 'english-lookup.ftd', 'english-spelling.ftd', 'radical-lookup.ftd') { $DataVersions[$name] = $InputToolsVersion }
$DataFiles = [ordered]@{}
foreach ($entry in $DataVersions.GetEnumerator()) {
    $DataFiles[$entry.Key] = [ordered]@{ version = $entry.Value; sha256 = Sha256 (Join-Path $StagedData $entry.Key) }
}
Write-Utf8 (Join-Path $StagedData 'DATA-MANIFEST') (([ordered]@{ format = 1; files = $DataFiles } | ConvertTo-Json -Depth 4) + "`n")

Step 'Collecting third-party notices and corresponding source'
Invoke-Native python @('-X', 'utf8', 'tools/make_third_party_notices.py', '--out', (Join-Path $Resources 'third-party'), '--sources', $SourceBundle, '--source-tree', $SourceTree)
Copy-Item (Join-Path $Root 'LICENSE') (Join-Path $Resources 'LICENSE')
Copy-Item (Join-Path $Root 'third_party\NOTICE.md') (Join-Path $Resources 'THIRD-PARTY-NOTICES.txt')

Step "Building the mygo app and installer (mygo $MygoVersion)"
$AppBuild = Join-Path $AppDir 'build'
Recycle-GeneratedDirectory $AppBuild
Invoke-Native go @('tool', 'mygo', 'build') $AppDir
$Installers = @(Get-ChildItem -Recurse -File $AppBuild -Filter "freetype-setup-$Version-*.exe")
if ($Installers.Count -ne 1) { throw "mygo must produce exactly one $Version installer under $AppBuild" }
$Built = $Installers[0]
$NsisCompiler = Find-NsisCompiler
$NsisVersion = (Invoke-Native $NsisCompiler @('/VERSION')).Trim()
$NoticeInputs = Get-Content -Raw -Encoding UTF8 (Join-Path $Root 'third_party\manifests\notice-inputs.json') | ConvertFrom-Json
if ($NsisVersion -ne "v$($NoticeInputs.nsisSource.version)") {
    throw "NSIS $NsisVersion does not match the bundled source and notices ($($NoticeInputs.nsisSource.version))"
}
$env:FREETYPE_MAKENSIS = $NsisCompiler

Step 'Checking Windows version resources and bundled notices'
$Stage = Join-Path $AppBuild 'windows-amd64'
# 核对真正进入安装包的两套图标，避免源图正确但复制路径遗漏白色外观。
$BrandIconHashes = [ordered]@{}
foreach ($Name in 'tray.png', 'tray-16.png', 'logo.png', 'freetype.ico', 'white/tray.png', 'white/tray-16.png', 'white/logo.png', 'white/freetype.ico', 'white/icon.png') {
    $Relative = "icons/$Name"
    $Hash = Sha256 (Join-Path $Resources $Relative)
    if ((Sha256 (Join-Path $Stage $Relative)) -ne $Hash) { throw "Staged brand icon hash mismatch: $Relative" }
    $BrandIconHashes[$Relative] = $Hash
}
$ArtifactPaths = [ordered]@{
    'FreeType.exe' = Join-Path $Stage 'FreeType.exe'
    'bin/FreeTypeServer.exe' = Join-Path $Stage 'bin\FreeTypeServer.exe'
    'bin/freetype_tsf.dll' = Join-Path $Stage 'bin\freetype_tsf.dll'
    'bin/x86/freetype_tsf.dll' = Join-Path $Stage 'bin\x86\freetype_tsf.dll'
    "FreeType-$Version-Setup.exe" = $Built.FullName
}
$VersionResources = [ordered]@{}
foreach ($Artifact in $ArtifactPaths.GetEnumerator()) {
    $Metadata = (Get-Item -LiteralPath $Artifact.Value).VersionInfo
    if ($Metadata.ProductName -ne 'FreeType' -or $Metadata.ProductVersion -ne $Version -or
        $Metadata.FileVersion -ne $Version -or -not $Metadata.FileDescription -or
        $Metadata.OriginalFilename -ne [IO.Path]::GetFileName($Artifact.Key)) {
        throw "Missing or inconsistent Windows version resource: $($Artifact.Key)"
    }
    $VersionResources[$Artifact.Key] = [ordered]@{
        product = $Metadata.ProductName
        productVersion = $Metadata.ProductVersion
        fileVersion = $Metadata.FileVersion
        description = $Metadata.FileDescription
        originalFilename = $Metadata.OriginalFilename
    }
}
$PackagedDataManifest = Join-Path $Stage 'data\DATA-MANIFEST'
foreach ($entry in $DataVersions.GetEnumerator()) {
    if ((Sha256 (Join-Path $Stage "data\$($entry.Key)")) -ne $DataFiles[$entry.Key].sha256) { throw "Staged data hash mismatch: $($entry.Key)" }
}
if ((Sha256 $PackagedDataManifest) -ne (Sha256 (Join-Path $StagedData 'DATA-MANIFEST'))) { throw 'Staged data manifest mismatch' }
$NoticeDirectory = Join-Path $Stage 'third-party'
$NoticeManifestPath = Join-Path $NoticeDirectory 'manifest.json'
$NoticeManifest = Get-Content -Raw -Encoding UTF8 $NoticeManifestPath | ConvertFrom-Json
foreach ($NoticeFile in $NoticeManifest.files.PSObject.Properties) {
    if ((Sha256 (Join-Path $NoticeDirectory $NoticeFile.Name)) -ne $NoticeFile.Value) {
        throw "Bundled third-party file hash mismatch: $($NoticeFile.Name)"
    }
}
$LicenseHash = Sha256 (Join-Path $Stage 'LICENSE')
if ($LicenseHash -ne (Sha256 (Join-Path $Root 'LICENSE')) -or $LicenseHash -ne $NoticeManifest.projectLicense.sha256) {
    throw 'Bundled project license does not match the authorized source'
}
$NoticeHash = Sha256 (Join-Path $Stage 'THIRD-PARTY-NOTICES.txt')
if ($NoticeHash -ne (Sha256 (Join-Path $Root 'third_party\NOTICE.md'))) { throw 'Bundled notice text does not match its source' }
if ($NoticeManifest.unresolved.Count -gt 0) {
    throw 'Unresolved third-party permissions prevent packaging this build'
}
if ((Sha256 $SourceBundle) -ne $NoticeManifest.sources.sha256 -or
    (Get-Item -LiteralPath $SourceBundle).Length -ne $NoticeManifest.sources.bytes) {
    throw 'Separate corresponding source artifact does not match the installed notice'
}

if (-not $SkipTests) {
    Step 'Testing installer preparation with disposable processes'
    $env:FREETYPE_TEST_RESOURCES = Join-Path $Stage 'data'
    $env:FREETYPE_TEST_SOURCE_BUNDLE = $SourceBundle
    # Exercise the new settings action against this build, with a separate pipe,
    # data directory and no desktop UI; never restart the installed service.
    $env:FREETYPE_TEST_SERVER = Join-Path $Root 'target\release\FreeTypeServer.exe'
    Invoke-Native go @('test', '-run', '^(TestRestartRealServicePreservesDataAndChangesProcess|TestRealSettingsArchiveAndSingleDictionaryReplacement|TestMascotLoadKeepsRealServiceResponsive|TestTraySettingsBeforeListsOnPrivateDesktop)$', '.') $AppDir
    $env:FREETYPE_TEST_MASCOT_EXE = Join-Path $Stage 'FreeType.exe'
    $env:FREETYPE_TEST_MASCOT_DATA = Join-Path $Scratch 'mascot-geometry'
    Invoke-Native cargo @('test', '--locked', '-p', 'freetype-tsf', '--lib', 'mascot_follows_real', '--', '--nocapture', '--test-threads=1')
    Remove-Item Env:FREETYPE_TEST_MASCOT_EXE
    Remove-Item Env:FREETYPE_TEST_MASCOT_DATA
    Remove-Item Env:FREETYPE_TEST_SERVER
    Invoke-Native python @('-X', 'utf8', '-m', 'unittest', 'discover', '-s', 'tests/windows', '-v')
}

Step 'Verifying the source snapshot has not changed'
Invoke-Native python @('-X', 'utf8', 'tools/capture_build_source.py', '--index', (Join-Path $Scratch 'source-after.index'), '--expect-tree', $SourceTree, '--expect-commit', $Head) | Out-Null

Step 'Recording the release'
New-Item -ItemType Directory -Force -Path $Release | Out-Null
Copy-Item $Built.FullName $Installer -Force
Copy-Item -LiteralPath $SourceBundle -Destination (Join-Path $Release $SourceBundleName) -Force
$SourceBundleHash = Sha256 (Join-Path $Release $SourceBundleName)
Write-Utf8 (Join-Path $Release "$SourceBundleName.sha256") "$SourceBundleHash *$SourceBundleName`n"
$InstallerHash = Sha256 $Installer
Write-Utf8 "$Installer.sha256" "$InstallerHash *FreeType-$Version-Setup.exe`n"
if ($BuildKind -eq 'fixed-test') {
    Recycle-StaleFixedTestArtifacts $Release $Version
}

$DataManifest = Get-Content -Raw -Encoding UTF8 (Join-Path $Data 'MANIFEST.json') | ConvertFrom-Json
$Pillow = (& python -c 'import PIL; print(PIL.__version__)').Trim()

$Info = [ordered]@{
    product        = 'FreeType'
    version        = $Version
    identifier     = $Identifier
    buildNumber    = $BuildNumber
    buildKind      = $BuildKind
    releaseTag     = $ReleaseTag
    builtAt        = (Get-Date).ToString('o')
    projectLicense = $NoticeManifest.projectLicense
    source         = [ordered]@{ baseCommit = $Head; tree = $SourceTree }
    configuration  = [ordered]@{
        sourceAppSha256 = Sha256 (Join-Path $SourceAppDir 'mygo.json')
        builtAppSha256 = Sha256 (Join-Path $AppDir 'mygo.json')
        productVersion = $Version
    }
    installer      = [ordered]@{ file = "FreeType-$Version-Setup.exe"; bytes = (Get-Item $Installer).Length; sha256 = $InstallerHash }
    correspondingSources = [ordered]@{ file = $SourceBundleName; bytes = (Get-Item -LiteralPath $SourceBundle).Length; sha256 = $SourceBundleHash }
    toolchain      = [ordered]@{
        rustc  = (& rustc --version).Trim()
        cargo  = (& cargo --version).Trim()
        go     = $GoVersion.Trim()
        mygo   = $MygoVersion
        goSelfUpdate = $SelfUpdateVersion
        nsis = $NsisVersion
        nsisSha256 = Sha256 $NsisCompiler
        python = (& python --version).Trim()
        pillow = $Pillow
    }
    dependencies   = [ordered]@{
        cargoLockSha256 = Sha256 (Join-Path $Root 'Cargo.lock')
        goModSha256 = Sha256 (Join-Path $AppDir 'go.mod')
        goSumSha256 = Sha256 (Join-Path $AppDir 'go.sum')
        dictionaryConverterManifestSha256 = Sha256 (Join-Path $Root 'third_party/manifests/dictionary-converter.json')
    }
    versionResources = $VersionResources
    thirdParty     = [ordered]@{
        noticeSha256 = $NoticeHash
        manifestSha256 = Sha256 $NoticeManifestPath
        componentCount = $NoticeManifest.components.Count
        fileCount = @($NoticeManifest.files.PSObject.Properties).Count
        unresolved = @($NoticeManifest.unresolved)
    }
    components     = [ordered]@{
        'FreeType.exe'                 = Sha256 (Join-Path $AppBuild 'windows-amd64\FreeType.exe')
        'bin/FreeTypeServer.exe'       = Sha256 (Join-Path $Bin 'FreeTypeServer.exe')
        'bin/freetype_tsf.dll'         = Sha256 (Join-Path $Bin 'freetype_tsf.dll')
        'bin/FreeTypeEnhancement.dll'   = Sha256 (Join-Path $Bin 'FreeTypeEnhancement.dll')
        'bin/x86/freetype_tsf.dll'     = Sha256 (Join-Path $Bin 'x86\freetype_tsf.dll')
        'bin/freetype.ico'             = Sha256 (Join-Path $Bin 'freetype.ico')
        'bin/dictionary-converter/ImeWlConverterCmd.exe' = Sha256 (Join-Path $Bin 'dictionary-converter/ImeWlConverterCmd.exe')
        'bin/dictionary-converter/manifest.json' = Sha256 (Join-Path $Bin 'dictionary-converter/manifest.json')
    }
    brandIcons     = $BrandIconHashes
    data           = [ordered]@{
        frostCommit    = $DataManifest.sources[0].revision
        wanxiangCommit = $DataManifest.sources[1].revision
        manifestSha256 = Sha256 (Join-Path $Data 'MANIFEST.json')
        packagedManifestSha256 = Sha256 $PackagedDataManifest
        counts         = $DataManifest.counts
        dataVersion    = (Get-Content -Raw (Join-Path $Data 'VERSION')).Trim()
        lexiconSha256  = Sha256 (Join-Path $Data 'lexicon.tsv')
        wordsLmSha256  = Sha256 (Join-Path $Data 'words.lm')
        nnlmSha256     = Sha256 (Join-Path $Data 'nnlm.bin')
        englishSha256  = Sha256 (Join-Path $Data 'english.txt')
        compiledLexiconSha256 = Sha256 (Join-Path $Stage 'data\lexicon.ftd')
        compiledLexiconBytes = (Get-Item -LiteralPath (Join-Path $Stage 'data\lexicon.ftd')).Length
    }
}
Write-Utf8 (Join-Path $Release 'build-info.json') (($Info | ConvertTo-Json -Depth 5) + "`n")
Recycle-GeneratedDirectory $Scratch

Write-Host ''
Write-Host "Installer : $Installer"
Write-Host "SHA-256   : $InstallerHash"
Write-Host "Sources   : $(Join-Path $Release $SourceBundleName)"
Write-Host "Build     : $BuildNumber (source tree $SourceTree)"
