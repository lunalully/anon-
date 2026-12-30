// Package models defines the shared data contracts used by the ANON engine,
// collection modules, persistence layer and reporting layer.
package models

import (
	"strings"
	"time"
)

// SchemaVersion is the version of the portable investigation export format.
const SchemaVersion = "1.0"

// Confidence expresses how strongly a single piece of evidence supports the
// observation attached to it. It is intentionally coarse: correlation
// confidence is calculated separately from explicit, documented factors.
type Confidence string

const (
	ConfidenceHigh   Confidence = "HIGH"
	ConfidenceMedium Confidence = "MEDIUM"
	ConfidenceLow    Confidence = "LOW"
)

// ConfidenceFromScore maps a correlation score (0-100) to a confidence band.
func ConfidenceFromScore(score int) Confidence {
	switch {
	case score >= 75:
		return ConfidenceHigh
	case score >= 50:
		return ConfidenceMedium
	default:
		return ConfidenceLow
	}
}

// RelationshipStatus classifies how well a correlation edge is supported.
//
//   - VERIFIED: a direct, deterministic public cross-reference exists (for
//     example an email in a GitHub commit or a website field matching a
//     discovered web mention). This verifies a link between artifacts, not
//     that two accounts belong to the same human.
//   - POTENTIAL: several verifiable signals agree, but there is no direct
//     cross-reference.
//   - UNVERIFIED: only a weak or single shared attribute supports the link.
type RelationshipStatus string

const (
	RelationVerified   RelationshipStatus = "VERIFIED"
	RelationPotential  RelationshipStatus = "POTENTIAL"
	RelationUnverified RelationshipStatus = "UNVERIFIED"
)

// TargetType identifies the kind of selector supplied by the operator.
type TargetType string

const (
	TargetUsername TargetType = "username"
	TargetPerson   TargetType = "person"
	TargetEmail    TargetType = "email"
)

// Target origins describe where a selector came from. They are used by the
// correlation engine to avoid treating generated variations as facts.
const (
	OriginPrimary     = "primary"
	OriginOperator    = "operator"
	OriginVariation   = "variation"
	OriginNameVariant = "name_variant"
	OriginNameSearch  = "name_search"
	OriginNameDerived = "name_derived"
)

// Target is a normalized selector scheduled for collection.
type Target struct {
	Type   TargetType `json:"type"`
	Value  string     `json:"value"`
	Origin string     `json:"origin,omitempty"`
	Parent string     `json:"parent,omitempty"`
}

// Key returns a stable key for deduplication.
func (t Target) Key() string {
	return string(t.Type) + ":" + strings.ToLower(t.Value)
}

