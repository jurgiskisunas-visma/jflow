package main

import (
	"bytes"
	"html/template"
)

var feedbackTemplate = template.Must(template.New("feedback").Funcs(template.FuncMap{"short": short, "statusClass": statusClass}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>PR feedback</title>
<style>
/* T3's theme variables win when the page is rendered in a thread; the hex values are the standalone fallback. */
:root { color-scheme: light dark; --pf-fg: var(--foreground, #1f2328); --pf-muted: var(--muted-foreground, #59636e); --pf-line: var(--border, #d1d9e0); --pf-card: var(--card, #f6f8fa);
  --pf-ok: var(--success, #1a7f37); --pf-ok-bg: var(--success-surface, #dafbe1); --pf-bad: var(--destructive, #cf222e); --pf-bad-bg: var(--destructive-surface, #ffebe9);
  --pf-warn: var(--warning, #9a6700); --pf-warn-bg: var(--warning-surface, #fff8c5); --pf-info: var(--info, #0969da); --pf-info-bg: var(--accent-surface, #ddf4ff); }
@media (prefers-color-scheme: dark) {
  :root { --pf-fg: var(--foreground, #e6edf3); --pf-muted: var(--muted-foreground, #9198a1); --pf-line: var(--border, #30363d); --pf-card: var(--card, #151b23);
    --pf-ok: var(--success, #3fb950); --pf-ok-bg: var(--success-surface, #12261e); --pf-bad: var(--destructive, #f85149); --pf-bad-bg: var(--destructive-surface, #2d1214);
    --pf-warn: var(--warning, #d29922); --pf-warn-bg: var(--warning-surface, #272115); --pf-info: var(--info, #4493f8); --pf-info-bg: var(--accent-surface, #121d2f); }
}
* { box-sizing: border-box; }
body { margin: 0; color: var(--pf-fg); font: 14px/1.5 var(--font-sans, system-ui, -apple-system, "Segoe UI", sans-serif); }
td:nth-child(3) { white-space: nowrap; }
a { color: var(--pf-info); }
.banner { padding: 12px 16px; border-radius: 8px; font-weight: 600; font-size: 16px; margin-bottom: 20px; }
.banner.clear { background: var(--pf-ok-bg); color: var(--pf-ok); border: 1px solid var(--pf-ok); }
.banner.blocked { background: var(--pf-bad-bg); color: var(--pf-bad); border: 1px solid var(--pf-bad); }
section { background: var(--pf-card); border: 1px solid var(--pf-line); border-radius: 8px; padding: 16px; margin-bottom: 20px; }
h2 { margin: 0 0 8px; font-size: 15px; word-break: break-all; }
.meta { color: var(--pf-muted); margin-bottom: 10px; }
.pills { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.pill { padding: 2px 10px; border-radius: 999px; font-size: 12px; border: 1px solid currentColor; }
.ok { color: var(--pf-ok); background: var(--pf-ok-bg); }
.bad { color: var(--pf-bad); background: var(--pf-bad-bg); }
.warn { color: var(--pf-warn); background: var(--pf-warn-bg); }
.info { color: var(--pf-info); background: var(--pf-info-bg); }
.muted { color: var(--pf-muted); }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; vertical-align: top; padding: 6px 8px; border-top: 1px solid var(--pf-line); }
th { color: var(--pf-muted); font-weight: 600; font-size: 12px; }
td.status span { display: inline-block; padding: 0 8px; border-radius: 4px; font-size: 12px; font-weight: 600; }
.note { color: var(--pf-bad); font-size: 12px; }
</style>
</head>
<body>
{{if .Blocked}}<div class="banner blocked">{{.Open}} open - merge blocked{{if .Truncated}} (truncated at 100){{end}}{{if .Failed}} (lookup failed){{end}}</div>
{{else}}<div class="banner clear">merge gate clear</div>
{{end}}
{{range .PRs}}<section>
<h2><a href="{{.URL}}">{{.URL}}</a></h2>
{{if .Error}}<div class="note">lookup failed: {{.Error}}</div>
{{else}}<div class="meta">state {{.State}}{{if .Draft}} <span class="pill warn">draft</span>{{end}} &middot; head {{short .Head}} &middot; {{.Open}} open of {{len .Items}}{{if .Truncated}} &middot; <span class="pill bad">truncated at 100</span>{{end}}</div>
<div class="pills"><span class="pill ok">{{.Checks.Passed}} passed</span>{{range .Checks.Failed}}<span class="pill bad">{{.}}</span>{{end}}{{range .Checks.Pending}}<span class="pill warn">{{.}}</span>{{end}}</div>
{{if .Items}}<table>
<tr><th>Status</th><th>Kind</th><th>Author</th><th>Where</th><th>Text</th><th>Evidence</th></tr>
{{range .Items}}<tr>
<td class="status"><span class="{{statusClass .Status}}">{{.Status}}</span></td>
<td>{{.Kind}}</td>
<td>{{.Author}}</td>
<td>{{if .Path}}{{.Path}}{{if .Line}}:{{.Line}}{{end}}{{if .Outdated}} <span class="muted">(outdated)</span>{{end}}{{end}}</td>
<td>{{if .URL}}<a href="{{.URL}}">{{.Excerpt}}</a>{{else}}{{.Excerpt}}{{end}}</td>
<td>{{.Evidence}}{{if .Note}}<div class="note">{{.Note}}</div>{{end}}</td>
</tr>
{{end}}</table>
{{else}}<div class="muted">no feedback items</div>
{{end}}{{end}}</section>
{{end}}</body>
</html>
`))

func statusClass(status string) string {
	switch status {
	case "open":
		return "bad"
	case "fixed", "resolved":
		return "ok"
	case "noise":
		return "muted"
	case "deferred":
		return "warn"
	}
	return "info"
}

func renderFeedbackHTML(prs []feedbackPR) []byte {
	view := struct {
		PRs                        []feedbackPR
		Open                       int
		Blocked, Truncated, Failed bool
	}{PRs: prs}
	for _, p := range prs {
		view.Open += p.Open
		view.Truncated = view.Truncated || p.Truncated
		view.Failed = view.Failed || p.Error != ""
		view.Blocked = view.Blocked || p.blocked()
	}
	var b bytes.Buffer
	if err := feedbackTemplate.Execute(&b, view); err != nil {
		return []byte("<!DOCTYPE html><p>render failed: " + template.HTMLEscapeString(err.Error()) + "</p>")
	}
	return b.Bytes()
}
