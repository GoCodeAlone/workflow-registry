package main

import (
	"bytes"
	"crypto/sha1" // Git SHA-1 object identity, not sole artifact integrity.
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// These pins are supplied independently of the archive under review. The
// expected operation, receipt, raw digests, before/after bytes and approved
// manifest semantic projection are not decoded from the candidate. A2c does
// not establish their provenance or authenticate any upstream provider.
type inertV1SemanticPlan struct {
	Receipt          receipt
	Operation        operation
	ReceiptSHA       string
	Before, After    map[string][]byte // exact approved changed paths only
	ApprovedManifest []byte            // independently approved complete semantic object
}

// A detached, inert candidate only. The tree/diff values match the reviewed
// pins; this stage does not reconstruct Git's trees/diff or authorize a PR.
// Exact clean-base checkout/tree verification, provider evidence and CAS remain
// later independent gates. No method here invokes Git, a writer or the network.
type inertV1SemanticCandidate struct {
	Status, BaseCommit, BaseTree, OperationTree, ResultTree, DiffDigest string
	Plugin, Target, CatalogProfile                                      string
	Files                                                               map[string][]byte
}

const (
	receiptSchema     inertV1EnvelopeRefusal = "receipt-schema"
	operationSchema   inertV1EnvelopeRefusal = "operation-schema"
	receiptBinding    inertV1EnvelopeRefusal = "receipt-binding"
	fileCustody       inertV1EnvelopeRefusal = "file-custody"
	treeCustody       inertV1EnvelopeRefusal = "tree-custody"
	releaseAuthority  inertV1EnvelopeRefusal = "release-authority"
	manifestSemantics inertV1EnvelopeRefusal = "manifest-projection"
)

func semanticJSON(raw []byte, operation bool) (any, error) {
	if len(raw) == 0 || len(raw) > limit || checkJSONShape(raw, operation) != nil {
		return nil, receiptSchema
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil, receiptSchema
	}
	return v, nil
}

// Compare the input's JSON value to the exact struct's encoded shape. This
// catches absent required fields, null scalar values, aliases, noncanonical
// integral tokens, and nested unknown keys without accepting encoding/json's
// permissive field-name matching/default zero values. Byte order/whitespace
// need not match; the separately reviewed raw digest binds actual bytes.
func strictSemanticRecord(raw []byte, out any, operation bool) bool {
	val, e := semanticJSON(raw, operation)
	if e != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return false
	}
	canonical, e := json.Marshal(out)
	if e != nil {
		return false
	}
	shape, e := semanticJSON(canonical, operation)
	return e == nil && reflect.DeepEqual(val, shape)
}
func inertGitBlob(data []byte) string {
	return inertGitObject("blob", data)
}

func inertGitObject(kind string, data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, len(data))
	_, _ = h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// Follow only the three fixed entries from a separately reviewed root.
// The raw tree observations are outside the candidate ZIP. Git SHA-1 is
// used for object identity alongside the reviewed exact bytes.
func (p reviewedV2) matchesBase(tree string) bool {
	role, registered := p.Expected.registeredRole()
	if !registered || tree != p.BaseTree || len(p.BaseManifest) == 0 || len(p.BaseManifest) > limit {
		return false
	}
	want := tree
	for i, key := range []string{"40000 plugins", "40000 " + role.plugin, "100644 manifest.json"} {
		raw := p.Trees[i]
		if len(raw) == 0 || len(raw) > limit || inertGitObject("tree", raw) != want {
			return false
		}
		want = ""
		for len(raw) != 0 {
			entry, rest, ok := bytes.Cut(raw, []byte{0})
			if !ok || len(rest) < sha1.Size {
				return false
			}
			if string(entry) == key {
				if want != "" {
					return false
				}
				want = hex.EncodeToString(rest[:sha1.Size])
			}
			raw = rest[sha1.Size:]
		}
		if want == "" {
			return false
		}
	}
	return want == p.BaseBlob && want == inertGitBlob(p.BaseManifest)
}

func inertReceiptIdentity(r receipt) receipt {
	// File and tree checks deliberately have their own refusal families.
	r.Files = nil
	r.OperationTree = ""
	r.ResultTree = ""
	r.DiffDigest = ""
	return r
}
func inertOperationIdentity(o operation) operation {
	// Independent semantic operation fields are checked before detached file
	// custody; tree/diff are bound separately to the independent plan.
	o.ResultTree = ""
	o.DiffDigest = ""
	return o
}
func verifyReviewedInertV1Semantic(plan inertV1SemanticPlan, envelope inertV1EnvelopeReceipt, members map[string][]byte) (inertV1SemanticCandidate, error) {
	return verifyInertSemantic(plan, envelope, members, nil)
}

