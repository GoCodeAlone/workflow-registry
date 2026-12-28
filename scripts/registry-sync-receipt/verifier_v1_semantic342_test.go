package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// This slice consumes only already qualified A2a/A2b bytes and independently
// assembled A1 plan pins. It does not authenticate a run or reconstruct Git.
func semantic342Plan(t *testing.T, b reviewed342Baseline) inertV1SemanticPlan {
	t.Helper()
	p := inertV1SemanticPlan{Receipt: b.PlanReceipt, Operation: b.PlanOperation, ReceiptSHA: digest(b.ReceiptBytes), Before: map[string][]byte{}, After: map[string][]byte{}, ApprovedManifest: slices.Clone(b.SourceBytes)}
	// Old/new Git bytes are from the independent synthetic base and review plan,
	// not receipt JSON. The fixture independently computed the expected trees.
	for _, f := range b.PlanReceipt.Files {
		old, err := git(b.Root, "", nil, "show", "HEAD:"+f.Path)
		must(t, err)
		p.Before[f.Path] = old
		p.After[f.Path] = slices.Clone(b.WorktreeBytes[f.Path])
	}
	return p
}
func semantic342Payload(t *testing.T, b reviewed342Baseline, index int) (inertV1EnvelopeReceipt, map[string][]byte) {
	t.Helper()
	f := reviewed342EnvelopeInputs(t, b, index)
	e, err := verifyReviewedInertV1Envelope(f.plan, f.run, f.main, f.artifact, f.list, f.archive)
	must(t, err)
	names := []string{}
	for name := range b.Payload {
		names = append(names, name)
	}
	members, err := readReviewedInertV1ZIP(e, names, f.archive)
	must(t, err)
	return e, members
}

