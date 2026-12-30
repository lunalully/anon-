// Package username implements ANON's native username intelligence engine. It
// evaluates public site rules from an attributed Sherlock-format manifest with
// its own HTTP probing, block detection, normalization and evidence model.
package username

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/lunalully/anon-/data"
)

// StringList accepts either a JSON string or an array of strings.
type StringList []string

func (s *StringList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = nil
		return nil
	}
	if b[0] == '[' {
		var arr []string
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*s = arr
		return nil
	}
	if b[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		*s = []string{str}
		return nil
	}
	return fmt.Errorf("expected string or array of strings")
}

// IntList accepts either a JSON number or an array of numbers.
type IntList []int

func (n *IntList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*n = nil
		return nil
	}
	if b[0] == '[' {
		var arr []int
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*n = arr
		return nil
	}
	var v int
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*n = []int{v}
	return nil
}

// Site is one Sherlock-format target definition.
type Site struct {
	Name            string            `json:"-"`
	URL             string            `json:"url"`
	URLMain         string            `json:"urlMain"`
	URLProbe        string            `json:"urlProbe"`
	UsernameClaimed string            `json:"username_claimed"`
	ErrorType       StringList        `json:"errorType"`
	ErrorMsg        StringList        `json:"errorMsg"`
	ErrorCode       IntList           `json:"errorCode"`
	ErrorURL        string            `json:"errorUrl"`
	RegexCheck      string            `json:"regexCheck"`
	RequestMethod   string            `json:"request_method"`
	RequestPayload  map[string]any    `json:"request_payload"`
	IsNSFW          bool              `json:"isNSFW"`
	Tags            StringList        `json:"tags"`
	Headers         map[string]string `json:"headers"`
	Comment         string            `json:"__comment__"`

	regex *regexp.Regexp
}

// HasErrorType reports whether the site declares a detection method.
func (s Site) HasErrorType(t string) bool {
	for _, v := range s.ErrorType {
		if v == t {
			return true
		}
	}
	return false
}

// IsAdult reports whether the manifest marks the site as adult/NSFW.
func (s Site) IsAdult() bool {
	if s.IsNSFW {
		return true
	}
	for _, t := range s.Tags {
		if strings.EqualFold(t, "adult") || strings.Contains(strings.ToLower(t), "nsfw") {
			return true
		}
	}
	return false
}

// Dataset is a parsed, filtered site manifest.
type Dataset struct {
	Sites           []Site
	byName          map[string]int
	bySlug          map[string]int
	NativeSkipped   int
	ExcludedSkipped int
	Unsupported     int
}

// Sources that ANON implements natively with official/structured APIs and
// therefore does not probe a second time through the manifest.
var nativeSites = map[string]string{
	"github": "github", "gitlab": "gitlab", "hackernews": "hackernews", "keybase": "keybase",
}

// Sites excluded from probing on principle:
//   - Discord: manifest used an unauthenticated username-availability endpoint
//     for account enumeration, which is not a public profile check.
//   - Holopin: manifest probed an authentication endpoint.
var excludedSites = map[string]string{
	"discord": "uses an account-availability enumeration endpoint, not a public profile",
	"holopin": "probes an authentication endpoint",
}

// CuratedSites is the default fast-search set. Every name must exist in the
// embedded manifest; the engine reports/ignores missing names defensively when
// an operator supplies a custom manifest. The set favors broadly used,
// long-lived platforms with dedicated public profile URLs.
var CuratedSites = []string{
	"Reddit", "Instagram", "LinkedIn", "Telegram", "TikTok", "Twitch", "Pinterest",
	"Medium", "SoundCloud", "Spotify", "YouTube", "Twitter",
	"Kaggle", "BitBucket", "Docker Hub", "Behance", "Dribbble",
	"DEV Community", "Hashnode", "Substack", "Codeforces", "LeetCode",
	"HackerRank", "HackerOne", "ProductHunt", "Patreon", "BuyMeACoffee",
	"Steam Community (User)", "last.fm", "Letterboxd", "GoodReads",
	"Strava", "Duolingo", "Untappd", "Wattpad", "DeviantArt",
	"VK", "tumblr", "Snapchat", "threads", "mastodon.social",
	"Replit.com", "StackBlitz", "SourceForge", "crates.io",
}

