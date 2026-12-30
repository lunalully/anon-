package reporting

import (
	"bytes"
	"html/template"
	"strings"
	"time"

	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

type htmlEvidenceGroup struct {
	Module     string
	ModuleName string
	Items      []models.Evidence
}

type htmlView struct {
	Inv         *models.Investigation
	Groups      []htmlEvidenceGroup
	GeneratedAt time.Time
}

var reportFuncs = template.FuncMap{
	"fmtTime":     fmtTime,
	"fmtDuration": fmtDuration,
	"moduleName":  moduleDisplayName,
	"statusClass": statusClass,
	"entityText":  entityText,
	"safeURL": func(raw string) template.URL {
		if abs, ok := helpers.AbsoluteHTTPURL(raw); ok {
			// Only validated http(s) URLs are allowed into href attributes.
			return template.URL(abs) // #nosec G203 -- scheme validated by AbsoluteHTTPURL
		}
		return template.URL("#")
	},
	"hasURL": func(raw string) bool {
		_, ok := helpers.AbsoluteHTTPURL(raw)
		return ok
	},
	"confClass": func(c models.Confidence) string {
		return strings.ToLower(string(c))
	},
	"factorClass": func(w int) string {
		if w < 0 {
			return "negative"
		}
		return "positive"
	},
	"join": strings.Join,
	"truncate": func(s string, n int) string {
		return helpers.Truncate(s, n)
	},
	"add": func(a, b int) int { return a + b },
	"weightSign": func(w int) string {
		if w > 0 {
			return "+"
		}
		return ""
	},
}

var reportTemplate = template.Must(template.New("anon-report").Funcs(reportFuncs).Parse(htmlReportTemplate))

// RenderHTML renders a complete, self-contained dark/neon-green HTML report.
func RenderHTML(inv *models.Investigation) ([]byte, error) {
	groups := []htmlEvidenceGroup{}
	for _, g := range groupEvidenceByModule(inv.Evidence) {
		groups = append(groups, htmlEvidenceGroup{Module: g.Module, ModuleName: moduleDisplayName(g.Module), Items: g.Items})
	}
	view := htmlView{Inv: inv, Groups: groups, GeneratedAt: time.Now().UTC()}
	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, view); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

const htmlReportTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="ANON Intelligence Framework">
<title>ANON Report — {{.Inv.Query}}</title>
<style>
:root{
  --bg:#040806; --panel:#08120c; --panel-2:#0b1810; --line:#123d26; --line-soft:#0d2a1a;
  --text:#d8f5e2; --muted:#79b892; --dim:#3f7a58; --neon:#4dff88; --bright:#a8ffc4;
  --mid:#25d36b; --deep:#0f7a43; --black:#020503; --mono:ui-monospace,"JetBrains Mono","Fira Code","Cascadia Code",Menlo,Consolas,monospace;
}
*{box-sizing:border-box}
html{background:var(--bg)}
body{margin:0;background:
  radial-gradient(1100px 500px at 50% -180px,rgba(77,255,136,.10),transparent 70%),
  repeating-linear-gradient(0deg,rgba(77,255,136,.018) 0,rgba(77,255,136,.018) 1px,transparent 1px,transparent 4px),
  var(--bg);
  color:var(--text);font-family:var(--mono);font-size:14px;line-height:1.55}
a{color:var(--neon);text-decoration:none;border-bottom:1px dotted var(--dim)}
a:hover{color:var(--bright);border-bottom-color:var(--neon)}
.wrap{max-width:1180px;margin:0 auto;padding:32px 22px 60px}
header.hero{border:1px solid var(--line);background:linear-gradient(180deg,rgba(77,255,136,.07),rgba(8,18,12,.94));padding:26px 26px 22px;position:relative;overflow:hidden}
header.hero:before{content:"";position:absolute;inset:0;pointer-events:none;
  background:repeating-linear-gradient(0deg,rgba(0,0,0,.16) 0,rgba(0,0,0,.16) 1px,transparent 1px,transparent 3px);opacity:.35}
.ascii{color:var(--neon);font-size:15px;line-height:1.08;margin:0 0 14px;white-space:pre;text-shadow:0 0 14px rgba(77,255,136,.45);position:relative}
.hero h1{margin:0;font-size:clamp(22px,3.2vw,34px);letter-spacing:.06em;color:var(--bright);font-weight:700;position:relative}
.hero h1 span{color:var(--neon)}
.hero .sub{color:var(--muted);margin-top:8px;position:relative;word-break:break-word}
.hero .chips{margin-top:16px;display:flex;flex-wrap:wrap;gap:8px;position:relative}
.chip{border:1px solid var(--line);background:rgba(4,8,6,.6);padding:4px 9px;color:var(--muted);font-size:12px}
.chip b{color:var(--bright);font-weight:600}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(165px,1fr));gap:10px;margin-top:14px}
.card{border:1px solid var(--line);background:var(--panel);padding:14px 15px;position:relative}
.card:after{content:"";position:absolute;left:0;top:0;width:24px;height:1px;background:var(--neon)}
.card .k{font-size:11px;letter-spacing:.13em;text-transform:uppercase;color:var(--dim)}
.card .v{font-size:26px;color:var(--neon);font-weight:700;margin-top:3px;line-height:1.1}
.card .h{color:var(--muted);font-size:11px;margin-top:4px}
.callout{border-left:3px solid var(--neon);background:rgba(77,255,136,.055);padding:12px 16px;margin:18px 0 4px;color:var(--muted);font-size:13px}
.callout b{color:var(--bright)}
section{margin-top:30px}
.sec-head{display:flex;align-items:baseline;gap:12px;border-bottom:1px solid var(--line);padding-bottom:8px;margin-bottom:14px}
.sec-head h2{margin:0;font-size:17px;letter-spacing:.08em;text-transform:uppercase;color:var(--bright)}
.sec-head .count{color:var(--dim);font-size:12px}
.subhead{display:flex;align-items:center;gap:10px;margin:22px 0 8px;color:var(--neon);font-size:13px;letter-spacing:.06em}
.subhead .line{flex:1;height:1px;background:linear-gradient(90deg,var(--line),transparent)}
.subhead .n{color:var(--dim)}
.table-wrap{border:1px solid var(--line);background:var(--panel);overflow-x:auto}
table{width:100%;border-collapse:collapse;min-width:760px}
th,td{text-align:left;vertical-align:top;padding:10px 12px;border-bottom:1px solid var(--line-soft)}
tr:last-child td{border-bottom:none}
th{font-size:11px;text-transform:uppercase;letter-spacing:.1em;color:var(--dim);font-weight:600;background:rgba(77,255,136,.035);white-space:nowrap}
td.evidence-cell{max-width:430px}
.kind{display:inline-block;font-size:10px;color:var(--dim);border:1px solid var(--line-soft);padding:1px 5px;margin-right:5px;letter-spacing:.04em}
.ev-title{color:var(--bright);font-weight:600;word-break:break-word}
.ev-value{color:var(--text);word-break:break-word;margin-top:2px}
.ev-url{color:var(--muted);font-size:12px;word-break:break-all;margin-top:3px}
.snippet{color:var(--muted);font-size:12px;margin-top:6px;word-break:break-word}
.why{margin:0;padding-left:16px;color:var(--muted);font-size:12px}
.why li{margin-bottom:4px}
.note{color:var(--dim);font-size:11px;margin-top:6px}
.badge{display:inline-block;padding:2px 7px;font-size:10px;letter-spacing:.08em;border:1px solid var(--line);white-space:nowrap}
.badge.high,.badge.verified{background:var(--neon);color:var(--black);border-color:var(--neon);font-weight:700}
.badge.medium,.badge.potential{border-color:var(--mid);color:var(--bright)}
.badge.low,.badge.unverified{border-color:var(--line);color:var(--muted);border-style:dashed}
.time{color:var(--dim);font-size:11px;white-space:nowrap}
.num{color:var(--neon);white-space:nowrap}
.rel{border:1px solid var(--line);background:var(--panel);margin-bottom:12px}
.rel.verified{border-left:3px solid var(--neon)}
.rel.potential{border-left:3px solid var(--mid)}
.rel.unverified{border-left:3px dashed var(--dim)}
.rel-head{display:flex;flex-wrap:wrap;align-items:center;gap:9px;padding:10px 14px;border-bottom:1px solid var(--line-soft);background:rgba(77,255,136,.03)}
.rel-head .kindtag{color:var(--muted);font-size:12px}
.rel-head .score{margin-left:auto;color:var(--muted);font-size:12px}
.rel-head .score b{color:var(--neon);font-size:16px}
.edge{display:grid;grid-template-columns:1fr auto 1fr;gap:12px;align-items:center;padding:14px}
.edge .node{border:1px solid var(--line-soft);background:var(--panel-2);padding:9px 11px;min-width:0}
.edge .node small{display:block;color:var(--dim);font-size:10px;text-transform:uppercase;letter-spacing:.1em;margin-bottom:3px}
.edge .node .lbl{color:var(--bright);font-weight:600;word-break:break-word}
.edge .node .val{color:var(--muted);font-size:11px;word-break:break-all;margin-top:2px}
.edge .arrow{color:var(--neon);font-size:20px}
.factors{display:flex;flex-wrap:wrap;gap:7px;padding:0 14px 12px}
.factor{font-size:11px;border:1px solid var(--line-soft);padding:4px 8px;color:var(--muted);background:rgba(4,8,6,.45)}
.factor b{color:var(--neon);font-weight:700;margin-right:4px}
.factor.negative{border-style:dashed}
.factor.negative b{color:var(--dim)}
.factor code{color:var(--dim);font-size:10px;margin-left:5px}
.rel details{border-top:1px solid var(--line-soft);padding:9px 14px;color:var(--muted);font-size:12px}
.rel summary{cursor:pointer;color:var(--dim);font-size:11px;letter-spacing:.06em;text-transform:uppercase}
.rel ul{margin:8px 0 2px;padding-left:18px}
.empty{border:1px dashed var(--line);padding:18px;color:var(--muted);background:var(--panel)}
.audit-status{font-size:11px;letter-spacing:.05em}
.ok{color:var(--neon)} .muted{color:var(--muted)} .dim{color:var(--dim)}
footer{margin-top:38px;border-top:1px solid var(--line);padding-top:16px;color:var(--dim);font-size:11px}
footer b{color:var(--muted)}
@media (max-width:720px){.edge{grid-template-columns:1fr}.edge .arrow{transform:rotate(90deg);text-align:center}.wrap{padding:18px 12px 40px}.ascii{font-size:10px}}
@media print{body{background:#fff;color:#000}.wrap{max-width:none;padding:0}header.hero,.card,.table-wrap,.rel,.edge .node,.empty{background:#fff;border-color:#888}.ascii,.hero h1,.hero h1 span,.card .v,.ev-title,.edge .node .lbl,.sec-head h2,.num{color:#000;text-shadow:none}.badge.high,.badge.verified{background:#000;color:#fff}.muted,.dim,.h,.sub,.k,.time,.snippet,.why,.note{color:#333}a{color:#000}.rel{break-inside:avoid}}
</style>
</head>
<body>
<div class="wrap">
<header class="hero">
<pre class="ascii" aria-label="ANON">    ▄▀█ █▄░█ █▀█ █▄░█
    █▀█ █░▀█ █▄█ █░▀█</pre>
<h1>ANON <span>//</span> INTELLIGENCE REPORT</h1>
<div class="sub">Target: <b>{{.Inv.Query}}</b> · Kind: {{.Inv.Kind}} · Investigation <b>{{.Inv.ID}}</b></div>
<div class="chips">
  <span class="chip">VERSION <b>{{.Inv.ANONVersion}}</b></span>
  <span class="chip">STARTED <b>{{fmtTime .Inv.StartedAt}}</b></span>
  <span class="chip">DURATION <b>{{fmtDuration .Inv.DurationMS}}</b></span>
  <span class="chip">SCHEMA <b>{{.Inv.SchemaVersion}}</b></span>
</div>
</header>

<div class="grid">
  <div class="card"><div class="k">Evidence</div><div class="v">{{.Inv.Summary.Evidence}}</div><div class="h">normalized public observations</div></div>
  <div class="card"><div class="k">Unique profiles</div><div class="v">{{.Inv.Summary.UniqueProfiles}}</div><div class="h">distinct profile URLs</div></div>
  <div class="card"><div class="k">Sources checked</div><div class="v">{{.Inv.Summary.SourcesChecked}}</div><div class="h">{{.Inv.Summary.ModulesRun}} module task(s)</div></div>
  <div class="card"><div class="k">Verified links</div><div class="v">{{.Inv.Summary.Verified}}</div><div class="h">direct public cross-references</div></div>
  <div class="card"><div class="k">Potential</div><div class="v">{{.Inv.Summary.Potential}}</div><div class="h">multiple agreeing signals</div></div>
  <div class="card"><div class="k">Unverified</div><div class="v">{{.Inv.Summary.Unverified}}</div><div class="h">weak or single shared attribute</div></div>
</div>

<div class="callout"><b>Assessment note.</b> ANON correlates public evidence; it does not prove that accounts belong to the same person. <b>VERIFIED</b> means a direct public cross-reference exists between artifacts (for example an email in commit metadata or a website field matching a discovered page), not that one human controls every artifact. Always review the original sources and the limitations listed with each relationship.</div>

<section>
  <div class="sec-head"><h2>Evidence</h2><span class="count">{{.Inv.Summary.Evidence}} item(s) · grouped by collection module</span></div>
  {{if not .Groups}}<div class="empty">No evidence was collected for this investigation. Review module execution notes below.</div>{{end}}
  {{range .Groups}}
  <div class="subhead"><span>{{.ModuleName}}</span><span class="n">{{len .Items}} item(s)</span><span class="line"></span><span class="n">module: {{.Module}}</span></div>
  <div class="table-wrap">
  <table>
    <thead><tr><th style="width:36%">Observation</th><th>Source</th><th>Confidence</th><th style="width:30%">Why / notes</th><th>Collected (UTC)</th></tr></thead>
    <tbody>
    {{range .Items}}
    <tr>
      <td class="evidence-cell">
        <span class="kind">{{.Kind}}</span><span class="ev-title">{{.Label}}</span>
        <div class="ev-value">{{.Value}}</div>
        {{if hasURL .URL}}<div class="ev-url"><a href="{{safeURL .URL}}" target="_blank" rel="noopener noreferrer nofollow">{{truncate .URL 110}}</a></div>{{end}}
        {{if .Snippet}}<div class="snippet">{{.Snippet}}</div>{{end}}
      </td>
      <td><span class="muted">{{.Source}}</span>{{if .HTTPStatus}}<div class="note">HTTP {{.HTTPStatus}}</div>{{end}}</td>
      <td><span class="badge {{confClass .Confidence}}">{{.Confidence}}</span></td>
      <td>
        {{if .Reasons}}<ul class="why">{{range .Reasons}}<li>{{.}}</li>{{end}}</ul>{{end}}
        {{if .Notes}}<div class="note">{{.Notes}}</div>{{end}}
      </td>
      <td><span class="time">{{fmtTime .CollectedAt}}</span></td>
    </tr>
    {{end}}
    </tbody>
  </table>
  </div>
  {{end}}
</section>

<section>
  <div class="sec-head"><h2>Identity correlation</h2><span class="count">{{.Inv.Summary.Relationships}} relationship(s) · verified {{.Inv.Summary.Verified}} · potential {{.Inv.Summary.Potential}} · unverified {{.Inv.Summary.Unverified}}</span></div>
  {{if not .Inv.Relationships}}<div class="empty">No scored relationship met the minimum threshold (25/100). This is a normal outcome for common names or unverified handles.</div>{{end}}
  {{range $i, $r := .Inv.Relationships}}
  <article class="rel {{statusClass $r.Status}}">
    <div class="rel-head">
      <span class="badge {{statusClass $r.Status}}">{{$r.Status}}</span>
      <span class="kindtag">{{$r.Kind}}</span>
      <span class="score"><b>{{$r.Score}}</b>/100 · {{$r.Confidence}}</span>
    </div>
    <div class="edge">
      <div class="node"><small>From · {{$r.From.Type}}</small><div class="lbl">{{$r.From.Label}}</div><div class="val">{{$r.From.Value}}</div></div>
      <div class="arrow">→</div>
      <div class="node"><small>To · {{$r.To.Type}}</small><div class="lbl">{{$r.To.Label}}</div><div class="val">{{$r.To.Value}}</div></div>
    </div>
    <div class="factors">
      {{range $r.Factors}}<span class="factor {{factorClass .Weight}}"><b>{{weightSign .Weight}}{{.Weight}}</b>{{.Description}}<code>{{.Code}}</code></span>{{end}}
    </div>
    <details>
      <summary>Limitations, evidence references & scoring transparency</summary>
      {{if $r.Limitations}}<ul>{{range $r.Limitations}}<li>{{.}}</li>{{end}}</ul>{{end}}
      {{if $r.EvidenceIDs}}<div class="note">Evidence IDs: {{join $r.EvidenceIDs ", "}}</div>{{end}}
      <div class="note">Score = sum of listed factor weights, clamped to 0–100. VERIFIED requires a direct cross-reference factor and score ≥ 75; POTENTIAL requires score ≥ 50; otherwise UNVERIFIED. The factor table is documented in docs/CONFIDENCE.md.</div>
    </details>
  </article>
  {{end}}
</section>

<section>
  <div class="sec-head"><h2>Module execution</h2><span class="count">{{len .Inv.ModuleRuns}} task(s)</span></div>
  {{if not .Inv.ModuleRuns}}<div class="empty">No module run records were attached to this investigation.</div>{{else}}
  <div class="table-wrap">
  <table>
    <thead><tr><th>Module / target</th><th>Status</th><th>Results</th><th>Sources</th><th>Duration</th><th>Notes / errors</th></tr></thead>
    <tbody>
    {{range .Inv.ModuleRuns}}
    <tr>
      <td><span class="ev-title">{{.Module}}</span><div class="ev-url">{{.Target.Type}}: {{.Target.Value}}{{if .Target.Origin}} · {{.Target.Origin}}{{end}}</div></td>
      <td><span class="audit-status {{if eq .Status "completed"}}ok{{else}}muted{{end}}">{{.Status}}</span></td>
      <td class="num">{{.Results}}</td>
      <td class="num">{{.SourcesChecked}}</td>
      <td class="time">{{fmtDuration .DurationMS}}</td>
      <td>
        {{if .Notes}}<ul class="why">{{range .Notes}}<li>{{.}}</li>{{end}}</ul>{{end}}
        {{if .Errors}}<ul class="why">{{range .Errors}}<li>error: {{.}}</li>{{end}}</ul>{{end}}
      </td>
    </tr>
    {{end}}
    </tbody>
  </table>
  </div>
  {{end}}
  {{if .Inv.Errors}}<div class="callout"><b>Run-level notes/errors:</b> {{join .Inv.Errors " · "}}</div>{{end}}
  {{if .Inv.Notes}}<div class="callout"><b>Investigation notes:</b> {{join .Inv.Notes " · "}}</div>{{end}}
</section>

<footer>
  <b>ANON Intelligence Framework</b> · report generated {{fmtTime .GeneratedAt}} · public-source OSINT only.<br>
  This report may contain personal data. Handle it lawfully, minimize retention, and respect platform terms and privacy rights. Signals are not verdicts: verify every correlation against the linked original sources.
</footer>
</div>
</body>
</html>
`
