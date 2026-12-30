package terminal

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/lunalully/anon-/pkg/models"
)

func TestBannerAndTheme(t *testing.T) {
	var buf bytes.Buffer
	ui := NewUI(&buf, &buf, Options{Color: true, Animations: true, Spinner: true, Language: "en"})
	if ui.Color || ui.Animations || ui.Spinner || ui.TTY {
		t.Errorf("non-TTY buffer should disable color/animations: %+v", ui)
	}
	ui.Banner("1.0.0", []models.ModuleInfo{
		{ID: "username", Name: "Username Intelligence", Enabled: true},
		{ID: "web", Name: "Web & Digital Footprint", Enabled: false},
	})
	out := buf.String()
	for _, want := range []string{"▄▀█", "A N O N", "INTELLIGENCE FRAMEWORK", "VERSION 1.0.0", "SYSTEM READY", "MODULES 02 LOADED", "DISABLED 01", "[✓] Username Intelligence", "[~] Web & Digital Footprint (disabled)"} {
		if !strings.Contains(out, want) {
			t.Errorf("banner missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("non-TTY banner should not contain ANSI colors")
	}

	buf.Reset()
	ui.Lang = "pt-BR"
	ui.Interactive = true
	ui.Banner("1.0.0", nil)
	if !strings.Contains(buf.String(), "Inteligência de Identidade Digital") || !strings.Contains(buf.String(), "PRONTO") {
		t.Errorf("pt-BR banner missing translations: %s", buf.String())
	}

	// Force color for unit checks.
	ui.Color = true
	if got := ui.Neon("x"); !strings.Contains(got, "\x1b[") || !strings.HasSuffix(got, "\x1b[0m") {
		t.Errorf("Neon not colored: %q", got)
	}
	if got := ui.Dim("y"); !strings.Contains(got, "\x1b[2m") {
		t.Errorf("Dim missing dim code: %q", got)
	}
	if got := ui.ConfidenceBadge(models.ConfidenceHigh); !strings.Contains(got, "[HIGH]") || !strings.Contains(got, "\x1b[") {
		t.Errorf("ConfidenceBadge = %q", got)
	}
	if got := ui.StatusBadge(models.RelationPotential); !strings.Contains(got, "POTENTIAL") {
		t.Errorf("StatusBadge = %q", got)
	}
}

func TestTableAlignmentTruncationAndANSI(t *testing.T) {
	var buf bytes.Buffer
	ui := NewUI(&buf, &buf, Options{})
	ui.Color = false
	longValue := strings.Repeat("long-value-", 16) // > default table width, forces truncation
	ui.Table([]string{"NAME", "VALUE"}, [][]string{
		{"alpha", "one"},
		{"longer-name", longValue},
		{"unicode", "café ☕"},
	})
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("table lines = %d: %q", len(lines), buf.String())
	}
	// Header and rows share the same column start position for column 2.
	headerCol := strings.Index(lines[0], "VALUE")
	row1Col := strings.Index(lines[2], "one")
	if headerCol <= 0 || row1Col != headerCol {
		t.Errorf("columns misaligned: header=%d row=%d\n%s", headerCol, row1Col, buf.String())
	}
	if !strings.Contains(buf.String(), "…") {
		t.Error("long cell should be truncated with ellipsis")
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Error("table should have no ANSI when color disabled")
	}
}

func TestWidthHelpers(t *testing.T) {
	if got := displayWidth("\x1b[38;2;1;2;3mhello\x1b[0m"); got != 5 {
		t.Errorf("displayWidth ANSI = %d, want 5", got)
	}
	if got := displayWidth("café"); got != 4 {
		t.Errorf("displayWidth café = %d", got)
	}
	if got := displayWidth("日本"); got != 4 {
		t.Errorf("displayWidth CJK = %d, want 4", got)
	}
	if got := truncateWidth("hello world", 6); displayWidth(got) > 6 || !strings.HasSuffix(got, "…") {
		t.Errorf("truncateWidth = %q (%d)", got, displayWidth(got))
	}
	if got := padCell("hi", 5); got != "hi   " {
		t.Errorf("padCell = %q", got)
	}
	if got := truncateWidth("hello", 10); got != "hello" {
		t.Errorf("truncateWidth short = %q", got)
	}
}

func TestLiveRendererPlainAndAnimated(t *testing.T) {
	var buf bytes.Buffer
	ui := NewUI(&buf, &buf, Options{})
	live := ui.NewLive("Starting")
	live.Start() // disabled: no-op
	live.Update(models.ProgressEvent{Type: "planned", Total: 2})
	live.Update(models.ProgressEvent{Type: "task_started", Module: "username", Target: "luna", Total: 2})
	live.Update(models.ProgressEvent{Type: "source", Module: "username", Target: "luna", Stage: "site", Source: "Reddit", Completed: 1, Total: 4, Results: 1, Sources: 1})
	live.Update(models.ProgressEvent{Type: "task_finished", Module: "username", Target: "luna", Status: "partial", Completed: 1, Total: 2, Results: 1, Sources: 4, DurationMS: 1500})
	live.Update(models.ProgressEvent{Type: "task_finished", Module: "github", Target: "luna", Status: "completed", Completed: 2, Total: 2, Results: 2, Sources: 3, DurationMS: 500})
	live.Stop()
	out := buf.String()
	for _, want := range []string{"[~]", "Username Intelligence @ luna", "1 results", "4 sources", "1.5s", "partial", "[✓]", "GitHub Intelligence @ luna"} {
		if !strings.Contains(out, want) {
			t.Errorf("plain live output missing %q:\n%s", want, out)
		}
	}

	// Animated path (force animations on a buffer for deterministic checks).
	buf.Reset()
	ui2 := NewUI(&buf, &buf, Options{})
	ui2.Animations = true
	ui2.Color = false
	live2 := ui2.NewLive("Initializing")
	live2.Start()
	live2.Update(models.ProgressEvent{Type: "planned", Total: 2})
	live2.Update(models.ProgressEvent{Type: "task_started", Module: "username", Target: "luna", Total: 2})
	live2.Update(models.ProgressEvent{Type: "source", Module: "username", Target: "luna", Stage: "site", Completed: 2, Total: 4, Results: 1, Sources: 2})
	time.Sleep(120 * time.Millisecond)
	live2.Update(models.ProgressEvent{Type: "task_finished", Module: "username", Target: "luna", Status: "completed", Completed: 1, Total: 2, Results: 2, Sources: 4, DurationMS: 900})
	time.Sleep(110 * time.Millisecond)
	live2.Stop()
	// Stop is idempotent.
	live2.Stop()
	anim := buf.String()
	for _, want := range []string{"\r\x1b[2K", "tasks 0/2", "Username Intelligence @ luna", "results 1", "█", "░"} {
		if !strings.Contains(anim, want) {
			t.Errorf("animated live output missing %q:\n%q", want, anim)
		}
	}
}

func TestDurationAndModuleTitle(t *testing.T) {
	cases := map[int64]string{0: "0ms", 500: "500ms", 1500: "1.5s", 61500: "1m01s"}
	for ms, want := range cases {
		if got := Duration(ms); got != want {
			t.Errorf("Duration(%d) = %q, want %q", ms, got, want)
		}
	}
	for id, want := range map[string]string{"username": "Username Intelligence", "github": "GitHub Intelligence", "correlation": "Correlation Engine", "x": "x"} {
		if got := ModuleTitle(id); got != want {
			t.Errorf("ModuleTitle(%q) = %q", id, got)
		}
	}
}
