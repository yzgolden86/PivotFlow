[CmdletBinding()]
param(
    [string]$Output = '',
    [string]$ServiceBinary = '',
    [string]$CodexBinary = 'codex',
    [string]$ClaudeBinary = 'claude',
    [string]$CodexACP = '',
    [string]$ACPSDK = '',
    [string]$CodexPath = '',
    [string]$ACPScript = '',
    [string]$CaseTimeout = '3m',
    [string]$Cases = ''
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$goCache = Join-Path $projectRoot '.tmp-l02-go-cache'
$goTemp = Join-Path $projectRoot '.tmp-l02-go-tmp'
$launcherRoot = Join-Path $projectRoot '.tmp-l02-launchers'
$launcherId = 'run-{0}-{1}' -f [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ'), ([guid]::NewGuid().ToString('N').Substring(0, 8))
$launcherDirectory = Join-Path $launcherRoot $launcherId
if ([string]::IsNullOrWhiteSpace($CodexACP)) {
    $CodexACP = Join-Path $env:APPDATA 'npm\node_modules\@agentclientprotocol\codex-acp\dist\index.js'
}
if ([string]::IsNullOrWhiteSpace($ACPSDK)) {
    $ACPSDK = Join-Path $env:APPDATA 'npm\node_modules\@agentclientprotocol\codex-acp\node_modules\@agentclientprotocol\sdk\dist\v1\stable\acp.js'
}
if ([string]::IsNullOrWhiteSpace($CodexPath)) {
    $CodexPath = Join-Path $env:APPDATA 'npm\node_modules\@openai\codex\node_modules\@openai\codex-win32-x64\vendor\x86_64-pc-windows-msvc\bin\codex.exe'
}
if ([string]::IsNullOrWhiteSpace($ACPScript)) {
    $ACPScript = Join-Path $projectRoot 'scripts\l02clis\acp-client.mjs'
}

[IO.Directory]::CreateDirectory($launcherDirectory) | Out-Null
[IO.Directory]::CreateDirectory($goCache) | Out-Null
[IO.Directory]::CreateDirectory($goTemp) | Out-Null

$savedEnvironment = @{}
$settings = @{
    GOPROXY = 'off'
    GOSUMDB = 'off'
    GOTOOLCHAIN = 'local'
    GOENV = 'off'
    GOWORK = 'off'
    GOFLAGS = ''
    CGO_ENABLED = '0'
    GOCACHE = $goCache
    GOTMPDIR = $goTemp
}

try {
    foreach ($name in $settings.Keys) {
        $savedEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
        [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
    }

    $runnerName = if ($env:OS -eq 'Windows_NT') { 'l02-cli-matrix.exe' } else { 'l02-cli-matrix' }
    $runnerPath = Join-Path $launcherDirectory $runnerName
    Push-Location -LiteralPath $projectRoot
    try {
        & go build -tags sonic -mod=readonly -trimpath -o $runnerPath ./scripts/l02clis
        if ($LASTEXITCODE -ne 0) {
            throw "Failed to build L02 CLI matrix runner (exit $LASTEXITCODE)."
        }

        $runnerArguments = @()
        if (-not [string]::IsNullOrWhiteSpace($Output)) {
            $runnerArguments += @('-output', $Output)
        }
        if (-not [string]::IsNullOrWhiteSpace($ServiceBinary)) {
            $runnerArguments += @('-service-binary', $ServiceBinary)
        }
        if (-not [string]::IsNullOrWhiteSpace($CodexBinary)) {
            $runnerArguments += @('-codex', $CodexBinary)
        }
        if (-not [string]::IsNullOrWhiteSpace($ClaudeBinary)) {
            $runnerArguments += @('-claude', $ClaudeBinary)
        }
        if (-not [string]::IsNullOrWhiteSpace($CodexACP)) {
            $runnerArguments += @('-codex-acp', $CodexACP)
        }
        if (-not [string]::IsNullOrWhiteSpace($ACPSDK)) {
            $runnerArguments += @('-acp-sdk', $ACPSDK)
        }
        if (-not [string]::IsNullOrWhiteSpace($CodexPath)) {
            $runnerArguments += @('-codex-path', $CodexPath)
        }
        if (-not [string]::IsNullOrWhiteSpace($ACPScript)) {
            $runnerArguments += @('-acp-script', $ACPScript)
        }
        if (-not [string]::IsNullOrWhiteSpace($CaseTimeout)) {
            $runnerArguments += @('-case-timeout', $CaseTimeout)
        }
        if (-not [string]::IsNullOrWhiteSpace($Cases)) {
            $runnerArguments += @('-cases', $Cases)
        }

        & $runnerPath @runnerArguments
        exit $LASTEXITCODE
    } finally {
        Pop-Location
    }
} finally {
    foreach ($name in $savedEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $savedEnvironment[$name], 'Process')
    }
}
