// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package catalog

import (
	"reflect"
	"strings"

	"github.com/k2m30/a9s/v3/core/domain"
)

// ResourceTypeDef is the declarative definition of one a9s resource type.
// It is the single source of truth: identity, display, fetchers, enrichers,
// related-panel definitions, and finding codes all live here.
//
// Boundary rule: ResourceTypeDef references types from core/domain only.
// Fetcher function signatures use `any` for the clients parameter (the
// concrete *aws.ServiceClients type lives in core/aws, which must NOT
// be imported from core/catalog).
//
// Wave2 carries the Wave 2 issue-enricher for this type. The concrete type is
// core/aws.IssueEnricher (a struct with Fn + Priority), stored as `any`
// here to avoid an import cycle.
type ResourceTypeDef struct {
	// ─── Identity ──────────────────────────────────────────────────────────

	// Name is the human-readable display name (e.g., "EC2 Instances").
	Name string
	// ShortName is the colon-command alias used as registry key (e.g., "ec2").
	ShortName string
	// Aliases are alternative command names for this resource type.
	Aliases []string
	// Category groups resource types in the main menu (e.g., "COMPUTE").
	Category string
	// ListTitle overrides ShortName for list-view frame titles.
	// When empty, ShortName is used.
	ListTitle string
	// TitleOmitsID suppresses the resource ID in the detail frame title for
	// types whose ID is an opaque synthetic key (e.g. a 56-digit CloudWatch
	// event id). When true the detail title renders "detail -- <Name>"
	// instead of "detail -- <ID> (<Name>)".
	TitleOmitsID bool
	// CostExplorerServiceName is the exact Cost Explorer SERVICE dimension
	// value (e.g. "Amazon Elastic Compute Cloud - Compute") this type's
	// billed usage is reported under. Empty means Cost Explorer's per-service
	// cost grid has no RESOURCE_ID drill-down mapped to this type — its rows
	// get an "unsupported" note instead of a detail-view jump.
	CostExplorerServiceName string
	// ConsoleURL returns the AWS console page for r, or "" when the type has
	// no console page or required inputs are missing. region is the active
	// session region; accountID may be "" before the identity fetch lands.
	ConsoleURL func(r domain.Resource, region, accountID string) string

	// ─── Display ───────────────────────────────────────────────────────────

	// Columns defines the table columns for the list view.
	Columns []domain.Column
	// LifecycleKey names the Resource.Fields key holding lifecycle state
	// (e.g. "running", "stopped"). Defaults to "state" when empty.
	//
	// It is also this type's DECLARATION of which column is its status
	// column: the one naming this key, and no other (config.IsStatusColumn).
	// A type whose state is a computed verdict rather than an API field names
	// that verdict's key — tg's health_summary, sg's risk_summary, cb's
	// last_build — and the cell reads exactly it. A type that renames this key
	// renames its column's Key in the same literal or loses the column.
	LifecycleKey string
	// StatusItemKind names the child kind whose newest item this type's
	// status column reports (cb's newest build). The column's key then holds
	// that item's own Status phrase, written only when the item is not in a
	// normal state, so the cell shows it although the parent carries no
	// finding for it: an in-flight, cancelled or unrecognised item keeps its
	// word, and a succeeded one leaves the cell blank.
	StatusItemKind string
	// IdentityKey optionally names the column key used to position the
	// enrichment-finding row marker. When empty, the row-marker resolver
	// uses a cascade (see internal/tui documentation).
	IdentityKey string
	// CellDecorators optionally transforms cell values per column key before
	// render. Key = column key; value = decorator func.
	CellDecorators map[string]func(domain.Resource, string) string
	// CopyField overrides which field CopyContent copies. When non-empty,
	// the resource list copies Fields[CopyField] instead of the default ID.
	CopyField string
	// HumanizeFields names the fields of this type whose value is an AWS
	// constant an operator should not have to read, so every surface routes
	// them through domain.HumanizeStatusPhrase. Entries are matched
	// case-insensitively against a Fields key, a RawStruct path or a detail
	// row's label, because one fact is reached by all three spellings.
	//
	// The declaration is on the TYPE and not on a column: it says something
	// about the FACT, so a field no column happens to show owes the same
	// wording on the detail as one that has a column, and a field with a
	// column cannot read one way there and another way in the detail. A
	// second declaration for the second surface is a fact in two places to
	// disagree.
	//
	// Only enum-shaped values belong here. A name AWS assigned and a person
	// types back — an access key, a role id, an API operation name — must
	// stay verbatim or it stops being the thing they can search for.
	HumanizeFields []string
	// RowTypes is every struct type a list row of this type carries as its
	// RawStruct: one per lane for a type whose fetcher stores more than one
	// (an REST and an HTTP API, a described and a listed server). A column or
	// detail path is checked against these types, and
	// core/config/views_reference.yaml is generated from them.
	RowTypes []reflect.Type
	// FieldKinds declares the kind of each Fields key the type's fetcher or
	// enricher writes in a machine form other than text (domain.Kind). It is
	// the one source of a key's kind: the list column and the detail row of
	// the key both read it (ColumnKind). A key it does not name is text; a
	// struct path takes the kind of its SDK leaf instead (PathKind).
	FieldKinds map[string]domain.Kind
	// ComputedDetailPaths lists the detail-view paths of this type whose value
	// is assembled outside the RowTypes structs — a policy document or an
	// attribute map fetched on detail open, a value the projector synthesises.
	ComputedDetailPaths []string
	// ReplayKeys maps a dotted detail path to the Fields key the fetcher
	// writes the same value under. A row replayed from the disk cache carries
	// Fields and no struct, and its detail reads such a path from that key.
	ReplayKeys map[string]string
	// ListOmits names the RowTypes members AWS documents its list call does
	// not return, though the struct has a field for them; the Get or Describe
	// call returns them. The demo answers the list call without them.
	ListOmits []string

	// ─── Behavior ──────────────────────────────────────────────────────────

	// Fetcher is the Wave 1 paginated fetcher for this resource type.
	Fetcher domain.PaginatedFetcher
	// FetcherClients returns, from the session's clients, every service
	// client Fetcher calls; a nil among them means the list cannot be read
	// and Fetcher must not run.
	FetcherClients func(clients any) []any
	// AvailabilityFetcher is an optional, cheaper alternative to Fetcher used
	// ONLY by the availability/count probe (core/runtime/probes.go's
	// Core.ProbeResourceAvailability). nil means the probe falls back to
	// Fetcher unchanged. Exists for types whose real list content is
	// materially more expensive to resolve than a mere availability/count
	// signal needs (e.g. "policy": managed policies alone suffice for a
	// count badge, without IAM's expensive per-group inline-policy sweep the
	// real list-open path also resolves).
	AvailabilityFetcher domain.PaginatedFetcher
	// Wave2 is the Wave 2 issue-enricher. nil means no Wave 2 signal.
	// Concrete type is aws.IssueEnricher (value type); stored as any to
	// avoid import cycle. A zero IssueEnricher with Fn == nil behaves
	// identically to a nil any — both bypass Wave 2 dispatch via the
	// AllWave2 filter in core/aws/wave2.go.
	Wave2 any
	// Project is an optional custom DetailProjector. When nil,
	// projection.GenericWithConfig (or GenericWithConfigAndNavProvider) is
	// used as the fallback projector.
	Project domain.DetailProjector
	// Related defines the right-column related-resource panel for this type.
	Related []domain.RelatedDef
	// Navigable associates detail-view field paths with target resource types.
	Navigable []domain.NavigableField
	// RefToID converts any AWS reference to this type (an ARN, an alias, a
	// qualified or suffixed name) into the ID its rows are keyed by. ok is
	// false when the reference names no row of this account and region. nil
	// means the type's references already are its row IDs. Every related
	// count and every navigable field reads a reference through here
	// (resource.ResolveRef), so the badge and the drill cannot disagree.
	RefToID func(ref string, rc domain.RefContext) (id string, ok bool)
	// Children defines child views that can be drilled into from the list view.
	Children []domain.ChildViewDef
	// Reveal is the fetcher for secret/reveal values (e.g. Secrets Manager).
	// nil means no reveal support.
	Reveal domain.RevealFetcher
	// DetailEnrich is an optional on-demand detail enricher (e.g. policy fetch).
	// nil means no detail enrichment beyond the base fetcher.
	DetailEnrich domain.DetailEnricher
	// FieldKeys lists the valid Resource.Fields keys produced by the Wave 1
	// fetcher. Populated by aws.Install(); zero value if no Wave 1 surface.
	FieldKeys []string
	// FieldAliases maps source field keys to alias keys copied into the
	// resource's Fields by ApplyFieldAliases. Populated by aws.Install().
	FieldAliases map[string]string
	// FetchByIDs fetches a specific set of resource instances by ID, bypassing
	// any pagination. Populated by aws.Install(); zero value if no Wave 1 surface.
	FetchByIDs domain.FetchByIDsFunc
	// FilteredFetcher returns a single page of resources filtered server-side.
	// Populated by aws.Install(); zero value if no server-side filter is supported.
	FilteredFetcher domain.FilteredPaginatedFetcher
	// IssueEnricherFieldKeys lists the Resource.Fields keys that the Wave 2
	// issue enricher writes via IssueEnricherResult.FieldUpdates. Populated by
	// aws.Install(); zero value if no Wave 2 surface.
	IssueEnricherFieldKeys []string
	// ChildFetcher is the paginated child-resource fetcher for child types.
	// Only meaningful on child-type entries (set via catalog.SetChildTypes).
	// Populated by aws.Install(); zero value on top-level type entries.
	ChildFetcher domain.PaginatedChildFetcher

	// ─── Cross-cutting ─────────────────────────────────────────────────────

	// CloudTrailKey specifies how to build the CloudTrail LookupEvents filter.
	// Format: "LookupAttr:ValueSource" (e.g., "ResourceName:ID"). LookupAttr is
	// a CloudTrail LookupAttributeKey (e.g. "Username", "ResourceName") sent as
	// a server-side filter, and LookupEvents accepts exactly one of them, so a
	// type whose question needs more than one attribute is answered by the
	// attribute that narrows it most. Empty string means no CloudTrail support.
	CloudTrailKey string
	// CloudTrailQualifier names the parent a row of this type belongs to,
	// for a type whose CloudTrail key is a name AWS scopes to that parent.
	// LookupEvents takes one attribute, so the parent cannot ride the
	// server-side key: an event whose body names a different parent is left
	// out on the way in, and an event naming none is kept.
	CloudTrailQualifier CloudTrailQualifier
	// CloudTrailWhere keeps, of the events the CloudTrailKey lookup returns,
	// those whose body carries each match: a lookup attribute can match more
	// than the row, as Username matches a role session named like the user.
	CloudTrailWhere []CloudTrailMatch
	// CloudTrailAlso is a second lookup, for the events that name the row only
	// in their body: Key in CloudTrailKey's format, and the matches an event
	// it returns must carry to be the row's.
	CloudTrailAlso CloudTrailAlso
	// CloudTrailRegion returns the Region whose event history holds this row's
	// events. CloudTrail keeps event history per Region, and a global service
	// records its events in one Region wherever the operator is browsing:
	// IAM, STS, CloudFront and Route 53 record in us-east-1, and a trail's own
	// configuration calls land in its home Region. Empty string (including a
	// nil function) means the session Region.
	CloudTrailRegion func(domain.Resource) string
	// ExcludeFromIssueBadge, when true, draws no issue number for this type on
	// the menu badge or the list title; its rows are colored, counted and kept
	// by ctrl+z like any type's. Read only through runtime.ShowsIssueBadge.
	ExcludeFromIssueBadge bool
	// StubCreator optionally creates a minimal stub Resource for the given ID
	// when the target is not yet in the resource cache.
	StubCreator func(string) domain.Resource
	// RelatedContextFromIDs extracts the ParentContext for a child-view
	// navigation triggered from the related panel.
	RelatedContextFromIDs func([]string) map[string]string

	// ─── Color & Augmentation ──────────────────────────────────────────────

	// Color classifies the row's health. REQUIRED for all registered types.
	// Findings-first: derives the color from the resource's own Findings via
	// colorFromAnyFinding (worst severity wins). Raw structural fields are a
	// fallback consulted only when the resource carries no Finding at all.
	Color func(domain.Resource) domain.Color

	// Augment is an optional post-projector hook that injects additional sections
	// after the main projector has run (e.g. EC2 status checks). When nil, no
	// augmentation is applied. Pure function.
	Augment domain.Augmenter

	// ─── Findings ──────────────────────────────────────────────────────────

	// Findings is the declarative table of finding codes for this type.
	Findings []FindingDef
	// Kind names what sort of resource a row is, read from the one AWS field
	// that says so (a Glue job's Command.Name, a DB instance's cluster
	// membership); Kinds is every value it returns for a row the list holds.
	// A finding that exists on some kinds only says which in OnlyKinds or
	// NotKinds, and Applies reads that beside its lifecycle declaration.
	Kind  func(domain.Resource) string
	Kinds []string
	// Policy declares the policy document attached to this type's resources.
	// nil means the type reads none.
	Policy *PolicyDecl

	// StateEnum is every value AWS can report in this type's lifecycle field
	// (Fields[StatusKey()]): the SDK enum's Values() or the documented list.
	// NormalStates are the values with no finding; every other value is in
	// the States of one FindingDef, and a value outside StateEnum raises
	// UnknownState with the value in its phrase. A type with an empty
	// StateEnum declares no state table.
	StateEnum    []string
	NormalStates []string
	UnknownState domain.FindingCode
	// StateRequired declares that AWS always sets the lifecycle field (the
	// SDK documents the member as required), so an empty value is one the
	// table does not know and raises UnknownState. Without it an empty value
	// is Normal: the field is optional and AWS may leave it unset.
	StateRequired bool
}

