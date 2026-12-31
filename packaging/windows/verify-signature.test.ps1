# No Pester dependency or real certificates/tools: deterministic gate tests.
$ErrorActionPreference = 'Stop'
$verifier = Join-Path $PSScriptRoot 'verify-signature.ps1'
$originalSubject = $env:WINDOWS_SIGNING_SUBJECT
$originalProgramFiles = ${env:ProgramFiles(x86)}
$originalFixture = Get-Variable -Name SignatureGateTestFixture -Scope Global -ErrorAction SilentlyContinue
$originalFixtureValue = $originalFixture.Value
$originalExitCode = Get-Variable -Name LASTEXITCODE -Scope Global -ErrorAction SilentlyContinue
$originalExitCodeValue = $originalExitCode.Value
$script:passed = 0

function Assert-True([bool]$Condition, [string]$Message) {
  if (-not $Condition) { throw $Message }
}

function Reset-Fixture {
  $env:WINDOWS_SIGNING_SUBJECT = 'CN=Approved Publisher, O=Approved Publisher, C=US'
  # Mocks also run from the verifier's child script scope.
  $global:SignatureGateTestFixture = @{
    status = 'Valid'; subject = $env:WINDOWS_SIGNING_SUBJECT; timestamp = $true
    missingFile = ''; missingTool = $false; toolExit = 0; calls = @(); checked = @()
  }
}

function Get-ChildItem {
  param($Path, [switch]$File, $ErrorAction)
  if (-not $global:SignatureGateTestFixture.missingTool) {
    [pscustomobject]@{ FullName = 'Invoke-TestSignTool'; Directory = @{ Parent = @{ Name = '10.0.26100.0' } } }
  }
}
function Test-Path {
  param($LiteralPath, $PathType)
  return $LiteralPath -ne $global:SignatureGateTestFixture.missingFile
}
function Resolve-Path {
  param($LiteralPath)
  [pscustomobject]@{ Path = "C:\qa\$LiteralPath" }
}
function Get-AuthenticodeSignature {
  param($LiteralPath)
  $global:SignatureGateTestFixture.checked += $LiteralPath
  [pscustomobject]@{
    Status = $global:SignatureGateTestFixture.status
    SignerCertificate = [pscustomobject]@{ Subject = $global:SignatureGateTestFixture.subject }
    TimeStamperCertificate = $(if ($global:SignatureGateTestFixture.timestamp) { [pscustomobject]@{ Subject = 'Timestamp Authority' } } else { $null })
  }
}
function Invoke-TestSignTool {
  $global:SignatureGateTestFixture.calls += ,@($args)
  $global:LASTEXITCODE = $global:SignatureGateTestFixture.toolExit
}

function Assert-Rejected([string]$Name, [scriptblock]$Configure, [string]$Message, [int]$ToolCalls = 0) {
  Reset-Fixture
  & $Configure
  $failure = $null
  try { & $verifier -FilePath @('first.exe', 'second.exe') } catch { $failure = $_.Exception.Message }
  Assert-True ($null -ne $failure -and $failure -match $Message) "$Name did not fail as expected: $failure"
  Assert-True ($global:SignatureGateTestFixture.calls.Count -eq $ToolCalls) "$Name invoked SignTool unexpectedly"
  $script:passed++
  Write-Host "PASS $Name"
}

try {
  # The SDK lookup is mocked; give Join-Path a root on non-Windows hosts too.
  if (-not ${env:ProgramFiles(x86)}) { ${env:ProgramFiles(x86)} = [IO.Path]::GetTempPath() }
  Reset-Fixture
  & $verifier -FilePath @('first.exe', 'second.exe')
  Assert-True ($global:SignatureGateTestFixture.checked.Count -eq 2) 'Did not inspect every file signature'
  Assert-True ($global:SignatureGateTestFixture.calls.Count -eq 2) 'Did not verify every file with SignTool'
  foreach ($index in 0..1) {
    $file = @('first.exe', 'second.exe')[$index]
    Assert-True (($global:SignatureGateTestFixture.calls[$index] -join '|') -ceq "verify|/pa|/all|/tw|/v|C:\qa\$file") 'Wrong SignTool policy, warning or file arguments'
  }
  $script:passed++
  Write-Host 'PASS all approved files use the Authenticode policy and timestamp check'

  Assert-Rejected 'missing approved publisher' { $env:WINDOWS_SIGNING_SUBJECT = '' } 'requires WINDOWS_SIGNING_SUBJECT'
  Assert-Rejected 'missing SDK verifier' { $global:SignatureGateTestFixture.missingTool = $true } 'Windows SDK signtool.exe is required'
  Assert-Rejected 'missing release file' { $global:SignatureGateTestFixture.missingFile = 'first.exe' } 'file is missing'
  Assert-Rejected 'unsigned file' { $global:SignatureGateTestFixture.status = 'NotSigned' } 'signature is not valid'
  Assert-Rejected 'invalid signature' { $global:SignatureGateTestFixture.status = 'HashMismatch' } 'signature is not valid'
  Assert-Rejected 'different publisher' { $global:SignatureGateTestFixture.subject = 'CN=Other Publisher' } 'publisher does not match'
  Assert-Rejected 'publisher match is exact' { $global:SignatureGateTestFixture.subject = $global:SignatureGateTestFixture.subject.ToLowerInvariant() } 'publisher does not match'
  Assert-Rejected 'missing timestamp' { $global:SignatureGateTestFixture.timestamp = $false } 'has no timestamp'
  Assert-Rejected 'SignTool failure' { $global:SignatureGateTestFixture.toolExit = 1 } 'verification failed \(exit 1\)' 1
  Assert-Rejected 'SignTool warning' { $global:SignatureGateTestFixture.toolExit = 2 } 'verification failed \(exit 2\)' 1
  Write-Host "$script:passed Windows signature gate tests passed."
} finally {
  $env:WINDOWS_SIGNING_SUBJECT = $originalSubject
  ${env:ProgramFiles(x86)} = $originalProgramFiles
  if ($originalFixture) { $global:SignatureGateTestFixture = $originalFixtureValue }
  else { Remove-Variable -Name SignatureGateTestFixture -Scope Global -ErrorAction SilentlyContinue }
  if ($originalExitCode) { $global:LASTEXITCODE = $originalExitCodeValue }
  else { Remove-Variable -Name LASTEXITCODE -Scope Global -ErrorAction SilentlyContinue }
}
