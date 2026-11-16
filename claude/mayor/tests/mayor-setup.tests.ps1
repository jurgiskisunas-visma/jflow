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

$jmayorName = if ($IsWindows) { 'jmayor.exe' } else { 'jmayor' }
$jplanName = if ($IsWindows) { 'jplan.exe' } else { 'jplan' }

function Get-HookCommand($sandbox) { ($sandbox.Home -replace '\\', '/') + "/bin/$jmayorName hook" }

function Get-MayorEntries($settings, [string]$event) {
    @($settings.hooks.$event | Where-Object { @($_.hooks | Where-Object { $_.command -match 'jmayor(\.exe)? hook$' }).Count })
}

function Get-OldJplanEntries($settings, [string]$event) {
    @($settings.hooks.$event | Where-Object { @($_.hooks | Where-Object { $_.command -match 'jplan"? hook$' }).Count })
}

function Write-Settings($sandbox) {
    New-Item -ItemType Directory -Force $sandbox.Home | Out-Null
    $old = '"' + ($sandbox.Home -replace '\\', '/') + '/bin/jplan" hook'
    @{
        model = 'sonnet'
        statusLine = @{ type = 'command'; command = 'status.ps1' }
        hooks = @{
            PreToolUse = @(@{ matcher = 'Bash'; hooks = @(@{ type = 'command'; command = 'pwsh -File guard.ps1' }) })
            SessionStart = @(@{ matcher = 'startup|resume'; hooks = @(@{ type = 'command'; command = $old }) })
            Stop = @(@{ hooks = @(@{ type = 'command'; command = 'other-stop' }) }, @{ hooks = @(@{ type = 'command'; command = $old }) })
        }
    } | ConvertTo-Json -Depth 10 | Set-Content (Join-Path $sandbox.Home 'settings.json') -Encoding utf8
}

