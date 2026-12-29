param(
    [ValidateSet('mock', 'asr')][string]$Mode = 'mock',
    [ValidateRange(1, 10)][int]$Repeats = 3,
    [ValidateRange(2, 3)][int]$Workers = 3,
    [ValidateRange(0.001, 10.0)][double]$MockScale = 0.01,
    [string]$Python = '',
    [string]$Output = ''
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if ([string]::IsNullOrWhiteSpace($Python)) { $Python = Join-Path $root '.venv\Scripts\python.exe' }
if ([string]::IsNullOrWhiteSpace($Output)) { $Output = Join-Path $root "results\experiments\$Mode" }
$go = (Get-Command go -ErrorAction SilentlyContinue)
if ($go) { $goPath = $go.Source } else { $goPath = 'C:\Program Files\Go\bin\go.exe' }
if (-not (Test-Path -LiteralPath $goPath)) { throw 'Go executable not found' }
$buildDir = Join-Path $root '.stage5'
New-Item -ItemType Directory -Force -Path $buildDir | Out-Null
$binary = Join-Path $buildDir 'nir.exe'
$previous = (Get-Location).Path
try {
    Set-Location $root
    & $goPath build -o $binary ./cmd/nir
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed' }
    $algorithms = @('rr', 'least-queue', 'least-workload')
    $failures = 0
    for ($rep = 1; $rep -le $Repeats; $rep++) {
        foreach ($count in 1..$Workers) {
            $runArgs = @('-mode', $Mode, '-workers', "$count", '-algorithm', 'rr', '-manifest', 'experiments/homogeneous.csv', '-output', $Output, '-scenario', 'A', '-repeat', "$rep", '-mock-scale', "$MockScale", '-python', $Python, '-model-cache', '.models')
            if ($Mode -eq 'asr') { $runArgs += '-offline' }
            & $binary @runArgs
            if ($LASTEXITCODE -ne 0) { $failures++ }
        }
        foreach ($scenario in @('B', 'C')) {
            $manifest = if ($scenario -eq 'B') { 'experiments/homogeneous.csv' } else { 'experiments/heterogeneous.csv' }
            foreach ($offset in 0..2) {
                $algorithm = $algorithms[($offset + $rep - 1) % 3]
                $runArgs = @('-mode', $Mode, '-workers', "$Workers", '-algorithm', $algorithm, '-manifest', $manifest, '-output', $Output, '-scenario', $scenario, '-repeat', "$rep", '-mock-scale', "$MockScale", '-python', $Python, '-model-cache', '.models')
                if ($Mode -eq 'asr') { $runArgs += '-offline' }
                & $binary @runArgs
                if ($LASTEXITCODE -ne 0) { $failures++ }
            }
        }
    }
    if ($failures -ne 0) { throw "$failures experiment runs failed; inspect saved errors.json and console output" }
    Write-Output "Completed all experiment runs. Output: $Output"
} finally {
    Set-Location $previous
}
