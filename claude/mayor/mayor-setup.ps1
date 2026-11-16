# Installs, inspects and removes the Mayor (opt-in ledger watcher). Safe to re-run; install.ps1 is not involved.
#
#   pwsh -NoProfile -File mayor-setup.ps1 -Action install -Runner t3     build jmayor (hooks, tasks, guard) and jplan (session linking), register the hooks,
#                                                                        seed the config, register the tick; runner claude also registers the daily run and
#                                                                        writes the guard, runner t3 prints the T3 steps instead
#   pwsh -NoProfile -File mayor-setup.ps1 -Action guard                  write the guard file (runner t3: only after the T3 schedule exists)
#   pwsh -NoProfile -File mayor-setup.ps1 -Action status                 what is installed and whether it works
#   pwsh -NoProfile -File mayor-setup.ps1 -Action remove                 undo install; data under <root>/_mayor stays unless -Purge
#
# -Runner defaults to t3 when the t3 command exists, else claude. -DailyTime (HH:mm, default 09:30) is the daily run for both runners.
# -Source is the jflow checkout, -ClaudeHome and -Root redirect the install (tests use a temp folder),
# -SkipBuild keeps the installed binaries, -SkipSchedule leaves the OS scheduler alone,
# -Purge (remove only) also deletes the session records, tails and stamps under <ClaudeHome>/state/jmayor and <root>/_mayor.

[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][ValidateSet('install', 'guard', 'status', 'remove')][string]$Action,
    [ValidateSet('t3', 'claude')][string]$Runner,
    [ValidatePattern('^([01]\d|2[0-3]):[0-5]\d$')][string]$DailyTime = '09:30',
    [string]$Source = (Split-Path (Split-Path $PSScriptRoot)),
    [string]$ClaudeHome = (Join-Path $HOME '.claude'),
    [string]$Root,
    [switch]$SkipBuild,
    [switch]$SkipSchedule,
    [switch]$Purge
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
$jmayorName = $IsWindows ? 'jmayor.exe' : 'jmayor'
$jmayor = Join-Path $bin $jmayorName
$backups = Join-Path $ClaudeHome 'backups/jmayor'
$stateDir = Join-Path $ClaudeHome 'state/jmayor'
$mayorHome = Join-Path $ClaudeHome 'mayor'
$settingsPath = Join-Path $ClaudeHome 'settings.json'
$mayorRoot = Join-Path $Root '_mayor'
$configPath = Join-Path $mayorRoot 'config.json'
$guardFile = Join-Path $mayorRoot 'run/.claude/settings.json'
$hookCommand = ($ClaudeHome -replace '\\', '/') + "/bin/$jmayorName hook"
$hookEvents = 'SessionStart', 'Stop'

function Assert-HookPath {
    if ($ClaudeHome -notmatch '^[A-Za-z0-9:/\\._-]+$') {
        throw "ClaudeHome '$ClaudeHome' holds a character other than letters, digits and : / \ . _ -, so the hook command cannot be registered unquoted (PowerShell rejects a quoted program path followed by an argument, and a shell would expand `$ or a backtick). Use a path made only of those characters. Nothing was changed."
    }
}

function Read-Settings {
    $text = if (Test-Path $settingsPath) { Get-Content $settingsPath -Raw } else { '' }
    if ($text.Trim()) { $text | ConvertFrom-Json -AsHashtable } else { @{} }
}

function Save-Settings($settings) {
    New-Item -ItemType Directory -Force (Split-Path $settingsPath) | Out-Null
    $settings | ConvertTo-Json -Depth 30 | Set-Content $settingsPath -Encoding utf8
}

function Test-MayorHook($entry) { @($entry.hooks | Where-Object { $_.command -match '(jmayor(\.exe)?|jplan") hook$' }).Count -gt 0 }

function Add-MayorHooks($settings) {
    if (-not $settings.hooks) { $settings.hooks = @{} }
    foreach ($hookEvent in $hookEvents) {
        $entry = @{ hooks = @(@{ type = 'command'; command = $hookCommand }) }
        if ($hookEvent -eq 'SessionStart') { $entry.matcher = 'startup|resume' }
        $settings.hooks[$hookEvent] = @(@($settings.hooks[$hookEvent]) | Where-Object { $_ -and -not (Test-MayorHook $_) }) + $entry
    }
}

