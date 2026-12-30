// Package normalizer validates and normalizes selectors and derives bounded
// search variations. Variations are exploratory pivots, never identity claims.
package normalizer

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"github.com/lunalully/anon-/pkg/helpers"
)

var (
	usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	hasAlnumRe = regexp.MustCompile(`[a-z0-9]`)
	localRe    = regexp.MustCompile("^[a-z0-9.!#$%&'*+/=?^_`{|}~-]+$")
	domainRe   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)
	spaceRe    = regexp.MustCompile(`\s+`)
	handleSep  = regexp.MustCompile(`[._-]+`)
	commaRe    = regexp.MustCompile(`\s*,\s*`)
	dotTrimRe  = regexp.MustCompile(`^[^\p{L}\p{N}]+|[^\p{L}\p{N}.]+$`)
)

// NormalizeUsername validates and canonicalizes a public username.
// The leading "@" is accepted and stripped. Output is lower-case ASCII.
func NormalizeUsername(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "@")
	s = strings.ToLower(s)
	if s == "" {
		return "", errors.New("username is empty")
	}
	if len(s) > 64 {
		return "", fmt.Errorf("username exceeds 64 characters (%d)", len(s))
	}
	if !usernameRe.MatchString(s) || !hasAlnumRe.MatchString(s) {
		return "", fmt.Errorf("invalid username %q: use letters, digits, dot, underscore or hyphen (must start with a letter or digit)", raw)
	}
	return s, nil
}

// ParseAlso parses comma-separated operator-supplied alternate usernames.
func ParseAlso(values []string) ([]string, error) {
	var out []string
	for _, group := range values {
		for _, part := range strings.Split(group, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			u, err := NormalizeUsername(part)
			if err != nil {
				return nil, err
			}
			out = append(out, u)
		}
	}
	return helpers.UniqueStrings(out), nil
}

// UsernameVariations derives deterministic orthographic variants. It never
// invents unrelated words: only separator forms are produced.
func UsernameVariations(primary string, limit int) []string {
	base, err := NormalizeUsername(primary)
	if err != nil {
		return nil
	}
	if limit <= 0 {
		limit = 8
	}
	candidates := []string{base}
	tokens := handleSep.Split(base, -1)
	clean := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) >= 2 {
		for _, sep := range []string{"", ".", "_", "-"} {
			v := strings.Join(clean, sep)
			if len(v) <= 64 {
				candidates = append(candidates, v)
			}
		}
	}
	out := make([]string, 0, limit)
	for _, v := range helpers.UniqueStrings(candidates) {
		u, err := NormalizeUsername(v)
		if err != nil {
			continue
		}
		out = append(out, u)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// EmailParts is a parsed, normalized email address.
type EmailParts struct {
	Local      string
	Domain     string
	Normalized string
}

// NormalizeEmail validates an email address and canonicalizes it for public
// source queries. Addresses are folded to lower case because public breach and
// search sources treat them case-insensitively.
func NormalizeEmail(raw string) (EmailParts, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return EmailParts{}, errors.New("email is empty")
	}
	// A trailing dot denotes the DNS root and is accepted on the domain part.
	s = strings.TrimSuffix(s, ".")
	if len(s) > 254 {
		return EmailParts{}, errors.New("email exceeds 254 characters")
	}
	if strings.ContainsAny(s, "<> \t\r\n") {
		return EmailParts{}, fmt.Errorf("invalid email address %q", raw)
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr == nil || !strings.EqualFold(addr.Address, s) {
		return EmailParts{}, fmt.Errorf("invalid email address %q", raw)
	}
	s = addr.Address
	at := strings.LastIndex(s, "@")
	if at <= 0 || at == len(s)-1 || strings.Count(s, "@") != 1 {
		return EmailParts{}, fmt.Errorf("invalid email address %q", raw)
	}
	local := strings.ToLower(s[:at])
	domainRaw := strings.ToLower(strings.TrimSuffix(s[at+1:], "."))
	domain, err := idna.Lookup.ToASCII(domainRaw)
	if err != nil {
		return EmailParts{}, fmt.Errorf("invalid email domain %q: %w", domainRaw, err)
	}
	if len(local) > 64 || len(local)+1+len(domain) > 254 {
		return EmailParts{}, errors.New("email exceeds length limits")
	}
	if !localRe.MatchString(local) || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return EmailParts{}, fmt.Errorf("invalid email local-part in %q", raw)
	}
	if !domainRe.MatchString(domain) {
		return EmailParts{}, fmt.Errorf("invalid email domain %q", domainRaw)
	}
	return EmailParts{Local: local, Domain: domain, Normalized: local + "@" + domain}, nil
}

// DomainOfEmail returns the lower-case domain if raw is a valid email.
func DomainOfEmail(raw string) string {
	p, err := NormalizeEmail(raw)
	if err != nil {
		return ""
	}
	return p.Domain
}

