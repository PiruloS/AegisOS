<# Corre las pruebas de logica pura (sin Android). Usa solo el JDK. TEMP en .tmp_go dentro del repo. #>
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
$Jdk  = Join-Path $env:JAVA_HOME "bin"   # define JAVA_HOME
$Out  = Join-Path (Split-Path -Parent $Root) ".tmp_go\logic_tests"
Remove-Item -Recurse -Force $Out -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $Out | Out-Null
$S = Join-Path $Root "src\com\aegis\remote"
$files = "Protocol","LanHost","PinFormat","PairLink","ReconnectPolicy","DiscoveryRules","Wol","LatestValue","MouseAccumulator" | % { Join-Path $S "$_.java" }
& "$Jdk\javac.exe" --release 8 -Xlint:-options -encoding UTF-8 -d $Out @files (Join-Path $Root "tests\LogicTests.java")
if ($LASTEXITCODE -ne 0) { throw "javac fallo" }
[Environment]::CurrentDirectory = $Root   # la prueba de colores lee res\
& "$Jdk\java.exe" -cp $Out com.aegis.remote.LogicTests
exit $LASTEXITCODE

