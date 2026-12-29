# Run after successful replacement, using manifests captured before NSIS copies new files.
# Only recycle unchanged old payload files; custom dictionaries and edited source copies survive.
$ErrorActionPreference = 'Stop'
$OutputEncoding = [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
# NSIS starts Windows PowerShell with an inherited module path; load its own hash/JSON cmdlets explicitly.
Import-Module ([IO.Path]::Combine($PSHOME, 'Modules/Microsoft.PowerShell.Utility/Microsoft.PowerShell.Utility.psd1')) -ErrorAction Stop
try {
    if ([string]::IsNullOrWhiteSpace($env:FREETYPE_INSTALL_DIR) -or
        [string]::IsNullOrWhiteSpace($env:FREETYPE_PREVIOUS_MANIFESTS)) { throw 'Missing cleanup directories' }
    $InstallRoot = (Resolve-Path -LiteralPath $env:FREETYPE_INSTALL_DIR).Path
    $Previous = (Resolve-Path -LiteralPath $env:FREETYPE_PREVIOUS_MANIFESTS).Path
    Add-Type -AssemblyName Microsoft.VisualBasic
    function Recycle-Unchanged([string]$Relative, [string]$Expected) {
        if ($Expected -notmatch '^[0-9a-fA-F]{64}$') { throw 'Missing previous payload checksum' }
        $Target = [IO.Path]::GetFullPath((Join-Path $InstallRoot $Relative))
        if (-not $Target.StartsWith(($InstallRoot.TrimEnd('\') + '\'), [StringComparison]::OrdinalIgnoreCase)) {
            throw 'Previous payload path escapes the installation directory'
        }
        if (-not (Test-Path -LiteralPath $Target -PathType Leaf)) { return }
        $Entry = Get-Item -LiteralPath $Target
        while ($Entry.FullName -ne $InstallRoot) {
            if ($Entry.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Payload cleanup refuses linked paths' }
            $Entry = Get-Item -LiteralPath (Split-Path -Parent $Entry.FullName)
        }
        if ((Get-FileHash -LiteralPath $Target -Algorithm SHA256).Hash -ne $Expected) { return }
        [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($Target,
            [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs,
            [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin,
            [Microsoft.VisualBasic.FileIO.UICancelOption]::ThrowException)
    }
    $NoticePath = Join-Path $Previous 'third-party.json'
    if (Test-Path -LiteralPath $NoticePath -PathType Leaf) {
        $Notice = Get-Content -LiteralPath $NoticePath -Raw -Encoding UTF8 | ConvertFrom-Json
        $CurrentPath = Join-Path $InstallRoot 'third-party/manifest.json'
        $Current = if (Test-Path -LiteralPath $CurrentPath -PathType Leaf) {
            Get-Content -LiteralPath $CurrentPath -Raw -Encoding UTF8 | ConvertFrom-Json
        }
        foreach ($Component in $Notice.components) {
            foreach ($Relative in $Component.sourceFiles) {
                if ($Relative -notmatch '^[^:]+/source/[^:]+$') { throw 'Invalid old source path' }
                Recycle-Unchanged ('third-party/' + $Relative) $Notice.files.$Relative
            }
            # Full upstream documents moved to the source archive. Keep all license and attribution texts.
            if ($Component.id -notin 'engine:wowtype-core', 'engine:wowtype-candidate-diagnostics', 'ui:wowtype-keyboard' -or
                $Component.version -notmatch '^[0-9a-f]{40}$') { continue }
            $Folder = $Component.id.Replace(':', '/') + '@' + $Component.version
            $Grant = "$Folder/WowType-MIT-LICENSE.txt"
            $GrantPath = Join-Path $InstallRoot "third-party/$Grant"
            if (!$Current.files.$Grant -or !(Test-Path -LiteralPath $GrantPath -PathType Leaf) -or
                (Get-FileHash -LiteralPath $GrantPath -Algorithm SHA256).Hash -ne $Current.files.$Grant) { continue }
            foreach ($Name in 'WowType-README.txt', 'WowType-STATS-README.txt', 'WowType-DIAGNOSTICS-README.txt', 'WowType-Cargo.toml.txt') {
                $Relative = "$Folder/$Name"
                if ($Relative -in $Component.licenseFiles -and !$Current.files.$Relative) {
                    Recycle-Unchanged ('third-party/' + $Relative) $Notice.files.$Relative
                }
            }
        }
    }
    $DataPath = Join-Path $Previous 'data.json'
    if (Test-Path -LiteralPath $DataPath -PathType Leaf) {
        $Data = Get-Content -LiteralPath $DataPath -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($Data.files.'lexicon.tsv') { Recycle-Unchanged 'data/lexicon.tsv' $Data.files.'lexicon.tsv'.sha256 }
    }
    exit 0
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