function Remove-MayorHooks($settings) {
    foreach ($hookEvent in $hookEvents) {
        if (-not $settings.hooks -or -not $settings.hooks.ContainsKey($hookEvent)) { continue }
        $kept = @(@($settings.hooks[$hookEvent]) | Where-Object { $_ -and -not (Test-MayorHook $_) })
        if ($kept.Count) { $settings.hooks[$hookEvent] = $kept } else { $settings.hooks.Remove($hookEvent) }
    }
    if ($settings.hooks -and -not $settings.hooks.Count) { $settings.Remove('hooks') }
}

function Find-Go {
    $candidates = @((Get-Command go -ErrorAction SilentlyContinue)?.Source, 'C:\Program Files\Go\bin\go.exe', '/usr/local/go/bin/go', '/opt/homebrew/bin/go', (Join-Path $ClaudeHome 'tools/go/bin/go'))
    $candidates | Where-Object { $_ -and (Test-Path $_) } | Select-Object -First 1
}

function Install-Binaries {
    $go = Find-Go
    if (-not $go) { throw 'Go is missing; install it (https://go.dev/dl) or pass -SkipBuild' }
    $jplanSource = Join-Path $Source 'jplan'
    if ($PSCmdlet.ShouldProcess("$jmayor and $jplan", 'test and build jmayor and jplan')) {
        & $go test -C $jplanSource ./... | Select-Object -Last 1 | Write-Host
        if ($LASTEXITCODE -ne 0) { throw 'jplan tests failed; nothing was changed' }
        New-Item -ItemType Directory -Force $bin, $backups | Out-Null
        $kept = Join-Path $backups (Split-Path $jplan -Leaf)
        if ((Test-Path $jplan) -and -not (Test-Path $kept) -and -not (Test-KnowsHook $jplan)) { Copy-Item $jplan $kept }
        foreach ($target in $jmayor, $jplan) {
            & $go build -C $jplanSource -ldflags '-s -w' -o $target .
            if ($LASTEXITCODE -ne 0) { throw "build of $target failed" }
        }
    }
}

function Set-Config {
    $config = if (Test-Path $configPath) { Get-Content $configPath -Raw | ConvertFrom-Json } else { Get-Content (Join-Path $Source 'claude/mayor/config.template.json') -Raw | ConvertFrom-Json }
    if (-not $config.orphanSince) { $config.orphanSince = (Get-Date).ToString('yyyy-MM-ddTHH:mm:sszzz') }
    if ($Runner) { $config | Add-Member -NotePropertyName runner -NotePropertyValue $Runner -Force }
    elseif (-not $config.runner) { $config | Add-Member -NotePropertyName runner -NotePropertyValue (Get-DefaultRunner $config) -Force }
    New-Item -ItemType Directory -Force (Join-Path $mayorRoot 'run') | Out-Null
    $config | ConvertTo-Json -Depth 5 | Set-Content $configPath -Encoding utf8
}

function Get-DefaultRunner($config) {
    $t3 = if ($config -and $config.t3Command) { $config.t3Command } else { 't3' }
    if (Get-Command $t3 -ErrorAction SilentlyContinue) { 't3' } else { 'claude' }
}

function Get-EffectiveRunner {
    if ($Runner) { return $Runner }
    $config = if (Test-Path $configPath) { Get-Content $configPath -Raw | ConvertFrom-Json } else { $null }
    if ($config.runner) { return $config.runner }
    Get-DefaultRunner $config
}

