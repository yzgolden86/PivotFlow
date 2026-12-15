[CmdletBinding()]
param(
    [ValidateRange(1, 1000)][int]$Cycles = 1,
    [ValidateRange(1, 3600)][int]$TimeoutSeconds = 300,
    [ValidateRange(0, 86400)][int]$IntervalSeconds = 0,
    [switch]$List,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$temporaryRoot = Join-Path ([IO.Path]::GetTempPath()) ('pivotflow-o08-launch-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($temporaryRoot) | Out-Null
$previousLocation = Get-Location
$savedEnvironment = @{}
$settings = @{
    GOPROXY = 'off'; GOSUMDB = 'off'; GOTOOLCHAIN = 'local'; GOENV = 'off'; GOWORK = 'off'; GOFLAGS = ''; CGO_ENABLED = '0'
    GOTMPDIR = $temporaryRoot
}
try {
    foreach ($name in $settings.Keys) {
        $savedEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
        [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
    }
    Set-Location -LiteralPath $projectRoot
    if ($SelfTest) {
        & go test -tags sonic -mod=readonly ./scripts/o08rehearsal -count=1 -v
    } else {
        $runnerArguments = @('-cycles', "$Cycles", '-timeout', "${TimeoutSeconds}s", '-interval', "${IntervalSeconds}s")
        if ($List) { $runnerArguments += '-list' }
        & go run -mod=readonly ./scripts/o08rehearsal @runnerArguments
    }
    $runnerExit = $LASTEXITCODE
} finally {
    Set-Location -LiteralPath $previousLocation
    foreach ($name in $savedEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $savedEnvironment[$name], 'Process')
    }
}
exit $runnerExit
