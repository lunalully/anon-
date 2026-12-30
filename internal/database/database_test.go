package database

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/lunalully/anon-/pkg/models"
)

func sampleInvestigation(id, kind, query string, completed time.Time) *models.Investigation {
	return &models.Investigation{
		SchemaVersion: models.SchemaVersion,
		ID:            id,
		ANONVersion:   "1.0.0",
		Kind:          kind,
		Query:         query,
		Targets:       []models.Target{{Type: models.TargetUsername, Value: query, Origin: models.OriginPrimary, Parent: query}},
		Options:       models.RunOptions{Deep: true, Workers: 8, Also: []string{"alt"}},
		StartedAt:     completed.Add(-2 * time.Second),
		CompletedAt:   completed,
		DurationMS:    2000,
		Errors:        []string{"run note"},
		Notes:         []string{"test note"},
		Evidence: []models.Evidence{
			{
				ID: "ev_same", Investigation: id, Module: "github", Source: "github", Kind: "profile", Label: "GitHub",
				Value: query, URL: "https://github.com/" + query, HTTPStatus: 200, CollectedAt: completed,
				Snippet: "bio", Confidence: models.ConfidenceHigh, Reasons: []string{"api verified"}, Notes: "note", Tags: []string{"api"},
				Attributes: models.EvidenceAttributes{Query: query, QueryOrigin: models.OriginPrimary, Username: query, DisplayName: "Luna", ProfileURL: "https://github.com/" + query, Verification: "api"},
				Metadata:   map[string]string{"followers": "10"},
			},
		},
		Relationships: []models.Relationship{
			{
				ID: "rel_1", From: models.Entity{Type: "target", Value: "username:" + query, Label: "Target"},
				To:   models.Entity{Type: "profile", Value: "https://github.com/" + query, Label: "GitHub"},
				Kind: "username_match", Status: models.RelationPotential, Confidence: models.ConfidenceMedium, Score: 55,
				Factors:     []models.Factor{{Code: "username_exact", Description: "exact handle", Weight: 40}, {Code: "api_verified_source", Description: "api", Weight: 15}},
				EvidenceIDs: []string{"ev_same"}, Limitations: []string{"shared usernames are common"},
			},
		},
		ModuleRuns: []models.ModuleRun{
			{
				Module: "github", Target: models.Target{Type: models.TargetUsername, Value: query}, Status: "completed",
				StartedAt: completed.Add(-2 * time.Second), FinishedAt: completed, DurationMS: 2000,
				SourcesChecked: 3, Results: 1, Notes: []string{"done"},
				Sources: []models.SourceRun{{Source: "github:profile", Status: "ok", Results: 1}},
			},
		},
		Summary: models.Summary{Evidence: 1, UniqueProfiles: 1, SourcesChecked: 3, ModulesRun: 1, Relationships: 1, Potential: 1},
	}
}

func TestSQLiteRoundTripAndDuplicateEvidenceIDsAcrossInvestigations(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	inv1 := sampleInvestigation("inv_1", "user", "luna", t0)
	inv2 := sampleInvestigation("inv_2", "user", "luna", t0.Add(time.Hour))
	inv3 := sampleInvestigation("inv_3", "github", "luna", t0.Add(2*time.Hour))
	for _, inv := range []*models.Investigation{inv1, inv2, inv3} {
		if err := db.SaveInvestigation(ctx, inv); err != nil {
			t.Fatalf("save %s: %v", inv.ID, err)
		}
	}
	got, err := db.GetInvestigation(ctx, "inv_2")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != inv2.ID || got.Kind != inv2.Kind || got.Query != inv2.Query || got.DurationMS != inv2.DurationMS {
		t.Errorf("header mismatch: %+v", got)
	}
	if !reflect.DeepEqual(got.Targets, inv2.Targets) || !reflect.DeepEqual(got.Options, inv2.Options) {
		t.Errorf("targets/options mismatch: %+v %+v", got.Targets, got.Options)
	}
	if !got.StartedAt.Equal(inv2.StartedAt) || !got.CompletedAt.Equal(inv2.CompletedAt) {
		t.Errorf("timestamps mismatch: %v %v", got.StartedAt, got.CompletedAt)
	}
	if !reflect.DeepEqual(got.Evidence, inv2.Evidence) {
		t.Errorf("evidence mismatch:\n got %+v\nwant %+v", got.Evidence, inv2.Evidence)
	}
	if !reflect.DeepEqual(got.Relationships, inv2.Relationships) {
		t.Errorf("relationships mismatch:\n got %+v\nwant %+v", got.Relationships, inv2.Relationships)
	}
	if !reflect.DeepEqual(got.ModuleRuns, inv2.ModuleRuns) {
		t.Errorf("module runs mismatch:\n got %+v\nwant %+v", got.ModuleRuns, inv2.ModuleRuns)
	}
	if got.Summary.Potential != 1 || len(got.Errors) != 1 || len(got.Notes) != 1 {
		t.Errorf("summary/notes mismatch: %+v", got)
	}

	// Idempotent replace of the same ID.
	inv2.Notes = []string{"updated"}
	if err := db.SaveInvestigation(ctx, inv2); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetInvestigation(ctx, "inv_2")
	if len(got.Notes) != 1 || got.Notes[0] != "updated" || len(got.Evidence) != 1 {
		t.Errorf("replace did not update cleanly: %+v", got)
	}

	id, err := db.LatestForQuery(ctx, "LUNA", "")
	if err != nil || id != "inv_3" {
		t.Errorf("LatestForQuery any = %q, %v", id, err)
	}
	id, err = db.LatestForQuery(ctx, "luna", "user")
	if err != nil || id != "inv_2" {
		t.Errorf("LatestForQuery kind = %q, %v", id, err)
	}
	if _, err := db.LatestForQuery(ctx, "missing", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("LatestForQuery missing err = %v", err)
	}
	recent, err := db.RecentForQuery(ctx, "luna", "", 2)
	if err != nil || len(recent) != 2 || recent[0].ID != "inv_3" || recent[1].ID != "inv_2" {
		t.Errorf("RecentForQuery = %+v, %v", recent, err)
	}
	recent, err = db.RecentForQuery(ctx, "luna", "user", 5)
	if err != nil || len(recent) != 2 {
		t.Errorf("RecentForQuery user = %d, %v", len(recent), err)
	}
	if _, err := db.GetInvestigation(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get missing err = %v", err)
	}
}

