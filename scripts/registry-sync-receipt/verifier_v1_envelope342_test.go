package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A2a is limited to the proposed pure outer-envelope verifier. It neither
// parses ZIP members nor constructs a proposal, and it observes no real
// provider, signed commit, credentials or external mutation API.
// Each plan/observation here is independently assembled from the approved
// synthetic identity and owned archive; none is parsed from receipt JSON.
func reviewed342EnvelopeInputs(t *testing.T, b reviewed342Baseline, index int) reviewed342EnvelopeFixture {
	t.Helper()
	runID := strconv.Itoa(400 + index)
	artifactID := strconv.Itoa(500 + index)
	if b.PlanReceipt.RunID != runID || b.PlanReceipt.Attempt != "1" ||
		b.PlanReceipt.RepoID != "1163950497" || b.PlanReceipt.OwnerID != "66024440" ||
		b.PlanReceipt.Repository != "GoCodeAlone/workflow-registry" {
		t.Fatal("synthetic approved baseline identity changed")
	}
	const actor = "fixture-approved-actor"
	const attempt = "1"
	// Keep the fixed service identity in the eventual verifier. The test's
	// actor/commit and IDs are fictional independently approved plan values.
	plan := inertV1EnvelopePlan{
		RunID: runID, Attempt: attempt, Actor: actor,
		WorkflowBlob: b.PlanReceipt.WorkflowBlob,
		BaseCommit:   b.PlanReceipt.Base, BaseTree: b.PlanReceipt.BaseTree,
		ArtifactID: artifactID, ArtifactName: "registry-inert-custody-" + runID + "-1",
		ArtifactSize: len(b.Archive), ArtifactDigest: digest(b.Archive),
	}
	// Reconstruct observations explicitly; do not copy an authoritative plan
	// or artifact into another observation. Independent provenance is modeled
	// solely by these synthetic test values, not claimed as an API readback.
	run := inertV1RunObservation{
		ID: strconv.Itoa(400 + index), Attempt: "1", Actor: "fixture-approved-actor",
		Repository: "GoCodeAlone/workflow-registry", RepositoryID: "1163950497", OwnerID: "66024440",
		WorkflowPath: ".github/workflows/sync-registry-manifests.yml",
		WorkflowBlob: command(t, b.Root, "rev-parse", "HEAD:"+workflowPath),
		HeadSHA:      command(t, b.Root, "rev-parse", "HEAD"),
		Ref:          "refs/heads/main", Event: "workflow_dispatch", Status: "completed", Conclusion: "success",
	}
	main := inertV1MainObservation{
		Commit:   command(t, b.Root, "rev-parse", "HEAD"),
		Tree:     command(t, b.Root, "rev-parse", "HEAD^{tree}"),
		Verified: true, // fictional observation; this fixture commit is not signed.
	}
	artifact := inertV1ArtifactObservation{
		ID: strconv.Itoa(500 + index), Name: "registry-inert-custody-" + strconv.Itoa(400+index) + "-1",
		RunID: strconv.Itoa(400 + index), Size: len(b.Archive), SHA256: digest(b.Archive), Expired: false,
	}
	list := inertV1ArtifactListing{
		RunID: strconv.Itoa(400 + index), Complete: true,
		Entries: []inertV1ArtifactObservation{{
			ID: strconv.Itoa(500 + index), Name: "registry-inert-custody-" + strconv.Itoa(400+index) + "-1",
			RunID: strconv.Itoa(400 + index), Size: len(b.Archive), SHA256: digest(b.Archive), Expired: false,
		}},
	}
	if runID == "999" || artifactID == "999" {
		t.Fatal("negative-only ID in positive fixture")
	}
	return reviewed342EnvelopeFixture{plan, run, main, artifact, list, slices.Clone(b.Archive)}
}

type reviewed342EnvelopeFixture struct {
	plan     inertV1EnvelopePlan
	run      inertV1RunObservation
	main     inertV1MainObservation
	artifact inertV1ArtifactObservation
	list     inertV1ArtifactListing
	archive  []byte
}

type reviewed342EnvelopeRefusal struct {
	id                      string
	reason                  string
	target, op, path, value string
	mutate                  func(*reviewed342EnvelopeFixture)
}