// PolicyKind is how a policy document is evaluated: as a resource or trust
// policy, which governs who may call the resource, or as a VPC endpoint
// policy, which governs what the endpoint may reach.
type PolicyKind int

const (
	PolicyResource PolicyKind = iota
	PolicyEndpoint
)

// PolicyDecl is what a type reads from the policy attached to its resources.
// The FindingDefs of Public and Cross are built from it, never written by
// hand, so every policy finding has one wording.
type PolicyDecl struct {
	Kind PolicyKind
	// Noun names the document ("key" reads "key policy") and Subject the
	// resource it is attached to ("this key").
	Noun, Subject string
	// Public is raised for a grant to anyone and Cross for a grant to another
	// AWS account; "" declares no such finding.
	Public, Cross  domain.FindingCode
	PublicSeverity domain.Severity
	// Unread is raised by a Wave 1 type when the document does not parse. A
	// Wave 1 row has no not-inspected mark, so this finding is the only place
	// the operator sees that the policy could not be judged.
	Unread domain.FindingCode
	// Source is the provenance of the findings, "wave1" or "wave2".
	Source string
	// Required declares that a successful read always carries a document:
	// AWS answers "no policy" with an error, or every resource has one. An
	// answer without a document is then unknown, not "no policy".
	Required bool
	// NotKinds is the kinds of resource whose policy is not the operator's to
	// write, so neither policy finding applies there.
	NotKinds []string
}

