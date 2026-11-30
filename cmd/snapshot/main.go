// Command snapshot downloads raw resource facts for EVERY resource type a9s
// can display, from a real read-only AWS account, into one big JSON file. It
// uses nothing but the AWS SDK and the cache package's path encoding — no
// other a9s packages, no a9s binary involvement.
// The output is the comparison baseline the checklist generator (cmd/checklist) turns into
// expected screen checklists; refresh it any time by re-running this command.
//
// The profile name is a runtime flag and never stored in code; the output
// directory is gitignored (real resource names).
//
//	go run ./cmd/snapshot --profile my-real-profile --region eu-west-2
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awscfg "github.com/aws/aws-sdk-go-v2/config"

	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/domain"
)

// captureFunc downloads the raw facts for one resource type. Implementations
// live in per-family files (ec2_network.go, databases.go, …), use plain SDK
// clients only, and return a JSON-marshalable struct of raw AWS facts.
type captureFunc func(ctx context.Context, cfg aws.Config) (any, error)

// snapshotFile is the single big JSON written per profile+region.
type snapshotFile struct {
	Region      string            `json:"region"`
	CollectedAt string            `json:"collected_at"`
	Types       map[string]any    `json:"types"`
	Errors      map[string]string `json:"errors,omitempty"`
}

func main() {
	var (
		profile = flag.String("profile", "", "AWS profile to read (required; never persisted)")
		region  = flag.String("region", "", "AWS region (defaults to the profile's region)")
		out     = flag.String("out", "tests/e2e/testdata/snapshot", "output root")
		types   = flag.String("types", "all", `comma-separated resource short names, or "all"`)
	)
	flag.Parse()

	if *profile == "" {
		log.Fatal("snapshot: --profile is required")
	}

	ctx := context.Background()
	cfg, err := awscfg.LoadDefaultConfig(ctx, awscfg.WithSharedConfigProfile(*profile))
	if err != nil {
		log.Fatalf("snapshot: loading profile: %v", err)
	}
	if *region != "" {
		cfg.Region = *region
	}
	if cfg.Region == "" {
		log.Fatal("snapshot: no region — pass --region or set one in the profile")
	}

	selected := captureOrder
	if *types != "all" {
		selected = nil
		for t := range strings.SplitSeq(*types, ",") {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			if _, ok := captures[t]; !ok {
				log.Fatalf("snapshot: unknown type %q", t)
			}
			selected = append(selected, t)
		}
	}

	dir, err := snapshotDir(*out, *profile, cfg.Region)
	if err != nil {
		log.Fatalf("snapshot: %v", err)
	}
	path := filepath.Join(dir, "snapshot.json")

	snap := snapshotFile{
		Region:      cfg.Region,
		CollectedAt: domain.TimeValue(time.Now()),
		Types:       make(map[string]any, len(selected)),
		Errors:      make(map[string]string),
	}
	// A partial run (--types x,y) refreshes just those types in the existing
	// file instead of clobbering the other 60+ — the file stays the one big
	// snapshot of everything. Carried sections stay json.RawMessage so their
	// numbers never round-trip through float64 (int64 facts above 2^53 would
	// silently lose precision otherwise).
	if *types != "all" {
		carried, carriedErrs := mergeSnapshotFile(path, selected)
		for k, v := range carried {
			snap.Types[k] = v
		}
		maps.Copy(snap.Errors, carriedErrs)
	}

	// One type failing (missing permission, unavailable service) must not sink
	// the others — record the error and keep going. A type that lost one of
	// its sources keeps the other sources' rows and is an error of the run too.
	failed := 0
	for _, name := range selected {
		start := time.Now()
		data, err := captures[name](ctx, cfg)
		if err != nil {
			failed++
			snap.Errors[name] = err.Error()
			fmt.Fprintf(os.Stderr, "  %-14s ERROR %v\n", name, err)
			continue
		}
		snap.Types[name] = data
		delete(snap.Errors, name)
		if p, ok := data.(interface{ partial() []string }); ok && len(p.partial()) > 0 {
			failed++
			snap.Errors[name] = strings.Join(p.partial(), "; ")
			fmt.Fprintf(os.Stderr, "  %-14s PARTIAL %s\n", name, snap.Errors[name])
			continue
		}
		fmt.Fprintf(os.Stderr, "  %-14s ok (%s)\n", name, time.Since(start).Round(time.Millisecond))
	}
	if len(snap.Errors) == 0 {
		snap.Errors = nil
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		log.Fatalf("snapshot: %v", err)
	}
	// MkdirAll is a no-op on an existing directory, so a dir created by an
	// older binary keeps its wider mode — enforce explicitly (real resource
	// names live under it).
	// 0700, not 0600: a directory without the owner execute bit cannot be
	// traversed at all — G302's file-oriented threshold doesn't fit dirs.
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: dirs need +x
		log.Printf("snapshot: warning: cannot tighten permissions on %s: %v", dir, err)
	}
	if err := writeJSON(path, snap); err != nil {
		log.Fatalf("snapshot: %v", err)
	}
	fmt.Printf("snapshot: wrote %s (%d types, %d errors)\n", path, len(snap.Types), failed)
}

// snapshotDir returns the output directory for one profile+region pair under
// out. Profile and region are user input; cache.DirIn escapes each into one
// path element (a separator becomes "%2F") and returns "" for a pair it cannot
// place under out, which is refused here before any directory is created.
func snapshotDir(out, profile, region string) (string, error) {
	root := out
	if root != "" {
		// Containment compares the pair directory against the root, and
		// filepath.Join drops the leading "./" — "--out ." would otherwise
		// never contain anything. An empty --out is left alone: it is the
		// pair-does-not-resolve sentinel, and Abs would turn it into the
		// working directory.
		abs, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		root = abs
	}
	dir := cache.DirIn(root, profile, region)
	if dir == "" {
		return "", fmt.Errorf("--out %q cannot contain profile %q and region %q", out, profile, region)
	}
	return dir, nil
}

// mergeSnapshotFile loads the existing snapshot at path (if any) and returns
// the sections to carry over for a partial run: every type section EXCEPT
// those in selected, preserved byte-for-byte, plus prior errors minus selected.
// A missing or malformed file degrades to empty maps — a partial run on a
// fresh directory simply produces a partial snapshot.
func mergeSnapshotFile(path string, selected []string) (map[string]json.RawMessage, map[string]string) {
	types := make(map[string]json.RawMessage)
	errs := make(map[string]string)
	data, err := os.ReadFile(path)
	if err != nil {
		return types, errs
	}
	var old struct {
		Types  map[string]json.RawMessage `json:"types"`
		Errors map[string]string          `json:"errors"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return types, errs
	}
	sel := make(map[string]bool, len(selected))
	for _, s := range selected {
		sel[s] = true
	}
	for k, v := range old.Types {
		if !sel[k] {
			types[k] = v
		}
	}
	for k, v := range old.Errors {
		if !sel[k] {
			errs[k] = v
		}
	}
	return types, errs
}

// writeJSON writes v to path atomically: the bytes go to a temp file beside
// the target and are renamed over it, so a write that fails or is interrupted
// leaves the previous snapshot byte-identical instead of truncated — the
// partial-run merge reads that file back for every section it does not
// refresh. CreateTemp's 0600 travels with the rename, which also tightens a
// target left wider by an older binary.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*.json")
	if err != nil {
		return err
	}
	// Harmless once the rename has consumed the temp file.
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
