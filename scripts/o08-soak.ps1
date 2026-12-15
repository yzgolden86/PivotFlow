[CmdletBinding()]
param(
    [switch]$Foreground,
    [switch]$Background,
    [switch]$Status,
    [switch]$List,
    [string]$Duration = '72h',
    [string]$SampleInterval = '1m',
    [string]$LoadInterval = '15s',
    [string]$Output = '',
    [string]$ServiceBinary = '',
    [int64]$MinFreeBytes = 1073741824,
    [int64]$MaxDataBytes = 4294967296
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$launcherRoot = Join-Path $projectRoot '.tmp-o08-launchers'
$goCache = Join-Path $projectRoot '.tmp-o08-go-cache'
$goTemp = Join-Path $projectRoot '.tmp-o08-go-tmp'
$selectedModes = @(@($Foreground, $Background, $Status, $List) | Where-Object { $_ })
if ($selectedModes.Count -gt 1) {
    throw 'Choose only one of -Foreground, -Background, -Status, or -List.'
}

function Resolve-OutputPath {
    param([string]$Requested, [DateTime]$Now)
    if ([string]::IsNullOrWhiteSpace($Requested)) {
        return Join-Path $projectRoot ('docs/research/{0}/o08-soak/run-{1}' -f
            $Now.ToString('yyyy-MM-dd'), $Now.ToString('yyyyMMddTHHmmssZ'))
    }
    if ([IO.Path]::IsPathRooted($Requested)) {
        return [IO.Path]::GetFullPath($Requested)
    }
    return [IO.Path]::GetFullPath((Join-Path $projectRoot $Requested))
}

function Show-RunStatus {
    param([string]$RequestedOutput)
    $statePath = $null
    if (-not [string]::IsNullOrWhiteSpace($RequestedOutput)) {
        $candidate = Resolve-OutputPath -Requested $RequestedOutput -Now ([DateTime]::UtcNow)
        if (Test-Path -LiteralPath $candidate -PathType Container) {
            $reportPath = Join-Path $candidate 'report.json'
            $statePath = if (Test-Path -LiteralPath $reportPath -PathType Leaf) {
                $reportPath
            } else {
                Join-Path $candidate 'state.json'
            }
        } else {
            $statePath = $candidate
        }
    } else {
        $latest = Get-ChildItem -LiteralPath (Join-Path $projectRoot 'docs/research') -Recurse -File -Filter 'state.json' -ErrorAction SilentlyContinue |
            Where-Object { $_.FullName -match '[\\/]o08-soak[\\/]run-' } |
            Sort-Object LastWriteTimeUtc -Descending |
            Select-Object -First 1
        if ($null -eq $latest) {
            throw 'No O08 soak run was found.'
        }
        $reportPath = Join-Path $latest.Directory.FullName 'report.json'
        $statePath = if (Test-Path -LiteralPath $reportPath -PathType Leaf) {
            $reportPath
        } else {
            $latest.FullName
        }
    }
    if (-not (Test-Path -LiteralPath $statePath -PathType Leaf)) {
        throw "O08 soak state file was not found: $statePath"
    }
    $runDirectory = Split-Path -Parent $statePath
    Write-Output "O08_SOAK_OUTPUT=$runDirectory"
    $launchers = Get-ChildItem -LiteralPath $launcherRoot -Recurse -File -Filter 'launcher.json' -ErrorAction SilentlyContinue |
        ForEach-Object {
            try {
                $value = Get-Content -Raw -LiteralPath $_.FullName | ConvertFrom-Json
                if ([IO.Path]::GetFullPath($value.output) -eq [IO.Path]::GetFullPath($runDirectory)) {
                    $value | Add-Member -NotePropertyName launcher_file -NotePropertyValue $_.FullName -PassThru
                }
            } catch {
                $null
            }
        } |
        Sort-Object started_at_utc -Descending |
        Select-Object -First 1
    if ($null -ne $launchers) {
        Write-Output "O08_RUNNER_PID=$($launchers.runner_pid)"
        Write-Output "O08_LAUNCHER_FILE=$($launchers.launcher_file)"
    }
    Push-Location -LiteralPath $projectRoot
    try {
        & go run -p 2 -tags sonic -mod=readonly ./scripts/o08soak -status $statePath
    } finally {
        Pop-Location
    }
}

$utcNow = [DateTime]::UtcNow
$runOutput = Resolve-OutputPath -Requested $Output -Now $utcNow
$launcherId = 'run-{0}-{1}' -f $utcNow.ToString('yyyyMMddTHHmmssZ'), ([guid]::NewGuid().ToString('N').Substring(0, 8))
$launcherDirectory = Join-Path $launcherRoot $launcherId
if (-not $Status) {
    [IO.Directory]::CreateDirectory($launcherDirectory) | Out-Null
}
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

    if ($Status) {
        Show-RunStatus -RequestedOutput $Output
        exit $LASTEXITCODE
    }

    $runnerName = if ($env:OS -eq 'Windows_NT') { 'o08-soak.exe' } else { 'o08-soak' }
    $runnerPath = Join-Path $launcherDirectory $runnerName
    Push-Location -LiteralPath $projectRoot
    try {
        & go build -tags sonic -mod=readonly -trimpath -o $runnerPath ./scripts/o08soak
        if ($LASTEXITCODE -ne 0) {
            throw "Failed to build O08 soak runner (exit $LASTEXITCODE)."
        }
    } finally {
        Pop-Location
    }

    $runnerArguments = @(
        '-duration', $Duration,
        '-sample-interval', $SampleInterval,
        '-load-interval', $LoadInterval,
        '-output', $runOutput,
        '-min-free-bytes', "$MinFreeBytes",
        '-max-data-bytes', "$MaxDataBytes"
    )
    if (-not [string]::IsNullOrWhiteSpace($ServiceBinary)) {
        $runnerArguments += @('-service-binary', [IO.Path]::GetFullPath($ServiceBinary))
    }
    if ($List) {
        & $runnerPath '-list'
        if ($LASTEXITCODE -ne 0) {
            throw "O08 soak contract listing failed (exit $LASTEXITCODE)."
        }
        exit 0
    }

    if ($Background) {
        $stdoutPath = Join-Path $launcherDirectory 'runner.stdout.log'
        $stderrPath = Join-Path $launcherDirectory 'runner.stderr.log'
        $identityPath = Join-Path $launcherDirectory 'process.json'
        & $runnerPath '--launch-detached' '-record' $identityPath '-stdout' $stdoutPath `
            '-stderr' $stderrPath '-directory' $projectRoot '--' @runnerArguments
        if ($LASTEXITCODE -ne 0) {
            throw "Detached O08 soak launch failed (exit $LASTEXITCODE)."
        }
        $identity = Get-Content -Raw -LiteralPath $identityPath | ConvertFrom-Json
        Start-Sleep -Milliseconds 750
        $process = Get-Process -Id ([int]$identity.pid) -ErrorAction SilentlyContinue
        $expectedStart = ([DateTime]$identity.started_at).ToUniversalTime()
        if ($null -eq $process -or $process.HasExited -or
            ($env:OS -eq 'Windows_NT' -and $process.StartTime.ToUniversalTime() -ne $expectedStart) -or
            ($env:OS -ne 'Windows_NT' -and [Math]::Abs(($process.StartTime.ToUniversalTime() - $expectedStart).TotalSeconds) -ge 1)) {
            $errorText = Get-Content -Raw -LiteralPath $stderrPath -ErrorAction SilentlyContinue
            throw "O08 soak runner exited immediately or changed identity: $errorText"
        }
        $launcherState = [ordered]@{
            version = 2
            launcher_id = $launcherId
            started_at_utc = $utcNow.ToString('o')
            runner_pid = $process.Id
            runner_started_at_utc = $identity.started_at
            runner_in_job = $identity.in_job
            detached_from_launcher_job = if ($identity.in_job -eq $false) { $true } else { $null }
            runner_path = $runnerPath
            runner_sha256 = (Get-FileHash -Algorithm SHA256 -LiteralPath $runnerPath).Hash.ToLowerInvariant()
            output = $runOutput
            duration = $Duration
            sample_interval = $SampleInterval
            load_interval = $LoadInterval
            stdout = $stdoutPath
            stderr = $stderrPath
        }
        $launcherPath = Join-Path $launcherDirectory 'launcher.json'
        $launcherState | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $launcherPath -Encoding utf8NoBOM
        Write-Output "O08_LAUNCHER_FILE=$launcherPath"
        Write-Output "O08_SOAK_OUTPUT=$runOutput"
        Write-Output "O08_RUNNER_PID=$($process.Id)"
        exit 0
    }

    & $runnerPath @runnerArguments
    exit $LASTEXITCODE
} finally {
    foreach ($name in $savedEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $savedEnvironment[$name], 'Process')
    }
}
