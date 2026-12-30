package correlation

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/models"
)

func profileEv(id, source, label, handle, display, profileURL, verification, origin string) models.Evidence {
	return models.Evidence{
		ID: id, Module: source, Source: source, Kind: "profile", Label: label, Value: handle, URL: profileURL,
		Confidence: models.ConfidenceHigh,
		Attributes: models.EvidenceAttributes{
			Query: handle, QueryOrigin: origin, Username: handle, DisplayName: display,
			ProfileURL: profileURL, Verification: verification,
		},
	}
}

func mentionEv(id, source, label, value, display, rawURL, origin, query string) models.Evidence {
	return models.Evidence{
		ID: id, Module: "person", Source: source, Kind: "mention", Label: label, Value: value, URL: rawURL,
		Confidence: models.ConfidenceMedium,
		Attributes: models.EvidenceAttributes{
			Query: query, QueryOrigin: origin, DisplayName: display, Website: rawURL,
			Domain: hostOf(rawURL), Verification: "search",
		},
	}
}

func hostOf(raw string) string {
	for i := 0; i+3 < len(raw); i++ {
		if raw[i:i+3] == "://" {
			rest := raw[i+3:]
			for j := 0; j < len(rest); j++ {
				if rest[j] == '/' {
					return rest[:j]
				}
			}
			return rest
		}
	}
	return ""
}

func invWith(kind, query string, evs ...models.Evidence) *models.Investigation {
	return &models.Investigation{ID: "inv_test", Kind: kind, Query: query, Evidence: evs}
}

func analyze(kind, query string, evs ...models.Evidence) []models.Relationship {
	return New(config.Default()).Analyze(invWith(kind, query, evs...))
}

