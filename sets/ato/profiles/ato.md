# ATO: project notes

What a session should know before working here. One dated line per fact; delete a line that turns out wrong. Under 60 lines.

## Traps

- 2026-11-13: Several repos hold untracked secret files that git does not ignore (`tna/build/docker/.env`, `taxation/docs/local-secrets-*.md`). Stage explicit paths only; the hook blocks sweeping `git add`.
- 2026-11-13: Six Core project files run `TASKKILL /F /IM` in a build target. A build in one checkout can kill services started from another.
- 2026-11-13: Marketplace skills that test `[ -d ".git" ]` stop in a linked worktree. Run them from the main checkout.
- 2026-11-13: `az` tokens expire daily. Refresh before telemetry queries, or use the Grafana path.
- 2026-12-10: Jira moved to Jira Cloud: every new ticket is `TAC-*` on spiris.atlassian.net (Atlassian MCP, cloudId `spiris.atlassian.net`; default type `Technical Task`, subtask `Sub-task`; epic via `parent`). jira.visma.com is no longer used; old `ATO-*` tickets live in the Cloud backup project `ATO` (same MCP, only for closing them; Feature Flag field `customfield_10363`). Only BUB stays on jira.visma.com. PR title checkers accept `^(ATO|TAC)-`. Details in `ato.json` → `jira`.

- 2026-11-19: A new `PackageVersion` line in core or Recon `Directory.Packages.props` (a transitive pin too) triggers the NuGet checker: a blocking review until the author confirms the license.
- 2026-11-19: `npm update <pkg>` and `overrides` + `npm install` on Windows (npm 10.9.4) strip `libc` fields from unrelated lockfile entries in Core.WebApp. For a one-entry bump, edit the lockfile entry and check the hash with `npm view <pkg>@<v> dist.integrity`, then `npm ci`.
- 2026-11-19: core has separate `Directory.Packages.props` files under `src/apps/admintool`, `publicapi` and `toolsite` that do not import the root one. A root pin does not reach them.
- 2026-11-19: `aikido_issues_list` is disabled for the workspace (400). Until the MCP permission is on, screenshots are the only record.
- 2026-11-19: `ato-agents:webapp-package-updater` has no Write tool: it cannot write its report file. Save its final message yourself.

- 2026-11-19: No XML comment on a package pin line (props or csproj). The owner removes them; the reason goes in the commit and PR.
- 2026-11-19: A fix in common.common goes first: merge and publish, then the services take the new package versions in their own PRs.

## Worktree builds

- 2026-11-26 (from j-crew): Worktree provisioning: when `package-lock.json` is byte-identical to the main checkout's, junction `node_modules` (`New-Item -ItemType Junction`), else `npm ci`. Copy the gitignored local config files. Build once before the implementer starts.
- 2026-11-26 (from j-crew): Taxation: the WebApp/WebJob `PreBuild` runs `TASKKILL /IM Taxation.WebApp.exe` machine-wide. Build and test worktrees with `-p:DEPENDABOT=true`.
- 2026-11-26 (from j-crew): Core: no skip property for the `TASKKILL` PreBuild. Pass `-p:CustomAfterMicrosoftCommonTargets=<file>` where the file holds an empty `<Target Name="PreBuild" />`, and run dotnet from PowerShell (Git Bash mangles the path).
- 2026-11-26 (from j-crew): Core LocalDB data tests under `.claude\worktrees\` exceed the 259-character .mdf path limit: pass a short `--results-directory` (`D:\tr\<KEY>`). A lone csproj that references Core.Data fails on `$(SolutionDir)`: build through the slnf.
- 2026-11-26 (from j-crew): ato-host: `start.ps1` does not notice a branch switch in its service clones and runs stale `bin/`; `dotnet build` the service after every checkout. Company setup there needs `ASB_CONNECTION_STRING` (core-worker), or there is no browser test data.

## Native slot (main checkout)

- 2026-11-26 (from j-crew): Landing a branch in the main checkout: tracked uncommitted changes there mean stop and ask, never stash. Record the original branch and the `package-lock.json` hash. `git -C <worktree> checkout --detach` frees the branch, then `git checkout <branch>` in the main checkout; `npm ci` only when the lock hash changed; build once. Afterwards restore the original branch, and say so when its `node_modules` no longer match.
- 2026-11-26 (from j-crew): Services running from the main checkout lock `bin/`, `obj/`, `dist/` and serve stale code: restart them on the new build. Never stop a PID you did not start; ask the owner once, with PID, port and the exact command.
- 2026-11-26 (from j-crew): `git worktree remove` can fail on Windows with `Invalid argument`: use `--force`, delete the folder, `git worktree prune`.
- 2026-11-26 (from j-crew): Red CI on a PR: `/ato-fix-red-pr` classifies each failure as PR_BUG, MASTER_BUG, FLAKY or INFRA. Only a PR_BUG is fixed on the branch; a MASTER_BUG gets its own PR; FLAKY and INFRA are rerun.

## Environment

- 2026-11-13: Two stacks can run side by side: native on ports 5xxx from `D:\Projects\ATO`, Aspire on ports 15xxx from `D:\Projects\ato-host` (`D:\Projects\ato.apphost` is an older copy, last commit 2026-09-11).
- 2026-11-13: Aspire ports are constants in `ato-host\src\AtoHost.AppHost\AtoEndpoints.cs`; the CORS lists and the login redirect in `build/docker/local-config*.env` repeat them as literals.

- 2026-11-20: Aspire slot (`D:\Projects\ato-host`) works for backend validation: `rdctl start` (the command never returns, run it in the background), land the branch with `git fetch <worktree> <branch>` + `git checkout --detach FETCH_HEAD` in `ato-host\core`, `start.ps1 -Wait -NoPrompt`, afterwards `stop.ps1`, `git checkout master`, release the lock. On ato-host branch `ATO-19073-hot-reload` every webapp dies under `dotnet watch` (`IRazorViewEngine`): start with process variables `WATCH_DOTNET=none WATCH_ANGULAR=none WATCH_BROWSER_REFRESH=off`.
- 2026-11-20: Company export/import without a browser on the Aspire stack: token `client_id=AdminTool` (secret in `ato-host\core\appsettings.Development.local.json`) + `identityProvider`/`nameIdentifier`; `POST :15016/api/export`, `POST api/admin/import/CreateCompanyFromExport` (AO identity). The ToolSite client gets 403 there. An export that includes `tna` forces keep-original-ids and is refused next to its source company: export `core,recon,tax`. Scripts: `ato/ATO-20830/evidence/local-validation/scripts/`.
- 2026-11-20: The ATO UI test repo (SIE fixtures, `scripts/local-matrix`) is `Visma-AO-Solutions-AdvisoryTools/playwright.uitests`; `D:\Projects\playwright.uitests` is a different repo. Its scripts hard-code `sqlcmd -S localhost -E`; on the Aspire stack SQL is inside the `sql-server` container.

## What works

- 2026-11-13: Every behaviour change behind a feature flag; reviewers ask for it otherwise.
- 2026-11-19: Taxation PR title check (`.github/checkers/pr-title-checker_config.json`) rejects any comma in the title. Use 'with'/'and'.
- 2026-11-19: Taxation App Service PR CI 'Start SQL LocalDB' can fail repeatedly (sqlservr error 575, 'SQL Server process failed to start') on ato-ghrunner-win-8core VMs; runner fault, not the PR. Needed 4 attempts on #10053. Check not required by master rules.
