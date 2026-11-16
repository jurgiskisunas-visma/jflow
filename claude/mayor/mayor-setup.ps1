# Installs, inspects and removes the Mayor (opt-in ledger watcher). Safe to re-run; install.ps1 is not involved.
#
#   pwsh -NoProfile -File mayor-setup.ps1 -Action install -Runner t3     build jplan, register the hooks, seed the config, register the tick;
#                                                                        runner claude also registers the daily run and writes the guard,
#                                                                        runner t3 prints the T3 steps instead
#   pwsh -NoProfile -File mayor-setup.ps1 -Action guard                  write the guard file (runner t3: only after the T3 schedule exists)
#   pwsh -NoProfile -File mayor-setup.ps1 -Action status                 what is installed and whether it works
#   pwsh -NoProfile -File mayor-setup.ps1 -Action remove                 undo install; data under <root>/_mayor stays
#
# -Source is the jflow checkout, -ClaudeHome and -Root redirect the install (tests use a temp folder),
# -SkipBuild keeps the installed jplan, -SkipSchedule leaves the OS scheduler alone.

[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][ValidateSet('install', 'guard', 'status', 'remove')][string]$Action,
    [ValidateSet('t3', 'claude')][string]$Runner,
    [string]$Source = (Split-Path (Split-Path $PSScriptRoot)),
    [string]$ClaudeHome = (Join-Path $HOME '.claude'),
    [string]$Root,
    [switch]$SkipBuild,
    [switch]$SkipSchedule
)

