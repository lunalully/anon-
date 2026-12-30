package reporting

import (
	"bytes"
	"html/template"

	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

type simpleHTMLView struct {
	Target   string
	Date     string
	Findings []SimpleFinding
}

var simpleHTMLFuncs = template.FuncMap{
	"safeURL": func(raw string) template.URL {
		if abs, ok := helpers.AbsoluteHTTPURL(raw); ok {
			// Only validated http(s) links reach href attributes.
			return template.URL(abs) // #nosec G203 -- scheme validated by AbsoluteHTTPURL
		}
		return template.URL("#")
	},
}

var simpleHTMLTemplate = template.Must(template.New("anon-simple-report").Funcs(simpleHTMLFuncs).Parse(simpleHTML))

// RenderHTML renders a minimal, self-contained dark/green list report:
// target header followed by "where it was found — link" entries.
func RenderHTML(inv *models.Investigation) ([]byte, error) {
	if inv == nil {
		return nil, errNilInvestigation
	}
	view := simpleHTMLView{
		Target:   inv.Query,
		Date:     reportDate(inv),
		Findings: SimpleFindings(inv),
	}
	var buf bytes.Buffer
	if err := simpleHTMLTemplate.Execute(&buf, view); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

const simpleHTML = `<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="ANON">
<title>ANON — {{.Target}}</title>
<style>
:root{--bg:#050806;--line:#123d26;--text:#d8f5e2;--neon:#4dff88;--bright:#a8ffc4;--muted:#79b892;--mono:ui-monospace,"JetBrains Mono","Fira Code",Menlo,Consolas,monospace}
*{box-sizing:border-box}
html{background:var(--bg)}
body{margin:0;background:var(--bg);color:var(--text);font-family:var(--mono);font-size:15px;line-height:1.55}
main{max-width:920px;margin:0 auto;padding:40px 20px 64px}
header{border-bottom:1px solid var(--line);margin-bottom:18px;padding-bottom:14px}
.brand{color:var(--neon);font-size:12px;font-weight:700;letter-spacing:.24em}
h1{margin:8px 0 4px;color:var(--bright);font-size:clamp(22px,4vw,30px);line-height:1.25;word-break:break-word}
.date{margin:0;color:var(--muted);font-size:12px}
ul{list-style:none;margin:0;padding:0}
li{display:flex;flex-wrap:wrap;gap:4px 10px;align-items:baseline;padding:11px 2px;border-bottom:1px solid #0d2a1a}
.name{color:var(--text);font-weight:600;word-break:break-word}
.sep{color:#2f6f4f}
a{color:var(--neon);text-decoration:none;word-break:break-all}
a:hover{color:var(--bright);text-decoration:underline}
.empty{margin:22px 0 0;padding:16px;border:1px dashed var(--line);color:var(--muted)}
@media print{body{background:#fff;color:#000}.brand,h1,a{color:#000}.date,.sep,.empty{color:#444}li{border-color:#bbb}}
</style>
</head>
<body>
<main>
<header>
  <div class="brand">ANON</div>
  <h1>{{.Target}}</h1>
  {{if .Date}}<p class="date">{{.Date}}</p>{{end}}
</header>
{{if .Findings}}
<ul>
  {{range .Findings}}<li><span class="name">{{.Name}}</span><span class="sep">—</span><a href="{{safeURL .Link}}" target="_blank" rel="noopener noreferrer nofollow">{{.Link}}</a></li>
  {{end}}
</ul>
{{else}}
<p class="empty">Nenhum resultado com link.</p>
{{end}}
</main>
</body>
</html>
`