// Rebind only synthetic outer byte observations after the prescribed raw
// inner mutations. All original identity/authority values stay fixed.
// Exercise the real A2a and A2b stages before semantic examination.
func semantic342ReboundPayload(t *testing.T, b reviewed342Baseline, index int, payload map[string][]byte) (inertV1EnvelopeReceipt, map[string][]byte) {
	t.Helper()
	f := reviewed342EnvelopeInputs(t, b, index)
	f.archive = reviewed342Archive(t, payload)
	n, h := len(f.archive), digest(f.archive)
	f.plan.ArtifactSize, f.plan.ArtifactDigest = n, h
	f.artifact.Size, f.artifact.SHA256 = n, h
	if len(f.list.Entries) != 1 {
		t.Fatal("unexpected fixture listing")
	}
	f.list.Entries[0].Size, f.list.Entries[0].SHA256 = n, h
	e, err := verifyReviewedInertV1Envelope(f.plan, f.run, f.main, f.artifact, f.list, f.archive)
	must(t, err)
	names := []string{}
	for name := range payload {
		names = append(names, name)
	}
	members, err := readReviewedInertV1ZIP(e, names, f.archive)
	must(t, err)
	if !reflect.DeepEqual(members, payload) {
		t.Fatal("rebound inner ZIP bytes differ")
	}
	return e, members
}
func semantic342Raw(t *testing.T, b []byte, old, new string) []byte {
	t.Helper()
	if bytes.Count(b, []byte(old)) != 1 {
		t.Fatalf("fixture raw replacement not isolated: %s", old)
	}
	return bytes.Replace(b, []byte(old), []byte(new), 1)
}
func semantic342Receipt(t *testing.T, m map[string][]byte, mutate func(*receipt)) {
	t.Helper()
	var r receipt
	must(t, json.Unmarshal(m["receipt.json"], &r))
	mutate(&r)
	m["receipt.json"] = reviewed342JSON(t, r)
}
func semantic342Operation(t *testing.T, m map[string][]byte, mutate func(*operation)) {
	t.Helper()
	var o operation
	must(t, json.Unmarshal(m["operation.json"], &o))
	mutate(&o)
	m["operation.json"] = reviewed342JSON(t, o)
}
func semantic342Rebind(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte, operation bool) {
	t.Helper()
	if operation {
		p.Receipt.OperationSHA = digest(m["operation.json"])
		semantic342Receipt(t, m, func(r *receipt) { r.OperationSHA = p.Receipt.OperationSHA })
	}
	p.ReceiptSHA = digest(m["receipt.json"])
}
func TestReviewedV1Fixture342SemanticPositive(t *testing.T) {
	for i, v := range []string{"manifest-only", "manifest-and-readme", "no-change"} {
		t.Run(v, func(t *testing.T) {
			b := reviewed342Build(t, v, i)
			p := semantic342Plan(t, b)
			e, m := semantic342Payload(t, b, i)
			got, err := verifyReviewedInertV1Semantic(p, e, m)
			must(t, err)
			if got.Status != b.PlanReceipt.Status || got.BaseCommit != b.PlanReceipt.Base || got.BaseTree != b.PlanReceipt.BaseTree || got.ResultTree != b.PlanReceipt.ResultTree || got.DiffDigest != b.PlanReceipt.DiffDigest || !reflect.DeepEqual(got.Files, p.After) {
				t.Fatal("detached semantic candidate mismatch")
			}
			for path, want := range p.After {
				ptr := got.Files[path]
				if len(ptr) == 0 {
					t.Fatal("empty candidate")
				}
				name := "manifest.json"
				if path == "README.md" {
					name = path
				}
				m[name][0] ^= 1
				if !bytes.Equal(ptr, want) {
					t.Fatal("output aliases member input")
				}
				p.After[path][0] ^= 1
				if !bytes.Equal(ptr, b.WorktreeBytes[path]) {
					t.Fatal("output aliases plan input")
				}
			}
			reviewed342Unchanged(t, b)
		})
	}
}
func TestReviewedV1Fixture342SemanticRefusals(t *testing.T) {
	contract := reviewed342Load(t)
	expected := map[string]string{}
	for _, c := range contract.Cases {
		for _, x := range c.Checks {
			if strings.HasPrefix(x, "reason:") {
				expected[c.ID] = strings.TrimPrefix(x, "reason:")
			}
		}
	}
	type row struct {
		id, reason string
		op         bool
		mutate     func(*testing.T, *inertV1SemanticPlan, map[string][]byte)
	}
	receiptField := func(f func(*receipt)) func(*testing.T, *inertV1SemanticPlan, map[string][]byte) {
		return func(t *testing.T, _ *inertV1SemanticPlan, m map[string][]byte) { semantic342Receipt(t, m, f) }
	}
	operationField := func(f func(*operation)) func(*testing.T, *inertV1SemanticPlan, map[string][]byte) {
		return func(t *testing.T, _ *inertV1SemanticPlan, m map[string][]byte) { semantic342Operation(t, m, f) }
	}
	raw := func(member, old, new string) func(*testing.T, *inertV1SemanticPlan, map[string][]byte) {
		return func(t *testing.T, _ *inertV1SemanticPlan, m map[string][]byte) {
			m[member] = semantic342Raw(t, m[member], old, new)
		}
	}
	appendRaw := func(member string) func(*testing.T, *inertV1SemanticPlan, map[string][]byte) {
		return func(_ *testing.T, _ *inertV1SemanticPlan, m map[string][]byte) {
			m[member] = append(m[member], []byte("{}")...)
		}
	}
	ones := strings.Repeat("1", 40)
	zeros := "sha256:" + strings.Repeat("0", 64)
	rawAsset := func(old, new string) func(*testing.T, *inertV1SemanticPlan, map[string][]byte) {
		return func(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte) {
			for _, a := range p.Operation.Assets {
				if a.Name == "foo-linux-arm64.tar.gz" {
					original := reviewed342JSON(t, a)
					changed := semantic342Raw(t, original, old, new)
					m["operation.json"] = semantic342Raw(t, m["operation.json"], string(original), string(changed))
					return
				}
			}
			t.Fatal("missing exact selected asset")
		}
	}
	rows := []row{
		{"receipt-exponent-size", "receipt-schema", false, func(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte) {
			m["receipt.json"] = semantic342Raw(t, m["receipt.json"], `"size":`+strconv.Itoa(p.Receipt.Files[0].Size), `"size":1e2`)
		}},
		{"receipt-excessive-depth", "receipt-schema", false, func(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte) {
			m["receipt.json"] = semantic342Raw(t, m["receipt.json"], `"files":`+string(reviewed342JSON(t, p.Receipt.Files)), `"files":`+strings.Repeat("[", 33)+`"fixture"`+strings.Repeat("]", 33))
		}},
		{"operation-duplicate-nested-key", "operation-schema", true, rawAsset(`"size":`, `"size":"42","size":`)},
		{"operation-casefold-nested-alias", "operation-schema", true, rawAsset(`"size":`, `"Size":`)},
		{"operation-unknown-nested-field", "operation-schema", true, rawAsset(`"size":`, `"extra":"fixture","size":`)},
		{"operation-numeric-size-token", "operation-schema", true, func(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte) {
			for _, a := range p.Operation.Assets {
				if a.Name == "foo-linux-arm64.tar.gz" {
					rawAsset(`"size":"`+a.Size+`"`, `"size":42`)(t, p, m)
					return
				}
			}
			t.Fatal("missing selected asset")
		}},
		{"operation-nonarray-assets", "operation-schema", true, func(t *testing.T, p *inertV1SemanticPlan, m map[string][]byte) {
			m["operation.json"] = semantic342Raw(t, m["operation.json"], `"assets":`+string(reviewed342JSON(t, p.Operation.Assets)), `"assets":{}`)
		}},
		{"selected-role-wrong-digest", "release-authority", true, operationField(func(o *operation) {
			for i := range o.Assets {
				if o.Assets[i].Name == "foo-linux-arm64.tar.gz" {
					o.Assets[i].Digest = zeros
				}
			}
			for i := range o.Checksums {
				if o.Checksums[i].Name == "foo-linux-arm64.tar.gz" {
					o.Checksums[i].SHA256 = strings.TrimPrefix(zeros, "sha256:")
				}
			}
		})},
		{"selected-role-wrong-size", "release-authority", true, operationField(func(o *operation) {
			for i := range o.Assets {
				if o.Assets[i].Name == "foo-linux-arm64.tar.gz" {
					n, err := strconv.Atoi(o.Assets[i].Size)
					if err != nil {
						panic(err)
					}
					o.Assets[i].Size = strconv.Itoa(n + 1)
				}
			}
		})},

		{"receipt-duplicate-key", "receipt-schema", false, raw("receipt.json", `"schema":"registry-sync-custody.v1"`, `"schema":"registry-sync-custody.v1","schema":"registry-sync-custody.v1"`)},
		{"receipt-case-alias", "receipt-schema", false, raw("receipt.json", `"schema":`, `"Schema":`)},
		{"receipt-unknown-field", "receipt-schema", false, raw("receipt.json", `"schema":`, `"extra":"fixture","schema":`)},
		{"receipt-missing-required-run", "receipt-schema", false, raw("receipt.json", `"run_id":"400",`, ``)},
		{"receipt-missing-files", "receipt-schema", false, func(t *testing.T, _ *inertV1SemanticPlan, m map[string][]byte) {
			i := bytes.Index(m["receipt.json"], []byte(`,"files":`))
			if i < 0 {
				t.Fatal("no files")
			}
			m["receipt.json"] = append(slices.Clone(m["receipt.json"][:i]), '}')
		}},
		{"receipt-null-files", "receipt-schema", false, receiptField(func(r *receipt) { r.Files = nil })},
		{"receipt-trailing-value", "receipt-schema", false, appendRaw("receipt.json")},
		{"receipt-invalid-utf8", "receipt-schema", false, raw("receipt.json", `"workflow_ref":"GoCodeAlone`, `"workflow_ref":"`+string([]byte{0xff})+`oCodeAlone`)},
		{"receipt-untrusted-v2", "receipt-schema", false, receiptField(func(r *receipt) { r.Schema = "registry-sync-custody.v2" })},
		{"receipt-wrong-run", "receipt-binding", false, receiptField(func(r *receipt) { r.RunID = "999" })},
		{"receipt-wrong-attempt", "receipt-binding", false, receiptField(func(r *receipt) { r.Attempt = "2" })},
		{"receipt-wrong-repository", "receipt-binding", false, receiptField(func(r *receipt) { r.Repository = "fixture-owner/other" })},
		{"receipt-wrong-repository-id", "receipt-binding", false, receiptField(func(r *receipt) { r.RepoID = "999" })},
		{"receipt-wrong-owner-id", "receipt-binding", false, receiptField(func(r *receipt) { r.OwnerID = "999" })},
		{"receipt-wrong-workflow-ref", "receipt-binding", false, receiptField(func(r *receipt) {
			r.Workflow = "GoCodeAlone/workflow-registry/.github/workflows/other.yml@refs/heads/main"
		})},
		{"receipt-wrong-workflow-blob", "receipt-binding", false, receiptField(func(r *receipt) { r.WorkflowBlob = ones })},
		{"receipt-wrong-event", "receipt-binding", false, receiptField(func(r *receipt) { r.Event = "repository_dispatch" })},
		{"receipt-wrong-ref", "receipt-binding", false, receiptField(func(r *receipt) { r.Ref = "refs/heads/other" })},
		{"receipt-wrong-base-commit", "receipt-binding", false, receiptField(func(r *receipt) { r.Base = ones })},
		{"receipt-wrong-base-tree", "receipt-binding", false, receiptField(func(r *receipt) { r.BaseTree = ones })},
		{"receipt-wrong-status", "receipt-binding", false, receiptField(func(r *receipt) { r.Status = "inert-no-change" })},
		{"receipt-wrong-generator-sha", "receipt-binding", false, receiptField(func(r *receipt) { r.GeneratorSHA = zeros })},
		{"receipt-wrong-operation-sha", "receipt-binding", false, receiptField(func(r *receipt) { r.OperationSHA = zeros })},
		{"receipt-wrong-plugin", "receipt-binding", false, receiptField(func(r *receipt) { r.Plugin = "other" })},
		{"receipt-wrong-target", "receipt-binding", false, receiptField(func(r *receipt) { r.Target = "v1.0.2" })},
		{"receipt-wrong-generator", "receipt-binding", false, receiptField(func(r *receipt) { r.Generator = "v0.96.2" })},
		{"receipt-foreign-path", "file-custody", false, receiptField(func(r *receipt) { r.Files[0].Path = "plugins/other/manifest.json" })},
		{"receipt-wrong-before", "file-custody", false, receiptField(func(r *receipt) { r.Files[0].Before = ones })},
		{"receipt-wrong-after", "file-custody", false, receiptField(func(r *receipt) { r.Files[0].After = ones })},
		{"receipt-wrong-file-sha", "file-custody", false, receiptField(func(r *receipt) { r.Files[0].SHA256 = zeros })},
		{"receipt-wrong-file-size", "file-custody", false, receiptField(func(r *receipt) { r.Files[0].Size++ })},
		{"receipt-result-tree-drift", "tree-custody", false, receiptField(func(r *receipt) { r.ResultTree = ones })},
		{"receipt-diff-drift", "tree-custody", false, receiptField(func(r *receipt) { r.DiffDigest = zeros })},
		{"operation-duplicate-root-key", "operation-schema", true, raw("operation.json", `"schema":"registry-sync-operation.v1"`, `"schema":"registry-sync-operation.v1","schema":"registry-sync-operation.v1"`)},
		{"operation-casefold-root-alias", "operation-schema", true, raw("operation.json", `"schema":`, `"Schema":`)},
		{"operation-unknown-root-field", "operation-schema", true, raw("operation.json", `"schema":`, `"extra":"fixture","schema":`)},
		{"operation-trailing-value", "operation-schema", true, appendRaw("operation.json")},
		{"operation-invalid-utf8", "operation-schema", true, raw("operation.json", `"source":"https://`, `"source":"`+string([]byte{0xff})+`ttps://`)},
		{"operation-numeric-id-token", "operation-schema", true, raw("operation.json", `"id":"200"`, `"id":42`)},
		{"operation-nonboolean-immutable", "operation-schema", true, raw("operation.json", `"immutable":true`, `"immutable":"true"`)},
		{"operation-v2-unqualified", "operation-schema", true, operationField(func(o *operation) { o.Schema = "registry-sync-operation.v2" })},
		{"operation-mutable-release", "release-authority", true, operationField(func(o *operation) { o.Release.Immutable = false })},
		{"operation-wrong-source", "release-authority", true, operationField(func(o *operation) { o.SourceSHA = ones; o.TagObjects[len(o.TagObjects)-1].SHA = ones })},
		{"operation-checksums-drift", "release-authority", true, operationField(func(o *operation) { o.ChecksumsDigest = zeros; o.Assets[0].Digest = zeros })},
		{"selected-role-missing", "release-authority", true, operationField(func(o *operation) {
			for i, a := range o.Assets {
				if a.Name == "foo-linux-arm64.tar.gz" {
					o.Assets = slices.Delete(o.Assets, i, i+1)
					return
				}
			}
		})},
		{"selected-role-wrong-asset-id", "release-authority", true, operationField(func(o *operation) {
			for i := range o.Assets {
				if o.Assets[i].Name == "foo-linux-arm64.tar.gz" {
					o.Assets[i].ID = "999"
				}
			}
		})},
	}
	b := reviewed342Build(t, "manifest-only", 0)
	seen := map[string]bool{}
	for _, tc := range rows {
		t.Run(tc.id, func(t *testing.T) {
			if seen[tc.id] || expected[tc.id] != tc.reason {
				t.Fatal("different reviewed fixture reason")
			}
			seen[tc.id] = true
			p := semantic342Plan(t, b)
			m := map[string][]byte{}
			for n, v := range b.Payload {
				m[n] = slices.Clone(v)
			}
			tc.mutate(t, &p, m)
			semantic342Rebind(t, &p, m, tc.op)
			e, m := semantic342ReboundPayload(t, b, 0, m)
			got, err := verifyReviewedInertV1Semantic(p, e, m)
			if err == nil || inertV1EnvelopeReason(err) != tc.reason || !reflect.DeepEqual(got, inertV1SemanticCandidate{}) {
				t.Fatalf("want detached refusal %s got %v", tc.reason, err)
			}
			reviewed342Unchanged(t, b)
		})
	}
}