// CloudTrailQualifier is how a row of a parent-scoped type is told from its
// namesake under another parent: the row field naming its parent, and the
// paths into an event's JSON body that carry the parent of what the event
// acted on. A path's value may be a bare name or an ARN.
type CloudTrailQualifier struct {
	ParentField string
	EventPaths  []string
}

// CloudTrailMatch is a path into an event's JSON body and the value it must
// carry, from the row in CloudTrailKey's value format ("ID", "Name",
// "Fields.<key>") or a literal written "=<value>".
type CloudTrailMatch struct {
	Path, Value string
}

// CloudTrailAlso is a second CloudTrail lookup of a type; see
// ResourceTypeDef.CloudTrailAlso.
type CloudTrailAlso struct {
	Key   string
	Where []CloudTrailMatch
}

// DegradedFindingField is where a degraded row records the code of the
// finding it carries, so a row rebuilt from Fields alone keeps the finding's
// one identity.
const DegradedFindingField = "degraded_finding"

// UninspectedField is where a row of a type no Wave 2 pass answers for
// records the check its fetch could not answer, present only on such a row.
// The runtime moves it into the session's not-inspected set, the one store
// the list and the detail read the mark from.
const UninspectedField = "uninspected"

// ResolveColor classifies r using d.Color, defaulting to a generic
// status-based color when d.Color is nil, reading Fields["status"]. All
// registered types have non-nil Color; the fallback exists only for ad-hoc
// test doubles.
func (d ResourceTypeDef) ResolveColor(r domain.Resource) domain.Color {
	// A degraded row rebuilt from Fields alone carries its finding's code in
	// DegradedFindingField, and the code's declared severity is its colour.
	if code := r.Fields[DegradedFindingField]; code != "" && len(r.Findings) == 0 {
		for _, def := range d.Findings {
			if string(def.Code) == code {
				return def.Severity.Color()
			}
		}
	}
	if d.Color != nil {
		return d.Color(r)
	}
	// A row's colour derives from its findings, and that rule does not stop
	// at the types with their own classifier: a child type is registered
	// outside the catalog and carries no Color func, so without this a Wave-2
	// finding lands on the row and the row still renders healthy.
	if top, ok := domain.TopFinding(r.Findings); ok {
		return top.Severity.Color()
	}
	return colorFallback(r.Fields["status"])
}

