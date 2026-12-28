package main

import (
	"bytes"
	"strings"
	"testing"
)

// Supplemental A2a controls only. Keep the reviewed plan, original producer
// bytes and the V4 case inventory fixed across these observation changes.
func TestReviewedV1Fixture342EnvelopePins(t *testing.T) {
	b := reviewed342Build(t, "manifest-only", 0)
	const otherRepository = "GoCodeAlone/fixture-other"
	otherOID := strings.Repeat("1", 40)
	for _, tc := range []struct {
		name, reason string
		change       func(*reviewed342EnvelopeFixture)
	}{
		{"run-head", "run-authority", func(f *reviewed342EnvelopeFixture) { f.run.HeadSHA = otherOID }},
		{"base-tree", "base-authority", func(f *reviewed342EnvelopeFixture) { f.main.Tree = otherOID }},
		{"repository-name", "run-authority", func(f *reviewed342EnvelopeFixture) { f.run.Repository = otherRepository }},
		{"matching-unplanned-artifact", "artifact-authority", func(f *reviewed342EnvelopeFixture) {
			// Both observations agree with the bytes and each other. Only
			// the independently approved artifact ID distinguishes them.
			f.artifact.ID = "999"
			f.list.Entries[0].ID = "999"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := reviewed342EnvelopeInputs(t, b, 0)
			plan := f.plan
			if f.run.HeadSHA == otherOID || f.main.Tree == otherOID || f.run.Repository == otherRepository ||
				len(f.list.Entries) != 1 || f.list.Entries[0] != f.artifact || f.artifact.ID != plan.ArtifactID {
				t.Fatal("invalid independent envelope baseline")
			}
			tc.change(&f)
			if f.plan != plan || !bytes.Equal(f.archive, b.Archive) || f.artifact != f.list.Entries[0] {
				t.Fatal("observation change disturbed envelope controls")
			}
			reviewed342EnvelopeExpectRefusal(t, f, tc.reason)
			reviewed342Unchanged(t, b)
		})
	}

	// Keep the selected entry first so a verifier must still check the
	// remaining listing. Only the additional entry's name differs here.
	for _, tc := range []struct {
		name, extraName string
	}{
		{"unrelated-same-run", "fixture-build-report"},
		{"same-name-different-id", "registry-inert-custody-400-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := reviewed342EnvelopeInputs(t, b, 0)
			f.list.Entries = append(f.list.Entries, inertV1ArtifactObservation{
				ID: "601", Name: tc.extraName, RunID: "400",
				Size: len(b.Archive), SHA256: digest(b.Archive),
			})
			if tc.name == "same-name-different-id" {
				reviewed342EnvelopeExpectRefusal(t, f, "artifact-authority")
			} else {
				got, err := reviewed342EnvelopeCall(f)
				must(t, err)
				want := inertV1EnvelopeReceipt{
					RunID: "400", Attempt: "1", ArtifactID: "500", ArtifactName: "registry-inert-custody-400-1",
					ArtifactSize: len(b.Archive), ArtifactDigest: digest(b.Archive),
					BaseCommit: b.PlanReceipt.Base, BaseTree: b.PlanReceipt.BaseTree, WorkflowBlob: b.PlanReceipt.WorkflowBlob,
				}
				if got != want {
					t.Fatal("unrelated listing entry changed the selected receipt")
				}
			}
			reviewed342Unchanged(t, b)
		})
	}
}