func findRel(rels []models.Relationship, kind string, fromContains, toContains string) *models.Relationship {
	for i := range rels {
		r := &rels[i]
		if r.Kind != kind {
			continue
		}
		if fromContains != "" && !contains(r.From.Label+r.From.Value, fromContains) {
			continue
		}
		if toContains != "" && !contains(r.To.Label+r.To.Value, toContains) {
			continue
		}
		return r
	}
	return nil
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func factorCodes(r *models.Relationship) []string {
	out := make([]string, 0, len(r.Factors))
	for _, f := range r.Factors {
		out = append(out, f.Code)
	}
	return out
}

func hasFactor(r *models.Relationship, code string) bool {
	for _, f := range r.Factors {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestPublishedFactorWeights(t *testing.T) {
	want := map[string]int{
		FUsernameExact: 40, FDerivedHandleMatch: 25, FNameExactFull: 30, FNameVariantMatch: 25,
		FNameTokenMatch: 15, FEmailExactPublic: 60, FGitHubCommitEmail: 60, FGravatarHash: 70,
		FWebsiteFieldMatch: 60, FExplicitCrossLink: 45, FSharedWebsiteDomain: 30, FSharedDisplayName: 15,
		FApiVerifiedSource: 15, FContentRuleSource: 10, FOperatorAlias: -5, FGeneratedVariation: -10,
		FCommonNamePenalty: -10, FGenericHandle: -10,
	}
	if len(factorTable) != len(want) {
		t.Fatalf("factorTable has %d entries, test expects %d", len(factorTable), len(want))
	}
	for code, weight := range want {
		meta, ok := factorTable[code]
		if !ok || meta.Weight != weight || meta.Label == "" {
			t.Errorf("factor %s = %+v, want weight %d", code, meta, weight)
		}
		f := factor(code)
		if f.Code != code || f.Weight != weight || f.Description == "" {
			t.Errorf("factor(%s) = %+v", code, f)
		}
	}
}

func TestUsernameRelationshipsNeverVerifiedFromHandleAlone(t *testing.T) {
	evs := []models.Evidence{
		profileEv("g1", "github", "GitHub", "luna_example", "Luna", "https://github.com/luna_example", "api", models.OriginPrimary),
		profileEv("r1", "reddit", "Reddit", "luna_example", "", "https://www.reddit.com/user/luna_example", "content_rule", models.OriginPrimary),
		profileEv("w1", "examplesite", "ExampleSite", "luna_example", "", "https://example.org/luna_example", "status_rule", models.OriginPrimary),
		profileEv("a1", "github", "GitHub", "luna_dev", "", "https://github.com/luna_dev", "api", models.OriginOperator),
		profileEv("v1", "github", "GitHub", "luna.example", "", "https://github.com/luna.example", "api", models.OriginVariation),
	}
	rels := analyze("user", "luna_example", evs...)
	if len(rels) != 5 {
		t.Fatalf("relationships = %d, want 5: %+v", len(rels), rels)
	}
	cases := []struct {
		to     string
		score  int
		status models.RelationshipStatus
		conf   models.Confidence
		codes  []string
	}{
		{"@luna_example", 55, models.RelationPotential, models.ConfidenceMedium, []string{FUsernameExact, FApiVerifiedSource}},
		{"reddit.com", 50, models.RelationPotential, models.ConfidenceMedium, []string{FUsernameExact, FContentRuleSource}},
		{"example.org", 40, models.RelationUnverified, models.ConfidenceLow, []string{FUsernameExact}},
		{"@luna_dev", 50, models.RelationPotential, models.ConfidenceMedium, []string{FUsernameExact, FOperatorAlias, FApiVerifiedSource}},
		{"@luna.example", 45, models.RelationUnverified, models.ConfidenceLow, []string{FUsernameExact, FGeneratedVariation, FApiVerifiedSource}},
	}
	for _, c := range cases {
		r := findRel(rels, "username_match", "", c.to)
		if r == nil {
			t.Errorf("missing relationship to %q", c.to)
			continue
		}
		if r.Score != c.score || r.Status != c.status || r.Confidence != c.conf {
			t.Errorf("relationship to %q = score %d status %s conf %s; want %d %s %s", c.to, r.Score, r.Status, r.Confidence, c.score, c.status, c.conf)
		}
		for _, code := range c.codes {
			if !hasFactor(r, code) {
				t.Errorf("relationship to %q missing factor %s: %v", c.to, code, factorCodes(r))
			}
		}
		if r.Status == models.RelationVerified {
			t.Errorf("handle-only match to %q must never be VERIFIED", c.to)
		}
		if len(r.Limitations) == 0 {
			t.Errorf("relationship to %q has no limitations", c.to)
		}
	}
}

func TestGenericHandlePenalty(t *testing.T) {
	rels := analyze("user", "admin",
		profileEv("p", "github", "GitHub", "admin", "", "https://github.com/admin", "api", models.OriginPrimary))
	if len(rels) != 1 {
		t.Fatalf("relationships = %d", len(rels))
	}
	r := &rels[0]
	if r.Score != 45 || !hasFactor(r, FGenericHandle) || r.Status != models.RelationUnverified {
		t.Errorf("generic handle relationship = score %d status %s factors %v", r.Score, r.Status, factorCodes(r))
	}
}

func TestEmailCorrelationVerifiedAndDeduplicated(t *testing.T) {
	grav := models.Evidence{
		ID: "g1", Module: "email", Source: "gravatar", Kind: "profile", Label: "Gravatar", Value: "user",
		URL: "https://gravatar.com/user", Confidence: models.ConfidenceHigh,
		Attributes: models.EvidenceAttributes{Query: "user@example.com", QueryOrigin: models.OriginPrimary, ProfileURL: "https://gravatar.com/user", Verification: "api"},
	}
	commit := func(id, sha string) models.Evidence {
		return models.Evidence{
			ID: id, Module: "email", Source: "github", Kind: "commit", Label: "GitHub public commit", Value: "alice/repo@" + sha,
			URL: "https://github.com/alice/repo/commit/" + sha, Confidence: models.ConfidenceHigh,
			Attributes: models.EvidenceAttributes{Query: "user@example.com", QueryOrigin: models.OriginPrimary, Username: "alice", DisplayName: "Alice", ProfileURL: "https://github.com/alice", Verification: "api"},
		}
	}
	rels := analyze("email", "user@example.com", grav, commit("c1", "111"), commit("c2", "222"))
	if len(rels) != 2 {
		t.Fatalf("relationships = %d: %+v", len(rels), rels)
	}
	gr := findRel(rels, "email_match", "", "Gravatar")
	if gr == nil || gr.Score != 85 || gr.Status != models.RelationVerified || gr.Confidence != models.ConfidenceHigh || !hasFactor(gr, FGravatarHash) {
		t.Errorf("Gravatar relationship = %+v", gr)
	}
	cr := findRel(rels, "email_commit", "", "GitHub")
	if cr == nil || cr.Score != 75 || cr.Status != models.RelationVerified || cr.Confidence != models.ConfidenceHigh || !hasFactor(cr, FGitHubCommitEmail) {
		t.Errorf("commit relationship = %+v", cr)
	}
	if cr != nil && (len(cr.EvidenceIDs) != 2 || cr.EvidenceIDs[0] != "c1" || cr.EvidenceIDs[1] != "c2") {
		t.Errorf("commit evidence IDs not merged: %v", cr.EvidenceIDs)
	}
	if cr != nil && len(cr.Limitations) < 2 {
		t.Errorf("commit relationship missing limitations: %v", cr.Limitations)
	}
}

func TestEmailPublicFieldAndUnlinkedMentions(t *testing.T) {
	ev := models.Evidence{
		ID: "p1", Module: "github", Source: "github", Kind: "profile", Label: "GitHub", Value: "alice",
		URL: "https://github.com/alice", Confidence: models.ConfidenceHigh,
		Attributes: models.EvidenceAttributes{Query: "alice", QueryOrigin: models.OriginPrimary, Username: "alice", PublicEmail: "USER@example.com", Verification: "api"},
	}
	rels := analyze("email", "user@example.com", ev)
	if len(rels) != 1 || rels[0].Score != 75 || rels[0].Status != models.RelationVerified || !hasFactor(&rels[0], FEmailExactPublic) {
		t.Fatalf("public email field relationship = %+v", rels)
	}
	mention := mentionEv("m1", "searxng", "SearXNG result", "Page mentioning email", "", "https://blog.example/page", models.OriginPrimary, "user@example.com")
	if rels := analyze("email", "user@example.com", mention); len(rels) != 0 {
		t.Errorf("web mentions alone should not create email relationships: %+v", rels)
	}
	if rels := analyze("user", "luna", mention); len(rels) != 0 {
		t.Errorf("web mentions alone should not create username relationships: %+v", rels)
	}
}

func TestPersonDerivedProfileAndMentions(t *testing.T) {
	derived := profileEv("p1", "github", "GitHub", "lunaexample", "Luna Example", "https://github.com/lunaexample", "api", models.OriginNameDerived)
	derived.Attributes.Query = "lunaexample"
	cand := models.Evidence{
		ID: "p2", Module: "person", Source: "github", Kind: "profile_candidate", Label: "GitHub profile (candidate)", Value: "luna-other",
		URL: "https://github.com/luna-other", Confidence: models.ConfidenceLow,
		Attributes: models.EvidenceAttributes{Query: "Luna Example", QueryOrigin: models.OriginNameSearch, Username: "luna-other", DisplayName: "Luna Example", ProfileURL: "https://github.com/luna-other", Verification: "api", Candidate: true},
	}
	m1 := mentionEv("m1", "wikipedia", "Wikipedia article", "Luna Example (singer)", "Luna Example (singer)", "https://en.wikipedia.org/wiki/Luna_Example_(singer)", models.OriginPrimary, "Luna Example")
	m2 := mentionEv("m2", "searxng", "SearXNG result", "Luna Example - Artist", "Luna Example - Artist", "https://artist.example/luna", models.OriginPrimary, "Luna Example")
	m3 := mentionEv("m3", "wikipedia", "Wikipedia article", "Other Person", "Other Person", "https://en.wikipedia.org/wiki/Other", models.OriginPrimary, "Luna Example")
	m4 := mentionEv("m4", "wikipedia", "Wikipedia article", "L. Example", "L. Example", "https://en.wikipedia.org/wiki/L._Example", models.OriginNameVariant, "L. Example")
	rels := analyze("person", "Luna Example", derived, cand, m1, m2, m3, m4)

	dr := findRel(rels, "name_match", "", "lunaexample")
	if dr == nil || dr.Score != 70 || dr.Status != models.RelationPotential || dr.Confidence != models.ConfidenceMedium {
		t.Errorf("derived profile relationship = %+v", dr)
	} else {
		for _, code := range []string{FDerivedHandleMatch, FNameExactFull, FApiVerifiedSource} {
			if !hasFactor(dr, code) {
				t.Errorf("derived profile relation missing %s: %v", code, factorCodes(dr))
			}
		}
	}
	cr := findRel(rels, "name_match", "", "luna-other")
	if cr == nil || cr.Score != 45 || cr.Status != models.RelationUnverified || !hasFactor(cr, FNameExactFull) || hasFactor(cr, FDerivedHandleMatch) {
		t.Errorf("candidate relationship = %+v", cr)
	}
	if wr := findRel(rels, "name_match", "", "Luna Example (singer)"); wr == nil || wr.Score != 30 || wr.Status != models.RelationUnverified {
		t.Errorf("wikipedia mention relationship = %+v", wr)
	}
	if ar := findRel(rels, "name_match", "", "Luna Example - Artist"); ar == nil || ar.Score != 30 {
		t.Errorf("web mention relationship = %+v", ar)
	}
	if findRel(rels, "name_match", "", "Other Person") != nil {
		t.Error("unrelated mention should not be correlated")
	}
	if vr := findRel(rels, "name_match", "", "L. Example"); vr == nil || vr.Score != 25 || !hasFactor(vr, FNameVariantMatch) {
		t.Errorf("name variant mention relationship = %+v", vr)
	}
	// A shared display name between the two candidate profiles is not an edge
	// on its own (no explicit link or shared domain).
	if len(rels) != 5 {
		t.Errorf("unexpected extra relationships: %d %+v", len(rels), rels)
	}
	if len(rels) > 0 && rels[0].EvidenceIDs == nil {
		t.Errorf("relationships should carry evidence IDs")
	}
}

func TestCommonNamePenaltyAndMentionThreshold(t *testing.T) {
	evs := []models.Evidence{
		profileEv("p1", "github", "GitHub", "luna", "Luna", "https://github.com/luna", "api", models.OriginNameDerived),
		mentionEv("m1", "wikipedia", "Wikipedia article", "Luna (singer)", "Luna (singer)", "https://en.wikipedia.org/wiki/Luna_(singer)", models.OriginPrimary, "Luna"),
	}
	rels := analyze("person", "Luna", evs...)
	if len(rels) != 1 {
		t.Fatalf("relationships = %d: %+v", len(rels), rels)
	}
	r := &rels[0]
	// 25 derived + 30 exact - 10 common + 15 API = 60. The mention alone would
	// score 30 - 10 = 20, below the 25 threshold, so no mention edge exists.
	if r.Score != 60 || !hasFactor(r, FCommonNamePenalty) || r.Status != models.RelationPotential {
		t.Errorf("common-name relationship = %+v", r)
	}
}

func TestExplicitCrossLinkWebsiteMatchAndSharedDomain(t *testing.T) {
	a := profileEv("a", "github", "GitHub", "luna", "Luna Example", "https://github.com/luna", "api", models.OriginPrimary)
	a.Attributes.Website = "https://luna.example"
	a.Attributes.Links = []string{"https://luna.example"}
	b := profileEv("b", "gitlab", "GitLab", "luna", "Luna Example", "https://gitlab.com/luna", "api", models.OriginPrimary)
	b.Attributes.Links = []string{"https://github.com/luna"}
	mention := mentionEv("m1", "searxng", "SearXNG result", "Luna Example — homepage", "", "https://luna.example/about", models.OriginPrimary, "luna")
	rels := analyze("user", "luna", a, b, mention)

	rootA := findRel(rels, "username_match", "Target", "@luna")
	if rootA == nil || rootA.Score != 55 {
		t.Errorf("missing root profile edge: %+v", rootA)
	}
	cross := findRel(rels, "explicit_cross_link", "GitHub", "GitLab")
	if cross == nil {
		t.Fatalf("explicit cross-link missing: %+v", rels)
	}
	if cross.Score != 90 || cross.Status != models.RelationVerified || cross.Confidence != models.ConfidenceHigh {
		t.Errorf("explicit cross-link = score %d status %s factors %v", cross.Score, cross.Status, factorCodes(cross))
	}
	for _, code := range []string{FExplicitCrossLink, FSharedDisplayName, FApiVerifiedSource} {
		if !hasFactor(cross, code) {
			t.Errorf("explicit cross-link missing factor %s: %v", code, factorCodes(cross))
		}
	}
	if len(cross.EvidenceIDs) != 2 {
		t.Errorf("cross-link evidence IDs = %v", cross.EvidenceIDs)
	}
	sm := findRel(rels, "website_match", "GitHub", "luna.example")
	if sm == nil || sm.Score != 75 || sm.Status != models.RelationVerified || !hasFactor(sm, FWebsiteFieldMatch) || sm.To.Type != "website" {
		t.Errorf("website match = %+v", sm)
	}

	// Shared website domain without an explicit link: potential, never verified.
	a2 := profileEv("a2", "github", "GitHub", "luna", "Luna Example", "https://github.com/luna", "api", models.OriginPrimary)
	a2.Attributes.Website = "https://luna.example"
	b2 := profileEv("b2", "gitlab", "GitLab", "luna", "Luna", "https://gitlab.com/luna", "api", models.OriginPrimary)
	b2.Attributes.Website = "https://luna.example/portfolio"
	rels2 := analyze("user", "luna", a2, b2)
	shared := findRel(rels2, "shared_website_domain", "GitHub", "GitLab")
	if shared == nil || shared.Score != 60 || shared.Status != models.RelationPotential || shared.Confidence != models.ConfidenceMedium {
		t.Errorf("shared website domain edge = %+v", shared)
	}
	if shared != nil && hasFactor(shared, FExplicitCrossLink) {
		t.Errorf("shared domain unexpectedly has explicit link factor: %v", factorCodes(shared))
	}

	// Generic platform domains never count as a shared personal website.
	a3 := profileEv("a3", "github", "GitHub", "luna", "", "https://github.com/luna", "api", models.OriginPrimary)
	a3.Attributes.Website = "https://github.com/features"
	b3 := profileEv("b3", "gitlab", "GitLab", "luna", "", "https://gitlab.com/luna", "api", models.OriginPrimary)
	b3.Attributes.Website = "https://github.com/features"
	if rels3 := analyze("user", "luna", a3, b3); len(rels3) != 2 {
		t.Errorf("generic shared domain should not create cross-profile edge: %+v", rels3)
	}
}

func TestSharedDisplayNameAloneProducesNoEdge(t *testing.T) {
	a := profileEv("a", "github", "GitHub", "alice1", "Alice Example", "https://github.com/alice1", "api", models.OriginNameSearch)
	b := profileEv("b", "github", "GitHub", "alice2", "Alice Example", "https://github.com/alice2", "api", models.OriginNameSearch)
	rels := analyze("person", "Alice Example", a, b)
	for _, r := range rels {
		if r.Kind == "shared_display_name" || r.Kind == "explicit_cross_link" || r.Kind == "shared_website_domain" {
			t.Errorf("display-name-only profiles should not produce cross edge: %+v", r)
		}
	}
	if len(rels) != 2 {
		t.Errorf("expected only two root name_match edges, got %d: %+v", len(rels), rels)
	}
}

func TestDeterministicOutputAndNilSafety(t *testing.T) {
	e := New(config.Default())
	if e.Analyze(nil) != nil {
		t.Error("nil investigation should return nil")
	}
	inv := invWith("user", "luna",
		profileEv("g1", "github", "GitHub", "luna", "", "https://github.com/luna", "api", models.OriginPrimary),
		profileEv("r1", "reddit", "Reddit", "luna", "", "https://reddit.com/user/luna", "content_rule", models.OriginPrimary),
	)
	a := e.Analyze(inv)
	b := e.Analyze(inv)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("correlation output not deterministic")
	}
	if info := e.Info(); info.ID != "correlation" || !info.Enabled {
		t.Errorf("Info = %+v", info)
	}
}

func BenchmarkCorrelationManyProfiles(b *testing.B) {
	evs := make([]models.Evidence, 0, 120)
	for i := 0; i < 60; i++ {
		evs = append(evs, profileEv(fmt.Sprintf("p%d", i), "site", "Site", fmt.Sprintf("handle%d", i), fmt.Sprintf("Name %d", i%10), fmt.Sprintf("https://example%d.org/u", i), "content_rule", models.OriginVariation))
	}
	for i := 0; i < 60; i++ {
		evs = append(evs, mentionEv(fmt.Sprintf("m%d", i), "web", "Web result", fmt.Sprintf("Mention %d", i), fmt.Sprintf("Name %d", i%10), fmt.Sprintf("https://mention%d.example/page", i), models.OriginPrimary, "target"))
	}
	inv := invWith("person", "Target Name", evs...)
	e := New(config.Default())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = e.Analyze(inv)
	}
}