// FindingDef is a declarative entry in a resource type's findings table.
// It maps a finding code to its display phrase, severity, and provenance.
type FindingDef struct {
	// Code is the machine-readable finding code (e.g., "ec2.impaired").
	Code domain.FindingCode
	// Phrase is the human-readable display phrase (e.g., "impaired").
	Phrase string
	// Severity classifies the finding for coloring and badge counting.
	Severity domain.Severity
	// Source is the provenance class: "wave1" (emitted by the fetcher)
	// or "wave2" (emitted by the Wave 2 enricher).
	Source string
	// SlotDefault words the phrase's slot when the emitter has no value for
	// it (a target health state AWS gives no reason for).
	SlotDefault string
	// Detail is the operator sentence the finding renders in the
	// detail-view Attention section, and the sentence catalogen writes into
	// the docs. Empty means the finding renders its Phrase alone and the doc
	// cell reads "—". The emitter copies it from here; nothing else declares it.
	Detail string

	// States are the lifecycle values AWS reports that raise this code, which
	// makes it the type's state finding for them; Class is what they mean for
	// the row. Each value of the type's StateEnum is owned by exactly one
	// state FindingDef or by the type's NormalStates.
	States []string
	Class  LifecycleClass
	// SeverityDeviates declares that Severity is not Class.DefaultSeverity(),
	// so a departure from the class's colour is a decision and not a typo.
	SeverityDeviates bool
	// AppliesIn names the classes a finding beside the state finding is true
	// in (an EFS file system has mount targets only once it is available).
	// Empty means every live class; a class that is not live is named only by
	// a finding AWS reports about a resource that has stopped (an ECS task's
	// stop code). AppliesInStates narrows it to the lifecycle
	// values it is true in, for a check two normal values tell apart (an
	// unattached network interface is "available", an attached one "in-use").
	AppliesIn       []LifecycleClass
	AppliesInStates []string
	// OnlyKinds names the kinds of resource the defect can exist on, and
	// NotKinds the kinds it cannot, as the type's Kind names them. A kind
	// neither list names is included by NotKinds and excluded by OnlyKinds,
	// so a value AWS adds later reads the way the declaration's form says.
	OnlyKinds []string
	NotKinds  []string
	// Rows declares, by label, the supporting rows of a Wave 2 finding that
	// exist on some kinds only. A finding whose every row is excluded has
	// nothing left to say and does not stand.
	Rows []RowDecl
}

