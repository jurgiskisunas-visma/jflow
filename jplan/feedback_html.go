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
:root { color-scheme: light dark; --bg: #ffffff; --fg: #1f2328; --muted: #59636e; --line: #d1d9e0; --card: #f6f8fa;
  --ok: #1a7f37; --ok-bg: #dafbe1; --bad: #cf222e; --bad-bg: #ffebe9; --warn: #9a6700; --warn-bg: #fff8c5; --info: #0969da; --info-bg: #ddf4ff; }
@media (prefers-color-scheme: dark) {
  :root { --bg: #0d1117; --fg: #e6edf3; --muted: #9198a1; --line: #30363d; --card: #151b23;
    --ok: #3fb950; --ok-bg: #12261e; --bad: #f85149; --bad-bg: #2d1214; --warn: #d29922; --warn-bg: #272115; --info: #4493f8; --info-bg: #121d2f; }
}
* { box-sizing: border-box; }
body { margin: 0; padding: 24px; background: var(--bg); color: var(--fg); font: 14px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; }
a { color: var(--info); }
.banner { padding: 12px 16px; border-radius: 8px; font-weight: 600; font-size: 16px; margin-bottom: 20px; }
.banner.clear { background: var(--ok-bg); color: var(--ok); border: 1px solid var(--ok); }
.banner.blocked { background: var(--bad-bg); color: var(--bad); border: 1px solid var(--bad); }
section { background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 16px; margin-bottom: 20px; }
h2 { margin: 0 0 8px; font-size: 15px; word-break: break-all; }
.meta { color: var(--muted); margin-bottom: 10px; }
.pills { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.pill { padding: 2px 10px; border-radius: 999px; font-size: 12px; border: 1px solid currentColor; }
.ok { color: var(--ok); background: var(--ok-bg); }
.bad { color: var(--bad); background: var(--bad-bg); }
.warn { color: var(--warn); background: var(--warn-bg); }
.info { color: var(--info); background: var(--info-bg); }
.muted { color: var(--muted); }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; vertical-align: top; padding: 6px 8px; border-top: 1px solid var(--line); }
th { color: var(--muted); font-weight: 600; font-size: 12px; }
td.status span { display: inline-block; padding: 0 8px; border-radius: 4px; font-size: 12px; font-weight: 600; }
.note { color: var(--bad); font-size: 12px; }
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