// Fold removes diacritics and lowercases text for comparison.
func Fold(s string) string {
	decomposed := norm.NFD.String(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CleanPersonName collapses whitespace and trims wrapping quotes.
func CleanPersonName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'“”‘’`)
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// NormalizeName returns a folded, alphanumeric-space form for equality checks.
func NormalizeName(raw string) string {
	folded := Fold(strings.Trim(CleanPersonName(raw), "."))
	var b strings.Builder
	lastSpace := false
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace && b.Len() > 0 {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// NameTokens returns folded name tokens.
func NameTokens(raw string) []string {
	return strings.Fields(NormalizeName(raw))
}

var honorifics = map[string]struct{}{
	"dr": {}, "prof": {}, "mr": {}, "mrs": {}, "ms": {}, "mx": {}, "eng": {}, "sr": {}, "sra": {}, "srta": {},
}

var nameParticles = map[string]struct{}{
	"de": {}, "da": {}, "do": {}, "dos": {}, "das": {}, "di": {}, "del": {}, "della": {}, "van": {}, "von": {},
}

func isHonorific(token string) bool {
	t := strings.Trim(strings.ToLower(token), ".")
	_, ok := honorifics[t]
	return ok
}

func stripHonorificTokens(tokens []string) []string {
	for len(tokens) > 1 && isHonorific(tokens[0]) {
		tokens = tokens[1:]
	}
	return tokens
}

// NameVariant is one search variation of a person's name.
type NameVariant struct {
	Value string `json:"value"`
	Kind  string `json:"kind"` // folded, reordered, initial, shortened, honorific_stripped
}

func cleanNameTokensPreserveCase(raw string) []string {
	raw = commaRe.ReplaceAllString(CleanPersonName(raw), " ")
	fields := strings.Fields(raw)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = dotTrimRe.ReplaceAllString(f, "")
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// NameVariations derives bounded alternate search strings for a person name.
// The original cleaned name is not included; callers schedule it separately.
func NameVariations(raw string, deep bool) []NameVariant {
	cleaned := CleanPersonName(raw)
	if cleaned == "" {
		return nil
	}
	var out []NameVariant
	seen := map[string]struct{}{strings.ToLower(cleaned): {}}
	add := func(v, kind string) {
		v = CleanPersonName(v)
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, NameVariant{Value: v, Kind: kind})
	}

	// "Last, First" form.
	if strings.Contains(cleaned, ",") {
		parts := strings.SplitN(cleaned, ",", 2)
		if len(parts) == 2 {
			add(strings.TrimSpace(parts[1])+" "+strings.TrimSpace(parts[0]), "reordered")
		}
	}

	origTokens := cleanNameTokensPreserveCase(cleaned)
	baseTokens := stripHonorificTokens(append([]string(nil), origTokens...))
	if len(baseTokens) != len(origTokens) {
		add(strings.Join(baseTokens, " "), "honorific_stripped")
	}

	folded := NormalizeName(cleaned)
	if folded != "" && folded != strings.ToLower(cleaned) {
		add(folded, "folded")
	}
	if !deep {
		return limitVariants(out, 4)
	}

	baseFolded := NameTokens(strings.Join(baseTokens, " "))
	if len(baseFolded) < 2 {
		return limitVariants(out, 6)
	}
	first, last := baseFolded[0], baseFolded[len(baseFolded)-1]
	if len(baseFolded) > 2 {
		// Drop middle tokens, preserving case from the original tokens.
		cased := stripHonorificTokens(cleanNameTokensPreserveCase(cleaned))
		if len(cased) >= 2 {
			add(cased[0]+" "+cased[len(cased)-1], "shortened")
		} else {
			add(first+" "+last, "shortened")
		}
	}
	// Reorder: Last First.
	cased := stripHonorificTokens(cleanNameTokensPreserveCase(cleaned))
	if len(cased) >= 2 {
		add(cased[len(cased)-1]+" "+cased[0], "reordered")
	}
	// Initial forms: F. Last, First L. Preserve the operator's casing.
	dispFirst, dispLast := first, last
	if len(cased) >= 2 {
		dispFirst, dispLast = cased[0], cased[len(cased)-1]
	}
	add(upperFirstRune(dispFirst)+". "+dispLast, "initial")
	add(dispFirst+" "+upperFirstRune(dispLast)+".", "initial")
	return limitVariants(out, 8)
}

func upperFirstRune(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	return strings.ToUpper(string(r[0]))
}

func limitVariants(in []NameVariant, max int) []NameVariant {
	if len(in) > max {
		return in[:max]
	}
	return in
}

// DeriveHandles produces candidate usernames from a person name. They are
// explicitly marked as name-derived by the planner and are never treated as
// confirmed identifiers.
func DeriveHandles(raw string, deep bool) []string {
	tokens := stripHonorificTokens(NameTokens(raw))
	var parts []string
	for i, t := range tokens {
		if _, ok := nameParticles[t]; ok && i > 0 {
			continue
		}
		if p := nonAlnumRe.ReplaceAllString(t, ""); p != "" {
			parts = append(parts, p)
		}
	}
	parts = helpers.UniqueStrings(parts)
	if len(parts) == 1 {
		if len(parts[0]) < 3 || len(parts[0]) > 30 {
			return nil
		}
		return []string{parts[0]}
	}
	if len(parts) < 2 {
		return nil
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(first) < 2 || len(last) < 2 {
		return nil
	}
	var candidates []string
	seen := map[string]struct{}{}
	add := func(s string) {
		if len(s) < 3 || len(s) > 30 {
			return
		}
		u, err := NormalizeUsername(s)
		if err != nil {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		candidates = append(candidates, u)
	}
	add(first + last)
	add(first + "." + last)
	add(first + "_" + last)
	add(first + "-" + last)
	add(string(first[:1]) + last)
	add(first + string(last[:1]))
	add(last + first)
	add(last + "." + first)
	add(last + "_" + first)
	if deep {
		add(last + string(first[:1]))
		if len(parts) > 2 {
			middle := parts[1]
			add(first + middle + last)
			add(first + "." + middle + "." + last)
			add(first + string(middle[:1]) + last)
		}
	}
	limit := 8
	if deep {
		limit = 14
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

// RegistrableDomain returns the eTLD+1 for a hostname, falling back to the
// lower-cased host when the public suffix list cannot decide.
func RegistrableDomain(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return ""
	}
	if net.ParseIP(host) != nil {
		return host
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return d
}

// SortedUnique returns sorted unique non-empty values.
func SortedUnique(values []string) []string {
	set := map[string]struct{}{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" {
			set[v] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