// RowDecl narrows one supporting row of a finding to kinds, read the way
// FindingDef.OnlyKinds and NotKinds are read.
type RowDecl struct {
	Label     string
	OnlyKinds []string
	NotKinds  []string
}

// HumanizeFieldKey normalizes a field identifier to the FACT it names: case
// and the separators between words dropped, so "ClusterType", "cluster_type",
// "Cluster Type" and the dotted path "Source.Type" are one key.
//
// One fact is reached by more than one spelling — a list column reads it by
// its RawStruct path, a fetcher writes it in snake_case, a detail row labels
// it in words — and a declaration that answered only one of them would
// humanize the surface that happens to use that spelling and leave the others
// showing the constant. That is the same fact in two words, which is the
// shape the declaration exists to remove.
//
// The dot matters because of which spelling an installation actually reads.
// ResolveListColumnCascade merges the catalog's Key onto the defaults only
// when no view config is loaded; with one loaded it returns that file's
// columns verbatim, and those files are written on first start. So the
// Key-less, Path-only column is the normal case, not the exception.
//
// Only separators are dropped. A path whose leaf is the fact but whose
// ancestors are not ("StreamModeDetails.StreamMode") does not fold to its
// leaf, because dropping a word is not normalizing a spelling — it would make
// "role_name_arn" and "role" one key. Such a path is declared on the type
// alongside the leaf's own spelling.
func HumanizeFieldKey(s string) string {
	return strings.ToLower(strings.NewReplacer("_", "", " ", "", ".", "").Replace(s))
}

// StatusKey is the Fields key this type's status cell reads, and so the key
// its status column names: LifecycleKey, or "state" when the type declares
// none. The render cascade, the decorator lookup, the status-column resolver
// and the docs generator all read the default here.
func (d ResourceTypeDef) StatusKey() string {
	if d.LifecycleKey != "" {
		return d.LifecycleKey
	}
	return "state"
}

// HumanizedFields returns HumanizeFields as a lookup set keyed by
// HumanizeFieldKey, or nil when the type declares none. The list surface, the
// detail surface and any later reader ask here, so none of them can disagree
// about which fields the type wants in words.
func (d ResourceTypeDef) HumanizedFields() map[string]bool {
	if len(d.HumanizeFields) == 0 {
		return nil
	}
	out := make(map[string]bool, len(d.HumanizeFields))
	for _, f := range d.HumanizeFields {
		out[HumanizeFieldKey(f)] = true
	}
	return out
}

// Humanizes reports whether set — a type's HumanizedFields — names any of the
// spellings by which one field is reached. Every reader asks here rather than
// indexing the map itself, so no two of them can normalize a spelling
// differently and disagree about the same field.
func Humanizes(set map[string]bool, names ...string) bool {
	for _, n := range names {
		if n != "" && set[HumanizeFieldKey(n)] {
			return true
		}
	}
	return false
}
