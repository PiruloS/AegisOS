param(
    [int]$SizeMB = 1536,
    # <repo>\vm\aegis_build_out: the vm folder sits next to the aegis_os repo.
    [string]$OutDir = (Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) "vm\aegis_build_out"),
    [string]$OutputImage = "",
    [string]$OutputISO = "",
    [switch]$SkipBuild,
    [switch]$SkipPack,
    [switch]$WithSamples,
    [switch]$DevSerial,
    [switch]$ISO,
    [switch]$All
)

$ErrorActionPreference = "Stop"
$RootDir = Split-Path -Parent $PSScriptRoot
Push-Location $RootDir
try {
    if (-not $SkipBuild) {
        python build\aegisctl.py --out $OutDir build
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    }
    if (-not $SkipPack) {
        python build\aegisctl.py --out $OutDir pack
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    }

    if (-not $ISO -or $All) {
        $imgArgs = @("build\aegisctl.py", "--out", $OutDir, "image", "--size-mb", "$SizeMB")
        if ($OutputImage -ne "") {
            $imgArgs += @("--img", $OutputImage)
        }
        if ($WithSamples) {
            $imgArgs += "--with-samples"
        }
        if ($DevSerial) {
            $imgArgs += "--dev"
        }
        python @imgArgs
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    }

    if ($ISO -or $All) {
        $isoArgs = @("build\aegisctl.py", "--out", $OutDir, "iso", "--size-mb", "$SizeMB")
        if ($OutputISO -ne "") {
            $isoArgs += @("--iso", $OutputISO)
        }
        if ($WithSamples) {
            $isoArgs += "--with-samples"
        }
        if ($DevSerial) {
            $isoArgs += "--dev"
        }
        python @isoArgs
        exit $LASTEXITCODE
    }
    exit 0
}
finally {
    Pop-Location
}
