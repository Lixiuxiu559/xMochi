#requires -Version 5.1
# xMochi quickstart demo for Windows (PowerShell 5.1+).
# Creates an isolated temporary workspace with its own APPDATA/LOCALAPPDATA/TEMP,
# runs real local checks with the installed xmochi binary, asserts the expected
# executed/reused/violation/fixed results, restores environment variables, and
# removes the temporary workspace.
# Usage (from the repository root): powershell -NoProfile -ExecutionPolicy Bypass -File .\examples\quickstart.ps1
# or with PowerShell 7: pwsh -File .\examples\quickstart.ps1
# Set $env:XMOCHI_DEMO_KEEP = '1' to keep the temporary workspace for inspection.

$ErrorActionPreference = 'Stop'

$cmd = Get-Command -Name xmochi -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if ($null -eq $cmd) {
    [Console]::Error.WriteLine('error: xmochi was not found in PATH; install it first and reopen the terminal or update PATH.')
    exit 1
}
$Xmochi = $cmd.Source
if ([string]::IsNullOrWhiteSpace($Xmochi)) { $Xmochi = $cmd.Definition }
if (-not (Test-Path -LiteralPath $Xmochi -PathType Leaf)) {
    [Console]::Error.WriteLine("error: cannot resolve xmochi executable path: $Xmochi")
    exit 1
}

$OriginalLocation = (Get-Location).Path
$OriginalEnv = @{
    APPDATA = [Environment]::GetEnvironmentVariable('APPDATA', 'Process')
    LOCALAPPDATA = [Environment]::GetEnvironmentVariable('LOCALAPPDATA', 'Process')
    TEMP = [Environment]::GetEnvironmentVariable('TEMP', 'Process')
    TMP = [Environment]::GetEnvironmentVariable('TMP', 'Process')
    XMOCHI_NO_UPDATE_CHECK = [Environment]::GetEnvironmentVariable('XMOCHI_NO_UPDATE_CHECK', 'Process')
}
$DemoRoot = Join-Path ([IO.Path]::GetTempPath()) ('xmochi-quickstart-' + [Guid]::NewGuid().ToString('N'))
$DemoHome = Join-Path $DemoRoot 'home'
$DemoAppData = Join-Path $DemoRoot 'AppData'
$DemoLocalAppData = Join-Path $DemoRoot 'LocalAppData'
$DemoTemp = Join-Path $DemoRoot 'tmp'
$DemoProject = Join-Path $DemoRoot 'project'
$Keep = ($env:XMOCHI_DEMO_KEEP -eq '1')
$ExitCode = 0

function Fail([string]$Message) {
    throw $Message
}
function Assert-True([bool]$Condition, [string]$Message) {
    if (-not $Condition) { Fail $Message }
}

