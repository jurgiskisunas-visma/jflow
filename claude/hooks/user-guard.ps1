# PreToolUse hook: deterministic guards for the mistakes that already cost real damage.
# Registered in ~/.claude/settings.json. Fails open on anything unexpected.
# Covers secret sweeps, remote SQL and outbound posts only; destructive DB/git/docker commands are left to a safety plugin.
# Tests: hooks/tests/user-guard.tests.ps1

[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'

$payloadText = [Console]::In.ReadToEnd()
if ([string]::IsNullOrWhiteSpace($payloadText)) { exit 0 }

try { $payload = $payloadText | ConvertFrom-Json -ErrorAction Stop } catch { exit 0 }

$tool = [string]$payload.tool_name

function Deny([string]$reason) {
    [Console]::Error.WriteLine($reason)
    exit 2
}

# Outbound actions are never blocked, only handed to the user for a yes.
function Ask([string]$what) {
    $decision = @{
        hookSpecificOutput = @{
            hookEventName            = 'PreToolUse'
            permissionDecision       = 'ask'
            permissionDecisionReason = "Outbound action: $what. Nothing leaves the machine without your yes."
        }
    }
    [Console]::Out.WriteLine(($decision | ConvertTo-Json -Compress -Depth 4))
    exit 0
}

# 3b. Jira and Slack writes through any MCP connection.
if ($tool -like 'mcp__*') {
    if ($tool -notmatch '(?i)jira|atlassian|slack') { exit 0 }
    $op = $tool -replace '^mcp__.*__', ''
    if ($op -match '(?i)_draft$') { exit 0 }
    $isWrite = $op -match '(?i)^(jira|slack)_(add|update|create|send|schedule|complete)_'
    if (-not $isWrite) {
        # Atlassian MCP (Jira Cloud) uses camelCase ops; executeWrite/executeDestructive run any discovered write.
        if ($op -cmatch '^(get|search|list|lookup|fetch|discover|atlassianUserInfo|executeRead$)') { exit 0 }
        if ($op -match '(?i)(^|_)(get|search|list|read|current|preflight|meta|download|draft|lookup|find)(_|$)') { exit 0 }
        $isWrite = $op -match '(?i)(transition|assign|comment|create|update|delete|link|send|schedule|reaction|add|upload|edit|execute)'
    }
    if ($isWrite) { Ask "$op via MCP" }
    exit 0
}

if ($tool -notin @('Bash', 'PowerShell', 'pwsh', 'cmd')) { exit 0 }

$cmd = [string]$payload.tool_input.command
if ([string]::IsNullOrWhiteSpace($cmd)) { exit 0 }

# 1. git add/stage that sweeps the tree — pulls untracked, non-gitignored secret files into commits.
#    One such commit pushed a .env with live tokens; a rotation followed.
#    Global options (-C <dir>, -c k=v, --git-dir=...) may sit between `git` and the subcommand.
$gitAdd = [regex]'(?i)\bgit(?:\.exe)?(?:\s+(?:-[cC]\s+(?:"[^"]*"|''[^'']*''|\S+)|--?[\w-]+(?:=(?:"[^"]*"|\S+))?))*\s+(?:add|stage)\b([^|;&\r\n]*)'
foreach ($m in $gitAdd.Matches($cmd)) {
    $tokens = @($m.Groups[1].Value -split '\s+' | Where-Object { $_ } | ForEach-Object { $_.Trim('"', "'") })
    if ($tokens -ccontains '-u' -or $tokens -contains '--update') { continue }
    foreach ($t in $tokens) {
        # git accepts unique prefixes of long options (--al, --no-ignore-rem).
        $longSweep = $t.Length -ge 3 -and ('--all'.StartsWith($t) -or ($t.Length -ge 6 -and '--no-ignore-removal'.StartsWith($t)))
        $fromFile = $t -match '^--pathspec-f'
        $sweeps = $t -cmatch '^-[a-zA-Z]*A[a-zA-Z]*$' -or $longSweep -or $fromFile -or
                  $t -match '^(\.[\\/]*|(\.[\\/])+\.?|:/|:\(top[^)]*\)|\*(\.\*)?)$'
        if ($sweeps) {
            Deny @'
BLOCKED: `git add` that sweeps the tree (-A, --all, ., ./, :/, *).
Repos can hold untracked, non-gitignored secret files (a .env with live tokens, local
secrets notes); a sweep commits them. Run `git status`, then stage explicit paths:
  git add <path1> <path2>
'@
        }
    }
}

# 2. sqlcmd against a non-local server — local dev use is routine, remote writes are not.
#    -S stays case-sensitive: -s is sqlcmd's column separator.
if ($cmd -match '(?i)\b(sqlcmd|Invoke-Sqlcmd)\b') {
    $servers = @(
        [regex]::Matches($cmd, '(?:(?i:\s--server|\s-ServerInstance)|\s-S|\s/S)\s*[:=]?\s*["'']?([^"''\s]+)') +
        [regex]::Matches($cmd, '(?i)SQLCMDSERVER\s*=\s*["'']?([^"''\s;]+)')
    ) | ForEach-Object { $_.Groups[1].Value }
    foreach ($server in $servers) {
        $isLocal = $server -match '^(?i)(\(localdb\)|localhost|127\.0\.0\.1|\.|\(local\)|tcp:localhost|tcp:127\.0\.0\.1)([\\,].*)?$'
        if (-not $isLocal) {
            Deny "BLOCKED: sqlcmd against non-local server '$server'. Local dev databases only from an agent. Run remote/prod queries yourself, or use a read-only MCP query tool."
        }
    }
}

# 3a. GitHub posts. Wrong-session and over-broad prompts already posted approvals and comments.
$short = if ($cmd.Length -gt 200) { $cmd.Substring(0, 200) + '...' } else { $cmd }

# 3c. Merge gate. TAC-119 #202 merged while notes in the approving review were unread: a merge needs the feedback ledger clear.
#     Returns @(exitCode, text); exitCode 'err' when the check could not run.
function Get-MergeFeedback([string]$command, [string]$cwd) {
    if ($env:JFLOW_FEEDBACK_STUB) { $parts = $env:JFLOW_FEEDBACK_STUB -split '\|', 2; return , @($parts[0], $parts[1]) }
    try {
        $url = [regex]::Match($command, 'https://github\.com/[^/\s"'']+/[^/\s"'']+/pull/\d+').Value
        if (-not $url) {
            $m = [regex]::Match($command, '(?i)\bpr\s+merge\s+(\d+)')
            if (-not $m.Success) { return , @('err', 'no PR number or URL in the merge command') }
            $repo = [regex]::Match($command, '(?:--repo|-R)[\s=]+["'']?([^\s"'']+)').Groups[1].Value
            $ghArgs = @('pr', 'view', $m.Groups[1].Value, '--json', 'url', '-q', '.url') + $(if ($repo) { @('--repo', $repo) } else { @() })
            $url = if ($cwd -and (Test-Path $cwd)) { Push-Location $cwd; try { (& gh @ghArgs 2>$null) } finally { Pop-Location } } else { (& gh @ghArgs 2>$null) }
            if ($LASTEXITCODE -ne 0 -or -not $url) { return , @('err', 'gh could not resolve the PR URL') }
        }
        $jplan = (Get-Command jplan -ErrorAction SilentlyContinue).Source
        if (-not $jplan) { $jplan = Join-Path $HOME ".claude/bin/$($IsWindows ? 'jplan.exe' : 'jplan')" }
        if (-not (Test-Path $jplan)) { return , @('err', 'jplan not found') }
        $text = (& $jplan feedback "$url".Trim() 2>&1 | Out-String)
        $code = if ($LASTEXITCODE -in 0, 1) { "$LASTEXITCODE" } else { 'err' }
        return , @($code, $text)
    }
    catch { return , @('err', $_.Exception.Message) }
}

if ($cmd -match '(?i)\bgh(?:\.exe)?\s+pr\s+merge\b') {
    $result = Get-MergeFeedback $cmd ([string]$payload.cwd)
    $code, $text = [string]$result[0], [string]$result[1]
    $lines = (@("$text" -split "\r?\n" | Where-Object { $_.Trim() }) | Select-Object -First 15) -join "`n"
    $forced = $cmd -match 'JFLOW_FORCE_MERGE\s*='
    switch ($code) {
        '0' { Ask "gh pr merge, feedback clear [$short]" }
        '1' {
            if ($forced) { Ask "FORCE MERGE ignoring open feedback:`n$lines`n[$short]" }
            Deny "BLOCKED: open PR feedback (merge gate).`n$lines`nAddress it (jflow follow-up card), or get the owner's explicit yes to ignore these items and prefix the command with JFLOW_FORCE_MERGE=`"<reason>`"."
        }
        default { Ask "gh pr merge, feedback check failed: $lines [$short]" }
    }
}

if ($cmd -match '(?i)\bgh(?:\.exe)?\s+pr\s+(review|comment|close|ready)\b') { Ask "gh pr $($Matches[1]) [$short]" }
if ($cmd -match '(?is)\bgh(?:\.exe)?\s+pr\s+edit\b.*?--(add|remove)-(reviewer|assignee)') { Ask "gh pr edit reviewers or assignees [$short]" }
if ($cmd -match '(?i)\bgh(?:\.exe)?\s+issue\s+(comment|create|close)\b') { Ask "gh issue $($Matches[1]) [$short]" }
# Any word may be quoted, a line may continue (` or \), the executable may be called with &, and flags may sit between the words of one command.
$joined = ($cmd -replace '[`\\]\r?\n', ' ') -replace '["'']', ''
if ($joined -match '(?i)\bjplan(?:\.exe)?\s[^|;&\r\n]*?(?<![\w.-])release\s[^|;&\r\n]*?(?<![\w.-])accept(?![\w.-])') { Ask "jplan release accept, a non-green test result is let through [$short]" }
if ($joined -match '(?i)\bgh(?:\.exe)?\s[^|;&\r\n]*?(?<![\w.-])workflow\s[^|;&\r\n]*?(?<![\w.-])run(?![\w.-])') { Ask "gh workflow run [$short]" }
if ($joined -match '(?i)\bgh(?:\.exe)?\s[^|;&\r\n]*?(?<![\w.-])run\s[^|;&\r\n]*?(?<![\w.-])rerun(?![\w.-])') { Ask "gh run rerun, a deploy run starts again [$short]" }

$ghApi = [regex]::Match($cmd, '(?i)\bgh(?:\.exe)?\s+api\b([^|;&\r\n]*)')
if ($ghApi.Success) {
    $apiArgs = $ghApi.Groups[1].Value
    $methodMatch = [regex]::Match($apiArgs, '(?i)(?:-X|--method)[\s=]*["'']?([A-Za-z]+)')
    $hasFields = $apiArgs -cmatch '(^|\s)(-f|-F|--field|--raw-field|--input)(\s|=)'
    if ($apiArgs -match '(?i)\bgraphql\b') {
        # A mutation kept in a file cannot be read here, so a file-fed query asks too.
        if ($apiArgs -match '(?i)mutation' -or $apiArgs -match '=@') { Ask "gh api graphql write [$short]" }
    }
    elseif ($methodMatch.Success) {
        if ($methodMatch.Groups[1].Value -ne 'GET') { Ask "gh api $($methodMatch.Groups[1].Value.ToUpper()) [$short]" }
    }
    elseif ($hasFields) { Ask "gh api with fields, POST by default [$short]" }
}

exit 0
