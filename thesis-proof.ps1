# Proofread a LaTeX thesis on Windows:  .\thesis-proof.ps1 [options] path\to\latex-folder
$ErrorActionPreference = 'Stop'
# Named after the source, so that an updated copy sets itself up again.
$files = @("$PSScriptRoot\Dockerfile", "$PSScriptRoot\go.mod", "$PSScriptRoot\go.sum") + (Get-ChildItem "$PSScriptRoot\cmd\*\*.go" | Sort-Object Name).FullName
$image = 'thesis-proof:' + (Get-FileHash -Algorithm SHA256 -InputStream ([IO.MemoryStream]::new([Text.Encoding]::UTF8.GetBytes((($files | Get-FileHash).Hash -join ''))))).Hash.Substring(0, 12).ToLower()
function Stop-With($text) { Write-Host $text; exit 2 }

if ($args.Count -eq 0) { Stop-With 'Usage: .\thesis-proof.ps1 [options] <latex folder>' }
if (-not (Test-Path -PathType Container $args[-1])) { Stop-With "The last argument must be your LaTeX folder: $($args[-1])" }
docker info *> $null
if ($LASTEXITCODE -ne 0) { Stop-With 'Docker is not running. Start it, or install it from https://docs.docker.com/get-docker/' }
docker image inspect $image *> $null
if ($LASTEXITCODE -ne 0) {
  Write-Host 'Setting up. This happens once and takes a few minutes.'
  docker build -q -t $image $PSScriptRoot | Out-Null
  if ($LASTEXITCODE -ne 0) { exit 1 }
}
$token = $env:CLAUDE_CODE_OAUTH_TOKEN -or $env:ANTHROPIC_API_KEY
if (-not $token -and -not ($args -contains '--dry-run')) {
  if (Get-Command claude -ErrorAction SilentlyContinue) { claude auth status *> $null } else { $global:LASTEXITCODE = 1 }
  if ($LASTEXITCODE -ne 0) { Stop-With 'Sign in to Claude Code first (run: claude), or set CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY.' }
}

if ($token -and -not ($args -contains '--dry-run')) {
  # Everything, Claude Code included, runs in the container.
  $src = (Resolve-Path $args[-1]).Path.TrimEnd('\')
  $name = Split-Path -Leaf $src
  $out = "$src-proofread-$(Get-Date -Format yyyyMMdd-HHmmss)"
  New-Item -ItemType Directory $out | Out-Null
  $options = @($args | Select-Object -SkipLast 1)
  $mounts = @()
  $i = [array]::IndexOf($options, '--data')
  if ($i -ge 0) { $mounts = @('-v', "$((Resolve-Path $options[$i + 1]).Path):/data:ro"); $options[$i + 1] = '/data' }
  docker run --rm --init -it --cap-drop ALL --security-opt no-new-privileges -e CLAUDE_CODE_OAUTH_TOKEN -e ANTHROPIC_API_KEY `
    -e "THESIS_PROOF_SHOW=$out" @mounts -v "${src}:/thesis/${name}:ro" -v "${out}:/results" $image --out /results @options "/thesis/$name"
  exit $LASTEXITCODE
}

# Claude Code is signed in on this computer: use it directly; only LaTeX runs in the container.
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$cache = Join-Path $env:LOCALAPPDATA 'thesis-proof'
New-Item -ItemType Directory -Force (Join-Path $cache 'tmp') | Out-Null
$program = Join-Path $cache 'thesis-proof.exe'
$box = docker create $image
docker cp "${box}:/native/windows-$arch" $program | Out-Null
docker rm $box | Out-Null
$env:TMP = $env:TEMP = Join-Path $cache 'tmp'
$env:THESIS_PROOF_IMAGE = $image
& $program @args
exit $LASTEXITCODE
