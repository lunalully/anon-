package terminal

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lunalully/anon-/pkg/models"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// ModuleTitle returns the display name for a module ID.
func ModuleTitle(id string) string {
	switch id {
	case "username":
		return "Username Intelligence"
	case "github":
		return "GitHub Intelligence"
	case "social":
		return "Social Intelligence"
	case "person":
		return "Person Intelligence"
	case "web":
		return "Web & Digital Footprint"
	case "email":
		return "Email Intelligence"
	case "correlation":
		return "Correlation Engine"
	default:
		return id
	}
}

// Live renders a spinner, progress bar and task completion lines from engine
// progress events. In non-animated mode it degrades to plain completion lines.
type Live struct {
	ui      *UI
	enabled bool
	label   string

	mu         sync.Mutex
	active     bool
	spinnerIdx int
	tasksDone  int
	tasksTotal int
	taskModule string
	taskTarget string
	stageDone  int
	stageTotal int
	results    int
	sources    int
	stopCh     chan struct{}
	doneCh     chan struct{}
	stopped    bool
}

// NewLive creates a live renderer. enabled is true only when animations are
// enabled and stdout is a terminal.
func (u *UI) NewLive(label string) *Live {
	return &Live{ui: u, enabled: u.Animations, label: label}
}

// Start begins the spinner ticker.
func (l *Live) Start() {
	if !l.enabled {
		return
	}
	l.mu.Lock()
	l.active = true
	l.stopCh = make(chan struct{})
	l.doneCh = make(chan struct{})
	l.drawLocked()
	l.mu.Unlock()
	go func() {
		defer close(l.doneCh)
		t := time.NewTicker(90 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-l.stopCh:
				return
			case <-t.C:
				l.mu.Lock()
				if l.active {
					l.spinnerIdx++
					l.drawLocked()
				}
				l.mu.Unlock()
			}
		}
	}()
}

// Stop halts the ticker and clears the live line.
func (l *Live) Stop() {
	if !l.enabled {
		return
	}
	l.mu.Lock()
	if !l.active || l.stopped {
		l.mu.Unlock()
		return
	}
	l.stopped = true
	close(l.stopCh)
	done := l.doneCh
	l.mu.Unlock()
	<-done
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active {
		fmt.Fprint(l.ui.Out, "\r\x1b[2K")
		l.active = false
	}
}

// Update consumes one engine progress event.
func (l *Live) Update(ev models.ProgressEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch ev.Type {
	case "planned":
		l.tasksTotal = ev.Total
	case "task_started":
		l.taskModule = ev.Module
		l.taskTarget = ev.Target
		l.stageDone = 0
		l.stageTotal = 0
		l.results = 0
		l.sources = 0
		if l.enabled && l.active {
			l.drawLocked()
		}
	case "source":
		if ev.Module != "" {
			l.taskModule = ev.Module
		}
		if ev.Target != "" {
			l.taskTarget = ev.Target
		}
		l.stageDone = ev.Completed
		l.stageTotal = ev.Total
		l.results = ev.Results
		l.sources = ev.Sources
		// The ticker redraws; avoid excessive terminal writes on deep probes.
	case "task_finished":
		l.tasksDone = ev.Completed
		if ev.Total > 0 {
			l.tasksTotal = ev.Total
		}
		// Switch the bar back to overall task progress for the next redraw.
		l.stageDone, l.stageTotal = 0, 0
		l.results, l.sources = 0, 0
		line := l.taskLine(ev)
		if l.enabled && l.active {
			fmt.Fprint(l.ui.Out, "\r\x1b[2K")
			fmt.Fprintln(l.ui.Out, line)
			l.drawLocked()
		} else {
			l.ui.writef("%s\n", line)
		}
	}
}

func (l *Live) taskLine(ev models.ProgressEvent) string {
	var glyph string
	switch ev.Status {
	case "completed":
		glyph = l.ui.Neon("[✓]")
	case "partial":
		glyph = l.ui.Mid("[~]")
	case "failed":
		glyph = l.ui.Neon("[✗]")
	default:
		glyph = l.ui.Mid("[!]")
	}
	title := l.ui.Bright(ModuleTitle(ev.Module))
	target := l.ui.Text(" @ " + ev.Target)
	stats := fmt.Sprintf("%d results · %d sources · %s", ev.Results, ev.Sources, Duration(ev.DurationMS))
	if ev.Status != "completed" {
		stats += " · " + ev.Status
	}
	if ev.Message != "" && ev.Status != "completed" {
		stats += " · " + truncatePlain(ev.Message, 90)
	}
	return fmt.Sprintf("  %s %s%s %s %s", glyph, title, target, l.ui.Deep("—"), l.ui.Muted(stats))
}

func truncatePlain(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

func (l *Live) drawLocked() {
	if !l.active {
		return
	}
	width := l.ui.Width() - 1
	if width < 40 {
		width = 40
	}
	done, total := l.stageDone, l.stageTotal
	if total <= 0 {
		done, total = l.tasksDone, l.tasksTotal
	}
	pct := 0
	if total > 0 {
		pct = done * 100 / total
		if pct > 100 {
			pct = 100
		}
		if pct < 0 {
			pct = 0
		}
	}
	barWidth := 22
	filled := pct * barWidth / 100
	bar := "[" + strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled) + "]"
	spinner := spinnerFrames[l.spinnerIdx%len(spinnerFrames)]
	tasks := fmt.Sprintf("tasks %d/%d", l.tasksDone, l.tasksTotal)
	prefixPlain := fmt.Sprintf("%s %s %3d%%  %s", spinner, bar, pct, tasks)
	activity := ""
	if l.taskModule != "" {
		activity = fmt.Sprintf("%s @ %s", ModuleTitle(l.taskModule), l.taskTarget)
	} else {
		activity = l.label
	}
	counters := ""
	if l.stageTotal > 0 {
		counters = fmt.Sprintf("results %d · sources %d/%d", l.results, l.sources, l.stageTotal)
	}
	avail := width - displayWidth(prefixPlain) - 2
	if len(counters) > 0 {
		avail -= displayWidth(counters) + 2
	}
	if avail < 8 {
		counters = ""
		avail = width - displayWidth(prefixPlain) - 2
	}
	activity = truncateWidth(activity, avail)
	line := "\r\x1b[2K" + l.ui.Neon(spinner) + " " + l.ui.Mid(bar) + " " + l.ui.Bright(fmt.Sprintf("%3d%%", pct)) +
		"  " + l.ui.Muted(tasks) + "  " + l.ui.Text(activity)
	if counters != "" {
		line += "  " + l.ui.Muted(counters)
	}
	fmt.Fprint(l.ui.Out, line)
}
