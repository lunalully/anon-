package analyzer

import (
	"testing"
	"time"

	"github.com/lunalully/anon-/pkg/models"
)

func TestDedupeEvidenceAndKey(t *testing.T) {
	a := models.Evidence{Source: "github", Kind: "profile", URL: "https://github.com/Luna/", Value: "Luna", Confidence: models.ConfidenceLow, Reasons: []string{"first"}}
	b := models.Evidence{Source: "github", Kind: "profile", URL: "https://github.com/luna", Value: "luna", Confidence: models.ConfidenceHigh, Reasons: []string{"second"}}
	c := models.Evidence{Source: "github", Kind: "repository", URL: "https://github.com/luna", Value: "luna/repo", Confidence: models.ConfidenceHigh}
	if EvidenceKey(a) != EvidenceKey(b) {
		t.Errorf("evidence keys should normalize case/trailing slash: %q vs %q", EvidenceKey(a), EvidenceKey(b))
	}
	out := DedupeEvidence([]models.Evidence{a, b, c})
	if len(out) != 2 {
		t.Fatalf("dedupe len = %d", len(out))
	}
	if out[0].Confidence != models.ConfidenceHigh {
		t.Errorf("dedupe should keep higher confidence: %+v", out[0])
	}
	if len(out[0].Reasons) != 2 || out[0].Reasons[0] != "first" || out[0].Reasons[1] != "second" {
		t.Errorf("reasons not merged: %v", out[0].Reasons)
	}
}

func TestAnnotateAndSummarize(t *testing.T) {
	inv := &models.Investigation{
		ID: "inv_test", Kind: "user", Query: "luna", ANONVersion: "1.0.0",
		StartedAt:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, 1, 1, 0, 0, 2, 0, time.UTC),
		Evidence: []models.Evidence{
			{Module: "github", Source: "github", Kind: "profile", Value: "luna", URL: "https://github.com/luna", Confidence: models.ConfidenceHigh},
			{Module: "github", Source: "github", Kind: "profile", Value: "luna", URL: "https://github.com/luna/", Confidence: models.ConfidenceHigh},
			{Module: "person", Source: "github", Kind: "profile_candidate", Value: "luna2", URL: "https://github.com/luna2", Confidence: models.ConfidenceLow},
			{Module: "web", Source: "hn", Kind: "mention", Value: "post", URL: "https://example.com/post", Confidence: models.ConfidenceLow},
		},
		Relationships: []models.Relationship{
			{Status: models.RelationVerified}, {Status: models.RelationPotential}, {Status: models.RelationUnverified}, {Status: models.RelationUnverified},
		},
		ModuleRuns: []models.ModuleRun{
			{Module: "github", SourcesChecked: 3, Results: 2},
			{Module: "web", SourcesChecked: 2, Results: 1},
		},
	}
	Annotate(inv)
	if inv.SchemaVersion != models.SchemaVersion {
		t.Errorf("schema = %q", inv.SchemaVersion)
	}
	if len(inv.Evidence) != 3 {
		t.Fatalf("dedupe failed: %d", len(inv.Evidence))
	}
	seenIDs := map[string]bool{}
	for _, e := range inv.Evidence {
		if e.ID == "" || e.Investigation != "inv_test" || e.CollectedAt.IsZero() || seenIDs[e.ID] {
			t.Errorf("annotation failed: %+v", e)
		}
		seenIDs[e.ID] = true
	}
	if inv.DurationMS != 2000 {
		t.Errorf("duration ms = %d", inv.DurationMS)
	}
	s := inv.Summary
	if s.Evidence != 3 || s.UniqueProfiles != 2 || s.SourcesChecked != 5 || s.ModulesRun != 2 {
		t.Errorf("summary counts = %+v", s)
	}
	if s.Relationships != 4 || s.Verified != 1 || s.Potential != 1 || s.Unverified != 2 {
		t.Errorf("relationship counts = %+v", s)
	}
	if s.EvidenceByModule["github"] != 1 || s.EvidenceByModule["person"] != 1 || s.EvidenceByModule["web"] != 1 || s.EvidenceBySource["github"] != 2 {
		t.Errorf("breakdown = %+v %+v", s.EvidenceByModule, s.EvidenceBySource)
	}
	// Idempotent annotation keeps IDs stable.
	firstID := inv.Evidence[0].ID
	Annotate(inv)
	if inv.Evidence[0].ID != firstID {
		t.Errorf("annotation not idempotent: %q vs %q", firstID, inv.Evidence[0].ID)
	}
}

