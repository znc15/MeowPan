$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$oldTest = $env:MEOWPAN_DESKTOP_TEST
try {
    dotnet build .\MeowPan.Sync.Tests -c Release --nologo
    if ($LASTEXITCODE) { throw 'Desktop test build failed' }
    $env:MEOWPAN_DESKTOP_TEST = (Resolve-Path '.\MeowPan.Sync.Tests\bin\Release\net8.0-windows\MeowPan.Sync.Tests.exe').Path
    Set-Location ..\server
    go test ./internal/files -run '^TestSync(ChangesAndConditionalWrites|CursorPages|WindowsDesktop)$' -count=1 -v -timeout 120s
    if ($LASTEXITCODE) { throw 'Sync integration tests failed' }
}
finally {
    $env:MEOWPAN_DESKTOP_TEST = $oldTest
    Pop-Location
}