// EvidenceAttributes carries structured, correlation-relevant attributes
// extracted from public evidence. Free-form or bulky data belongs in Metadata.
type EvidenceAttributes struct {
	Query       string   `json:"query,omitempty"`
	QueryOrigin string   `json:"query_origin,omitempty"`
	Username    string   `json:"username,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	Bio         string   `json:"bio,omitempty"`
	Website     string   `json:"website,omitempty"`
	Links       []string `json:"links,omitempty"`
	Location    string   `json:"location,omitempty"`
	Company     string   `json:"company,omitempty"`
	PublicEmail string   `json:"public_email,omitempty"`
	Domain      string   `json:"domain,omitempty"`
	ProfileURL  string   `json:"profile_url,omitempty"`
	EntityID    string   `json:"entity_id,omitempty"`
	// Verification records how presence was established:
	// api, content_rule, status_rule, redirect_rule, dns or search.
	Verification string `json:"verification,omitempty"`
	Candidate    bool   `json:"candidate,omitempty"`
}

// Evidence is a single normalized public observation.
type Evidence struct {
	ID            string             `json:"id"`
	Investigation string             `json:"investigation_id,omitempty"`
	Target        string             `json:"target,omitempty"`
	Module        string             `json:"module"`
	Source        string             `json:"source"`
	Kind          string             `json:"kind"`
	Label         string             `json:"label"`
	Value         string             `json:"value"`
	URL           string             `json:"url,omitempty"`
	CollectedAt   time.Time          `json:"collected_at"`
	HTTPStatus    int                `json:"http_status,omitempty"`
	Snippet       string             `json:"snippet,omitempty"`
	Confidence    Confidence         `json:"confidence"`
	Reasons       []string           `json:"reasons,omitempty"`
	Notes         string             `json:"notes,omitempty"`
	Tags          []string           `json:"tags,omitempty"`
	Attributes    EvidenceAttributes `json:"attributes,omitempty"`
	Metadata      map[string]string  `json:"metadata,omitempty"`
}

// Factor is one transparent component of a correlation score.
type Factor struct {
	Code        string `json:"code"`
	Description string `json:"description"`
	Weight      int    `json:"weight"`
}

// Entity is a graph node referenced by a Relationship.
type Entity struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

// Key returns a stable identifier for the entity.
func (e Entity) Key() string {
	return e.Type + ":" + strings.ToLower(e.Value)
}

// Relationship is a scored, explainable correlation edge. Score is derived
// only from the listed factors; the factor table lives in the correlation
// package and is documented in docs/CONFIDENCE.md.
type Relationship struct {
	ID          string             `json:"id"`
	From        Entity             `json:"from"`
	To          Entity             `json:"to"`
	Kind        string             `json:"kind"`
	Status      RelationshipStatus `json:"status"`
	Confidence  Confidence         `json:"confidence"`
	Score       int                `json:"score"`
	Factors     []Factor           `json:"factors"`
	EvidenceIDs []string           `json:"evidence_ids,omitempty"`
	Limitations []string           `json:"limitations,omitempty"`
}

// SourceRun reports the outcome of one upstream source inside a module run.
type SourceRun struct {
	Source  string `json:"source"`
	Status  string `json:"status"` // ok, not_found, empty, skipped, blocked, rate_limited, error
	Results int    `json:"results"`
	Note    string `json:"note,omitempty"`
}

// ModuleResult is returned by a collection module for one task.
type ModuleResult struct {
	Evidence []Evidence  `json:"evidence"`
	Sources  []SourceRun `json:"sources,omitempty"`
	Notes    []string    `json:"notes,omitempty"`
}

// ModuleRun is persisted metadata about the execution of one module task.
type ModuleRun struct {
	Module         string      `json:"module"`
	Target         Target      `json:"target"`
	Status         string      `json:"status"` // completed, partial, failed, cancelled
	StartedAt      time.Time   `json:"started_at"`
	FinishedAt     time.Time   `json:"finished_at"`
	DurationMS     int64       `json:"duration_ms"`
	SourcesChecked int         `json:"sources_checked"`
	Results        int         `json:"results"`
	Errors         []string    `json:"errors,omitempty"`
	Notes          []string    `json:"notes,omitempty"`
	Sources        []SourceRun `json:"sources,omitempty"`
}

// RunOptions are the operator-selectable options for an investigation.
type RunOptions struct {
	Deep    bool     `json:"deep,omitempty"`
	Sites   []string `json:"sites,omitempty"`
	Also    []string `json:"also,omitempty"`
	Workers int      `json:"workers,omitempty"`
}

// Summary holds derived counts displayed in the CLI and reports.
type Summary struct {
	Evidence         int            `json:"evidence"`
	UniqueProfiles   int            `json:"unique_profiles"`
	SourcesChecked   int            `json:"sources_checked"`
	ModulesRun       int            `json:"modules_run"`
	Relationships    int            `json:"relationships"`
	Verified         int            `json:"verified_relationships"`
	Potential        int            `json:"potential_relationships"`
	Unverified       int            `json:"unverified_relationships"`
	EvidenceByModule map[string]int `json:"evidence_by_module,omitempty"`
	EvidenceBySource map[string]int `json:"evidence_by_source,omitempty"`
}

// Investigation is the complete, portable result of an ANON run.
type Investigation struct {
	SchemaVersion string         `json:"schema_version"`
	ID            string         `json:"id"`
	ANONVersion   string         `json:"anon_version"`
	Kind          string         `json:"kind"`
	Query         string         `json:"query"`
	Targets       []Target       `json:"targets"`
	Options       RunOptions     `json:"options"`
	StartedAt     time.Time      `json:"started_at"`
	CompletedAt   time.Time      `json:"completed_at"`
	DurationMS    int64          `json:"duration_ms"`
	Evidence      []Evidence     `json:"evidence"`
	Relationships []Relationship `json:"relationships"`
	ModuleRuns    []ModuleRun    `json:"module_runs"`
	Errors        []string       `json:"errors,omitempty"`
	Notes         []string       `json:"notes,omitempty"`
	Summary       Summary        `json:"summary"`
}

// ModuleInfo is the public description of a module used by "anon modules".
type ModuleInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Version      string   `json:"version"`
	Sources      []string `json:"sources"`
	Capabilities []string `json:"capabilities"`
	RequiresAuth bool     `json:"requires_auth"`
	Enabled      bool     `json:"enabled"`
}

// ProgressEvent is emitted by the engine while an investigation runs.
type ProgressEvent struct {
	Type       string `json:"type"` // task_started, task_finished, source, module_done
	Module     string `json:"module,omitempty"`
	Target     string `json:"target,omitempty"`
	Source     string `json:"source,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Status     string `json:"status,omitempty"`
	Message    string `json:"message,omitempty"`
	Completed  int    `json:"completed"`
	Total      int    `json:"total"`
	Results    int    `json:"results"`
	Sources    int    `json:"sources"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}
