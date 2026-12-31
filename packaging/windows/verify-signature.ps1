# Trusted-release gate only. Call before executing or publishing each installer
# and each installed first-party executable. This script never signs a file.
[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [ValidateNotNullOrEmpty()]
  [string[]]$FilePath
)

$ErrorActionPreference = 'Stop'
$expectedSubject = $env:WINDOWS_SIGNING_SUBJECT
if ([string]::IsNullOrWhiteSpace($expectedSubject)) {
  throw 'Trusted Windows signing requires WINDOWS_SIGNING_SUBJECT for the approved publisher'
}

# Use the Windows SDK tool, never another program named signtool on PATH.
$sdk = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits/10/bin/*/x64/signtool.exe'
$signTool = Get-ChildItem -Path $sdk -File -ErrorAction SilentlyContinue |
  Sort-Object { [version]$_.Directory.Parent.Name } -Descending |
  Select-Object -First 1
if (-not $signTool) { throw 'Microsoft Windows SDK signtool.exe is required for trusted release verification' }

foreach ($file in $FilePath) {
  if ([string]::IsNullOrWhiteSpace($file) -or -not (Test-Path -LiteralPath $file -PathType Leaf)) {
    throw "Signed release file is missing: $file"
  }
  $resolved = (Resolve-Path -LiteralPath $file).Path
  $signature = Get-AuthenticodeSignature -LiteralPath $resolved
  if ($signature.Status.ToString() -cne 'Valid') { throw "Authenticode signature is not valid: $resolved" }
  if ($signature.SignerCertificate.Subject -cne $expectedSubject) {
    throw "Authenticode publisher does not match WINDOWS_SIGNING_SUBJECT: $resolved"
  }
  if (-not $signature.TimeStamperCertificate) { throw "Authenticode signature has no timestamp: $resolved" }
  & $signTool.FullName verify /pa /all /tw /v $resolved
  if ($LASTEXITCODE -ne 0) { throw "SignTool verification failed (exit $LASTEXITCODE): $resolved" }
}
Write-Host "Trusted Windows signatures verified for $($FilePath.Count) file(s)."
