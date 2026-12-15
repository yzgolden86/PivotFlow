param(
    [string]$Root = (Split-Path -Parent $PSScriptRoot)
)

$ErrorActionPreference = 'Stop'
function Get-ProjectMarkdownFile([string]$Directory) {
    foreach ($entry in Get-ChildItem -LiteralPath $Directory -Force) {
        if ($entry.Name -match '^(node_modules|\.git|\.superpowers|\.tmp-.+)$') { continue }
        if (-not $entry.PSIsContainer) {
            if ($entry.Name -like '*.md') { $entry }
            continue
        }
        if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
        $relative = [IO.Path]::GetRelativePath($Root, $entry.FullName).Replace('\', '/')
        if ($relative -match '^docs/research/[^/]+/sources$' -or
            $relative -match '^docs/research/(?:[^/]+/)*cases$') { continue }
        Get-ProjectMarkdownFile $entry.FullName
    }
}
$markdownFiles = @(Get-ProjectMarkdownFile $Root)
$missing = [System.Collections.Generic.List[string]]::new()
$localOnly = [System.Collections.Generic.List[string]]::new()
$legacy = [System.Collections.Generic.List[string]]::new()

foreach ($file in $markdownFiles) {
    $content = Get-Content -LiteralPath $file.FullName -Raw
    foreach ($match in [regex]::Matches($content, '!?(?:\[[^\]]*\])\(([^)]+)\)')) {
        $target = $match.Groups[1].Value.Trim().Trim('<', '>')
        if ($target -match '^(https?:|mailto:|#)') { continue }
        $pathOnly = ($target -split '#', 2)[0]
        if ([string]::IsNullOrWhiteSpace($pathOnly)) { continue }
        $decoded = [Uri]::UnescapeDataString($pathOnly)
        $resolved = Join-Path -Path $file.DirectoryName -ChildPath $decoded
        if (-not (Test-Path -LiteralPath $resolved)) {
            $relative = [IO.Path]::GetRelativePath($Root, $file.FullName)
            if ($decoded.Replace('\', '/') -match '(^|/)\.tmp-[^/]+(/|$)') {
                $localOnly.Add("${relative}: $target")
            } else {
                $missing.Add("${relative}: $target")
            }
        }
    }
    $legacyCheckContent = $content
    if ($file.Name -in @('README.md', 'README.zh-CN.md')) {
        $legacyCheckContent = $legacyCheckContent -replace '(?ms)^## (?:Acknowledgements|致谢)\s*$.*\z', ''
    }
    if ($legacyCheckContent -match 'images/pivotflow|pivotflow-dashboard|pivotflow-logs') {
        $legacy.Add([IO.Path]::GetRelativePath($Root, $file.FullName))
    }
}

if ($missing.Count -gt 0) {
    Write-Error ("Missing local documentation targets:`n" + ($missing -join "`n"))
}
if ($legacy.Count -gt 0) {
    Write-Error ("Legacy product documentation references remain:`n" + ($legacy -join "`n"))
}

if ($localOnly.Count -gt 0) {
    Write-Output "Skipped $($localOnly.Count) local-only .tmp-* documentation links."
}
Write-Output "Validated $($markdownFiles.Count) project Markdown files: local links and images resolve."
