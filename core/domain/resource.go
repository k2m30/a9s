// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package domain is the leaf type-declaration package for a9s.
// It carries no internal imports and no presentation library imports.
// All types declared here are stable contracts shared across layers.
package domain

import (
	"maps"
	"slices"
)

// Resource represents a single AWS resource instance.
// core/resource re-exports this via a type alias.
type Resource struct {
	// ID is the primary identifier (instance ID, ARN, name).
	ID string
	// Name is the display name (from Name tag or identifier).
	Name string
	// Type is the resource short name (e.g. "ec2", "rds", "s3"). Set by
	// fetchers and by the detail view before calling a DetailProjector.
	// Used by projection.GenericWithConfig to look up per-type view config,
	// navigable fields, and field aliases. Empty string = unknown type
	// (falls back to Fields-only rendering with no navigability).
	Type string
	// Fields holds all visible column values by key.
	Fields map[string]string
	// RawStruct holds the original AWS SDK typed struct for reflection-based
	// field extraction.
	RawStruct any
	// Findings is the canonical finding list. Fetchers and enrichers populate
	// it; views read Findings[0].Phrase / Findings[0].Severity for list
	// rendering.
	// Empty for healthy rows.
	Findings []Finding
	// AttentionDetails carries supporting structured facts per finding,
	// keyed by Finding.Code. Consumed only by the detail view's Attention
	// section. Nil/empty for rows with no findings or no extra facts.
	AttentionDetails map[FindingCode]AttentionDetail
	// Parent is the parent context a child row's drill resolved
	// (ChildViewDef.ContextKeys), set on every child row its ChildFetcher
	// returns; nil on a top-level row.
	Parent ParentContext
	// NotRead is the RawStruct members a detail read failed to fill, each with
	// the cause, so the detail can tell them from members with no value.
	NotRead map[string]string
	// ReadInPart is the causes of the detail reads that answered in part: what
	// they returned is shown, and the page says that there may be more.
	ReadInPart []string
	// Listed is the row a detail read started from, as the list returned it
	// and the background checks judged it since. nil on a row no detail read
	// has added to. Everything else in this Resource is Listed with what that
	// one read added (WithDetail).
	Listed *Resource
}

// AsListed is r without what a detail read added.
func (r Resource) AsListed() Resource {
	if r.Listed != nil {
		return *r.Listed
	}
	return r
}

// WithDetail is the listed row r with what the detail read behind read added
// to the row it started from (read.Listed, r itself when read names none): the
// struct, what was not read, and the fields and findings that row did not
// have, without the findings of that row the read took off it. What a
// background check wrote on r since that read began stands.
func (r Resource) WithDetail(read Resource) Resource {
	from := r
	if read.Listed != nil {
		from = *read.Listed
	}
	out := r
	out.Listed = &r
	out.RawStruct, out.NotRead, out.ReadInPart = read.RawStruct, read.NotRead, read.ReadInPart
	out.Fields = maps.Clone(r.Fields)
	for k, v := range read.Fields {
		if had, ok := from.Fields[k]; ok && had == v {
			continue
		}
		if out.Fields == nil {
			out.Fields = map[string]string{}
		}
		out.Fields[k] = v
	}
	out.Findings, out.AttentionDetails = slices.Clone(r.Findings), maps.Clone(r.AttentionDetails)
	for _, f := range from.Findings {
		if slices.Contains(read.Findings, f) {
			continue
		}
		if i := slices.Index(out.Findings, f); i >= 0 {
			out.Findings = slices.Delete(out.Findings, i, i+1)
			if !slices.ContainsFunc(out.Findings, func(left Finding) bool { return left.Code == f.Code }) {
				delete(out.AttentionDetails, f.Code)
			}
		}
	}
	for _, f := range read.Findings {
		if slices.Contains(from.Findings, f) {
			continue
		}
		out.Findings = append(out.Findings, f)
		if ad, ok := read.AttentionDetails[f.Code]; ok {
			if out.AttentionDetails == nil {
				out.AttentionDetails = map[FindingCode]AttentionDetail{}
			}
			out.AttentionDetails[f.Code] = ad
		}
	}
	return out
}

// Clone returns a deep copy of r's reference-typed fields — Fields,
// Findings, AttentionDetails (including each AttentionDetail's own Rows
// slice), Parent and NotRead — so a caller that retains the clone across an
// ownership boundary (e.g. core/session.RowStore, which hands rows across a
// two-mutex boundary
// to a controller's own per-screen state) can never leak an in-place
// mutation (r.Fields[k] = ..., r.Findings = append(...),
// r.AttentionDetails[code] = ...) back into whatever r was cloned from, or
// vice versa. This is the single place that decides how deep a Resource
// copy goes — a field added to Resource above is a decision made here, in
// the same file, rather than in a copier several packages away that has no
// reason to know the field exists.
//
// RawStruct is deliberately left aliased: it is the original AWS SDK typed
// struct, assigned exactly once by a fetcher/enricher constructing a fresh
// Resource value (every known write site reassigns the field on a
// freshly-built value — core/aws/detail_enrich_engine.go's enrichDetail,
// e.g. — never mutates a field of the pointed-to SDK struct on a Resource
// that has already been handed across a boundary), and every consumer of it
// (core/fieldpath reflection, json.Marshal, related-checker type assertions)
// only reads through it. Aliasing a read-only allocation is safe; cloning it
// would just be an unreachable-benefit allocation on every row. Listed is
// aliased for the same reason: WithDetail builds a new one, and nothing writes
// through it.
func (r Resource) Clone() Resource {
	if r.Fields != nil {
		fields := make(map[string]string, len(r.Fields))
		maps.Copy(fields, r.Fields)
		r.Fields = fields
	}
	if r.Findings != nil {
		findings := make([]Finding, len(r.Findings))
		copy(findings, r.Findings)
		r.Findings = findings
	}
	if r.AttentionDetails != nil {
		details := make(map[FindingCode]AttentionDetail, len(r.AttentionDetails))
		for code, ad := range r.AttentionDetails {
			if ad.Rows != nil {
				rows := make([]DetailRow, len(ad.Rows))
				copy(rows, ad.Rows)
				ad.Rows = rows
			}
			details[code] = ad
		}
		r.AttentionDetails = details
	}
	if r.Parent != nil {
		r.Parent = maps.Clone(r.Parent)
	}
	r.NotRead = maps.Clone(r.NotRead)
	r.ReadInPart = slices.Clone(r.ReadInPart)
	return r
}
