// Package parser provides small HTML/text extraction helpers for public pages.
package parser

import (
	"html"
	"regexp"
	"strings"
)

var (
	scriptStyleRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	tagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
	titleRe       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	urlRe         = regexp.MustCompile(`https?://[^\s<>"'\)\]}]+`)
	spaceRe       = regexp.MustCompile(`\s+`)
)

// StripHTML removes script/style blocks and tags, unescapes entities and
// collapses whitespace. It is deliberately simple; it is not a DOM parser.
func StripHTML(s string) string {
	s = scriptStyleRe.ReplaceAllString(s, " ")
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

// ExtractTitle returns the decoded contents of the first <title> element.
func ExtractTitle(body []byte) string {
	m := titleRe.FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	title := html.UnescapeString(string(m[1]))
	return strings.TrimSpace(spaceRe.ReplaceAllString(title, " "))
}

// ExtractURLs finds absolute http(s) URLs in free text, trimming common
// trailing punctuation.
func ExtractURLs(s string) []string {
	matches := urlRe.FindAllString(s, -1)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		m = strings.TrimRight(m, ".,;:!?")
		if m == "" {
			continue
		}
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out
}
