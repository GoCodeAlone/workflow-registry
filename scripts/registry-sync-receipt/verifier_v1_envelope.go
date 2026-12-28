package main

import "strings"

// The caller supplies a reviewed plan independently of the observed run,
// current main, artifact, complete listing and immutable archive bytes.
type inertV1EnvelopePlan struct {
	RunID, Attempt, Actor              string
	WorkflowBlob, BaseCommit, BaseTree string
	ArtifactID, ArtifactName           string
	ArtifactSize                       int
	ArtifactDigest                     string
}

type inertV1RunObservation struct {
	ID, Attempt, Actor                string
	Repository, RepositoryID, OwnerID string
	WorkflowPath, WorkflowBlob        string
	HeadSHA, Ref, Event               string
	Status, Conclusion                string
}

type inertV1MainObservation struct {
	Commit, Tree string
	Verified     bool
}

type inertV1ArtifactObservation struct {
	ID, Name, RunID, SHA256 string
	Size                    int
	Expired                 bool
}

type inertV1ArtifactListing struct {
	RunID    string
	Complete bool
	Entries  []inertV1ArtifactObservation
}

// This records only outer-envelope consistency. It is not an authenticated
// provider observation, verified ZIP payload or permission to propose changes.
type inertV1EnvelopeReceipt struct {
	RunID, Attempt                     string
	WorkflowBlob, BaseCommit, BaseTree string
	ArtifactID, ArtifactName           string
	ArtifactSize                       int
	ArtifactDigest                     string
}

type inertV1EnvelopeRefusal string

func (r inertV1EnvelopeRefusal) Error() string { return string(r) }

func inertV1EnvelopeReason(err error) string {
	reason, _ := err.(inertV1EnvelopeRefusal)
	return string(reason)
}

func verifyReviewedInertV1Envelope(plan inertV1EnvelopePlan, run inertV1RunObservation, main inertV1MainObservation,
	artifact inertV1ArtifactObservation, list inertV1ArtifactListing, archive []byte,
) (inertV1EnvelopeReceipt, error) {
	const (
		runRefusal      inertV1EnvelopeRefusal = "run-authority"
		baseRefusal     inertV1EnvelopeRefusal = "base-authority"
		artifactRefusal inertV1EnvelopeRefusal = "artifact-authority"
		maxArchiveBytes                        = 4 << 20
	)
	var zero inertV1EnvelopeReceipt
	if run.Repository != repoName || run.RepositoryID != repoID || run.OwnerID != ownerID ||
		run.WorkflowPath != workflowPath || run.Ref != "refs/heads/main" || run.Event != "workflow_dispatch" ||
		run.Status != "completed" || run.Conclusion != "success" ||
		!decimalRE.MatchString(plan.RunID) || run.ID != plan.RunID ||
		!decimalRE.MatchString(plan.Attempt) || run.Attempt != plan.Attempt ||
		strings.TrimSpace(plan.Actor) == "" || run.Actor != plan.Actor ||
		!oidRE.MatchString(plan.WorkflowBlob) || run.WorkflowBlob != plan.WorkflowBlob || run.HeadSHA != plan.BaseCommit {
		return zero, runRefusal
	}
	if !main.Verified || !oidRE.MatchString(plan.BaseCommit) || main.Commit != plan.BaseCommit ||
		!oidRE.MatchString(plan.BaseTree) || main.Tree != plan.BaseTree {
		return zero, baseRefusal
	}

	if !decimalRE.MatchString(plan.ArtifactID) || plan.ArtifactName != "registry-inert-custody-"+plan.RunID+"-"+plan.Attempt ||
		len(archive) == 0 || len(archive) > maxArchiveBytes || len(archive) != plan.ArtifactSize ||
		!list.Complete || list.RunID != plan.RunID {
		return zero, artifactRefusal
	}
	want := inertV1ArtifactObservation{
		ID: plan.ArtifactID, Name: plan.ArtifactName, RunID: plan.RunID,
		Size: plan.ArtifactSize, SHA256: plan.ArtifactDigest, Expired: false,
	}
	if artifact != want {
		return zero, artifactRefusal
	}
	found := false
	for _, entry := range list.Entries {
		if entry.RunID != list.RunID {
			return zero, artifactRefusal
		}
		if entry.ID != want.ID && entry.Name != want.Name {
			continue
		}
		if found || entry != want {
			return zero, artifactRefusal
		}
		found = true
	}
	if !found || digest(archive) != plan.ArtifactDigest {
		return zero, artifactRefusal
	}
	return inertV1EnvelopeReceipt{
		RunID: run.ID, Attempt: run.Attempt, WorkflowBlob: run.WorkflowBlob,
		BaseCommit: main.Commit, BaseTree: main.Tree,
		ArtifactID: artifact.ID, ArtifactName: artifact.Name,
		ArtifactSize: artifact.Size, ArtifactDigest: artifact.SHA256,
	}, nil
}
