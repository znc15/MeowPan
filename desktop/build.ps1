[CmdletBinding()]
param(
    [string]$Version
)

$ErrorActionPreference = 'Stop'

$fileVersion = $null
if ($PSBoundParameters.ContainsKey('Version')) {
    $semverPattern = '\A(?<major>0|[1-9][0-9]*)\.(?<minor>0|[1-9][0-9]*)\.(?<patch>0|[1-9][0-9]*)(?:-(?<prerelease>(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?\z'
    if (-not ($Version -cmatch $semverPattern)) {
        throw "Invalid -Version '$Version'. Expected semantic version such as 2.0.0 or 2.0.1-rc.1."
    }
    foreach ($partName in 'major', 'minor', 'patch') {
        $partValue = 0
        if (-not [int]::TryParse($Matches[$partName], [System.Globalization.NumberStyles]::None, [System.Globalization.CultureInfo]::InvariantCulture, [ref]$partValue) -or $partValue -lt 0 -or $partValue -gt 65534) {
            throw "Invalid -Version '$Version'. Version $partName component must be between 0 and 65534."
        }
    }
    $fileVersion = "$($Matches['major']).$($Matches['minor']).$($Matches['patch']).0"
}

Push-Location $PSScriptRoot
try {
    $publishArgs = @(
        'publish', '.\MeowPan.Sync',
        '-c', 'Release',
        '-r', 'win-x64',
        '--self-contained', 'true',
        '-p:PublishSingleFile=true',
        '-p:IncludeNativeLibrariesForSelfExtract=true',
        '-p:DebugType=None',
        '-o', '.\publish',
        '--nologo'
    )
    if ($null -ne $fileVersion) {
        $publishArgs += @(
            "-p:Version=$Version",
            "-p:AssemblyVersion=$fileVersion",
            "-p:FileVersion=$fileVersion",
            "-p:InformationalVersion=$Version",
            '-p:IncludeSourceRevisionInInformationalVersion=false'
        )
    }

    & dotnet @publishArgs
    if ($LASTEXITCODE) { throw 'Desktop publish failed' }

    $exePath = '.\publish\MeowPan.Sync.exe'
    if ($null -ne $fileVersion) {
        $versionInfo = (Get-Item -LiteralPath $exePath).VersionInfo
        if ($versionInfo.FileVersion -ne $fileVersion -or $versionInfo.ProductVersion -ne $Version) {
            throw "Desktop version metadata mismatch: FileVersion='$($versionInfo.FileVersion)' (expected '$fileVersion'), ProductVersion='$($versionInfo.ProductVersion)' (expected '$Version')"
        }
    }

    & $exePath --help
    if ($LASTEXITCODE) { throw 'Desktop executable failed to start' }
}
finally { Pop-Location }