func TestFindInvestigationIDsByPrefix(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	t0 := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"inv_20261230t220705_f95a3180ce", "inv_20261230t220705_f95a3180cf", "inv_20261230t220442_4355faa697"} {
		inv := sampleInvestigation(id, "user", "luna", t0.Add(time.Duration(i)*time.Minute))
		if err := db.SaveInvestigation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	// Exact ID and a truncated ID missing its final character.
	ids, err := db.FindInvestigationIDsByPrefix(ctx, "inv_20261230t220705_f95a3180ce", 5)
	if err != nil || len(ids) != 1 || ids[0] != "inv_20261230t220705_f95a3180ce" {
		t.Errorf("full-prefix lookup = %v, %v", ids, err)
	}
	ids, err = db.FindInvestigationIDsByPrefix(ctx, "inv_20261230t220442_4355faa69", 5)
	if err != nil || len(ids) != 1 || ids[0] != "inv_20261230t220442_4355faa697" {
		t.Errorf("unique truncated prefix = %v, %v", ids, err)
	}
	// Case-insensitive matching; a shared truncated prefix returns both IDs.
	ids, err = db.FindInvestigationIDsByPrefix(ctx, "INV_20261230T220705_F95A3180C", 5)
	if err != nil || len(ids) != 2 {
		t.Errorf("uppercase shared prefix = %v, %v", ids, err)
	}
	// Literal matching: SQL wildcards are not expanded.
	if ids, err := db.FindInvestigationIDsByPrefix(ctx, "inv_%", 5); err != nil || len(ids) != 0 {
		t.Errorf("wildcard prefix should not match: %v, %v", ids, err)
	}
	if ids, err := db.FindInvestigationIDsByPrefix(ctx, "", 5); err != nil || len(ids) != 0 {
		t.Errorf("empty prefix = %v, %v", ids, err)
	}
	ids, err = db.FindInvestigationIDsByPrefix(ctx, "inv_", 2)
	if err != nil || len(ids) != 2 {
		t.Errorf("limited prefix = %v, %v", ids, err)
	}
}

func TestSQLiteFilePersistenceWithSpacesAndCache(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir with spaces")
	path := filepath.Join(dir, "anon test.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open file db: %v", err)
	}
	ctx := context.Background()
	inv := sampleInvestigation("inv_file", "user", "luna", time.Now().UTC())
	if err := db.SaveInvestigation(ctx, inv); err != nil {
		t.Fatal(err)
	}
	if err := db.Set(ctx, "k1", []byte("v1"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.Set(ctx, "k2", []byte("v2"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.Set(ctx, "k3", []byte("v3"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if payload, ok := db.Get(ctx, "k1"); !ok || string(payload) != "v1" {
		t.Errorf("cache get k1 = %q %v", payload, ok)
	}
	if _, ok := db.Get(ctx, "missing"); ok {
		t.Error("cache get missing should fail")
	}
	// Overwrite and expire.
	if err := db.Set(ctx, "expired", []byte("x"), 1*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok := db.Get(ctx, "expired"); ok {
		t.Error("expired cache entry should not be returned")
	}
	// Prune to two newest entries.
	time.Sleep(2 * time.Millisecond)
	if err := db.PruneCache(ctx, 2); err != nil {
		t.Fatal(err)
	}
	remaining := 0
	for _, k := range []string{"k1", "k2", "k3"} {
		if _, ok := db.Get(ctx, k); ok {
			remaining++
		}
	}
	if remaining != 2 {
		t.Errorf("cache entries after prune = %d, want 2", remaining)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopen and verify persistence.
	db2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	got, err := db2.GetInvestigation(ctx, "inv_file")
	if err != nil || got.ID != "inv_file" || len(got.Evidence) != 1 {
		t.Errorf("reopen get = %+v, %v", got, err)
	}
}