$ErrorActionPreference = 'Stop'
$redirects = foreach ($name in 'ClaudeHome', 'Root') { if ($PSBoundParameters.ContainsKey($name)) { " -$name `"$((Get-Variable $name).Value)`"" } }
$syncTask = 'jmayor-sync'
$dailyTask = 'jmayor-daily'

function Step([string]$text) { Write-Host "== $text" }

if (-not $Root) { $Root = if ($IsWindows) { [Environment]::GetEnvironmentVariable('JPLAN_ROOT', 'User') } else { $env:JPLAN_ROOT } }
if (-not $Root -and (Test-Path (Join-Path $ClaudeHome 'jflow.json'))) { $Root = (Get-Content (Join-Path $ClaudeHome 'jflow.json') -Raw | ConvertFrom-Json).planningRoot }
if (-not $Root) { $Root = Join-Path $HOME 'project-planning' }
$Root = [IO.Path]::GetFullPath($Root)

$bin = Join-Path $ClaudeHome 'bin'
$jplan = Join-Path $bin ($IsWindows ? 'jplan.exe' : 'jplan')
$backups = Join-Path $ClaudeHome 'backups/jmayor'
$mayorHome = Join-Path $ClaudeHome 'mayor'
$settingsPath = Join-Path $ClaudeHome 'settings.json'
$mayorRoot = Join-Path $Root '_mayor'
$configPath = Join-Path $mayorRoot 'config.json'
$guardFile = Join-Path $mayorRoot 'run/.claude/settings.json'
$hookCommand = '"' + ($ClaudeHome -replace '\\', '/') + '/bin/jplan" hook'
$hookEvents = 'SessionStart', 'Stop'

function Read-Settings {
    $text = if (Test-Path $settingsPath) { Get-Content $settingsPath -Raw } else { '' }
    if ($text.Trim()) { $text | ConvertFrom-Json -AsHashtable } else { @{} }
}

function Save-Settings($settings) {
    New-Item -ItemType Directory -Force (Split-Path $settingsPath) | Out-Null
    $settings | ConvertTo-Json -Depth 30 | Set-Content $settingsPath -Encoding utf8
}

function Test-JplanHook($entry) { @($entry.hooks | Where-Object { $_.command -match 'jplan"? hook$' }).Count -gt 0 }

function Add-JplanHooks($settings) {
    if (-not $settings.hooks) { $settings.hooks = @{} }
    foreach ($hookEvent in $hookEvents) {
        $entry = @{ hooks = @(@{ type = 'command'; command = $hookCommand }) }
        if ($hookEvent -eq 'SessionStart') { $entry.matcher = 'startup|resume' }
        $settings.hooks[$hookEvent] = @(@($settings.hooks[$hookEvent]) | Where-Object { $_ -and -not (Test-JplanHook $_) }) + $entry
    }
}

function Remove-JplanHooks($settings) {
    foreach ($hookEvent in $hookEvents) {
        if (-not $settings.hooks -or -not $settings.hooks.ContainsKey($hookEvent)) { continue }
        $kept = @(@($settings.hooks[$hookEvent]) | Where-Object { $_ -and -not (Test-JplanHook $_) })
        if ($kept.Count) { $settings.hooks[$hookEvent] = $kept } else { $settings.hooks.Remove($hookEvent) }
    }
    if ($settings.hooks -and -not $settings.hooks.Count) { $settings.Remove('hooks') }
}

function Find-Go {
    $candidates = @((Get-Command go -ErrorAction SilentlyContinue)?.Source, 'C:\Program Files\Go\bin\go.exe', '/usr/local/go/bin/go', '/opt/homebrew/bin/go', (Join-Path $ClaudeHome 'tools/go/bin/go'))
    $candidates | Where-Object { $_ -and (Test-Path $_) } | Select-Object -First 1
}

function Install-Jplan {
    $go = Find-Go
    if (-not $go) { throw 'Go is missing; install it (https://go.dev/dl) or pass -SkipBuild' }
    $jplanSource = Join-Path $Source 'jplan'
    if ($PSCmdlet.ShouldProcess($jplan, 'test and build jplan')) {
        & $go test -C $jplanSource ./... | Select-Object -Last 1 | Write-Host
        if ($LASTEXITCODE -ne 0) { throw 'jplan tests failed; nothing was changed' }
        New-Item -ItemType Directory -Force $bin, $backups | Out-Null
        $kept = Join-Path $backups (Split-Path $jplan -Leaf)
        if ((Test-Path $jplan) -and -not (Test-Path $kept)) { Copy-Item $jplan $kept }
        & $go build -C $jplanSource -ldflags '-s -w' -o $jplan .
        if ($LASTEXITCODE -ne 0) { throw 'jplan build failed' }
    }
}

function Set-Config {
    $config = if (Test-Path $configPath) { Get-Content $configPath -Raw | ConvertFrom-Json } else { Get-Content (Join-Path $Source 'claude/mayor/config.template.json') -Raw | ConvertFrom-Json }
    if (-not $config.orphanSince) { $config.orphanSince = (Get-Date).ToString('yyyy-MM-ddTHH:mm:sszzz') }
    if ($Runner) { $config | Add-Member -NotePropertyName runner -NotePropertyValue $Runner -Force }
    New-Item -ItemType Directory -Force (Join-Path $mayorRoot 'run') | Out-Null
    $config | ConvertTo-Json -Depth 5 | Set-Content $configPath -Encoding utf8
}

function Get-EffectiveRunner {
    if ($Runner) { return $Runner }
    if (Test-Path $configPath) {
        $configured = (Get-Content $configPath -Raw | ConvertFrom-Json).runner
        if ($configured) { return $configured }
    }
    't3'
}

function Register-JmayorTask([string]$name, [string]$arguments, $trigger, [int]$limitMinutes, [string]$schedule) {
    $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument "--headless `"$jplan`" $arguments"
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes $limitMinutes)
    if ($PSCmdlet.ShouldProcess($name, 'register scheduled task')) {
        Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Settings $settings -Force | Out-Null
        Write-Host "registered $name ($schedule)"
    }
}

function Register-SyncTask {
    $trigger = New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Minutes 10)
    Register-JmayorTask $syncTask 'sync' $trigger 5 'every 10 minutes'
}

function Register-DailyTask {
    $trigger = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday, Tuesday, Wednesday, Thursday, Friday -At '08:30'
    Register-JmayorTask $dailyTask 'mayor run daily' $trigger 20 'Monday to Friday 08:30'
}

function Unregister-JmayorTask([string]$name) {
    if ((Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) -and $PSCmdlet.ShouldProcess($name, 'unregister scheduled task')) {
        Unregister-ScheduledTask -TaskName $name -Confirm:$false
        Write-Host "unregistered $name"
    }
}

function Write-GuardFile {
    $guard = Get-Content (Join-Path $Source 'claude/mayor/project-settings.json') -Raw | ConvertFrom-Json -AsHashtable
    $guard.hooks.PreToolUse[0].hooks[0].command = $hookCommand
    if ($PSCmdlet.ShouldProcess($guardFile, 'write the guard file')) {
        New-Item -ItemType Directory -Force (Split-Path $guardFile) | Out-Null
        $guard | ConvertTo-Json -Depth 10 | Set-Content $guardFile -Encoding utf8
        Write-Host "guard file: $guardFile"
    }
}

