# Tests for mayor-setup.ps1 against a temp home and a temp planning root; the real ~/.claude is never touched.
# Usage: pwsh -NoProfile -File mayor-setup.tests.ps1 [-Script <path>]
param([string]$Script = (Join-Path $PSScriptRoot '../mayor-setup.ps1'))

$script:failed = 0
$script:checks = 0

function Check([string]$name, [bool]$ok) {
    $script:checks++
    if ($ok) { "ok    $name" } else { $script:failed++; "FAIL  $name" }
}

function New-Sandbox {
    $dir = Join-Path ([IO.Path]::GetTempPath()) ('mayor-setup-test-' + [guid]::NewGuid())
    New-Item -ItemType Directory $dir | Out-Null
    [pscustomobject]@{ Dir = $dir; Home = (Join-Path $dir 'home'); Root = (Join-Path $dir 'root') }
}

function Invoke-Setup($sandbox, [string]$action, [string[]]$extra = @()) {
    $out = pwsh -NoProfile -File $Script -Action $action -ClaudeHome $sandbox.Home -Root $sandbox.Root @extra *>&1
    [pscustomobject]@{ Code = $LASTEXITCODE; Text = ($out | Out-String) }
}

function Read-Json([string]$path) { Get-Content $path -Raw | ConvertFrom-Json }

function Get-JplanEntries($settings, [string]$event) {
    @($settings.hooks.$event | Where-Object { @($_.hooks | Where-Object { $_.command -match 'jplan" hook$' }).Count })
}

function Write-Settings($sandbox) {
    New-Item -ItemType Directory -Force $sandbox.Home | Out-Null
    @{
        model = 'sonnet'
        statusLine = @{ type = 'command'; command = 'status.ps1' }
        hooks = @{
            PreToolUse = @(@{ matcher = 'Bash'; hooks = @(@{ type = 'command'; command = 'pwsh -File guard.ps1' }) })
            Stop = @(@{ hooks = @(@{ type = 'command'; command = 'other-stop' }) })
        }
    } | ConvertTo-Json -Depth 10 | Set-Content (Join-Path $sandbox.Home 'settings.json') -Encoding utf8
}

$fast = @('-SkipBuild', '-SkipSchedule')
$sandboxes = @()

$s = New-Sandbox; $sandboxes += $s
Write-Settings $s
$original = Get-Content (Join-Path $s.Home 'settings.json') -Raw
$first = Invoke-Setup $s install $fast
Check 'install exits 0' ($first.Code -eq 0)
$second = Invoke-Setup $s install $fast
Check 'second install exits 0' ($second.Code -eq 0)
$settings = Read-Json (Join-Path $s.Home 'settings.json')
Check 'install twice leaves one SessionStart entry' ((Get-JplanEntries $settings 'SessionStart').Count -eq 1)
Check 'install twice leaves one Stop entry' ((Get-JplanEntries $settings 'Stop').Count -eq 1)
Check 'SessionStart matcher is startup|resume' ((Get-JplanEntries $settings 'SessionStart')[0].matcher -eq 'startup|resume')
$expectedCommand = '"' + ($s.Home -replace '\\', '/') + '/bin/jplan" hook'
Check 'hook command is the quoted installed jplan' ((Get-JplanEntries $settings 'Stop')[0].hooks[0].command -eq $expectedCommand)
Check 'other keys are kept' ($settings.model -eq 'sonnet' -and $settings.statusLine.command -eq 'status.ps1')
Check 'the other Stop hook is kept' (@($settings.hooks.Stop | Where-Object { $_.hooks[0].command -eq 'other-stop' }).Count -eq 1)
Check 'PreToolUse hooks are untouched' ($settings.hooks.PreToolUse.Count -eq 1 -and $settings.hooks.PreToolUse[0].hooks[0].command -eq 'pwsh -File guard.ps1')
Check 'settings.json is backed up once, unchanged' ((Get-Content (Join-Path $s.Home 'backups/jmayor/settings.json') -Raw) -eq $original)
Check 'claude/mayor is copied' ((Test-Path (Join-Path $s.Home 'mayor/config.template.json')) -and (Test-Path (Join-Path $s.Home 'mayor/mayor-setup.ps1')))

$configPath = Join-Path $s.Root '_mayor/config.json'
$config = Read-Json $configPath
Check 'config is created disabled with the t3 runner' ($config.enabled -eq $false -and $config.runner -eq 't3' -and $config.link -eq $true)
Check 'orphanSince is stamped at install' ([datetimeoffset]::Parse($config.orphanSince) -gt [datetimeoffset]::UtcNow.AddMinutes(-5))
Check 'the Mayor folder exists' (Test-Path (Join-Path $s.Root '_mayor/run'))
$stamp = $config.orphanSince

