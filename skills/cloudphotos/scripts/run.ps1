# Run the installed CLI or provision a verified release for this Windows user.
$ErrorActionPreference = 'Stop'
$cli = $env:CLOUDPHOTOS_BIN
if (-not $cli) {
    $existing = Get-Command cloudphotos.exe -CommandType Application -ErrorAction SilentlyContinue
    if ($existing) { $cli = $existing.Source }
}
if (-not $cli) {
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    $arch = $arch.ToLowerInvariant()
    if ($arch -notin 'amd64', 'arm64') { throw "Unsupported Windows architecture: $arch" }
    $dir = Join-Path $HOME ".cloudphotos/bin/windows-$arch"
    $cli = Join-Path $dir 'cloudphotos.exe'
    if (-not (Test-Path -LiteralPath $cli -PathType Leaf)) {
        $base = 'https://github.com/longbai/cloudphotos/releases/latest/download'
        $asset = "cloudphotos-windows-$arch.exe"
        [Console]::Error.WriteLine("Installing $asset from GitHub Releases...")
        $null = [IO.Directory]::CreateDirectory($dir)
        $tmp = Join-Path $dir ([IO.Path]::GetRandomFileName())
        $null = [IO.Directory]::CreateDirectory($tmp)
        try {
            $sums = Join-Path $tmp 'SHA256SUMS'
            $file = Join-Path $tmp $asset
            Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile $sums
            Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile $file
            $hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
            if ((Get-Content -LiteralPath $sums) -notcontains "$hash  $asset") {
                throw "SHA-256 verification failed for $asset"
            }
            & $file version | Out-Null
            if ($LASTEXITCODE -ne 0) { throw 'CLI version check failed' }
            if (-not (Test-Path -LiteralPath $cli)) { [IO.File]::Move($file, $cli) }
        } finally {
            Remove-Item -LiteralPath $tmp -Recurse -Force
        }
    }
}
& $cli @args
exit $LASTEXITCODE
