# Table-driven tests for user-guard.ps1. Usage: pwsh -NoProfile -File user-guard.tests.ps1 [-Script <path>]
param([string]$Script = (Join-Path $PSScriptRoot '../user-guard.ps1'))

$jira = 'mcp__claude_ai_Atlassian_Jira__'
$cloud = 'mcp__claude_ai_Atlassian_MCP__'
$slack = 'mcp__claude_ai_Slack__'
$cases = @(
    @('deny',  'Bash', 'git add -A'),
    @('deny',  'Bash', 'git add --all'),
    @('deny',  'Bash', 'git add .'),
    @('deny',  'Bash', 'git add ./'),
    @('deny',  'Bash', 'git add -Av'),
    @('deny',  'Bash', 'git add :/'),
    @('deny',  'Bash', 'git add *'),
    @('deny',  'Bash', 'git stage .'),
    @('deny',  'Bash', 'git -C D:/Projects/ATO/core add .'),
    @('deny',  'PowerShell', 'git -C "D:\My Repos\core" add -A'),
    @('deny',  'Bash', 'git -c core.autocrlf=false add . && git commit -m x'),
    @('deny',  'Bash', 'cd tna && git status && git add .'),
    @('deny',  'Bash', 'git add --al'),
    @('deny',  'Bash', 'git add --no-ignore-rem'),
    @('deny',  'Bash', 'git add --pathspec-from-file=list.txt'),
    @('deny',  'Bash', 'git add ./.'),
    @('deny',  'PowerShell', 'git add .\'),
    @('deny',  'Bash', 'git add *.*'),
    @('deny',  'Bash', 'git add ":(top)"'),
    @('deny',  'Bash', 'sqlcmd -Sprod-sql.database.windows.net -Q "select 1"'),
    @('deny',  'PowerShell', 'Invoke-Sqlcmd -ServerInstance prod-sql.database.windows.net -Query "select 1"'),
    @('deny',  'PowerShell', '$env:SQLCMDSERVER="prod-sql.database.windows.net"; sqlcmd -Q "select 1"'),
    @('allow', 'Bash', 'sqlcmd -S localhost -s "," -Q "select 1"'),
    @('allow', 'PowerShell', 'Invoke-Sqlcmd -ServerInstance "(localdb)\MSSQLLocalDB" -Query "select 1"'),
    @('ask',   'Bash', 'gh api -XPOST repos/o/r/issues/1/comments'),
    @('ask',   'Bash', 'gh api --method=DELETE repos/o/r/issues/comments/9'),
    @('allow', 'Bash', 'git add src/Foo.cs tests/FooTests.cs'),
    @('allow', 'Bash', 'git -C D:/Projects/ATO/core add src/Foo.cs'),
    @('allow', 'Bash', 'git add -u'),
    @('allow', 'Bash', 'git add -p src/Foo.cs'),
    @('allow', 'Bash', 'git status'),
    @('allow', 'Bash', 'git commit -m "tidy"'),
    @('deny',  'Bash', 'sqlcmd -S prod-sql.database.windows.net -Q "select 1"'),
    @('allow', 'Bash', 'sqlcmd -S localhost -Q "select 1"'),
    @('ask',   'Bash', 'gh pr review 123 --approve'),
    @('ask',   'Bash', 'gh pr comment 123 --body "x"'),
    @('ask',   'PowerShell', 'gh pr merge 123 --squash', '0|feedback clear'),
    @('deny',  'Bash', 'gh pr merge 202 --merge', '1|  OPEN review R1 by mihai'),
    @('deny',  'Bash', 'gh pr merge https://github.com/o/r/pull/202 --auto --squash', '1|  OPEN thread T1 by raul'),
    @('ask',   'Bash', 'JFLOW_FORCE_MERGE="owner accepts" gh pr merge 202', '1|  OPEN review R1'),
    @('ask',   'PowerShell', '$env:JFLOW_FORCE_MERGE="owner accepts"; gh pr merge 202', '1|  OPEN review R1'),
    @('ask',   'Bash', 'gh pr merge 202 --squash', '0|feedback clear'),
    @('ask',   'Bash', 'gh pr merge 202 --auto', 'err|binary missing'),
    @('ask',   'Bash', 'gh pr ready https://github.com/o/r/pull/5'),
    @('ask',   'Bash', 'gh pr edit 5 --add-reviewer alice'),
    @('ask',   'Bash', "gh pr edit 5 \`n  --add-reviewer alice"),
    @('ask',   'PowerShell', "gh pr edit 5 ```n  --remove-assignee bob"),
    @('allow', 'Bash', 'gh pr edit 5 --body-file body.md'),
    @('ask',   'Bash', 'gh pr edit 5 --title "a|b" --add-reviewer alice'),
    @('ask',   'Bash', 'gh issue comment 5 --body "x"'),
    @('ask',   'Bash', 'gh api repos/o/r/pulls/1/comments -f body=hi'),
    @('ask',   'Bash', 'gh api -X POST repos/o/r/issues/1/comments'),
    @('ask',   'Bash', 'gh api graphql -f query=''mutation { resolveReviewThread(input:{threadId:"x"}) { thread { id } } }'''),
    @('ask',   'Bash', 'gh api graphql -F query=@reply.graphql'),
    @('allow', 'Bash', 'gh pr view 123 --json state'),
    @('allow', 'Bash', 'gh pr list --repo o/r'),
    @('allow', 'Bash', 'gh pr create --draft --title x --body y', '0|reviewed at abc1234'),
    @('deny',  'Bash', 'gh pr create --draft --title x --body y', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('allow', 'Bash', 'git push -u origin feat', '0|reviewed'),
    @('deny',  'Bash', 'git -C D:/wt/core-kill push', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('deny',  'PowerShell', 'cd D:\wt\core-kill; git push', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('deny',  'Bash', 'git --no-pager push origin feat', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('deny',  'PowerShell', '& "C:\Program Files\Git\cmd\git.exe" push', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('deny',  'Bash', 'git fetch && git -c user.name=x push', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('ask',   'Bash', 'JFLOW_FORCE_PUSH="owner accepts" git push', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('ask',   'Bash', 'git push', '3|not a git work tree'),
    @('ask',   'Bash', 'git push', '1|jplan: unknown command "push-gate"'),
    @('allow', 'Bash', 'git pull --rebase=false', '1|jflow delta gate: never called'),
    @('allow', 'Bash', 'git commit -m "make git push retry"', '1|jflow delta gate: never called'),
    @('allow', 'Bash', 'grep -n "git push" build.ps1', '1|jflow delta gate: never called'),
    @('ask',   'Bash', 'env X=1 git push', '0|never called'),
    @('ask',   'Bash', 'time git push origin feat', '0|never called'),
    @('ask',   'Bash', 'cd ~/x && git push', '0|reviewed'),
    @('ask',   'Bash', 'GIT_DIR=/x/.git git push', '0|reviewed'),
    @('ask',   'Bash', 'git push origin feat && env X=1 git push', '0|reviewed'),
    @('ask',   'Bash', 'cd D:/x && bash -c "git push"', '0|reviewed'),
    @('ask',   'PowerShell', 'pushd D:\x; git push; popd', '0|reviewed'),
    @('allow', 'Bash', 'git -C "D:/My path" push origin feat', '0|reviewed'),
    @('deny',  'PowerShell', 'if ($x) { git push }', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('deny',  'Bash', 'bash -c "git push origin feat"', '1|jflow delta gate: HEAD abc1234 is not reviewed'),
    @('allow', 'Bash', 'gh api repos/o/r/compare/a...main --jq .ahead_by'),
    @('allow', 'Bash', 'gh api -X GET repos/o/r/pulls -f state=open'),
    @('allow', 'Bash', 'gh api graphql -f query=''query { viewer { login } }'''),
    @('ask',   'Bash', 'jplan release accept ato core 20261215.092554 reason="flaky login test"'),
    @('ask',   'PowerShell', 'jplan release accept ato core 20261215.092554 reason="flaky login test"'),
    @('ask',   'Bash', '$HOME/.claude/bin/jplan.exe release accept core 20261215.092554 reason="flaky login test"'),
    @('ask',   'PowerShell', '& $HOME/.claude/bin/jplan.exe release accept core 20261215.092554 reason="flaky login test"'),
    @('ask',   'PowerShell', '& "$HOME/.claude/bin/jplan.exe" release accept ato core 1 reason="x"'),
    @('ask',   'Bash', '''C:/x/jplan.exe'' release accept ato core 1 reason="x"'),
    @('ask',   'Bash', 'jplan --root D:/planning release accept ato core 1 reason="x"'),
    @('allow', 'Bash', 'jplan release candidate ato core'),
    @('allow', 'Bash', 'jplan release status core'),
    @('ask',   'Bash', 'gh workflow run cd.yml -R o/r -f environment=prod'),
    @('ask',   'PowerShell', 'gh workflow run cd.yml -R o/r -f environment=prod'),
    @('ask',   'Bash', 'gh -R org/repo workflow run cd.yml'),
    @('ask',   'PowerShell', '& "gh.exe" workflow run x'),
    @('allow', 'Bash', 'gh workflow list'),
    @('allow', 'Bash', 'gh workflow view cd.yml'),
    @('allow', 'Bash', 'gh run list -w cd.yml'),
    @('ask',   'Bash', 'gh run rerun 50261832263 -R o/core'),
    @('ask',   'Bash', 'gh run rerun 50261832263 --failed'),
    @('ask',   'Bash', 'gh -R o/core run rerun 50261832263'),
    @('ask',   'PowerShell', '& "gh.exe" run rerun 50261832263 --job 7'),
    @('allow', 'Bash', 'gh run view 50261832263 -R o/core --log'),
    @('allow', 'Bash', 'gh run watch 50261832263'),
    @('ask',   'Bash', 'jplan release "accept" ato core 1 reason="x"'),
    @('ask',   'PowerShell', "& 'jplan' 'release' 'accept' ato core 1 reason=x"),
    @('ask',   'Bash', "jplan release \`n  accept ato core 1 reason=x"),
    @('ask',   'PowerShell', "jplan release ```n  accept ato core 1 reason=x"),
    @('ask',   'Bash', '"gh" "workflow" "run" cd.yml -f environment=prod'),
    @('ask',   'PowerShell', "gh 'workflow' run cd.yml"),
    @('ask',   'Bash', "gh workflow \`n  run cd.yml -f environment=prod"),
    @('ask',   'PowerShell', "gh workflow ```n  run cd.yml"),
    @('ask',   'Bash', '"gh" "run" "rerun" 50261832263'),
    @('ask',   'PowerShell', "& 'gh' run 'rerun' 50261832263"),
    @('ask',   'Bash', "gh run \`n  rerun 50261832263 --failed"),
    @('ask',   'PowerShell', "gh run ```n  rerun 50261832263"),
    @('allow', 'Bash', "gh run view 50261832263 \`n  --log"),
    @('allow', 'Bash', 'jplan release "status" core'),
    @('ask',   ($jira + 'jira_issues_transition'), ''),
    @('ask',   ($jira + 'jira_issues_assign'), ''),
    @('ask',   ($jira + 'jira_issues_comment'), ''),
    @('ask',   ($jira + 'jira_issues_create'), ''),
    @('ask',   ($jira + 'jira_issues_update'), ''),
    @('allow', ($jira + 'jira_issues_get'), ''),
    @('allow', ($jira + 'jira_issues_comments_get'), ''),
    @('allow', ($jira + 'jira_search_jql'), ''),
    @('allow', ($jira + 'jira_issue_create_preflight'), ''),
    @('allow', ($jira + 'jira_my_issues'), ''),
    @('ask',   ($cloud + 'createJiraIssue'), ''),
    @('ask',   ($cloud + 'editJiraIssue'), ''),
    @('ask',   ($cloud + 'transitionJiraIssue'), ''),
    @('ask',   ($cloud + 'addOrEditJiraIssueComment'), ''),
    @('ask',   ($cloud + 'executeWrite'), ''),
    @('ask',   ($cloud + 'executeDestructive'), ''),
    @('allow', ($cloud + 'getJiraIssue'), ''),
    @('allow', ($cloud + 'searchJiraIssuesUsingJql'), ''),
    @('allow', ($cloud + 'listJiraIssueComments'), ''),
    @('allow', ($cloud + 'executeRead'), ''),
    @('allow', ($cloud + 'discover'), ''),
    @('allow', ($cloud + 'atlassianUserInfo'), ''),
    @('ask',   ($slack + 'slack_send_message'), ''),
    @('ask',   ($slack + 'slack_add_list_record'), ''),
    @('allow', ($slack + 'slack_send_message_draft'), ''),
    @('allow', ($slack + 'slack_read_channel'), ''),
    @('allow', 'mcp__context7__query-docs', ''),
    @('allow', 'Read', '')
)

$failed = 0
foreach ($c in $cases) {
    $expected, $tool, $command, $stub = $c
    $payload = @{ tool_name = $tool; cwd = 'C:\cwd'; tool_input = @{ command = $command } } | ConvertTo-Json -Compress
    $env:JFLOW_FEEDBACK_STUB = $stub
    $env:JFLOW_PUSHGATE_STUB = $stub
    $errFile = New-TemporaryFile
    $out = $payload | pwsh -NoProfile -File $Script 2>$errFile
    $code = $LASTEXITCODE
    $err = Get-Content $errFile -Raw
    Remove-Item $errFile
    $env:JFLOW_FEEDBACK_STUB = $null
    $env:JFLOW_PUSHGATE_STUB = $null
    # A merge gate verdict must show the open items, or the human says yes blind.
    $items = if ($stub -match '^1\|') { [regex]::Escape(($stub -split '\|', 2)[1].Trim()) }
    if ($items -and $code -eq 2 -and "$err" -notmatch $items) { $code = 99 }
    if ($items -and $command -match 'FORCE_MERGE' -and "$out" -notmatch "FORCE MERGE.*$items") { $out = '' }
    $actual = if ($code -eq 2) { 'deny' } elseif ("$out" -match '"permissionDecision":"ask"') { 'ask' } elseif ($code -eq 0) { 'allow' } else { "exit $code" }
    $label = if ($command) { "$tool :: $command" } else { $tool }
    if ($actual -eq $expected) { "ok    $expected  $label" } else { $failed++; "FAIL  expected $expected got $actual  $label" }
}
# Push gate parsing: the folder and refs handed to jplan, payload cwd C:\cwd.
$parse = @(
    @('Bash', 'git push', 'dir=C:\cwd|refs='),
    @('Bash', 'git -C D:/wt/core-kill push origin feat', 'dir=D:/wt/core-kill|refs=feat'),
    @('Bash', 'git -C D:/a fetch && git -C D:/b push', 'dir=D:/b|refs='),
    @('Bash', 'cd /d/wt/x && git push origin +feat:feat other', 'dir=d:/wt/x|refs=feat,other'),
    @('PowerShell', "cd 'D:\it''s here'; git push", "dir=D:\it's here|refs="),
    @('Bash', 'git fetch; cd sub && git push origin HEAD:refs/heads/x', 'dir=C:\cwd\sub|refs=HEAD'),
    @('Bash', 'git push --all origin', 'dir=C:\cwd|refs=|all=1'),
    @('Bash', 'gh pr create --head fork:feat --title x', 'dir=C:\cwd|refs=feat|pr=1'),
    @('Bash', 'git -c user.name=x push', 'dir=C:\cwd|refs='),
    @('PowerShell', "git -C 'D:\it''s repo' push", "dir=D:\it's repo|refs="),
    @('Bash', 'git -c user.name="a b" push origin feat', 'dir=C:\cwd|refs=feat'),
    @('Bash', 'git push origin :', 'dir=C:\cwd|refs=|all=1'),
    @('Bash', 'git push --branches origin', 'dir=C:\cwd|refs=|all=1'),
    @('Bash', 'git push -o ci.skip origin feat', 'dir=C:\cwd|refs=feat'),
    @('PowerShell', 'Git push origin feat', 'dir=C:\cwd|refs=feat'),
    @('Bash', 'git -C D:/a push && git -C D:/b push origin x', 'dir=D:/a|refs=|dir=D:/b|refs=x'),
    @('PowerShell', 'Set-Location -Path D:\wt\y; git push', 'dir=D:\wt\y|refs='),
    @('PowerShell', 'Push-Location D:\wt\z; git push', 'dir=D:\wt\z|refs='),
    @('Bash', 'bash -c "git -C D:/q push"', 'dir=D:/q|refs='),
    @('Bash', 'cd ~/x && git push', '(not called)'),
    @('Bash', 'git push --al origin', 'dir=C:\cwd|refs=|all=1'),
    @('Bash', 'git push --mir=x origin', 'dir=C:\cwd|refs=|all=1'),
    @('Bash', 'git -c alias.x="-C D:/y" push origin feat', 'dir=C:\cwd|refs=feat'),
    @('PowerShell', 'git -C "D:\My path" push', 'dir=D:\My path|refs='),
    @('Bash', 'grep -n "git push" build.ps1', '(not called)')
)
$argsFile = Join-Path ([IO.Path]::GetTempPath()) "pushgate-args-$PID.txt"
foreach ($p in $parse) {
    $tool, $command, $want = $p
    $payload = @{ tool_name = $tool; cwd = 'C:\cwd'; session_id = 's'; tool_input = @{ command = $command } } | ConvertTo-Json -Compress
    Remove-Item -LiteralPath $argsFile -ErrorAction SilentlyContinue
    $env:JFLOW_PUSHGATE_ARGS_FILE = $argsFile
    $null = $payload | pwsh -NoProfile -File $Script 2>$null
    $env:JFLOW_PUSHGATE_ARGS_FILE = $null
    $got = if (Test-Path -LiteralPath $argsFile) { (Get-Content -LiteralPath $argsFile | Where-Object { $_ -notmatch '^(push-gate|session=)' }) -join '|' } else { '(not called)' }
    if ($got -eq $want) { "ok    parse  $command" } else { $failed++; "FAIL  parse  $command`n      want $want`n      got  $got" }
}
Remove-Item -LiteralPath $argsFile -ErrorAction SilentlyContinue
"--- $($cases.Count + $parse.Count) cases, $failed failed"
exit $failed
