package unit

import (
	"maps"

	"github.com/k2m30/a9s/v3/core/resource"
)

// WithRows is cache with target's list held whole, its rows being ids: a
// target a source names counts when it has a row.
func WithRows(cache resource.ResourceCache, target string, ids ...string) resource.ResourceCache {
	held := resource.ResourceCache{}
	maps.Copy(held, cache)
	rows := make([]resource.Resource, len(ids))
	for i, id := range ids {
		rows[i] = resource.Resource{ID: id, Name: id, Type: target, Fields: map[string]string{}}
	}
	held[target] = resource.ResourceCacheEntry{Resources: rows}
	return held
}

var withRows = WithRows