// Keep the existing custody.v1 envelope, ZIP and common file/tree pins.
// Only a separate trusted review selects operation.v2, never the payload.
func verifyReviewedInertV2Semantic(plan inertV1SemanticPlan, review reviewedV2, envelope inertV1EnvelopeReceipt, members map[string][]byte) (inertV1SemanticCandidate, error) {
	return verifyInertSemantic(plan, envelope, members, &review)
}

func verifyInertSemantic(plan inertV1SemanticPlan, envelope inertV1EnvelopeReceipt, members map[string][]byte, review *reviewedV2) (inertV1SemanticCandidate, error) {
	var zero inertV1SemanticCandidate
	// A2b's detached bytes are the only external input. Check bounds again
	// before hashing or decoding; the caller keeps inputs stable for this call.
	if len(members) < 2 || len(members) > 4 {
		return zero, fileCustody
	}
	total := 0
	for _, b := range members {
		if len(b) == 0 || len(b) > limit || len(b) > zipDecodedLimit-total {
			return zero, fileCustody
		}
		total += len(b)
	}
	var r receipt
	if !strictSemanticRecord(members["receipt.json"], &r, false) || r.Schema != "registry-sync-custody.v1" || r.Files == nil || len(r.Files) > 2 {
		return zero, receiptSchema
	}
	version, binaryDigest := generatorVersion, "sha256:"+generatorSHA
	if review != nil {
		version, binaryDigest = review.Generator, review.GeneratorSHA
	}
	if digest(members["receipt.json"]) != plan.ReceiptSHA || r.Repository != repoName || r.RepoID != repoID || r.OwnerID != ownerID || r.Workflow != repoName+"/"+workflowPath+"@refs/heads/main" || r.Event != "workflow_dispatch" || r.Ref != "refs/heads/main" || !decimalRE.MatchString(r.RunID) || !decimalRE.MatchString(r.Attempt) || r.RunID != envelope.RunID || r.Attempt != envelope.Attempt || !oidRE.MatchString(r.WorkflowBlob) || r.WorkflowBlob != envelope.WorkflowBlob || !oidRE.MatchString(r.Base) || r.Base != envelope.BaseCommit || !oidRE.MatchString(r.BaseTree) || r.BaseTree != envelope.BaseTree || r.Generator != version || r.GeneratorSHA != binaryDigest || !pluginRE.MatchString(r.Plugin) || r.Plugin == "." || r.Plugin == ".." || !versionRE.MatchString(r.Target) || (r.Status != "inert-proposal" && r.Status != "inert-no-change") || !shaRE.MatchString(r.OperationSHA) || r.OperationSHA != digest(members["operation.json"]) || !reflect.DeepEqual(inertReceiptIdentity(r), inertReceiptIdentity(plan.Receipt)) {
		return zero, receiptBinding
	}
	var o operation
	if review != nil {
		var err error
		o, err = decodeReviewedV2(members["operation.json"], *review)
		if err != nil {
			return zero, operationSchema
		}
		if !review.matchesBase(envelope.BaseTree) {
			return zero, treeCustody
		}
	} else if !strictSemanticRecord(members["operation.json"], &o, true) || o.Schema != "registry-sync-operation.v1" || o.TagObjects == nil || o.Assets == nil || o.Checksums == nil || o.ChangedPaths == nil {
		return zero, operationSchema
	}
	manifest := "plugins/" + r.Plugin + "/manifest.json"
	if !validOperationEvidence(o) || !o.Release.Immutable || !decimalRE.MatchString(o.Release.ID) || o.Plugin != r.Plugin || o.Tag != r.Target || o.NewVersion != strings.TrimPrefix(r.Target, "v") || o.Release.TagName != r.Target || o.BaseTree != r.BaseTree || !oidRE.MatchString(o.SourceSHA) || !shaRE.MatchString(o.SourceDigest) || !shaRE.MatchString(o.ChecksumsDigest) || len(o.ChangedPaths) > 1 || (len(o.ChangedPaths) == 1 && o.ChangedPaths[0] != manifest) || !reflect.DeepEqual(inertOperationIdentity(o), inertOperationIdentity(plan.Operation)) {
		return zero, releaseAuthority
	}
	// Validate all file receipts and independent bytes before publishing any.
	if !reflect.DeepEqual(r.Files, plan.Receipt.Files) || len(plan.Before) != len(r.Files) || len(plan.After) != len(r.Files) || len(members) != 2+len(r.Files) {
		return zero, fileCustody
	}
	files := make(map[string][]byte, len(r.Files))
	haveManifest := false
	for i, f := range r.Files {
		name := ""
		switch f.Path {
		case manifest:
			name = "manifest.json"
			haveManifest = true
		case "README.md":
			name = "README.md"
		default:
			return zero, fileCustody
		}
		if (i > 0 && r.Files[i-1].Path >= f.Path) || f.Size <= 0 || f.Size > limit || !oidRE.MatchString(f.Before) || !oidRE.MatchString(f.After) || f.Before == f.After || !shaRE.MatchString(f.SHA256) {
			return zero, fileCustody
		}
		old, oldOK := plan.Before[f.Path]
		approved, approvedOK := plan.After[f.Path]
		raw, rawOK := members[name]
		if !oldOK || !approvedOK || !rawOK || len(old) == 0 || len(old) > limit || len(approved) != f.Size || len(raw) != f.Size || inertGitBlob(old) != f.Before || inertGitBlob(raw) != f.After || digest(raw) != f.SHA256 || !bytes.Equal(raw, approved) {
			return zero, fileCustody
		}
		files[f.Path] = bytes.Clone(raw)
	}
	if (r.Status == "inert-no-change" && len(files) != 0) || (r.Status == "inert-proposal" && (!haveManifest || len(files) == 0)) || haveManifest != (len(o.ChangedPaths) == 1) {
		return zero, fileCustody
	}
	// Exact complete independently reviewed manifest semantics guard release
	// role substitutions and non-release drift, even after file pins rebind.
	approved, e := semanticJSON(plan.ApprovedManifest, false)
	if e != nil {
		return zero, manifestSemantics
	}
	newRaw := plan.ApprovedManifest
	if haveManifest {
		newRaw = members["manifest.json"]
	}
	if review != nil {
		if !haveManifest {
			newRaw = review.BaseManifest
		} else if !bytes.Equal(plan.Before[manifest], review.BaseManifest) {
			return zero, fileCustody
		}
		if !bytes.Equal(plan.ApprovedManifest, review.ApprovedManifest) || !review.matchesManifest(review.BaseManifest, newRaw) {
			return zero, manifestSemantics
		}
	}
	actual, e := semanticJSON(newRaw, false)
	if e != nil || !reflect.DeepEqual(actual, approved) {
		return zero, manifestSemantics
	}
	mp, e := manifestProjection(newRaw)
	if e != nil || mp.Version != o.NewVersion {
		return zero, manifestSemantics
	}
	source := mp.Repository
	if source == "" {
		source = mp.Source
	}
	if source != o.Source || strings.TrimSuffix(strings.TrimPrefix(source, "https://github.com/"), ".git") != o.Repository {
		return zero, manifestSemantics
	}
	beforeRaw := newRaw
	if haveManifest {
		beforeRaw = plan.Before[manifest]
	}
	if (review != nil && r.CatalogProfile != review.Expected.CatalogProfile) || !catalogProfileMatches(r.CatalogProfile, r.Plugin, beforeRaw, newRaw) {
		return zero, manifestSemantics
	}
	if haveManifest {
		old, e := manifestProjection(plan.Before[manifest])
		if e != nil || old.Version != o.OldVersion || old.Repository != mp.Repository || old.Source != mp.Source {
			return zero, manifestSemantics
		}
	}
	if !oidRE.MatchString(o.ResultTree) || !shaRE.MatchString(o.DiffDigest) || !oidRE.MatchString(r.OperationTree) || !oidRE.MatchString(r.ResultTree) || !shaRE.MatchString(r.DiffDigest) || r.OperationTree != o.ResultTree || o.ResultTree != plan.Operation.ResultTree || o.DiffDigest != plan.Operation.DiffDigest || r.OperationTree != plan.Receipt.OperationTree || r.ResultTree != plan.Receipt.ResultTree || r.DiffDigest != plan.Receipt.DiffDigest {
		return zero, treeCustody
	}
	if len(files) == 0 {
		if o.OldVersion != o.NewVersion || o.ResultTree != r.BaseTree || r.ResultTree != r.BaseTree || o.DiffDigest != digest(nil) || r.DiffDigest != digest(nil) {
			return zero, treeCustody
		}
	} else if o.ResultTree == r.BaseTree || r.ResultTree == r.BaseTree || (len(files) == 1 && (r.ResultTree != o.ResultTree || r.DiffDigest != o.DiffDigest)) {
		return zero, treeCustody
	}
	return inertV1SemanticCandidate{Status: r.Status, BaseCommit: r.Base, BaseTree: r.BaseTree, OperationTree: r.OperationTree, ResultTree: r.ResultTree, DiffDigest: r.DiffDigest, Plugin: r.Plugin, Target: r.Target, CatalogProfile: r.CatalogProfile, Files: files}, nil
}