function Register-JmayorTask([string]$name, [string]$arguments, $trigger, [int]$limitMinutes, [string]$schedule) {
    $commandLine = "--headless `"$jmayor`" $arguments"
    Write-Host "task $name runs: conhost.exe $commandLine"
    Write-Host "task $name schedule: $schedule"
    $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument $commandLine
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
    $trigger = New-ScheduledTaskTrigger -Weekly -DaysOfWeek Monday, Tuesday, Wednesday, Thursday, Friday -At $DailyTime
    Register-JmayorTask $dailyTask 'mayor run daily' $trigger 20 "Monday to Friday $DailyTime"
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
    $plugins = (Read-Settings).enabledPlugins
    if ($plugins -and $plugins.Count) {
        $guard.enabledPlugins = [ordered]@{}
        foreach ($id in $plugins.Keys | Sort-Object) { $guard.enabledPlugins[$id] = $false }
    }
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
       Call schedule_task with title "jmayor: daily", prompt "$dailyPrompt", schedule {type: "fixed_time", timeOfDay: "$DailyTime", weekdays: [1,2,3,4,5]}, bindToCurrentThread: true, freshSession: true.
  4. Run the guard, which must come after the schedule exists because it blocks the mcp tools:
       $guardCommand
  5. Set "enabled": true in $configPath
"@
}

function Invoke-Install {
    Assert-HookPath
    Step 'jmayor and jplan'
    if ($SkipBuild) { Write-Host 'skipped  build (-SkipBuild)' } else { Install-Binaries }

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
        Add-MayorHooks $settings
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
        Write-Host '*/10 * * * * $HOME/.claude/bin/jmayor sync'
        if ($runnerNow -eq 'claude') { Write-Host "$([int]$DailyTime.Substring(3)) $([int]$DailyTime.Substring(0, 2)) * * 1-5 `$HOME/.claude/bin/jmayor mayor run daily" }
    }

    if ($runnerNow -eq 'claude') { Step 'Guard'; Write-GuardFile } else { Write-T3Steps }
}

function Invoke-Guard {
    Assert-HookPath
    Step 'Guard'
    Write-GuardFile
}

function Invoke-Remove {
    Step 'Schedule'
    if ($SkipSchedule) { Write-Host 'skipped  scheduled tasks (-SkipSchedule)' }
    elseif ($IsWindows) { foreach ($name in $syncTask, $dailyTask) { Unregister-JmayorTask $name } }

    Step 'Hooks in settings.json'
    if ((Test-Path $settingsPath) -and $PSCmdlet.ShouldProcess($settingsPath, 'remove the Mayor hook entries')) {
        $settings = Read-Settings
        Remove-MayorHooks $settings
        Save-Settings $settings
        Write-Host 'removed the Mayor hook entries'
    }

    Step 'Files'
    foreach ($path in $guardFile, $mayorHome, $jmayor, (Join-Path $Root 'BOARD.md')) { Remove-Path $path }
    $kept = Join-Path $backups (Split-Path $jplan -Leaf)
    if ((Test-Path $kept) -and $PSCmdlet.ShouldProcess($jplan, 'restore the previous jplan')) {
        Copy-Item $kept $jplan -Force
        Remove-Item $kept
        Write-Host 'restored the previous jplan'
    }

    Step 'Config'
    if ((Test-Path $configPath) -and $PSCmdlet.ShouldProcess($configPath, 'set enabled to false')) {
        $config = Get-Content $configPath -Raw | ConvertFrom-Json
        $config.enabled = $false
        $config | ConvertTo-Json -Depth 5 | Set-Content $configPath -Encoding utf8
        Write-Host 'enabled is false; data under _mayor stays'
    }

    if ($Purge) {
        Step 'Purge'
        foreach ($path in $stateDir, $mayorRoot) { Remove-Path $path }
    }

    Write-Host ''
    Write-Host '!! MANUAL STEP, NOT DONE BY THIS SCRIPT: the T3 schedule "jmayor: daily" keeps firing until you delete it.'
    Write-Host '!! Paste this into any T3 thread:'
    Write-Host '!!   List the scheduled tasks and delete every one titled "jmayor: daily".'
}

function Remove-Path([string]$path) {
    if ((Test-Path $path) -and $PSCmdlet.ShouldProcess($path, 'delete')) { Remove-Item $path -Recurse -Force; Write-Host "deleted  $path" }
}

function Measure-HookLatency {
    $probeRoot = Join-Path ([IO.Path]::GetTempPath()) ('jmayor-probe-' + [guid]::NewGuid())
    New-Item -ItemType Directory (Join-Path $probeRoot '_mayor') -Force | Out-Null
    '{"enabled": true}' | Set-Content (Join-Path $probeRoot '_mayor/config.json')
    $previous = $env:JPLAN_ROOT
    $env:JPLAN_ROOT = $probeRoot
    try {
        $payload = '{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"jmayor ls"},"cwd":"."}'
        $times = 1..20 | ForEach-Object {
            $watch = [Diagnostics.Stopwatch]::StartNew()
            $payload | & $jmayor hook 2>$null | Out-Null
            $watch.Elapsed.TotalMilliseconds
        }
        [math]::Round(($times | Sort-Object)[18])
    } finally {
        $env:JPLAN_ROOT = $previous
        Remove-Item $probeRoot -Recurse -Force
    }
}