function New-OldJplan {
    $dir = Join-Path ([IO.Path]::GetTempPath()) ('old-jplan-' + [guid]::NewGuid())
    New-Item -ItemType Directory $dir | Out-Null
    Set-Content (Join-Path $dir 'go.mod') "module oldjplan`n`ngo 1.22"
    Set-Content (Join-Path $dir 'main.go') "package main`n`nimport (`"fmt`"; `"os`")`n`nfunc main() {`n`tfmt.Fprintf(os.Stderr, `"jplan: unknown command %q; run jplan help\n`", os.Args[1])`n`tos.Exit(1)`n}"
    $go = (Get-Command go -ErrorAction SilentlyContinue)?.Source ?? 'C:\Program Files\Go\bin\go.exe'
    $exe = Join-Path $dir ($IsWindows ? 'jplan.exe' : 'jplan')
    & $go build -C $dir -o $exe . | Out-Null
    $exe
}

$fast = @('-SkipBuild', '-SkipSchedule')
$sandboxes = @()
$oldJplan = New-OldJplan
$sandboxes += [pscustomobject]@{ Dir = (Split-Path $oldJplan) }

$s = New-Sandbox; $sandboxes += $s
Write-Settings $s
$original = Get-Content (Join-Path $s.Home 'settings.json') -Raw
$first = Invoke-Setup $s install $fast
Check 'install exits 0' ($first.Code -eq 0)
$second = Invoke-Setup $s install $fast
Check 'second install exits 0' ($second.Code -eq 0)
$settings = Read-Json (Join-Path $s.Home 'settings.json')
Check 'install twice leaves one SessionStart entry' ((Get-MayorEntries $settings 'SessionStart').Count -eq 1)
Check 'install twice leaves one Stop entry' ((Get-MayorEntries $settings 'Stop').Count -eq 1)
Check 'install removes the old quoted jplan hook entries' ((Get-OldJplanEntries $settings 'SessionStart').Count -eq 0 -and (Get-OldJplanEntries $settings 'Stop').Count -eq 0)
Check 'SessionStart matcher is startup|resume' ((Get-MayorEntries $settings 'SessionStart')[0].matcher -eq 'startup|resume')
$expectedCommand = Get-HookCommand $s
Check 'hook command is the unquoted installed jmayor' ((Get-MayorEntries $settings 'Stop')[0].hooks[0].command -eq $expectedCommand -and $expectedCommand -notmatch '"')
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
Check 'status reports the guard file the claude runner wrote, and no binaries' ($status.Text -match 'guard file: present' -and $status.Text -match 'jmayor present: no' -and $status.Text -match 'jplan knows hook: no')

$removed = Invoke-Setup $s remove $fast
Check 'remove exits 0' ($removed.Code -eq 0)
$settings = Read-Json (Join-Path $s.Home 'settings.json')
Check 'remove strips the Mayor hook entries' ((Get-MayorEntries $settings 'SessionStart').Count -eq 0 -and (Get-MayorEntries $settings 'Stop').Count -eq 0)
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
foreach ($bad in 'home with space', "home'quote") {
    $odd = [pscustomobject]@{ Dir = $s.Dir; Home = (Join-Path $s.Dir $bad); Root = $s.Root }
    foreach ($action in 'install', 'guard') {
        $refused = Invoke-Setup $odd $action $fast
        Check "$action refuses a ClaudeHome that is '$bad'" ($refused.Code -ne 0 -and ($refused.Text -replace '\s+', ' ') -match 'space or a quote' -and ($refused.Text -replace '\s+', ' ') -match 'Nothing was changed')
    }
    Check "nothing is written for '$bad'" (-not (Test-Path $odd.Home) -and -not (Test-Path $odd.Root))
}

foreach ($prompt in 'daily.md', 'self-review.md') {
    $text = Get-Content (Join-Path (Split-Path $Script) $prompt) -Raw
    Check "$prompt calls jmayor and never jplan" ($text -match 'jmayor mayor|jmayor health' -and $text -notmatch 'jplan')
}
Check 'the guard template registers jmayor hook' ((Get-Content (Join-Path (Split-Path $Script) 'project-settings.json') -Raw) -match '"jmayor hook"')

$s = New-Sandbox; $sandboxes += $s
$dry = Invoke-Setup $s install ('-WhatIf')
Check '-WhatIf install exits 0' ($dry.Code -eq 0)
Check '-WhatIf install writes nothing' (-not (Test-Path $s.Home) -and -not (Test-Path $s.Root))

$s = New-Sandbox; $sandboxes += $s
New-Item -ItemType Directory -Force (Join-Path $s.Home 'bin') | Out-Null
$installed = Join-Path $s.Home "bin/$jplanName"
$installedJmayor = Join-Path $s.Home "bin/$jmayorName"
Copy-Item (Get-Command hostname).Source $installed
$previous = [IO.File]::ReadAllBytes($installed)
$built = Invoke-Setup $s install @('-SkipSchedule')
Check 'install with a build exits 0' ($built.Code -eq 0)
Check 'the build replaced the previous jplan' ((Compare-Object $previous ([IO.File]::ReadAllBytes($installed)) -SyncWindow 0).Count -gt 0)
Check 'the build also installs jmayor, the same program under its own name' ((Test-Path $installedJmayor) -and (Get-Item $installedJmayor).Length -eq (Get-Item $installed).Length)
$backup = Join-Path $s.Home "backups/jmayor/$jplanName"
Check 'the previous jplan is backed up' ((Test-Path $backup) -and (Compare-Object $previous ([IO.File]::ReadAllBytes($backup)) -SyncWindow 0).Count -eq 0)
Invoke-Setup $s install @('-SkipSchedule') | Out-Null
Check 'a second build does not overwrite the backup' ((Compare-Object $previous ([IO.File]::ReadAllBytes($backup)) -SyncWindow 0).Count -eq 0)
$status = Invoke-Setup $s status @('-SkipSchedule')
Check 'status says jmayor is present' ($status.Text -match 'jmayor present: yes')
Check 'status says the installed jplan knows hook' ($status.Text -match 'jplan knows hook: yes')
Check 'status reports a p95 for 20 jmayor hook calls' ($status.Text -match 'jmayor hook p95 of 20 calls: \d+ ms')
Copy-Item $oldJplan $installed -Force
$stale = Invoke-Setup $s status @('-SkipSchedule')
Check 'a jplan rebuilt from main loses only the linking: status says so, jmayor stays present' ($stale.Text -match 'jplan knows hook: no' -and $stale.Text -match 'jmayor present: yes' -and $stale.Text -match 'jmayor hook p95 of 20 calls: \d+ ms')
Invoke-Setup $s remove @('-SkipSchedule') | Out-Null
Check 'remove deletes jmayor' (-not (Test-Path $installedJmayor))
Check 'remove restores the previous jplan' ((Compare-Object $previous ([IO.File]::ReadAllBytes($installed)) -SyncWindow 0).Count -eq 0)

$s = New-Sandbox; $sandboxes += $s
Write-Settings $s
$expectedCommand = Get-HookCommand $s
$guardPath = Join-Path $s.Root '_mayor/run/.claude/settings.json'
$claude = Invoke-Setup $s install ($fast + '-Runner', 'claude')
Check 'install with the claude runner exits 0' ($claude.Code -eq 0)
Check 'the claude runner writes the guard file' (Test-Path $guardPath)
$guard = Read-Json $guardPath
Check 'the guard registers one PreToolUse entry with matcher .*' (@($guard.hooks.PreToolUse).Count -eq 1 -and $guard.hooks.PreToolUse[0].matcher -eq '.*')
Check 'the guard command is the unquoted installed jmayor hook' ($guard.hooks.PreToolUse[0].hooks[0].command -eq $expectedCommand)
Check 'the guard registers no other event' ((@($guard.hooks.PSObject.Properties.Name) -join ',') -eq 'PreToolUse')
$settings = Read-Json (Join-Path $s.Home 'settings.json')
Check 'the user-level settings.json gets no Mayor PreToolUse guard' (@($settings.hooks.PreToolUse | Where-Object { $_.hooks[0].command -match '(jmayor(\.exe)?|jplan"?) hook$' }).Count -eq 0 -and $settings.hooks.PreToolUse.Count -eq 1)
Check 'the claude runner prints no T3 steps' ($claude.Text -notmatch 'schedule_task')
Check 'status reports the guard file present' ((Invoke-Setup $s status $fast).Text -match 'guard file: present')
$guardRaw = Get-Content $guardPath -Raw
Invoke-Setup $s install ($fast + '-Runner', 'claude') | Out-Null
Check 'a second install leaves the guard file unchanged' ((Get-Content $guardPath -Raw) -eq $guardRaw)
Invoke-Setup $s remove $fast | Out-Null
Check 'remove deletes the guard file' (-not (Test-Path $guardPath))

$s = New-Sandbox; $sandboxes += $s
$guardPath = Join-Path $s.Root '_mayor/run/.claude/settings.json'
$expectedCommand = Get-HookCommand $s
$t3 = Invoke-Setup $s install $fast
Check 'install with the t3 runner exits 0' ($t3.Code -eq 0)
Check 'the t3 runner writes no guard file' (-not (Test-Path $guardPath))
$dailyFile = ($s.Home -replace '\\', '/') + '/mayor/daily.md'
Check 'the t3 runner prints the schedule_task text' ($t3.Text -match 'schedule_task' -and $t3.Text -match 'jmayor: daily' -and $t3.Text -match 'fixed_time' -and $t3.Text -match '08:30' -and $t3.Text -match '1,2,3,4,5' -and $t3.Text -match 'bindToCurrentThread: true' -and $t3.Text -match 'freshSession: true')
Check 'the t3 text names the Mayor folder, the thread setup and the installed daily.md' ($t3.Text.Contains([IO.Path]::GetFullPath((Join-Path $s.Root '_mayor/run'))) -and $t3.Text -match 'approval-required' -and $t3.Text -match 'Sonnet' -and $t3.Text.Contains("Read $dailyFile and follow it exactly."))
Check 'the t3 text points to the guard action' ($t3.Text -match '-Action guard')
Check 'status reports a missing guard file before the guard action' ((Invoke-Setup $s status $fast).Text -match 'guard file: missing')
$guarded = Invoke-Setup $s guard $fast
Check 'the guard action exits 0' ($guarded.Code -eq 0)
Check 'the guard action writes the guard file' ((Test-Path $guardPath) -and (Read-Json $guardPath).hooks.PreToolUse[0].hooks[0].command -eq $expectedCommand)
Check 'the guard action is repeatable' ((Invoke-Setup $s guard $fast).Code -eq 0 -and @((Read-Json $guardPath).hooks.PreToolUse).Count -eq 1)
Check 'the guard action does not touch the config' ((Read-Json (Join-Path $s.Root '_mayor/config.json')).enabled -eq $false)
Check 'remove prints the text that deletes the T3 schedules' ((Invoke-Setup $s remove $fast).Text -match 'jmayor: daily')

$s = New-Sandbox; $sandboxes += $s
$dry = Invoke-Setup $s guard ('-WhatIf')
Check '-WhatIf guard exits 0 and writes nothing' ($dry.Code -eq 0 -and -not (Test-Path $s.Root))

$s = New-Sandbox; $sandboxes += $s
$dry = Invoke-Setup $s install ('-WhatIf', '-Runner', 'claude')
Check '-WhatIf install with the claude runner exits 0 and writes nothing' ($dry.Code -eq 0 -and -not (Test-Path $s.Home) -and -not (Test-Path $s.Root))
if ($IsWindows) {
    Check '-WhatIf install with the claude runner names jmayor-daily' ($dry.Text -match 'jmayor-daily')
    $flat = $dry.Text -replace '\s+', ' '
    Check 'both scheduled tasks run jmayor, never jplan' ($flat -match 'jmayor-sync runs: conhost\.exe --headless "[^"]*jmayor\.exe" sync' -and $flat -match 'jmayor-daily runs: conhost\.exe --headless "[^"]*jmayor\.exe" mayor run daily' -and $flat -notmatch 'runs: conhost\.exe --headless "[^"]*jplan')
}

$sandboxes | ForEach-Object { Remove-Item $_.Dir -Recurse -Force -ErrorAction SilentlyContinue }
"--- $script:checks checks, $script:failed failed"
exit $script:failed
