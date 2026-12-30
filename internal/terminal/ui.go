// Package terminal implements ANON's green-on-black terminal identity:
// banner, palette, tables, status lines, live spinner/progress rendering and
// small English/Portuguese interface strings.
package terminal

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/term"

	"github.com/lunalully/anon-/pkg/models"
)

// Truecolor ANSI sequences from the ANON green palette.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiNeon   = "\x1b[38;2;77;255;136m"  // #4dff88 primary neon
	ansiBright = "\x1b[38;2;168;255;196m" // #a8ffc4 pale highlight
	ansiMid    = "\x1b[38;2;37;211;107m"  // #25d36b medium green
	ansiDeep   = "\x1b[38;2;21;132;82m"   // #158452 deep green
	ansiText   = "\x1b[38;2;216;245;226m" // #d8f5e2 readable text
	ansiMuted  = "\x1b[38;2;121;184;146m" // #79b892 muted green
)

// Options configures a UI instance.
type Options struct {
	Color       bool
	Animations  bool
	Spinner     bool
	Compact     bool
	Language    string
	Interactive bool
}

// UI is a concurrency-safe terminal renderer.
type UI struct {
	Out         io.Writer
	Err         io.Writer
	Color       bool
	Animations  bool
	Spinner     bool
	Compact     bool
	Interactive bool
	TTY         bool
	Lang        string
	mu          sync.Mutex
}

// NewUI builds a UI, automatically disabling color/animations for non-TTY
// output, NO_COLOR and dumb terminals.
func NewUI(out, errOut io.Writer, opts Options) *UI {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	tty := isTerminal(out)
	dumb := strings.EqualFold(os.Getenv("TERM"), "dumb")
	noColor := strings.TrimSpace(os.Getenv("NO_COLOR")) != ""
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(opts.Language)), "pt") {
		lang = "pt-BR"
	}
	return &UI{
		Out: out, Err: errOut, Lang: lang, TTY: tty,
		Color:       opts.Color && tty && !noColor && !dumb,
		Animations:  opts.Animations && opts.Spinner && tty && !dumb,
		Spinner:     opts.Spinner && tty && !dumb,
		Compact:     opts.Compact,
		Interactive: opts.Interactive,
	}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

// Width returns the usable terminal width (defaults to 110).
func (u *UI) Width() int {
	if f, ok := u.Out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 40 {
			if w > 160 {
				return 160
			}
			return w
		}
	}
	return 110
}

// T selects an English or Portuguese string.
func (u *UI) T(en, pt string) string {
	if u.Lang == "pt-BR" {
		return pt
	}
	return en
}

func (u *UI) paint(code, s string) string {
	if !u.Color || s == "" {
		return s
	}
	return code + s + ansiReset
}

func (u *UI) Neon(s string) string   { return u.paint(ansiBold+ansiNeon, s) }
func (u *UI) Bright(s string) string { return u.paint(ansiBright, s) }
func (u *UI) Mid(s string) string    { return u.paint(ansiMid, s) }
func (u *UI) Deep(s string) string   { return u.paint(ansiDeep, s) }
func (u *UI) Text(s string) string   { return u.paint(ansiText, s) }
func (u *UI) Muted(s string) string  { return u.paint(ansiMuted, s) }
func (u *UI) Dim(s string) string    { return u.paint(ansiDim+ansiMuted, s) }
func (u *UI) Bold(s string) string   { return u.paint(ansiBold, s) }

func (u *UI) writef(format string, args ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintf(u.Out, format, args...)
}

// Printf writes formatted text to stdout.
func (u *UI) Printf(format string, args ...any) { u.writef(format, args...) }

// Println writes a text line to stdout.
func (u *UI) Println(args ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintln(u.Out, args...)
}

// Blank writes an empty line.
func (u *UI) Blank() { u.writef("\n") }

// Success prints a neon [✓] status line.
func (u *UI) Success(label, msg string, args ...any) {
	u.writef("%s %s %s\n", u.Neon("✓"), u.Bright(label), u.Text(fmt.Sprintf(msg, args...)))
}

// Info prints a medium [•] status line.
func (u *UI) Info(label, msg string, args ...any) {
	u.writef("%s %s %s\n", u.Mid("•"), u.Text(label), u.Muted(fmt.Sprintf(msg, args...)))
}

// Warn prints a deep-green [!] warning line.
func (u *UI) Warn(label, msg string, args ...any) {
	u.writef("%s %s %s\n", u.Mid("!"), u.Bright(label), u.Muted(fmt.Sprintf(msg, args...)))
}

// Errorf prints a [!] error line (still within the green palette).
func (u *UI) Errorf(label, msg string, args ...any) {
	u.writef("%s %s %s\n", u.Neon("!"), u.Bold(label), u.Text(fmt.Sprintf(msg, args...)))
}

// Section prints a minimalist section divider.
func (u *UI) Section(title string) {
	width := u.Width() - displayWidth(title) - 6
	if width < 4 {
		width = 4
	}
	if width > 70 {
		width = 70
	}
	u.writef("\n%s %s %s\n", u.Deep("──"), u.Neon(title), u.Deep(strings.Repeat("─", width)))
}

// Rule prints a dim horizontal rule.
func (u *UI) Rule() {
	w := u.Width()
	if w > 78 {
		w = 78
	}
	u.writef("%s\n", u.Deep(strings.Repeat("─", w)))
}

// KV prints a key/value line aligned for summaries.
func (u *UI) KV(key, value string) {
	u.writef("  %s %s\n", u.Muted(fmt.Sprintf("%-22s", key)), value)
}