try {
    New-Item -ItemType Directory -Path $DemoRoot -ErrorAction Stop | Out-Null
    New-Item -ItemType Directory -Path $DemoHome, $DemoAppData, $DemoLocalAppData, $DemoTemp, $DemoProject -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $DemoProject 'src'), (Join-Path $DemoProject 'rules'), (Join-Path $DemoProject 'tools'), (Join-Path $DemoProject '.xmochi') -Force | Out-Null

    # Child processes only see the isolated state/cache/temp roots below $DemoRoot.
    $env:APPDATA = $DemoAppData
    $env:LOCALAPPDATA = $DemoLocalAppData
    $env:TEMP = $DemoTemp
    $env:TMP = $DemoTemp
    $env:XMOCHI_NO_UPDATE_CHECK = '1'

    $Utf8 = New-Object -TypeName System.Text.UTF8Encoding -ArgumentList $false
    [IO.File]::WriteAllText((Join-Path $DemoProject 'src\order.txt'), "order 1001: paid=true`naction: apply discount`n", $Utf8)
    [IO.File]::WriteAllText((Join-Path $DemoProject 'rules\rule.txt'), "# refund-guard`nLines containing refund(order) must be guarded by a paid-order check.`n", $Utf8)
    [IO.File]::WriteAllText((Join-Path $DemoProject 'tools\check.ps1'), @'
$ErrorActionPreference = 'Stop'
$lines = @(Get-Content -LiteralPath 'src/order.txt')
$items = @()
for ($i = 0; $i -lt $lines.Count; $i++) {
    $line = [string]$lines[$i]
    $idx = $line.IndexOf('refund(order)', [System.StringComparison]::Ordinal)
    if ($idx -ge 0) {
        $items += '{"path":"src/order.txt","line":' + ($i + 1) + ',"column":' + ($idx + 1) + ',"severity":"error","object":"Order.refund()","anchor":"refund(order)","context":"unconditional","syntaxEvidence":true,"basis":"refund(order) without a paid guard","fix":"guard the refund with a paid-order check or remove the call"}'
    }
}
$json = '{"schema":1,"complete":true,"analysis":"Text","rule":"refund-guard","version":"1","tool":"demo-check@1","environment":[],"covered":["src/order.txt"],"total":' + $items.Count + ',"findings":[' + ($items -join ',') + '],"metrics":[]}'
[Console]::Out.Write($json + [Environment]::NewLine)
if ($items.Count -gt 0) { exit 1 }
exit 0
'@, $Utf8)
    [IO.File]::WriteAllText((Join-Path $DemoProject '.xmochi\project.json'), @'
{
  "schema": 1,
  "project": "demo",
  "target": null,
  "modules": [{"id": "root", "root": ".", "dependsOn": []}],
  "checks": [{
    "id": "refund-guard",
    "module": "root",
    "analysis": "Text",
    "rule": "refund-guard",
    "version": "1",
    "source": "rules/rule.txt",
    "required": true,
    "scope": ["src"],
    "argv": ["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "tools/check.ps1"],
    "inputs": ["rules/rule.txt", "tools/check.ps1"],
    "report": "json-v1",
    "tests": false,
    "findingExits": [1],
    "severity": "error",
    "timeoutSeconds": 30
  }]
}
'@, $Utf8)

    Set-Location -LiteralPath $DemoProject
    $Root = (Get-Location).Path
    $RuleDigest = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $DemoProject 'rules\rule.txt')).Hash.ToLowerInvariant()
    $State = Join-Path $env:APPDATA 'xmochi'
    $Registry = Join-Path $State 'registry\demo'
    [IO.Directory]::CreateDirectory($Registry) | Out-Null
    $Trust = [ordered]@{
        schema = 1
        projects = [ordered]@{
            demo = [ordered]@{
                root = $Root
                producer = 'local-demo'
                profile = 'demo-v1'
                identityVersion = '1'
                checks = [ordered]@{
                    'refund-guard' = [ordered]@{
                        argv = @('powershell.exe', '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', 'tools/check.ps1')
                        tool = 'demo-check@1'
                        adapter = 'json@1'
                        ruleDigest = $RuleDigest
                    }
                }
            }
        }
    }
    [IO.File]::WriteAllText((Join-Path $State 'trust.json'), (($Trust | ConvertTo-Json -Depth 8) + "`n"), $Utf8)
    [IO.File]::WriteAllText((Join-Path $Registry 'local-demo.json'), '{"schema":1,"project":"demo","producer":"local-demo","generation":1,"enabled":true,"checks":["refund-guard"],"profile":"demo-v1","maxAgeSeconds":3600,"revokedRuns":[]}' + "`n", $Utf8)

    Write-Output (& $Xmochi version)

    # 1. First clean check: actually executes the trusted tool.
    $out1 = @(& $Xmochi --json check --full)
    $code1 = $LASTEXITCODE
    $json1 = $out1 -join "`n"
    Assert-True ($code1 -eq 0) "clean check exit=$code1 expected 0; output=$json1"
    $j1 = $json1 | ConvertFrom-Json
    $item1 = @($j1.items)[0]
    $run1 = $j1.run
    Assert-True ($j1.status -eq 'pass') 'clean check status is not pass'
    Assert-True ($j1.exit -eq 0) 'clean check JSON exit is not 0'
    Assert-True ($item1.state -eq 'clean') 'clean check item state is not clean'
    Assert-True ($item1.source -eq 'executed') 'clean check did not execute the tool'
    Assert-True ($item1.childExit -eq 0) 'clean check childExit is not 0'
    Assert-True (-not [string]::IsNullOrWhiteSpace($run1)) 'could not read run id from clean check'
    Write-Output "1. clean check: exit=$code1 status=pass source=executed childExit=0 run=$run1"

    # 2. Same input again: the sealed receipt is legally reused and the tool is not restarted.
    $out2 = @(& $Xmochi --json check --full)
    $code2 = $LASTEXITCODE
    $json2 = $out2 -join "`n"
    Assert-True ($code2 -eq 0) "reuse check exit=$code2 expected 0; output=$json2"
    $j2 = $json2 | ConvertFrom-Json
    $item2 = @($j2.items)[0]
    Assert-True ($j2.status -eq 'pass') 'reuse check status is not pass'
    Assert-True ($j2.exit -eq 0) 'reuse check JSON exit is not 0'
    Assert-True ($item2.state -eq 'clean') 'reuse check item state is not clean'
    Assert-True ($item2.source -eq 'reused') 'same-input check was not reused'
    Assert-True (-not [string]::IsNullOrWhiteSpace([string]$item2.receipt)) 'reused check has no receipt reference'
    Write-Output "2. same input again: exit=$code2 status=pass source=reused receipt=$($item2.receipt)"

    # 3. Add a real violation: the tool executes and exits 1; result is violation/new_error.
    Add-Content -LiteralPath (Join-Path $DemoProject 'src\order.txt') -Value 'refund(order)' -Encoding Ascii
    $out3 = @(& $Xmochi --json check --full)
    $code3 = $LASTEXITCODE
    $json3 = $out3 -join "`n"
    Assert-True ($code3 -eq 1) "violation check exit=$code3 expected 1; output=$json3"
    $j3 = $json3 | ConvertFrom-Json
    $item3 = @($j3.items)[0]
    $issue3 = @($item3.issues)[0]
    Assert-True ($j3.status -eq 'violation') 'violation check status is not violation'
    Assert-True ($j3.exit -eq 1) 'violation check JSON exit is not 1'
    Assert-True ($json3.Contains('"reasons":["new_error"]')) 'violation check reasons are not new_error'
    Assert-True ($item3.state -eq 'findings') 'violation item state is not findings'
    Assert-True ($item3.source -eq 'executed') 'violation check did not execute the tool'
    Assert-True ($item3.childExit -eq 1) 'violation childExit is not 1'
    Assert-True ($item3.reason -eq 'new_error') 'violation item reason is not new_error'
    Assert-True (($item3.counts.existing -eq 0) -and ($item3.counts.new -eq 1) -and ($item3.counts.fixed -eq 0) -and ($item3.counts.uncertain -eq 0)) 'violation counts are unexpected'
    Assert-True (($issue3.path -eq 'src/order.txt') -and ($issue3.line -eq 3) -and ($issue3.column -eq 1)) 'violation location is not src/order.txt:3:1'
    Write-Output "3. violation check: exit=$code3 status=violation reasons=[`"new_error`"] source=executed childExit=1 issue=$($issue3.path):$($issue3.line):$($issue3.column) new=1"

    # 4. Fix the violation with a changed safe sample (order 1002), then recheck the
    #    original run so a new logical input is actually executed rather than reused.
    [IO.File]::WriteAllText((Join-Path $DemoProject 'src\order.txt'), "order 1002: paid=true`naction: apply discount`n", $Utf8)
    $out4 = @(& $Xmochi --json check --recheck $run1)
    $code4 = $LASTEXITCODE
    $json4 = $out4 -join "`n"
    Assert-True ($code4 -eq 0) "fixed recheck exit=$code4 expected 0; output=$json4"
    $j4 = $json4 | ConvertFrom-Json
    $item4 = @($j4.items)[0]
    Assert-True ($j4.status -eq 'pass') 'fixed recheck status is not pass'
    Assert-True ($j4.exit -eq 0) 'fixed recheck JSON exit is not 0'
    Assert-True ($item4.state -eq 'clean') 'fixed recheck item state is not clean'
    Assert-True ($item4.source -eq 'executed') 'fixed recheck did not execute the tool'
    Assert-True ($item4.childExit -eq 0) 'fixed recheck childExit is not 0'
    Write-Output "4. fixed recheck: exit=$code4 status=pass source=executed childExit=0"

    Write-Output 'quickstart passed: clean=executed, same-input=reused, violation=executed, fixed=executed'
}
catch {
    [Console]::Error.WriteLine('quickstart failed: ' + $_.Exception.Message)
    $ExitCode = 1
}
finally {
    try { Set-Location -LiteralPath $OriginalLocation -ErrorAction SilentlyContinue } catch { }
    foreach ($name in $OriginalEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $OriginalEnv[$name], 'Process')
    }
    if ($DemoRoot -and (Test-Path -LiteralPath $DemoRoot)) {
        if ($Keep) {
            Write-Output "kept demo workspace: $DemoRoot"
        } else {
            Get-ChildItem -LiteralPath $DemoRoot -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object {
                try {
                    if (([int]$_.Attributes -band [int][IO.FileAttributes]::ReadOnly) -ne 0) {
                        $_.Attributes = [IO.FileAttributes]([int]$_.Attributes -bxor [int][IO.FileAttributes]::ReadOnly)
                    }
                } catch { }
            }
            Remove-Item -LiteralPath $DemoRoot -Recurse -Force -ErrorAction SilentlyContinue
            if (Test-Path -LiteralPath $DemoRoot) {
                [Console]::Error.WriteLine("warning: could not fully remove $DemoRoot")
                if ($ExitCode -eq 0) { $ExitCode = 1 }
            }
        }
    }
}
exit $ExitCode