// LoadDataset reads a Sherlock-format manifest. When customPath is empty the
// embedded snapshot (data.SherlockSitesJSON) is used.
func LoadDataset(customPath string) (*Dataset, error) {
	raw := data.SherlockSitesJSON
	source := "embedded Sherlock snapshot " + data.SherlockCommit[:12]
	if strings.TrimSpace(customPath) != "" {
		b, err := os.ReadFile(customPath)
		if err != nil {
			return nil, fmt.Errorf("read username dataset: %w", err)
		}
		raw = b
		source = customPath
	}
	ds, err := ParseDataset(raw)
	if err != nil {
		return nil, fmt.Errorf("parse username dataset %s: %w", source, err)
	}
	return ds, nil
}

// ParseDataset parses manifest bytes.
func ParseDataset(raw []byte) (*Dataset, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	ds := &Dataset{byName: map[string]int{}, bySlug: map[string]int{}}
	names := make([]string, 0, len(top))
	for name := range top {
		if strings.HasPrefix(name, "$") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		low := strings.ToLower(name)
		if _, ok := nativeSites[low]; ok {
			ds.NativeSkipped++
			continue
		}
		if _, ok := excludedSites[low]; ok {
			ds.ExcludedSkipped++
			continue
		}
		var site Site
		if err := json.Unmarshal(top[name], &site); err != nil {
			return nil, fmt.Errorf("site %q: %w", name, err)
		}
		site.Name = name
		cleanURL := strings.TrimSpace(site.URL)
		if cleanURL == "" || !strings.Contains(cleanURL, "{}") {
			ds.Unsupported++
			continue
		}
		validType := false
		for _, t := range site.ErrorType {
			switch t {
			case "status_code", "message", "response_url":
				validType = true
			}
		}
		if !validType {
			ds.Unsupported++
			continue
		}
		// Message detection needs at least one marker.
		if site.HasErrorType("message") && len(nonEmpty(site.ErrorMsg)) == 0 {
			ds.Unsupported++
			continue
		}
		if strings.EqualFold(name, "LinkedIn") {
			// Public LinkedIn /in/ slugs commonly contain hyphens/underscores;
			// the upstream pattern only allows alphanumerics. Normalized
			// usernames are lowercase and dots are not valid in /in/ slugs.
			site.regex = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,99}$`)
		} else if site.RegexCheck != "" {
			if re, err := regexp.Compile(site.RegexCheck); err == nil {
				site.regex = re
			}
			// Patterns using Python-only constructs (for example lookahead)
			// are ignored here; the global username validator keeps probes safe.
		}
		ds.byName[low] = len(ds.Sites)
		ds.bySlug[slugify(name)] = len(ds.Sites)
		ds.Sites = append(ds.Sites, site)
	}
	return ds, nil
}

func nonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func slugify(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// Lookup finds a site by display name (case-insensitive) or slug.
func (d *Dataset) Lookup(name string) (Site, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if i, ok := d.byName[key]; ok {
		return d.Sites[i], true
	}
	if i, ok := d.bySlug[slugify(name)]; ok {
		return d.Sites[i], true
	}
	return Site{}, false
}

// Selection is the set of sites chosen for one username task.
type Selection struct {
	Sites   []Site
	Missing []string
	NSFW    []string
}

// SelectSites resolves an explicit site filter or the curated/all default.
func (d *Dataset) SelectSites(requested []string, deep, includeNSFW bool, maxSites int) Selection {
	var sel Selection
	if len(requested) > 0 {
		seen := map[string]struct{}{}
		for _, r := range requested {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			site, ok := d.Lookup(r)
			if !ok {
				sel.Missing = append(sel.Missing, r)
				continue
			}
			if _, dup := seen[site.Name]; dup {
				continue
			}
			seen[site.Name] = struct{}{}
			if site.IsAdult() && !includeNSFW {
				sel.NSFW = append(sel.NSFW, site.Name)
				continue
			}
			sel.Sites = append(sel.Sites, site)
		}
		return sel
	}
	if deep {
		for _, s := range d.Sites {
			if s.IsAdult() && !includeNSFW {
				continue
			}
			sel.Sites = append(sel.Sites, s)
		}
	} else {
		for _, name := range CuratedSites {
			site, ok := d.Lookup(name)
			if !ok {
				continue
			}
			if site.IsAdult() && !includeNSFW {
				continue
			}
			sel.Sites = append(sel.Sites, site)
		}
	}
	if maxSites > 0 && len(sel.Sites) > maxSites {
		sel.Sites = sel.Sites[:maxSites]
	}
	return sel
}