func reviewed342EnvelopeRefusals() []reviewed342EnvelopeRefusal {
	// The exact typed negative constructor is hand-authored for each V4
	// case. The declarative mutation recipe is checked against the table;
	// it is not run as an arbitrary reflection/JSON-path interpreter.
	return []reviewed342EnvelopeRefusal{
		{"foreign-run", "run-authority", "observed-run", "replace", "repository_id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.run.RepositoryID = "999" }},
		{"wrong-owner", "run-authority", "observed-run", "replace", "repository_owner_id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.run.OwnerID = "999" }},
		{"wrong-workflow", "run-authority", "observed-run", "replace", "workflow_path", `".github/workflows/other.yml"`, func(f *reviewed342EnvelopeFixture) { f.run.WorkflowPath = ".github/workflows/other.yml" }},
		{"wrong-workflow-blob", "run-authority", "observed-run", "replace", "workflow_blob", `"1111111111111111111111111111111111111111"`, func(f *reviewed342EnvelopeFixture) { f.run.WorkflowBlob = strings.Repeat("1", 40) }},
		{"wrong-event", "run-authority", "observed-run", "replace", "event", `"repository_dispatch"`, func(f *reviewed342EnvelopeFixture) { f.run.Event = "repository_dispatch" }},
		{"wrong-ref", "run-authority", "observed-run", "replace", "ref", `"refs/heads/other"`, func(f *reviewed342EnvelopeFixture) { f.run.Ref = "refs/heads/other" }},
		{"failed-run-conclusion", "run-authority", "observed-run", "replace", "conclusion", `"failure"`, func(f *reviewed342EnvelopeFixture) { f.run.Conclusion = "failure" }},
		{"incomplete-run-status", "run-authority", "observed-run", "replace", "status", `"in_progress"`, func(f *reviewed342EnvelopeFixture) { f.run.Status = "in_progress" }},
		{"wrong-run-id", "run-authority", "observed-run", "replace", "id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.run.ID = "999" }},
		{"wrong-attempt", "run-authority", "observed-run", "replace", "attempt", `"2"`, func(f *reviewed342EnvelopeFixture) { f.run.Attempt = "2" }},
		{"wrong-actor", "run-authority", "observed-run", "replace", "actor", `"unapproved-fixture-actor"`, func(f *reviewed342EnvelopeFixture) { f.run.Actor = "unapproved-fixture-actor" }},
		{"stale-current-main", "base-authority", "current-main", "replace", "commit", `"1111111111111111111111111111111111111111"`, func(f *reviewed342EnvelopeFixture) { f.main.Commit = strings.Repeat("1", 40) }},
		{"unsigned-base", "base-authority", "current-main", "replace", "verified", "false", func(f *reviewed342EnvelopeFixture) { f.main.Verified = false }},
		{"wrong-artifact-id", "artifact-authority", "observed-artifact", "replace", "id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.artifact.ID = "999" }},
		{"wrong-artifact-name", "artifact-authority", "observed-artifact", "replace", "name", `"registry-inert-custody-999-1"`, func(f *reviewed342EnvelopeFixture) { f.artifact.Name = "registry-inert-custody-999-1" }},
		{"wrong-artifact-run-id", "artifact-authority", "observed-artifact", "replace", "workflow_run.id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.artifact.RunID = "999" }},
		{"artifact-missing-from-run-list", "artifact-authority", "observed-run-artifacts", "remove", "entries[expected-artifact-id]", "null", func(f *reviewed342EnvelopeFixture) { f.list.Entries = nil }},
		{"artifact-conflicting-list-duplicate", "artifact-authority", "observed-run-artifacts", "duplicate-conflicting", "entries[expected-artifact-id]", `{"name":"registry-inert-custody-999-1","sha256":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`, func(f *reviewed342EnvelopeFixture) {
			entry := f.list.Entries[0]
			entry.Name = "registry-inert-custody-999-1"
			entry.SHA256 = "sha256:" + strings.Repeat("0", 64)
			f.list.Entries = append(f.list.Entries, entry)
		}},
		{"artifact-identical-list-duplicate", "artifact-authority", "observed-run-artifacts", "duplicate", "entries[expected-artifact-id]", "null", func(f *reviewed342EnvelopeFixture) { f.list.Entries = append(f.list.Entries, f.list.Entries[0]) }},
		{"artifact-list-incomplete", "artifact-authority", "observed-run-artifacts", "replace", "complete", "false", func(f *reviewed342EnvelopeFixture) { f.list.Complete = false }},
		{"artifact-list-wrong-run", "artifact-authority", "observed-run-artifacts", "replace", "run_id", `"999"`, func(f *reviewed342EnvelopeFixture) { f.list.RunID = "999" }},
		{"wrong-artifact-size", "artifact-authority", "observed-artifact", "increment", "size", "1", func(f *reviewed342EnvelopeFixture) { f.artifact.Size++ }},
		{"wrong-artifact-digest", "artifact-authority", "observed-artifact", "replace", "sha256", `"sha256:0000000000000000000000000000000000000000000000000000000000000000"`, func(f *reviewed342EnvelopeFixture) { f.artifact.SHA256 = "sha256:" + strings.Repeat("0", 64) }},
		{"expired-artifact", "artifact-authority", "observed-artifact", "replace", "expired", "true", func(f *reviewed342EnvelopeFixture) { f.artifact.Expired = true }},
	}
}

func reviewed342EnvelopeCall(f reviewed342EnvelopeFixture) (inertV1EnvelopeReceipt, error) {
	return verifyReviewedInertV1Envelope(f.plan, f.run, f.main, f.artifact, f.list, f.archive)
}

func reviewed342EnvelopeExpectRefusal(t *testing.T, f reviewed342EnvelopeFixture, reason string) {
	t.Helper()
	got, err := reviewed342EnvelopeCall(f)
	if err == nil || inertV1EnvelopeReason(err) != reason || got != (inertV1EnvelopeReceipt{}) {
		t.Fatalf("expected %s refusal with no authorized envelope, got receipt=%#v err=%v", reason, got, err)
	}
}

func TestReviewedV1Fixture342ActualEnvelope(t *testing.T) {
	contract := reviewed342Load(t)
	byID := map[string]reviewed342Case{}
	for _, c := range contract.Cases {
		if _, exists := byID[c.ID]; exists {
			t.Fatal("duplicate reviewed fixture ID")
		}
		byID[c.ID] = c
	}
	bases := []reviewed342Baseline{
		reviewed342Build(t, "manifest-only", 0),
		reviewed342Build(t, "manifest-and-readme", 1),
		reviewed342Build(t, "no-change", 2),
	}
	for i, tc := range []struct{ id, variant, expected string }{
		{"valid-manifest-only", "manifest-only", "verified-proposal"},
		{"valid-derived-readme", "manifest-and-readme", "verified-proposal"},
		{"valid-no-change", "no-change", "no-change"},
	} {
		c, ok := byID[tc.id]
		if !ok || c.Variant != tc.variant || c.Expected != tc.expected || len(c.Mutation) != 0 {
			t.Fatal("positive reviewed fixture mismatch")
		}
		t.Run(tc.id, func(t *testing.T) {
			b := bases[i]
			f := reviewed342EnvelopeInputs(t, b, i)
			got, err := reviewed342EnvelopeCall(f)
			must(t, err)
			want := inertV1EnvelopeReceipt{
				RunID: strconv.Itoa(400 + i), Attempt: "1", ArtifactID: strconv.Itoa(500 + i),
				ArtifactName: "registry-inert-custody-" + strconv.Itoa(400+i) + "-1",
				ArtifactSize: len(b.Archive), ArtifactDigest: digest(b.Archive),
				BaseCommit: b.PlanReceipt.Base, BaseTree: b.PlanReceipt.BaseTree,
				WorkflowBlob: b.PlanReceipt.WorkflowBlob,
			}
			if got != want {
				t.Fatal("accepted envelope does not bind exact independent identity and archive bytes")
			}
			reviewed342Unchanged(t, b)
		})
	}
	refusals := reviewed342EnvelopeRefusals()
	if len(refusals) != 24 {
		t.Fatal("expected precise A2a V4 refusal family size")
	}
	seen := map[string]bool{}
	for _, tc := range refusals {
		c, ok := byID[tc.id]
		if !ok || seen[tc.id] || c.Variant != "manifest-only" || c.Expected != "refuse" || len(c.Mutation) != 1 || len(c.Checks) != 4 || c.Checks[0] != "reason:"+tc.reason {
			t.Fatal("unknown, duplicate or changed reviewed envelope case: " + tc.id)
		}
		seen[tc.id] = true
		m := c.Mutation[0]
		var gotValue, wantValue bytes.Buffer
		must(t, json.Compact(&gotValue, m.Value))
		must(t, json.Compact(&wantValue, []byte(tc.value)))
		if m.Target != tc.target || m.Op != tc.op || m.Path != tc.path || m.Rebind != "none" || !bytes.Equal(gotValue.Bytes(), wantValue.Bytes()) {
			t.Fatal("typed mutation recipe differs from V4: " + tc.id)
		}
		t.Run(tc.id, func(t *testing.T) {
			b := bases[0]
			f := reviewed342EnvelopeInputs(t, b, 0)
			before := reviewed342EnvelopeInputs(t, b, 0)
			tc.mutate(&f)
			if reflect.DeepEqual(f, before) || f.plan != before.plan || !bytes.Equal(f.archive, before.archive) {
				t.Fatal("negative must change only observation, retain exact plan and bytes")
			}
			reviewed342EnvelopeExpectRefusal(t, f, tc.reason)
			reviewed342Unchanged(t, b)
		})
	}
	// Additional A2a integrity controls, not extra V4 case IDs. Metadata
	// stays byte-for-byte equal; otherwise bad observed metadata could hide
	// missing validation of the actual received archive.
	for _, name := range []string{"actual-archive-truncated", "actual-archive-same-size-substitution"} {
		t.Run("supplemental/"+name, func(t *testing.T) {
			b := bases[0]
			f := reviewed342EnvelopeInputs(t, b, 0)
			before := reviewed342EnvelopeInputs(t, b, 0)
			if len(f.archive) < 2 {
				t.Fatal("expected valid nonempty producer archive")
			}
			switch name {
			case "actual-archive-truncated":
				f.archive = f.archive[:len(f.archive)-1]
			case "actual-archive-same-size-substitution":
				f.archive[0] ^= 1
			}
			if f.plan != before.plan || f.run != before.run || f.main != before.main || f.artifact != before.artifact || !reflect.DeepEqual(f.list, before.list) ||
				bytes.Equal(f.archive, before.archive) || digest(f.archive) == digest(before.archive) {
				t.Fatal("actual byte integrity mutation did not preserve independent metadata")
			}
			reviewed342EnvelopeExpectRefusal(t, f, "artifact-authority")
			reviewed342Unchanged(t, b)
		})
	}
}