Invoke-Setup $s install ($fast + '-Runner', 'claude') | Out-Null
$config = Read-Json $configPath
Check '-Runner is written to the config' ($config.runner -eq 'claude')
Check 'a re-install keeps orphanSince and enabled' ($config.orphanSince -eq $stamp -and $config.enabled -eq $false)
Invoke-Setup $s install $fast | Out-Null
Check 'a re-install without -Runner keeps the runner' ((Read-Json $configPath).runner -eq 'claude')

$config.enabled = $true
$config | ConvertTo-Json -Depth 5 | Set-Content $configPath -Encoding utf8
$status = Invoke-Setup $s status $fast
Check 'status exits 0' ($status.Code -eq 0)
Check 'status reports config and runner' ($status.Text -match 'enabled=True' -and $status.Text -match 'runner: claude')
Check 'status reports both hooks' ($status.Text -match 'hook SessionStart: registered' -and $status.Text -match 'hook Stop: registered')
Check 'status reports a missing guard file and no jplan' ($status.Text -match 'guard file: missing' -and $status.Text -match 'jplan knows hook: no')

$removed = Invoke-Setup $s remove $fast
Check 'remove exits 0' ($removed.Code -eq 0)
$settings = Read-Json (Join-Path $s.Home 'settings.json')
Check 'remove strips the jplan hook entries' ((Get-JplanEntries $settings 'SessionStart').Count -eq 0 -and (Get-JplanEntries $settings 'Stop').Count -eq 0)
Check 'remove drops the emptied SessionStart key' (@($settings.hooks.PSObject.Properties.Name) -notcontains 'SessionStart')
Check 'remove keeps the other hooks and keys' ($settings.model -eq 'sonnet' -and $settings.hooks.PreToolUse.Count -eq 1 -and @($settings.hooks.Stop).Count -eq 1)
Check 'remove deletes the installed mayor folder' (-not (Test-Path (Join-Path $s.Home 'mayor')))
Check 'remove sets enabled to false and keeps the data' ((Read-Json $configPath).enabled -eq $false -and (Test-Path (Join-Path $s.Root '_mayor')))
Check 'remove twice is harmless' ((Invoke-Setup $s remove $fast).Code -eq 0)

$s = New-Sandbox; $sandboxes += $s
Invoke-Setup $s install $fast | Out-Null
Invoke-Setup $s remove $fast | Out-Null
Check 'remove leaves no hooks key in a settings file install created' (@((Read-Json (Join-Path $s.Home 'settings.json')).PSObject.Properties.Name) -notcontains 'hooks')

$s = New-Sandbox; $sandboxes += $s
$dry = Invoke-Setup $s install ('-WhatIf')
Check '-WhatIf install exits 0' ($dry.Code -eq 0)
Check '-WhatIf install writes nothing' (-not (Test-Path $s.Home) -and -not (Test-Path $s.Root))

$s = New-Sandbox; $sandboxes += $s
New-Item -ItemType Directory -Force (Join-Path $s.Home 'bin') | Out-Null
$jplanName = if ($IsWindows) { 'jplan.exe' } else { 'jplan' }
$installed = Join-Path $s.Home "bin/$jplanName"
Copy-Item (Get-Command hostname).Source $installed
$previous = [IO.File]::ReadAllBytes($installed)
$built = Invoke-Setup $s install @('-SkipSchedule')
Check 'install with a build exits 0' ($built.Code -eq 0)
Check 'the build replaced the previous jplan' ((Compare-Object $previous ([IO.File]::ReadAllBytes($installed)) -SyncWindow 0).Count -gt 0)
$backup = Join-Path $s.Home "backups/jmayor/$jplanName"
Check 'the previous jplan is backed up' ((Test-Path $backup) -and (Compare-Object $previous ([IO.File]::ReadAllBytes($backup)) -SyncWindow 0).Count -eq 0)
Invoke-Setup $s install @('-SkipSchedule') | Out-Null
Check 'a second build does not overwrite the backup' ((Compare-Object $previous ([IO.File]::ReadAllBytes($backup)) -SyncWindow 0).Count -eq 0)
$status = Invoke-Setup $s status @('-SkipSchedule')
Check 'status says the installed jplan knows hook' ($status.Text -match 'jplan knows hook: yes')
Check 'status reports a p95 for 20 hook calls' ($status.Text -match 'p95 of 20 calls: \d+ ms')
Invoke-Setup $s remove @('-SkipSchedule') | Out-Null
Check 'remove restores the previous jplan' ((Compare-Object $previous ([IO.File]::ReadAllBytes($installed)) -SyncWindow 0).Count -eq 0)

$sandboxes | ForEach-Object { Remove-Item $_.Dir -Recurse -Force -ErrorAction SilentlyContinue }
"--- $script:checks checks, $script:failed failed"
exit $script:failed
