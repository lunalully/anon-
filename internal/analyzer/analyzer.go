// Package analyzer contains deterministic post-collection utilities:
// evidence deduplication, annotation, summary computation and comparison of
// investigations over time.
package analyzer

import (
	"sort"
	"strings"
	"time"

	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// EvidenceKey is the stable identity of an observation across runs and
// sources. Volatile fields (IDs, timestamps, confidence notes) are excluded.
func EvidenceKey(e models.Evidence) string {
	parts := []string{
		strings.ToLower(strings.TrimSpace(e.Source)),
		strings.ToLower(strings.TrimSpace(e.Kind)),
		strings.ToLower(strings.TrimRight(strings.TrimSpace(e.URL), "/")),
		strings.ToLower(strings.Join(strings.Fields(e.Value), " ")),
	}
	return strings.Join(parts, "|")
}

func confidenceRank(c models.Confidence) int {
	switch c {
	case models.ConfidenceHigh:
		return 3
	case models.ConfidenceMedium:
		return 2
	default:
		return 1
	}
}

// DedupeEvidence removes duplicate observations, preferring the version with
// higher confidence and merging reasons.
func DedupeEvidence(in []models.Evidence) []models.Evidence {
	index := map[string]int{}
	out := make([]models.Evidence, 0, len(in))
	for _, e := range in {
		key := EvidenceKey(e)
		if i, ok := index[key]; ok {
			if confidenceRank(e.Confidence) > confidenceRank(out[i].Confidence) {
				// Preserve merged reasons across replacements.
				merged := append(append([]string(nil), out[i].Reasons...), e.Reasons...)
				out[i] = e
				out[i].Reasons = helpers.UniqueStrings(merged)
			} else {
				out[i].Reasons = helpers.UniqueStrings(append(out[i].Reasons, e.Reasons...))
			}
			continue
		}
		index[key] = len(out)
		out = append(out, e)
	}
	return out
}

// Annotate fills identifiers and timestamps, removes duplicates and keeps
// evidence ordering deterministic.
func Annotate(inv *models.Investigation) {
	if inv == nil {
		return
	}
	inv.SchemaVersion = models.SchemaVersion
	if inv.StartedAt.IsZero() {
		inv.StartedAt = time.Now().UTC()
	}
	if inv.CompletedAt.IsZero() {
		inv.CompletedAt = time.Now().UTC()
	}
	deduped := DedupeEvidence(inv.Evidence)
	usedIDs := map[string]int{}
	now := time.Now().UTC()
	for i := range deduped {
		e := &deduped[i]
		if e.Investigation == "" {
			e.Investigation = inv.ID
		}
		if e.CollectedAt.IsZero() {
			e.CollectedAt = now
		}
		base := "ev_" + helpers.ShortHash(evidenceKeyForID(*e), 12)
		id := base
		if n := usedIDs[base]; n > 0 {
			id = base + "_" + strings.Repeat("x", n)
		}
		usedIDs[base]++
		e.ID = id
	}
	inv.Evidence = deduped
	if inv.DurationMS == 0 && !inv.StartedAt.IsZero() && !inv.CompletedAt.IsZero() {
		inv.DurationMS = inv.CompletedAt.Sub(inv.StartedAt).Milliseconds()
		if inv.DurationMS < 0 {
			inv.DurationMS = 0
		}
	}
	inv.Summary = Summarize(inv)
}

func evidenceKeyForID(e models.Evidence) string {
	return strings.Join([]string{e.Module, e.Source, e.Kind, strings.ToLower(strings.TrimRight(e.URL, "/")), strings.ToLower(strings.TrimSpace(e.Value)), e.Attributes.Query}, "|")
}

// Summarize recomputes derived counts for an investigation.
func Summarize(inv *models.Investigation) models.Summary {
	s := models.Summary{
		Evidence:         len(inv.Evidence),
		ModulesRun:       len(inv.ModuleRuns),
		EvidenceByModule: map[string]int{},
		EvidenceBySource: map[string]int{},
		Relationships:    len(inv.Relationships),
	}
	profiles := map[string]struct{}{}
	for _, e := range inv.Evidence {
		if e.Module != "" {
			s.EvidenceByModule[e.Module]++
		}
		if e.Source != "" {
			s.EvidenceBySource[e.Source]++
		}
		if e.Kind == "profile" || e.Kind == "profile_candidate" {
			key := strings.ToLower(strings.TrimRight(e.URL, "/"))
			if key == "" {
				key = e.Source + "|" + strings.ToLower(e.Value)
			}
			profiles[key] = struct{}{}
		}
	}
	s.UniqueProfiles = len(profiles)
	for _, m := range inv.ModuleRuns {
		s.SourcesChecked += m.SourcesChecked
	}
	for _, r := range inv.Relationships {
		switch r.Status {
		case models.RelationVerified:
			s.Verified++
		case models.RelationPotential:
			s.Potential++
		default:
			s.Unverified++
		}
	}
	if len(s.EvidenceByModule) == 0 {
		s.EvidenceByModule = nil
	}
	if len(s.EvidenceBySource) == 0 {
		s.EvidenceBySource = nil
	}
	return s
}

// EvidenceDiff groups evidence added, removed and still present.
type EvidenceDiff struct {
	Added   []models.Evidence `json:"added"`
	Removed []models.Evidence `json:"removed"`
	Common  int               `json:"common"`
}

// RelationshipChange describes a relationship added, removed or changed.
type RelationshipChange struct {
	ID        string                    `json:"id"`
	Kind      string                    `json:"kind"`
	From      models.Entity             `json:"from"`
	To        models.Entity             `json:"to"`
	OldStatus models.RelationshipStatus `json:"old_status,omitempty"`
	NewStatus models.RelationshipStatus `json:"new_status,omitempty"`
	OldScore  int                       `json:"old_score,omitempty"`
	NewScore  int                       `json:"new_score,omitempty"`
}

// DiffResult compares an older and newer investigation.
type DiffResult struct {
	OlderID              string                `json:"older_id"`
	NewerID              string                `json:"newer_id"`
	Evidence             EvidenceDiff          `json:"evidence"`
	AddedRelationships   []models.Relationship `json:"added_relationships"`
	RemovedRelationships []models.Relationship `json:"removed_relationships"`
	ChangedRelationships []RelationshipChange  `json:"changed_relationships"`
}

func relationshipKey(r models.Relationship) string {
	return r.Kind + "|" + r.From.Key() + "|" + r.To.Key()
}

// Diff compares two investigations of the same target (older, newer).
func Diff(older, newer *models.Investigation) DiffResult {
	res := DiffResult{OlderID: older.ID, NewerID: newer.ID}
	oldEv := map[string]models.Evidence{}
	for _, e := range older.Evidence {
		oldEv[EvidenceKey(e)] = e
	}
	newEv := map[string]models.Evidence{}
	for _, e := range newer.Evidence {
		newEv[EvidenceKey(e)] = e
	}
	for k, e := range newEv {
		if _, ok := oldEv[k]; ok {
			res.Evidence.Common++
		} else {
			res.Evidence.Added = append(res.Evidence.Added, e)
		}
	}
	for k, e := range oldEv {
		if _, ok := newEv[k]; !ok {
			res.Evidence.Removed = append(res.Evidence.Removed, e)
		}
	}
	sortEvidence(res.Evidence.Added)
	sortEvidence(res.Evidence.Removed)

	oldRels := map[string]models.Relationship{}
	for _, r := range older.Relationships {
		oldRels[relationshipKey(r)] = r
	}
	newRels := map[string]models.Relationship{}
	for _, r := range newer.Relationships {
		newRels[relationshipKey(r)] = r
	}
	for k, nr := range newRels {
		or, ok := oldRels[k]
		if !ok {
			res.AddedRelationships = append(res.AddedRelationships, nr)
			continue
		}
		if or.Status != nr.Status || or.Score != nr.Score {
			res.ChangedRelationships = append(res.ChangedRelationships, RelationshipChange{
				ID: nr.ID, Kind: nr.Kind, From: nr.From, To: nr.To,
				OldStatus: or.Status, NewStatus: nr.Status, OldScore: or.Score, NewScore: nr.Score,
			})
		}
	}
	for k, or := range oldRels {
		if _, ok := newRels[k]; !ok {
			res.RemovedRelationships = append(res.RemovedRelationships, or)
		}
	}
	sortRelationships(res.AddedRelationships)
	sortRelationships(res.RemovedRelationships)
	sort.Slice(res.ChangedRelationships, func(i, j int) bool { return res.ChangedRelationships[i].ID < res.ChangedRelationships[j].ID })
	return res
}

func sortEvidence(e []models.Evidence) {
	sort.SliceStable(e, func(i, j int) bool {
		if e[i].Source != e[j].Source {
			return e[i].Source < e[j].Source
		}
		return EvidenceKey(e[i]) < EvidenceKey(e[j])
	})
}

func sortRelationships(r []models.Relationship) {
	sort.SliceStable(r, func(i, j int) bool { return r[i].ID < r[j].ID })
}

// GroupByTargetKey returns a grouping key for comparing investigations.
// Deep variants are grouped with their base kind so a normal and a deep run of
// the same selector can be compared over time.
func GroupByTargetKey(inv *models.Investigation) string {
	kind := strings.ToLower(inv.Kind)
	switch kind {
	case "deep_user":
		kind = "user"
	case "deep_person":
		kind = "person"
	case "deep_email":
		kind = "email"
	}
	return kind + "|" + strings.ToLower(strings.TrimSpace(inv.Query))
}