// Synthetic test-only independent tree/diff construction: never invoked by
// the A2c helper. Own private index, no changes to fixture's index/worktree.
func semantic342FixtureBlob(t *testing.T, b reviewed342Baseline, data []byte) string {
	t.Helper()
	raw, e := git(b.Root, "", data, "hash-object", "--stdin")
	must(t, e)
	return strings.TrimSpace(string(raw))
}
func semantic342ReboundTree(t *testing.T, b reviewed342Baseline, files map[string][]byte) (string, string) {
	t.Helper()
	idx := filepath.Join(t.TempDir(), "index")
	_, e := git(b.Root, idx, nil, "read-tree", b.PlanReceipt.Base)
	must(t, e)
	for p, data := range files {
		raw, e := git(b.Root, idx, data, "hash-object", "-w", "--stdin")
		must(t, e)
		blob := strings.TrimSpace(string(raw))
		_, e = git(b.Root, idx, nil, "update-index", "--cacheinfo", "100644,"+blob+","+p)
		must(t, e)
	}
	tree, e := stringGit(b.Root, idx, "write-tree")
	must(t, e)
	diff, e := gitDiff(b.Root, b.PlanReceipt.BaseTree, tree)
	must(t, e)
	return tree, digest(diff)
}
func TestReviewedV1Fixture342SemanticRebind(t *testing.T) {
	const manifest = "plugins/foo/manifest.json"
	contract := reviewed342Load(t)
	expected := map[string]string{}
	for _, c := range contract.Cases {
		for _, x := range c.Checks {
			if strings.HasPrefix(x, "reason:") {
				expected[c.ID] = strings.TrimPrefix(x, "reason:")
			}
		}
	}
	for _, tc := range []struct {
		id, reason string
		mutate     func(*testing.T, map[string]json.RawMessage)
	}{
		{"manifest-role-substitution", "manifest-projection", func(t *testing.T, f map[string]json.RawMessage) {
			var d []reviewed342Download
			must(t, json.Unmarshal(f["downloads"], &d))
			for i := range d {
				if d[i].OS == "linux" && d[i].Arch == "arm64" {
					d[i].URL = "https://github.com/fixture-owner/foo/releases/download/v1.0.1/foo-linux-amd64.tar.gz"
					f["downloads"] = reviewed342JSON(t, d)
					return
				}
			}
			t.Fatal("missing role")
		}},
		{"manifest-identity-drift", "manifest-projection", func(_ *testing.T, f map[string]json.RawMessage) {
			f["repository"] = json.RawMessage(`"https://github.com/example.invalid/other"`)
		}},
		{"manifest-unknown-nonrelease-field", "manifest-projection", func(_ *testing.T, f map[string]json.RawMessage) {
			f["unreviewed_fixture_field"] = json.RawMessage(`"unexpected"`)
		}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if expected[tc.id] != tc.reason {
				t.Fatal("fixture reason drift")
			}
			b := reviewed342Build(t, "manifest-only", 0)
			p := semantic342Plan(t, b)
			e, m := semantic342Payload(t, b, 0)
			var fields map[string]json.RawMessage
			must(t, json.Unmarshal(m["manifest.json"], &fields))
			tc.mutate(t, fields)
			raw := reviewed342JSON(t, fields)
			m["manifest.json"] = raw
			p.After[manifest] = slices.Clone(raw)
			tree, diff := semantic342ReboundTree(t, b, p.After)
			p.Operation.ResultTree, p.Operation.DiffDigest = tree, diff
			p.Receipt.OperationTree, p.Receipt.ResultTree, p.Receipt.DiffDigest = tree, tree, diff
			p.Receipt.Files = slices.Clone(p.Receipt.Files)
			p.Receipt.Files[0].After = semantic342FixtureBlob(t, b, raw)
			p.Receipt.Files[0].SHA256 = digest(raw)
			p.Receipt.Files[0].Size = len(raw)
			m["operation.json"] = reviewed342JSON(t, p.Operation)
			m["receipt.json"] = reviewed342JSON(t, p.Receipt)
			semantic342Rebind(t, &p, m, true)
			e, m = semantic342ReboundPayload(t, b, 0, m)
			got, err := verifyReviewedInertV1Semantic(p, e, m)
			if err == nil || inertV1EnvelopeReason(err) != tc.reason || !reflect.DeepEqual(got, inertV1SemanticCandidate{}) {
				t.Fatalf("want projection refusal got %v", err)
			}
			reviewed342Unchanged(t, b)
		})
	}
	t.Run("readme-not-reviewed-postimage", func(t *testing.T) {
		if expected["readme-not-reviewed-postimage"] != "file-custody" {
			t.Fatal("fixture reason drift")
		}
		b := reviewed342Build(t, "manifest-and-readme", 1)
		p := semantic342Plan(t, b)
		e, m := semantic342Payload(t, b, 1)
		m["README.md"] = append(m["README.md"], []byte("unreviewed fixture text\n")...)
		files := map[string][]byte{manifest: p.After[manifest], "README.md": m["README.md"]}
		tree, diff := semantic342ReboundTree(t, b, files)
		semantic342Receipt(t, m, func(r *receipt) {
			r.ResultTree, r.DiffDigest = tree, diff
			for i := range r.Files {
				if r.Files[i].Path == "README.md" {
					r.Files[i].After = semantic342FixtureBlob(t, b, m["README.md"])
					r.Files[i].SHA256 = digest(m["README.md"])
					r.Files[i].Size = len(m["README.md"])
				}
			}
		})
		semantic342Rebind(t, &p, m, false)
		e, m = semantic342ReboundPayload(t, b, 1, m)
		got, err := verifyReviewedInertV1Semantic(p, e, m)
		if err == nil || inertV1EnvelopeReason(err) != "file-custody" || !reflect.DeepEqual(got, inertV1SemanticCandidate{}) {
			t.Fatalf("want README refusal got %v", err)
		}
		reviewed342Unchanged(t, b)
	})
}
