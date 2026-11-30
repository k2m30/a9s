// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_policy_doc_cache.go provides a session-scoped, concurrency-safe cache for
// decoded IAM policy documents. Owned by the session runtime (tui.Model's
// embedded sessionRuntime), passed to detail enrichers via
// DetailEnrichmentCtx and wired into ServiceClients for the Wave 2 issue
// pass. Cache lifetime is tied to the session; profile/region
// rotation rebuilds the cache so entries from a previous account are not
// returned to the next one.
package aws

import (
	"context"
	"errors"

	"golang.org/x/sync/singleflight"

	"github.com/k2m30/a9s/v3/core/domain"
)

// PolicyDocumentCache is a concurrency-safe cache for decoded IAM policy documents.
// Zero value is ready to use — no constructor needed.
//
// Cache keys use explicit prefixes to namespace by policy type:
//   - a managed policy's version: "managed:<policyArn>@<versionId>"; a
//     version's document never changes, so this entry is never replaced
//   - a managed policy's GetPolicy answer, which names the default version:
//     answerKey("policy", <policyArn>)
//   - inline policies:  "inline:<roleName>/<policyName>", and
//     "inline:<user|group>/<name>/<policyName>" for a user's or a group's
//
// One freshness rule holds for every writer: a read fills a key nothing holds
// and never replaces what another read stored meanwhile. The detail engine
// writes through SetIfNewer, so its explicit refresh replaces the entry and an
// older operation never replaces a newer one's. These keys are stable (never
// version-evicted), so SetIfNewer always passes resource "".
type PolicyDocumentCache struct {
	opAwareDocStore
	flight singleflight.Group
}

// load returns key's document, calling read when the cache does not hold it.
// Concurrent misses of one key share one read, and the cache is consulted
// again inside the flight, so a read that finished between a caller's miss
// and its join is not repeated. The read fills the key only if nothing was
// stored while it ran; otherwise the stored entry is the answer. A failed
// read is not kept: the next caller asks again. The shared read runs under
// the context of the caller that started it; a caller that joined it and is
// still live does not take that caller's cancellation as its own answer, and
// reads again, once.
func (c *PolicyDocumentCache) load(ctx context.Context, key string, read func(context.Context) (any, error)) (any, error) {
	for attempt := 0; ; attempt++ {
		if doc := c.get(key); doc != nil {
			return doc, nil
		}
		doc, err, shared := c.flight.Do(key, func() (any, error) {
			if doc := c.get(key); doc != nil {
				return doc, nil
			}
			doc, err := read(ctx)
			if err == nil {
				doc = c.fill(key, doc)
			}
			return doc, err
		})
		if attempt > 0 || !shared || ctx.Err() != nil || !isContextEnded(err) {
			return doc, err
		}
	}
}

func isContextEnded(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// Get returns the cached document for the given key, or nil if absent.
func (c *PolicyDocumentCache) Get(key string) any { return c.get(key) }

// Set stores a document in the cache, unconditionally — the op-oblivious
// write path every caller outside the on-demand detail-enrichment engine
// uses.
func (c *PolicyDocumentCache) Set(key string, doc any) { c.set(key, doc) }

// SetIfNewer stores doc under key per opAwareDocStore.setIfNewer's contract.
// Returns whether the write was accepted.
func (c *PolicyDocumentCache) SetIfNewer(key string, doc any, opID domain.Gen) bool {
	return c.setIfNewer(key, "", doc, opID)
}

// InlineKey returns the cache key for an inline policy document.
func InlineKey(roleName, policyName string) string {
	return "inline:" + roleName + "/" + policyName
}

// holderInlineKey is InlineKey for any holder kind. IAM names contain no
// "/", so a user's or a group's key has one segment more than any role's and
// the three never meet.
func holderInlineKey(kind, holder, policyName string) string {
	if kind == holderRole {
		return InlineKey(holder, policyName)
	}
	return "inline:" + kind + "/" + holder + "/" + policyName
}
