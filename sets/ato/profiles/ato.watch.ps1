# Runs one source of the ATO log watch (the "watch" entry of ato.json) against PROD and writes az's JSON to -Out.
# Read-only. Never az account set and never az login: the subscription is passed per call.
param(
    [Parameter(Mandatory)][ValidateSet('backend-exceptions', 'backend-traces', 'frontend-exceptions')][string]$Source,
    [Parameter(Mandatory)][ValidatePattern('^\d{4}-\d{2}-\d{2}T00:00:00Z$')][string]$From,
    [Parameter(Mandatory)][string]$Out
)

$workspaceName = $Source -like 'frontend-*' ? 'law-ato-appinsfrontend-prod' : 'law-ato-appins-prod'
$workspace = az monitor log-analytics workspace show --subscription PROD-ATCOR-VCDM --resource-group rg-ato-prod-shared --workspace-name $workspaceName --query customerId -o tsv
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# Comment lines go first: joined into one line, a // would swallow the rest of the query.
$kql = ((Get-Content (Join-Path $PSScriptRoot "ato.watch.$Source.kql")) -notmatch '^\s*//') -join ' '
az monitor log-analytics query --workspace $workspace --analytics-query $kql.Replace('{from}', $From) -o json > $Out
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# On Windows az writes a redirected stream in the ANSI code page; JSON has to be UTF-8.
$bytes = [IO.File]::ReadAllBytes($Out)
try { [void][Text.UTF8Encoding]::new($false, $true).GetString($bytes) }
catch {
    $ansi = [Text.Encoding]::GetEncoding([int](Get-ItemPropertyValue 'HKLM:\SYSTEM\CurrentControlSet\Control\Nls\CodePage' ACP))
    [IO.File]::WriteAllText($Out, $ansi.GetString($bytes))
}
