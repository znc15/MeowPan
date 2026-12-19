$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    dotnet publish .\MeowPan.Sync -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -p:DebugType=None -o .\publish --nologo
    if ($LASTEXITCODE) { throw 'Desktop publish failed' }
    & .\publish\MeowPan.Sync.exe --help
    if ($LASTEXITCODE) { throw 'Desktop executable failed to start' }
}
finally { Pop-Location }