func TestDiff(t *testing.T) {
	a := models.Evidence{Module: "web", Source: "hn", Kind: "mention", Value: "A", URL: "https://a.example"}
	b := models.Evidence{Module: "web", Source: "hn", Kind: "mention", Value: "B", URL: "https://b.example"}
	c := models.Evidence{Module: "web", Source: "hn", Kind: "mention", Value: "C", URL: "https://c.example"}
	oldRel := models.Relationship{ID: "r1", Kind: "username_match", From: models.Entity{Type: "target", Value: "t"}, To: models.Entity{Type: "profile", Value: "p1"}, Status: models.RelationUnverified, Score: 40}
	changedOld := models.Relationship{ID: "r2", Kind: "username_match", From: models.Entity{Type: "target", Value: "t"}, To: models.Entity{Type: "profile", Value: "p2"}, Status: models.RelationUnverified, Score: 40}
	removedRel := models.Relationship{ID: "r3", Kind: "username_match", From: models.Entity{Type: "target", Value: "t"}, To: models.Entity{Type: "profile", Value: "p3"}, Status: models.RelationUnverified, Score: 40}
	changedNew := changedOld
	changedNew.Status, changedNew.Score = models.RelationPotential, 55
	addedRel := models.Relationship{ID: "r4", Kind: "username_match", From: models.Entity{Type: "target", Value: "t"}, To: models.Entity{Type: "profile", Value: "p4"}, Status: models.RelationVerified, Score: 80}
	older := &models.Investigation{ID: "old", Evidence: []models.Evidence{a, b}, Relationships: []models.Relationship{oldRel, changedOld, removedRel}}
	newer := &models.Investigation{ID: "new", Evidence: []models.Evidence{b, c}, Relationships: []models.Relationship{oldRel, changedNew, addedRel}}
	diff := Diff(older, newer)
	if diff.OlderID != "old" || diff.NewerID != "new" {
		t.Errorf("ids = %+v", diff)
	}
	if len(diff.Evidence.Added) != 1 || diff.Evidence.Added[0].Value != "C" || len(diff.Evidence.Removed) != 1 || diff.Evidence.Removed[0].Value != "A" || diff.Evidence.Common != 1 {
		t.Errorf("evidence diff = %+v", diff.Evidence)
	}
	if len(diff.AddedRelationships) != 1 || diff.AddedRelationships[0].ID != "r4" {
		t.Errorf("added relationships = %+v", diff.AddedRelationships)
	}
	if len(diff.RemovedRelationships) != 1 || diff.RemovedRelationships[0].ID != "r3" {
		t.Errorf("removed relationships = %+v", diff.RemovedRelationships)
	}
	if len(diff.ChangedRelationships) != 1 || diff.ChangedRelationships[0].ID != "r2" || diff.ChangedRelationships[0].OldScore != 40 || diff.ChangedRelationships[0].NewScore != 55 || diff.ChangedRelationships[0].NewStatus != models.RelationPotential {
		t.Errorf("changed relationships = %+v", diff.ChangedRelationships)
	}
}

func TestGroupByTargetKey(t *testing.T) {
	cases := []struct{ kind, query, want string }{
		{"user", "Luna", "user|luna"},
		{"deep_user", "Luna", "user|luna"},
		{"person", "Luna Example", "person|luna example"},
		{"deep_person", "Luna Example", "person|luna example"},
		{"email", "User@Example.com", "email|user@example.com"},
		{"deep_email", "User@Example.com", "email|user@example.com"},
	}
	for _, c := range cases {
		if got := GroupByTargetKey(&models.Investigation{Kind: c.kind, Query: c.query}); got != c.want {
			t.Errorf("GroupByTargetKey(%s,%q) = %q, want %q", c.kind, c.query, got, c.want)
		}
	}
}