function Test-KnowsHook([string]$binary) {
    if (-not (Test-Path $binary)) { return $false }
    $output = '' | & $binary hook 2>&1 | Out-String
    $output -notmatch 'unknown command'
}

function Get-TaskLine([string]$name) {
    if ($SkipSchedule) { return 'skipped' }
    if (-not $IsWindows) { return 'n/a' }
    $task = Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue
    if (-not $task) { return 'not registered' }
    "$($task.State), last result $((Get-ScheduledTaskInfo -TaskName $name).LastTaskResult)"
}

function Get-T3ProjectLines($config) {
    $t3 = if ($config.t3Command) { $config.t3Command } else { 't3' }
    $seen = @{}
    foreach ($project in @($config.t3Projects)) {
        try {
            $global:LASTEXITCODE = 0
            $text = & $t3 thread list --project $project --json 2>&1 | Out-String
            if ($LASTEXITCODE -ne 0) { throw ($text.Trim() -split "`n")[0] }
            $ids = @(@($text | ConvertFrom-Json) | ForEach-Object { $_.threadId } | Sort-Object)
            $signature = $ids -join ','
            if ($signature -and $seen.ContainsKey($signature)) { "t3 project ${project}: duplicate of $($seen[$signature])"; continue }
            if ($signature) { $seen[$signature] = $project }
            "t3 project ${project}: ok ($($ids.Count) threads)"
        } catch {
            "t3 project ${project}: error: $($_.Exception.Message)"
        }
    }
}

function Invoke-Status {
    $config = if (Test-Path $configPath) { Get-Content $configPath -Raw | ConvertFrom-Json } else { $null }
    $settings = Read-Settings
    $state = if (Test-Path (Join-Path $mayorRoot 'state.json')) { Get-Content (Join-Path $mayorRoot 'state.json') -Raw | ConvertFrom-Json } else { $null }
    $inbox = if (Test-Path (Join-Path $mayorRoot 'inbox.json')) { Get-Content (Join-Path $mayorRoot 'inbox.json') -Raw | ConvertFrom-Json } else { $null }

    Write-Output "config: $(if ($config) { "$configPath enabled=$($config.enabled) link=$($config.link)" } else { 'missing' })"
    Write-Output "runner: $(if ($config) { $config.runner } else { 'n/a' })"
    if ($config) { Get-T3ProjectLines $config }
    foreach ($hookEvent in $hookEvents) {
        $registered = $settings.hooks -and $settings.hooks[$hookEvent] -and (@($settings.hooks[$hookEvent]) | Where-Object { Test-MayorHook $_ })
        Write-Output "hook ${hookEvent}: $(if ($registered) { 'registered' } else { 'not registered' })"
    }
    Write-Output "task ${syncTask}: $(Get-TaskLine $syncTask)"
    Write-Output "task ${dailyTask}: $(Get-TaskLine $dailyTask)"
    Write-Output "guard file: $(if (Test-Path $guardFile) { 'present' } else { 'missing' })"
    Write-Output "last sync: $(if ($state) { $state.syncedAt } else { 'never' })"
    Write-Output "last prune: $(if ($state -and $state.lastPrune) { $state.lastPrune } else { 'never' })"
    Write-Output "open inbox items: $(if ($inbox) { @($inbox.items | Where-Object state -eq 'open').Count } else { 0 })"
    if (Test-Path $jmayor) {
        Write-Output "jmayor present: yes"
        Write-Output "jmayor hook p95 of 20 calls: $(Measure-HookLatency) ms"
    } else {
        Write-Output "jmayor present: no ($jmayor is missing; rerun install)"
    }
    if (Test-Path $jplan) {
        Write-Output "jplan knows hook: $(if (Test-KnowsHook $jplan) { 'yes (session linking active)' } else { 'no (session linking inactive; rerun install)' })"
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