// Banner renders the ANON identity and live module readiness lines.
func (u *UI) Banner(version string, modules []models.ModuleInfo) {
	art := []string{
		`    ▄▀█ █▄░█ █▀█ █▄░█`,
		`    █▀█ █░▀█ █▄█ █░▀█`,
	}
	u.writef("\n%s  %s\n", u.Neon(art[0]), u.Bright("A N O N"))
	u.writef("%s  %s\n", u.Neon(art[1]), u.Muted("INTELLIGENCE FRAMEWORK"))
	u.writef("\n  %s\n", u.Text(u.T("Digital Identity Intelligence · Public-source OSINT", "Inteligência de Identidade Digital · OSINT de fontes públicas")))
	u.writef("  %s %s   %s %s\n", u.Deep("VERSION"), u.Bright(version), u.Deep("SYSTEM"), u.Neon(u.T("READY", "PRONTO")))
	disabled := 0
	for _, m := range modules {
		if !m.Enabled {
			disabled++
		}
	}
	u.writef("  %s %s   %s %s\n", u.Deep("MODULES"), u.Bright(fmt.Sprintf("%02d LOADED", len(modules))), u.Deep("DISABLED"), u.Muted(fmt.Sprintf("%02d", disabled)))
	u.Blank()
	for _, m := range modules {
		mark := u.Neon("✓")
		name := u.Text(m.Name)
		if !m.Enabled {
			mark = u.Deep("~")
			name = u.Muted(m.Name + " (disabled)")
		}
		u.writef("    [%s] %s\n", mark, name)
	}
}

// CompactHeader renders a one-shot command header.
func (u *UI) CompactHeader(title, target string) {
	u.Blank()
	u.writef("%s %s\n", u.Neon("▄▀█ █▄░█ █▀█ █▄░█"), u.Neon("  "+title))
	u.writef("%s %s\n", u.Neon("█▀█ █░▀█ █▄█ █░▀█"), u.Muted("  "+target))
	u.Rule()
}

// Table renders a borderless, aligned table with a dim header rule. Cells are
// truncated to fit the terminal width.
func (u *UI) Table(headers []string, rows [][]string) {
	n := len(headers)
	if n == 0 {
		return
	}
	widths := make([]int, n)
	for i, h := range headers {
		widths[i] = displayWidth(h)
	}
	norm := make([][]string, len(rows))
	for ri, row := range rows {
		norm[ri] = make([]string, n)
		for ci := 0; ci < n; ci++ {
			cell := ""
			if ci < len(row) {
				cell = strings.Join(strings.Fields(row[ci]), " ")
			}
			norm[ri][ci] = cell
			if w := displayWidth(cell); w > widths[ci] {
				widths[ci] = w
			}
		}
	}
	maxWidth := u.Width() - 2 - (n-1)*2
	if maxWidth < 30 {
		maxWidth = 30
	}
	// Shrink the widest columns until the table fits.
	for {
		total := (n - 1) * 2
		widest, wIdx := 0, -1
		for i, w := range widths {
			total += w
			if w > widest {
				widest, wIdx = w, i
			}
		}
		if total <= maxWidth || widest <= 6 || wIdx < 0 {
			break
		}
		widths[wIdx]--
	}
	headerCells := make([]string, n)
	for i, h := range headers {
		headerCells[i] = u.Deep(padCell(strings.ToUpper(h), widths[i]))
	}
	u.writef("  %s\n", strings.Join(headerCells, "  "))
	ruleLen := (n - 1) * 2
	for _, w := range widths {
		ruleLen += w
	}
	u.writef("  %s\n", u.Deep(strings.Repeat("─", ruleLen)))
	for _, row := range norm {
		cells := make([]string, n)
		for ci := 0; ci < n; ci++ {
			cell := truncateWidth(row[ci], widths[ci])
			padded := padCell(cell, widths[ci])
			if ci == 0 {
				cells[ci] = u.Bright(padded)
			} else {
				cells[ci] = u.Text(padded)
			}
		}
		u.writef("  %s\n", strings.Join(cells, "  "))
	}
}

// ConfidenceBadge formats a confidence label using green intensity.
func (u *UI) ConfidenceBadge(c models.Confidence) string {
	switch c {
	case models.ConfidenceHigh:
		return u.Neon("[HIGH]")
	case models.ConfidenceMedium:
		return u.Mid("[MED] ")
	default:
		return u.Muted("[LOW] ")
	}
}

// StatusBadge formats a relationship status.
func (u *UI) StatusBadge(status models.RelationshipStatus) string {
	switch status {
	case models.RelationVerified:
		return u.Neon("VERIFIED")
	case models.RelationPotential:
		return u.Mid("POTENTIAL")
	default:
		return u.Muted("UNVERIFIED")
	}
}

// Duration formats a duration for status lines.
func Duration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// stripANSI removes ANSI escape sequences for width calculations.
func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func runeWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r >= 0x1100 && (r <= 0x115F || (r >= 0x2E80 && r <= 0xA4CF) || (r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFE30 && r <= 0xFE4F) || (r >= 0xFF00 && r <= 0xFF60) || (r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x20000 && r <= 0x3FFFD)) {
		return 2
	}
	return 1
}

func displayWidth(s string) int {
	w := 0
	for _, r := range stripANSI(s) {
		w += runeWidth(r)
	}
	return w
}

func padCell(s string, width int) string {
	w := displayWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func truncateWidth(s string, width int) string {
	if displayWidth(s) <= width {
		return s
	}
	if width <= 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runeWidth(r)
		if w+rw > width-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}