function Write-T3Steps {
    $dailyPrompt = 'Read ' + ($ClaudeHome -replace '\\', '/') + '/mayor/daily.md and follow it exactly.'
    $guardCommand = "pwsh -NoProfile -File `"$PSCommandPath`" -Action guard" + ($redirects -join '')
    Write-Host @"
Runner t3: set up the daily run in T3 Code once.
  1. Add this folder as a T3 project: $(Join-Path $mayorRoot 'run')
  2. Open one thread in it titled Mayor, with a Sonnet model and runtime mode approval-required, and pin it.
  3. Paste this into that thread:
       Call schedule_task with title "jmayor: daily", prompt "$dailyPrompt", schedule {type: "fixed_time", timeOfDay: "08:30", weekdays: [1,2,3,4,5]}, bindToCurrentThread: true, freshSession: true.
  4. Run the guard, which must come after the schedule exists because it blocks the mcp tools:
       $guardCommand
  5. Set "enabled": true in $configPath
"@
}

function Invoke-Install {
    Step 'jplan'
    if ($SkipBuild) { Write-Host 'skipped  build (-SkipBuild)' } else { Install-Jplan }

    Step 'Mayor files'
    if ($PSCmdlet.ShouldProcess($mayorHome, 'copy claude/mayor')) {
        New-Item -ItemType Directory -Force $mayorHome | Out-Null
        Copy-Item (Join-Path $Source 'claude/mayor/*') $mayorHome -Recurse -Force
    }

    Step 'Hooks in settings.json'
    if ($PSCmdlet.ShouldProcess($settingsPath, 'register SessionStart and Stop hooks')) {
        if ((Test-Path $settingsPath) -and -not (Test-Path (Join-Path $backups 'settings.json'))) {
            New-Item -ItemType Directory -Force $backups | Out-Null
            Copy-Item $settingsPath (Join-Path $backups 'settings.json')
        }
        $settings = Read-Settings
        Add-JplanHooks $settings
        Save-Settings $settings
        Write-Host 'registered SessionStart and Stop hooks'
    }

    Step 'Config'
    if ($PSCmdlet.ShouldProcess($configPath, 'create or update')) {
        Set-Config
        Write-Host "config: $configPath (enabled stays false until you set it)"
    }

    $runnerNow = Get-EffectiveRunner
    Step "Schedule (runner $runnerNow)"
    if ($SkipSchedule) { Write-Host 'skipped  scheduled tasks (-SkipSchedule)' }
    elseif ($IsWindows) {
        Register-SyncTask
        if ($runnerNow -eq 'claude') { Register-DailyTask } else { Unregister-JmayorTask $dailyTask }
    } else {
        Write-Host 'add to your crontab:'
        Write-Host '*/10 * * * * $HOME/.claude/bin/jplan sync'
        if ($runnerNow -eq 'claude') { Write-Host '30 8 * * 1-5 $HOME/.claude/bin/jplan mayor run daily' }
    }

    if ($runnerNow -eq 'claude') { Step 'Guard'; Write-GuardFile } else { Write-T3Steps }
}

function Invoke-Guard {
    Step 'Guard'
    Write-GuardFile
}

function Invoke-Remove {
    Step 'Schedule'
    if ($SkipSchedule) { Write-Host 'skipped  scheduled tasks (-SkipSchedule)' }
    elseif ($IsWindows) { foreach ($name in $syncTask, $dailyTask) { Unregister-JmayorTask $name } }

    Step 'Hooks in settings.json'
    if ((Test-Path $settingsPath) -and $PSCmdlet.ShouldProcess($settingsPath, 'remove the jplan hook entries')) {
        $settings = Read-Settings
        Remove-JplanHooks $settings
        Save-Settings $settings
        Write-Host 'removed the jplan hook entries'
    }

    Step 'Files'
    foreach ($path in $guardFile, $mayorHome) {
        if ((Test-Path $path) -and $PSCmdlet.ShouldProcess($path, 'delete')) { Remove-Item $path -Recurse -Force; Write-Host "deleted  $path" }
    }
    $kept = Join-Path $backups (Split-Path $jplan -Leaf)
    if ((Test-Path $kept) -and $PSCmdlet.ShouldProcess($jplan, 'restore the previous jplan')) { Copy-Item $kept $jplan -Force; Write-Host 'restored the previous jplan' }

    Step 'Config'
    if ((Test-Path $configPath) -and $PSCmdlet.ShouldProcess($configPath, 'set enabled to false')) {
        $config = Get-Content $configPath -Raw | ConvertFrom-Json
        $config.enabled = $false
        $config | ConvertTo-Json -Depth 5 | Set-Content $configPath -Encoding utf8
        Write-Host 'enabled is false; data under _mayor stays'
    }

    Write-Host 'If the T3 runner was used, ask the Mayor thread: "List the scheduled tasks and delete every one titled jmayor: daily."'
}

function Measure-HookLatency {
    $probeRoot = Join-Path ([IO.Path]::GetTempPath()) ('jmayor-probe-' + [guid]::NewGuid())
    New-Item -ItemType Directory (Join-Path $probeRoot '_mayor') -Force | Out-Null
    '{"enabled": true}' | Set-Content (Join-Path $probeRoot '_mayor/config.json')
    $previous = $env:JPLAN_ROOT
    $env:JPLAN_ROOT = $probeRoot
    try {
        '{"hook_event_name":"SessionEnd"}' | & $jplan hook 2>$null | Out-Null
        $knows = $LASTEXITCODE -eq 0
        $payload = '{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"jplan ls"},"cwd":"."}'
        $times = 1..20 | ForEach-Object {
            $watch = [Diagnostics.Stopwatch]::StartNew()
            $payload | & $jplan hook 2>$null | Out-Null
            $watch.Elapsed.TotalMilliseconds
        }
        [pscustomobject]@{ Knows = $knows; P95 = [math]::Round(($times | Sort-Object)[18]) }
    } finally {
        $env:JPLAN_ROOT = $previous
        Remove-Item $probeRoot -Recurse -Force
    }
}

function Get-TaskLine([string]$name) {
    if ($SkipSchedule) { return 'skipped' }
    if (-not $IsWindows) { return 'n/a' }
    $task = Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue
    if (-not $task) { return 'not registered' }
    "$($task.State), last result $((Get-ScheduledTaskInfo -TaskName $name).LastTaskResult)"
}

function Invoke-Status {
    $config = if (Test-Path $configPath) { Get-Content $configPath -Raw | ConvertFrom-Json } else { $null }
    $settings = Read-Settings
    $state = if (Test-Path (Join-Path $mayorRoot 'state.json')) { Get-Content (Join-Path $mayorRoot 'state.json') -Raw | ConvertFrom-Json } else { $null }
    $inbox = if (Test-Path (Join-Path $mayorRoot 'inbox.json')) { Get-Content (Join-Path $mayorRoot 'inbox.json') -Raw | ConvertFrom-Json } else { $null }

    Write-Output "config: $(if ($config) { "$configPath enabled=$($config.enabled) link=$($config.link)" } else { 'missing' })"
    Write-Output "runner: $(if ($config) { $config.runner } else { 'n/a' })"
    foreach ($hookEvent in $hookEvents) {
        $registered = $settings.hooks -and $settings.hooks[$hookEvent] -and (@($settings.hooks[$hookEvent]) | Where-Object { Test-JplanHook $_ })
        Write-Output "hook ${hookEvent}: $(if ($registered) { 'registered' } else { 'not registered' })"
    }
    Write-Output "task ${syncTask}: $(Get-TaskLine $syncTask)"
    Write-Output "task ${dailyTask}: $(Get-TaskLine $dailyTask)"
    Write-Output "guard file: $(if (Test-Path $guardFile) { 'present' } else { 'missing' })"
    Write-Output "last sync: $(if ($state) { $state.syncedAt } else { 'never' })"
    Write-Output "last prune: $(if ($state -and $state.lastPrune) { $state.lastPrune } else { 'never' })"
    Write-Output "open inbox items: $(if ($inbox) { @($inbox.items | Where-Object state -eq 'open').Count } else { 0 })"
    if (Test-Path $jplan) {
        $probe = Measure-HookLatency
        Write-Output "jplan knows hook: $(if ($probe.Knows) { 'yes' } else { 'no (rerun install)' })"
        Write-Output "jplan hook p95 of 20 calls: $($probe.P95) ms"
    } else {
        Write-Output "jplan knows hook: no ($jplan is missing)"
    }
}

switch ($Action) {
    'install' { Invoke-Install }
    'guard' { Invoke-Guard }
    'remove' { Invoke-Remove }
    'status' { Invoke-Status }
}
