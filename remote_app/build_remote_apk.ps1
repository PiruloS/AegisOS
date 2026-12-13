<#
.SYNOPSIS
  Compila y firma AegisRemote.apk y deja el resultado en out\AegisRemote.apk.
  Variables de entorno: ANDROID_SDK_ROOT (SDK de Android), JAVA_HOME (JDK),
  Llave de firma: por defecto D:\AegisOS\keys\aegisremote.jks (alias aegisremote) y su clave en aegisremote.pass,
  en la misma carpeta (fuera del repo). Se pueden cambiar con AEGIS_KEYSTORE, AEGIS_KEYSTORE_PASS (la clave) y AEGIS_KEY_ALIAS.
  AEGIS_COPY_ASSETS=1 copia ademas el APK a aegis_os\assets (por defecto NO: lo copia quien arma el ISO).
#>
$ErrorActionPreference = "Stop"

$Root       = Split-Path -Parent $MyInvocation.MyCommand.Path
$SdkRoot    = $env:ANDROID_SDK_ROOT
if (-not $SdkRoot) { throw "Define ANDROID_SDK_ROOT (carpeta del SDK de Android)." }
$BuildTools = Join-Path $SdkRoot "build-tools\36.0.0"
$AndroidJar = Join-Path $SdkRoot "platforms\android-34\android.jar"
if (-not $env:JAVA_HOME) { throw "Define JAVA_HOME (carpeta del JDK)." }
$JdkBin     = Join-Path $env:JAVA_HOME "bin"

$Aapt2     = Join-Path $BuildTools "aapt2.exe"
$D8        = Join-Path $BuildTools "d8.bat"
$Zipalign  = Join-Path $BuildTools "zipalign.exe"
$Apksigner = Join-Path $BuildTools "apksigner.bat"
$Javac     = Join-Path $JdkBin "javac.exe"

$BuildDir = Join-Path $Root "build"
$GenDir   = Join-Path $BuildDir "gen"
$ObjDir   = Join-Path $BuildDir "obj"
$ResFlat  = Join-Path $BuildDir "res_flat"
$DexDir   = Join-Path $BuildDir "dex"
$OutDir   = Join-Path $Root "out"
$Keystore = $env:AEGIS_KEYSTORE
$KeyPass  = $env:AEGIS_KEYSTORE_PASS
$KeyDir   = Join-Path (Split-Path -Parent $PSScriptRoot) "keys"
if (-not $Keystore) { $Keystore = Join-Path $KeyDir "aegisremote.jks" }
if (-not $KeyPass -and (Test-Path (Join-Path $KeyDir "aegisremote.pass"))) { $KeyPass = ([IO.File]::ReadAllText((Join-Path $KeyDir "aegisremote.pass"))).Trim() }
$KeyAlias = if ($env:AEGIS_KEY_ALIAS) { $env:AEGIS_KEY_ALIAS } else { "aegisremote" }
if (-not (Test-Path $Keystore) -or -not $KeyPass) { throw "Falta la llave: $Keystore y su clave (keys\aegisremote.pass o AEGIS_KEYSTORE_PASS)." }

Remove-Item -Recurse -Force $BuildDir -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $GenDir, $ObjDir, $ResFlat, $DexDir, $OutDir | Out-Null

Write-Host "[1/5] Compilando recursos de AegisRemote..."
& $Aapt2 compile --dir (Join-Path $Root "res") -o (Join-Path $ResFlat "res.zip")
if ($LASTEXITCODE -ne 0) { throw "aapt2 compile fallo" }

$UnalignedApk = Join-Path $BuildDir "unaligned.apk"
Write-Host "[2/5] Enlazando recursos y manifest..."
& $Aapt2 link `
    -I $AndroidJar `
    --manifest (Join-Path $Root "AndroidManifest.xml") `
    --java $GenDir `
    --min-sdk-version 23 `
    --target-sdk-version 34 `
    -o $UnalignedApk `
    (Join-Path $ResFlat "res.zip")
if ($LASTEXITCODE -ne 0) { throw "aapt2 link fallo" }

Write-Host "[3/5] Compilando fuentes Java..."
$JavaFiles = @(Get-ChildItem -Path (Join-Path $Root "src"), $GenDir -Recurse -Filter "*.java" | ForEach-Object { $_.FullName })
& $Javac --release 8 -encoding UTF-8 -classpath $AndroidJar -d $ObjDir @JavaFiles
if ($LASTEXITCODE -ne 0) { throw "javac fallo" }

Write-Host "[4/5] Empaquetando DEX y firmando APK..."
$ClassFiles = @(Get-ChildItem -Path $ObjDir -Recurse -Filter "*.class" | ForEach-Object { $_.FullName })
& $D8 --min-api 23 --lib $AndroidJar --output $DexDir @ClassFiles
if ($LASTEXITCODE -ne 0) { throw "d8 fallo" }

$DexApk = Join-Path $BuildDir "with_dex.apk"
Copy-Item $UnalignedApk $DexApk -Force
python -c "
import zipfile, sys
with zipfile.ZipFile(sys.argv[1], 'a', compression=zipfile.ZIP_DEFLATED) as z:
    z.write(sys.argv[2], 'classes.dex')
" $DexApk (Join-Path $DexDir "classes.dex")
if ($LASTEXITCODE -ne 0) { throw "Fallo empaquetando classes.dex" }

$AlignedApk = Join-Path $BuildDir "aligned.apk"
$FinalApk   = Join-Path $OutDir "AegisRemote.apk"
& $Zipalign -f -p 4 $DexApk $AlignedApk
if ($LASTEXITCODE -ne 0) { throw "zipalign fallo" }

# R4-c B-5: the key goes through an environment variable of this process only, never on the command line
$env:AEGIS_APKSIGN_PASS = $KeyPass
try {
    & $Apksigner sign --ks $Keystore --ks-key-alias $KeyAlias --ks-pass env:AEGIS_APKSIGN_PASS --key-pass env:AEGIS_APKSIGN_PASS --out $FinalApk $AlignedApk
} finally {
    Remove-Item Env:\AEGIS_APKSIGN_PASS -ErrorAction SilentlyContinue
}
if ($LASTEXITCODE -ne 0) { throw "apksigner sign fallo" }
& $Apksigner verify --verbose $FinalApk
if ($LASTEXITCODE -ne 0) { throw "apksigner verify fallo" }

# Solo con AEGIS_COPY_ASSETS=1 (el integrador del ISO copia el APK; no se toca por defecto).
$LinuxAssets    = Join-Path (Split-Path -Parent $PSScriptRoot) "aegis_os\assets"
if ($env:AEGIS_COPY_ASSETS -eq "1") {
    New-Item -ItemType Directory -Force -Path $LinuxAssets | Out-Null
    Copy-Item $FinalApk (Join-Path $LinuxAssets "AegisRemote.apk") -Force
}

$Info = Get-Item $FinalApk
Write-Host "[5/5] [OK] AegisRemote.apk ($([math]::Round($Info.Length / 1KB, 1)) KB) en $OutDir"
