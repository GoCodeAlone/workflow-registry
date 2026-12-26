package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A1 is a fixture consumer and independent baseline custody witness only.
// It does not implement or call a proposed verifier. A negative vector's
// construction contract passing here is NOT proof of behavioral refusal.
type reviewed342Mutation struct {
	Target string          `json:"target"`
	Op     string          `json:"op"`
	Path   string          `json:"path"`
	Value  json.RawMessage `json:"value"`
	Rebind string          `json:"rebind"`
}
type reviewed342Case struct {
	ID       string                `json:"id"`
	Variant  string                `json:"variant"`
	Mutation []reviewed342Mutation `json:"mutation"`
	Expected string                `json:"expected"`
	Checks   []string              `json:"checks"`
}
type reviewed342Contract struct {
	Schema  string `json:"schema"`
	Status  string `json:"status"`
	Purpose string `json:"purpose"`
	Source  struct {
		Repository string   `json:"repository"`
		Commit     string   `json:"commit"`
		Tree       string   `json:"tree"`
		Reuse      []string `json:"reuse"`
	} `json:"source"`
	FutureBoundary json.RawMessage   `json:"futureBoundary"`
	Fixture        json.RawMessage   `json:"fixture"`
	Cases          []reviewed342Case `json:"cases"`
}

func reviewed342Load(t *testing.T) reviewed342Contract {
	t.Helper()
	raw, err := os.ReadFile("testdata/verifier-v1-contract.json")
	must(t, err)
	if digest(raw) != "sha256:c3ea2e9cabfbba54e8b9fb0210084928e9966f880f7449488de1948b686ddebc" {
		t.Fatal("V4 fixture bytes changed; independent review required")
	}
	must(t, checkJSONShape(raw, false))
	var c reviewed342Contract
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	must(t, dec.Decode(&c))
	if dec.Decode(new(any)) != io.EOF || c.Schema != "registry-sync-inert-verifier-v1-contract.fixture.v1" || c.Status != "desired-unimplemented-test-first-contract" || c.Source.Repository != repoName || c.Source.Commit != "323250f5d0d72cfe00c1eb51de6730dfafc1bb02" || c.Source.Tree != "30b8e5fc676ed8d362f82a64b5190ba53bad4933" || len(c.Cases) != 101 {
		t.Fatal("different, incomplete or noncanonical reviewed fixture")
	}
	return c
}

type reviewed342Download struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}
type reviewed342Manifest struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Version     string                `json:"version"`
	Source      string                `json:"source"`
	Repository  string                `json:"repository"`
	Downloads   []reviewed342Download `json:"downloads"`
}
type reviewed342Baseline struct {
	PlanReceipt                           receipt
	PlanOperation                         operation
	OperationBytes, ReceiptBytes, Archive []byte
	Payload                               map[string][]byte
	SourceBytes, ChecksumBytes            []byte
	RoleBytes                             map[string][]byte
	// Separate synthetic read observations; no provider API/authority.
	PlanTransport, ArtifactObservation, ListingEntry reviewed342Transport
	Root                                             string
	StagedBefore, FilesBefore, IndexBefore           []byte
	WorktreeBytes                                    map[string][]byte
}
type reviewed342Transport struct {
	ID, Name, RunID, SHA256 string
	Size                    int
	Expired                 bool
}

func reviewed342JSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	must(t, err)
	return data
}
func reviewed342Release(t *testing.T, target string) (operation, reviewed342Manifest, map[string][]byte, []byte, []byte) {
	t.Helper()
	const source = "https://github.com/fixture-owner/foo"
	var o operation
	o.Schema = "registry-sync-operation.v1"
	o.Plugin = "foo"
	o.Repository = "fixture-owner/foo"
	o.Source = source
	o.OldVersion = "1.0.0"
	o.NewVersion = strings.TrimPrefix(target, "v")
	o.Tag = target
	o.Release.ID = "200"
	o.Release.TagName = target
	o.Release.TargetCommitish = "main"
	o.Release.Immutable = true
	o.SourceSHA = strings.Repeat("a", 40)
	o.TagObjects = []tagObject{{Type: "tag", SHA: strings.Repeat("b", 40)}, {Type: "commit", SHA: o.SourceSHA}}
	m := reviewed342Manifest{Name: "foo", Description: "independent fixture description", Version: o.NewVersion, Source: source, Repository: source}
	roleBytes := map[string][]byte{}
	var sums strings.Builder
	for i, role := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		osName, arch, _ := strings.Cut(role, "-")
		name := "foo-" + role + ".tar.gz"
		body := []byte("fictional full archive bytes for " + target + " " + role + "\n")
		roleBytes[name] = body
		sum := digest(body)
		url := source + "/releases/download/" + target + "/" + name
		o.Assets = append(o.Assets, asset{ID: strconv.Itoa(300 + i), Name: name, Size: strconv.Itoa(len(body)), URL: url, Digest: sum})
		o.Checksums = append(o.Checksums, checksum{Name: name, SHA256: strings.TrimPrefix(sum, "sha256:")})
		fmt.Fprintf(&sums, "%s  %s\n", strings.TrimPrefix(sum, "sha256:"), name)
		m.Downloads = append(m.Downloads, reviewed342Download{OS: osName, Arch: arch, URL: url, SHA256: strings.TrimPrefix(sum, "sha256:")})
	}
	checksumBytes := []byte(sums.String())
	o.ChecksumsDigest = digest(checksumBytes)
	o.Assets = append([]asset{{ID: "250", Name: "checksums.txt", Size: strconv.Itoa(len(checksumBytes)), URL: source + "/releases/download/" + target + "/checksums.txt", Digest: o.ChecksumsDigest}}, o.Assets...)
	// The selected source-manifest bytes are separate from observed artifact
	// metadata even when the modeled exact release yields identical bytes.
	sourceBytes := reviewed342JSON(t, m)
	o.SourceDigest = digest(sourceBytes)
	return o, m, roleBytes, sourceBytes, checksumBytes
}
func reviewed342Archive(t *testing.T, payload map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	names := make([]string, 0, len(payload))
	for name := range payload {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(0600)
		f, err := w.CreateHeader(h)
		must(t, err)
		_, err = f.Write(payload[name])
		must(t, err)
	}
	must(t, w.Close())
	return b.Bytes()
}
func reviewed342ReadArchive(t *testing.T, body []byte, want map[string][]byte) {
	t.Helper()
	if len(body) == 0 || len(body) > 4<<20 {
		t.Fatal("fixture ZIP bound invalid")
	}
	r, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	must(t, err)
	if len(r.File) != len(want) {
		t.Fatal("fixture member census differs")
	}
	seen := map[string]bool{}
	total := 0
	for _, f := range r.File {
		expected, ok := want[f.Name]
		if !ok || seen[f.Name] || !f.Mode().IsRegular() || f.Mode().Perm()&0111 != 0 || f.Flags&1 != 0 || f.UncompressedSize64 > 1<<20 {
			t.Fatal("baseline archive member not exact regular expected path")
		}
		seen[f.Name] = true
		c, err := f.Open()
		must(t, err)
		got, err := io.ReadAll(io.LimitReader(c, (1<<20)+1))
		closeErr := c.Close()
		must(t, err)
		must(t, closeErr)
		total += len(got)
		if !bytes.Equal(got, expected) || uint64(len(got)) != f.UncompressedSize64 || total > 4<<20 {
			t.Fatal("archive payload, length or CRC read differs")
		}
	}
}

func reviewed342Build(t *testing.T, variant string, index int) reviewed342Baseline {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	const manifest = "plugins/foo/manifest.json"
	must(t, os.MkdirAll(filepath.Join(root, "plugins/foo"), 0700))
	must(t, os.MkdirAll(filepath.Join(root, ".github/workflows"), 0700))
	_, oldManifest, _, _, _ := reviewed342Release(t, "v1.0.0")
	oldBytes := reviewed342JSON(t, oldManifest)
	oldREADME := []byte("old independent README\n")
	put(t, filepath.Join(root, manifest), oldBytes)
	put(t, filepath.Join(root, "README.md"), oldREADME)
	put(t, filepath.Join(root, workflowPath), []byte("synthetic workflow declaration\n"))
	command(t, root, "init", "-q")
	command(t, root, "add", ".")
	command(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture")
	base := command(t, root, "rev-parse", "HEAD")
	baseTree := command(t, root, "rev-parse", "HEAD^{tree}")
	wf := command(t, root, "rev-parse", "HEAD:"+workflowPath)
	target := "v1.0.1"
	if variant == "no-change" {
		target = "v1.0.0"
	}
	o, m, roles, source, sums := reviewed342Release(t, target)
	newBytes := reviewed342JSON(t, m)
	newREADME := oldREADME
	o.ChangedPaths = []string{}
	o.BaseTree = baseTree
	o.ResultTree = baseTree
	// Use real synthetic Git object identities and exact diff algorithm already
	// used by the custody producer. This repository is created only inside t.TempDir.
	if variant != "no-change" {
		put(t, filepath.Join(root, manifest), newBytes)
		command(t, root, "add", manifest)
		o.ResultTree = command(t, root, "write-tree")
		o.ChangedPaths = []string{manifest}
	}
	operationDiff, err := gitDiff(root, baseTree, o.ResultTree)
	must(t, err)
	o.DiffDigest = digest(operationDiff)
	if variant == "manifest-and-readme" {
		newREADME = []byte("independently reviewed README for v1.0.1\n")
		put(t, filepath.Join(root, "README.md"), newREADME)
		command(t, root, "add", "README.md")
	}
	finalTree := command(t, root, "write-tree")
	finalDiff, err := gitDiff(root, baseTree, finalTree)
	must(t, err)
	files := []fileReceipt{}
	payload := map[string][]byte{}
	for _, f := range []struct {
		path, name    string
		before, after []byte
	}{
		{"README.md", "README.md", oldREADME, newREADME}, {manifest, "manifest.json", oldBytes, newBytes},
	} {
		if bytes.Equal(f.before, f.after) {
			continue
		}
		before := command(t, root, "rev-parse", "HEAD:"+f.path)
		after := command(t, root, "hash-object", "--no-filters", f.path)
		files = append(files, fileReceipt{Path: f.path, Before: before, After: after, SHA256: digest(f.after), Size: len(f.after)})
		payload[f.name] = slices.Clone(f.after)
	}
	command(t, root, "reset", "-q", "HEAD", "--", manifest, "README.md")
	operationRaw := reviewed342JSON(t, o)
	report := filepath.Join(dir, "operation.json")
	put(t, report, operationRaw)
	run := strconv.Itoa(400 + index)
	artifactID := strconv.Itoa(500 + index)
	attempt := "1"
	in := input{root: root, report: report, out: filepath.Join(dir, "out"), plugin: "foo", target: target, base: base, run: run, attempt: attempt, repo: repoName, repoID: repoID, ownerID: ownerID, ref: "refs/heads/main", event: "workflow_dispatch", workflow: repoName + "/" + workflowPath + "@refs/heads/main"}
	status := "inert-proposal"
	if variant == "no-change" {
		status = "inert-no-change"
	}
	expected := receipt{Schema: "registry-sync-custody.v1", Status: status, Repository: "GoCodeAlone/workflow-registry", RepoID: "1163950497", OwnerID: "66024440", Workflow: "GoCodeAlone/workflow-registry/.github/workflows/sync-registry-manifests.yml@refs/heads/main", WorkflowBlob: wf, RunID: run, Attempt: "1", Event: "workflow_dispatch", Ref: "refs/heads/main", Base: base, BaseTree: baseTree, Generator: "v0.95.1", GeneratorSHA: "sha256:0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c", Plugin: "foo", Target: target, OperationSHA: digest(operationRaw), OperationTree: o.ResultTree, ResultTree: finalTree, DiffDigest: digest(finalDiff), Files: files}
	stagedBefore, err := git(root, "", nil, "diff", "--cached", "--binary", "HEAD", "--")
	must(t, err)
	filesBefore, err := git(root, "", nil, "status", "--porcelain", "-z")
	must(t, err)
	indexBefore, err := os.ReadFile(filepath.Join(root, ".git/index"))
	must(t, err)
	// Existing actual producer is a separate test subject, never the plan oracle.
	got, err := create(in)
	must(t, err)
	if !reflect.DeepEqual(got, expected) {
		t.Fatal("producer receipt differs from independently assembled inner pins")
	}
	receiptRaw, err := os.ReadFile(filepath.Join(in.out, "receipt.json"))
	must(t, err)
	if !bytes.Equal(receiptRaw, reviewed342JSON(t, expected)) {
		t.Fatal("exact receipt representation differs")
	}
	payload["receipt.json"] = receiptRaw
	payload["operation.json"] = operationRaw
	entries, err := os.ReadDir(in.out)
	must(t, err)
	if len(entries) != len(payload) {
		t.Fatal("producer output census differs")
	}
	for name, want := range payload {
		got, err := os.ReadFile(filepath.Join(in.out, name))
		must(t, err)
		if !bytes.Equal(got, want) {
			t.Fatal("exact producer payload differs")
		}
	}
	archive := reviewed342Archive(t, payload)
	// Independent values are derived from owned final bytes, not parsed from
	// the receipt or a service. All three transport copies are value-owned.
	meta := reviewed342Transport{ID: artifactID, Name: "registry-inert-custody-" + run + "-1", RunID: run, SHA256: digest(archive), Size: len(archive)}
	b := reviewed342Baseline{PlanReceipt: expected, PlanOperation: o, OperationBytes: operationRaw, ReceiptBytes: receiptRaw, Archive: archive, Payload: payload, SourceBytes: source, ChecksumBytes: sums, RoleBytes: roles, PlanTransport: meta, ArtifactObservation: meta, ListingEntry: meta, Root: root, StagedBefore: stagedBefore, FilesBefore: filesBefore, IndexBefore: indexBefore, WorktreeBytes: map[string][]byte{manifest: newBytes, "README.md": newREADME, workflowPath: []byte("synthetic workflow declaration\n")}}
	reviewed342InnerPins(t, b)
	reviewed342Unchanged(t, b)
	return b
}
func reviewed342InnerPins(t *testing.T, b reviewed342Baseline) {
	t.Helper()
	operationDiff, err := gitDiff(b.Root, b.PlanOperation.BaseTree, b.PlanOperation.ResultTree)
	must(t, err)
	finalDiff, err := gitDiff(b.Root, b.PlanReceipt.BaseTree, b.PlanReceipt.ResultTree)
	must(t, err)
	if b.PlanOperation.DiffDigest != digest(operationDiff) || b.PlanReceipt.DiffDigest != digest(finalDiff) || command(t, b.Root, "rev-parse", "HEAD^{tree}") != b.PlanReceipt.BaseTree || command(t, b.Root, "rev-parse", "HEAD:"+workflowPath) != b.PlanReceipt.WorkflowBlob {
		t.Fatal("independent actual base/operation/final tree or diff pin differs")
	}
	if b.PlanReceipt.OperationSHA != digest(b.OperationBytes) || !bytes.Equal(b.OperationBytes, reviewed342JSON(t, b.PlanOperation)) || !bytes.Equal(b.ReceiptBytes, reviewed342JSON(t, b.PlanReceipt)) || !bytes.Equal(b.Payload["operation.json"], b.OperationBytes) || !bytes.Equal(b.Payload["receipt.json"], b.ReceiptBytes) || b.PlanReceipt.OperationTree != b.PlanOperation.ResultTree || b.PlanReceipt.BaseTree != b.PlanOperation.BaseTree || b.PlanReceipt.Target != b.PlanOperation.Tag || b.PlanReceipt.Plugin != b.PlanOperation.Plugin {
		t.Fatal("independent inner operation/receipt pins differ")
	}
	if !validOperationEvidence(b.PlanOperation) || b.PlanOperation.SourceDigest != digest(b.SourceBytes) || b.PlanOperation.ChecksumsDigest != digest(b.ChecksumBytes) || len(b.PlanOperation.Assets) != 7 || len(b.PlanOperation.Checksums) != 6 || len(b.RoleBytes) != 6 {
		t.Fatal("release role/checksum/source census differs")
	}
	var sumText strings.Builder
	for i, c := range b.PlanOperation.Checksums {
		body, ok := b.RoleBytes[c.Name]
		a := b.PlanOperation.Assets[i+1]
		if !ok || a.Name != c.Name || a.Digest != digest(body) || a.Size != strconv.Itoa(len(body)) || c.SHA256 != strings.TrimPrefix(digest(body), "sha256:") {
			t.Fatal("role bytes, size, identity or digest differ")
		}
		fmt.Fprintf(&sumText, "%s  %s\n", c.SHA256, c.Name)
	}
	cs := b.PlanOperation.Assets[0]
	if sumText.String() != string(b.ChecksumBytes) || cs.Name != "checksums.txt" || cs.Size != strconv.Itoa(len(b.ChecksumBytes)) || cs.Digest != digest(b.ChecksumBytes) {
		t.Fatal("checksum bytes or asset differs")
	}
	for _, f := range b.PlanReceipt.Files {
		name := filepath.Base(f.Path)
		if f.Path == "plugins/foo/manifest.json" {
			name = "manifest.json"
		}
		raw, ok := b.Payload[name]
		if !ok || len(raw) != f.Size || digest(raw) != f.SHA256 {
			t.Fatal("file SHA256/size pin differs")
		}
		if command(t, b.Root, "rev-parse", "HEAD:"+f.Path) != f.Before || command(t, b.Root, "hash-object", "--no-filters", f.Path) != f.After {
			t.Fatal("raw Git blob pin differs")
		}
	}
	if b.PlanReceipt.Repository != "GoCodeAlone/workflow-registry" || b.PlanReceipt.RepoID != "1163950497" || b.PlanReceipt.OwnerID != "66024440" || b.PlanReceipt.Workflow != "GoCodeAlone/workflow-registry/.github/workflows/sync-registry-manifests.yml@refs/heads/main" || b.PlanReceipt.Event != "workflow_dispatch" || b.PlanReceipt.Ref != "refs/heads/main" || b.PlanReceipt.Attempt != "1" || b.PlanReceipt.RunID == "999" || b.PlanTransport.RunID != b.PlanReceipt.RunID || b.PlanTransport.Name != "registry-inert-custody-"+b.PlanReceipt.RunID+"-1" || b.PlanTransport.ID == "999" {
		t.Fatal("synthetic fixed identity/run/attempt binding differs")
	}
	if b.PlanTransport != b.ArtifactObservation || b.PlanTransport != b.ListingEntry || b.PlanTransport.SHA256 != digest(b.Archive) || b.PlanTransport.Size != len(b.Archive) || b.PlanTransport.Expired {
		t.Fatal("independent transport pins differ")
	}
	reviewed342ReadArchive(t, b.Archive, b.Payload)
}
func reviewed342Unchanged(t *testing.T, b reviewed342Baseline) {
	t.Helper()
	staged, err := git(b.Root, "", nil, "diff", "--cached", "--binary", "HEAD", "--")
	must(t, err)
	files, err := git(b.Root, "", nil, "status", "--porcelain", "-z")
	must(t, err)
	index, err := os.ReadFile(filepath.Join(b.Root, ".git/index"))
	must(t, err)
	if !bytes.Equal(index, b.IndexBefore) {
		t.Fatal("synthetic original index bytes changed")
	}
	for path, want := range b.WorktreeBytes {
		got, err := os.ReadFile(filepath.Join(b.Root, path))
		must(t, err)
		if !bytes.Equal(got, want) {
			t.Fatal("synthetic original worktree bytes changed")
		}
	}
	if !bytes.Equal(staged, b.StagedBefore) || !bytes.Equal(files, b.FilesBefore) || command(t, b.Root, "rev-parse", "HEAD") != b.PlanReceipt.Base {
		t.Fatal("synthetic base/index or inventory changed")
	}
}

// Shared envelope update is isolated and pure. It replaces only transport
// byte identity across all three records; nothing is authorized by this.
func reviewed342RebindTransport(plan, individual, listed reviewed342Transport, body []byte) (reviewed342Transport, reviewed342Transport, reviewed342Transport) {
	n, h := len(body), digest(body)
	plan.Size, plan.SHA256 = n, h
	individual.Size, individual.SHA256 = n, h
	listed.Size, listed.SHA256 = n, h
	return plan, individual, listed
}

func TestReviewedV1Fixture342BaselineAndCaseInventory(t *testing.T) {
	contract := reviewed342Load(t)
	bases := map[string]reviewed342Baseline{}
	for i, v := range []string{"manifest-only", "manifest-and-readme", "no-change"} {
		bases[v] = reviewed342Build(t, v, i)
	}
	expectedReasons := map[string]string{}
	// Independently classified fixed case census; absence, unknown or duplicate
	// IDs may not be silently skipped or treated as a passing refusal.
	for reason, ids := range map[string]string{
		"exact-output-paths":         "valid-manifest-only valid-derived-readme valid-no-change",
		"reason:run-authority":       "foreign-run wrong-owner wrong-workflow wrong-workflow-blob wrong-event wrong-ref failed-run-conclusion incomplete-run-status wrong-run-id wrong-attempt wrong-actor",
		"reason:base-authority":      "stale-current-main unsigned-base",
		"reason:artifact-authority":  "wrong-artifact-id wrong-artifact-name wrong-artifact-run-id artifact-missing-from-run-list artifact-conflicting-list-duplicate artifact-identical-list-duplicate artifact-list-incomplete artifact-list-wrong-run wrong-artifact-size wrong-artifact-digest expired-artifact",
		"reason:zip-shape":           "zip-traversal zip-case-alias zip-duplicate zip-extra-member zip-directory zip-symlink zip-executable zip-encrypted zip-missing-payload readme-only-no-change",
		"reason:zip-bounds":          "zip-bomb",
		"reason:zip-read":            "zip-crc-failure",
		"reason:receipt-schema":      "receipt-duplicate-key receipt-case-alias receipt-unknown-field receipt-exponent-size receipt-missing-required-run receipt-missing-files receipt-null-files receipt-trailing-value receipt-invalid-utf8 receipt-excessive-depth receipt-untrusted-v2",
		"reason:receipt-binding":     "receipt-wrong-run receipt-wrong-attempt receipt-wrong-repository receipt-wrong-repository-id receipt-wrong-owner-id receipt-wrong-workflow-ref receipt-wrong-workflow-blob receipt-wrong-event receipt-wrong-ref receipt-wrong-base-commit receipt-wrong-base-tree receipt-wrong-status receipt-wrong-generator-sha receipt-wrong-operation-sha receipt-wrong-plugin receipt-wrong-target receipt-wrong-generator",
		"reason:file-custody":        "receipt-foreign-path receipt-wrong-before receipt-wrong-after receipt-wrong-file-sha receipt-wrong-file-size readme-not-reviewed-postimage",
		"reason:tree-custody":        "receipt-result-tree-drift receipt-diff-drift",
		"reason:operation-schema":    "operation-duplicate-root-key operation-duplicate-nested-key operation-casefold-root-alias operation-casefold-nested-alias operation-unknown-root-field operation-unknown-nested-field operation-trailing-value operation-invalid-utf8 operation-numeric-size-token operation-numeric-id-token operation-nonboolean-immutable operation-nonarray-assets operation-v2-unqualified",
		"reason:release-authority":   "operation-mutable-release operation-wrong-source operation-checksums-drift selected-role-missing selected-role-wrong-asset-id selected-role-wrong-digest selected-role-wrong-size",
		"reason:manifest-projection": "manifest-role-substitution manifest-identity-drift manifest-unknown-nonrelease-field",
		"reason:checkout-authority":  "ambient-git-filter wrong-index checkout-symlink",
	} {
		for _, id := range strings.Fields(ids) {
			if _, exists := expectedReasons[id]; exists {
				t.Fatal("duplicate independent case ID")
			}
			expectedReasons[id] = reason
		}
	}
	if len(expectedReasons) != 101 {
		t.Fatal("independent case census is incomplete")
	}
	seen := map[string]bool{}
	modes := map[string]int{}
	outcomes := map[string]int{}
	for _, c := range contract.Cases {
		t.Run(c.ID, func(t *testing.T) {
			reason, exists := expectedReasons[c.ID]
			if !exists || seen[c.ID] {
				t.Fatal("unknown or duplicate reviewed case")
			}
			seen[c.ID] = true
			b, ok := bases[c.Variant]
			if !ok || len(c.Checks) != 4 || c.Checks[0] != reason {
				t.Fatal("case variant or explicit reason/checks differs")
			}
			outcomes[c.Expected]++
			if len(c.Mutation) == 0 {
				if reason != "exact-output-paths" || c.Expected != "verified-proposal" && c.Expected != "no-change" || (c.Expected == "no-change") != (c.Variant == "no-change") || !slices.Equal(c.Checks[1:], []string{"exact-output-bytes", "zero-provider-mutations", "base-checkout-unchanged"}) {
					t.Fatal("invalid positive construction contract")
				}
			} else {
				if c.Expected != "refuse" || !slices.Equal(c.Checks[1:], []string{"no-proposal", "zero-provider-mutations", "base-checkout-unchanged"}) {
					t.Fatal("negative must demand no proposal/effects/base changes")
				}
				mode := c.Mutation[0].Rebind
				modes[mode]++
				for _, m := range c.Mutation {
					targetMode, ok := map[string]string{"observed-run": "none", "current-main": "none", "observed-artifact": "none", "observed-run-artifacts": "none", "checkout": "none", "zip": "zip-envelope", "receipt": "receipt-envelope", "operation": "operation-envelope", "manifest": "projection-envelope", "README.md": "readme-self-consistency-envelope"}[m.Target]
					if !ok || targetMode != mode || m.Rebind != mode || m.Op == "" || m.Path == "" || len(m.Value) == 0 || !json.Valid(m.Value) {
						t.Fatal("invalid typed mutation construction recipe")
					}
				}
				// Exercise common transport-only rebind independently using new
				// owned test bytes. This does not pretend to construct the
				// named malformed inner mutation or verify its refusal.
				if mode != "none" {
					probe := append(slices.Clone(b.Archive), []byte("transport-fidelity:"+c.ID)...)
					p, a, l := reviewed342RebindTransport(b.PlanTransport, b.ArtifactObservation, b.ListingEntry, probe)
					want := b.PlanTransport
					want.Size = len(probe)
					want.SHA256 = digest(probe)
					if p != want || a != want || l != want || p.SHA256 == b.PlanTransport.SHA256 {
						t.Fatal("shared transport rebind did not preserve exact identity and update all copies")
					}
				}
			}
			// Every one of the 101 cases consumes the exact independently
			// verified baseline; baseline remains immutable. No case claims
			// that the yet-unimplemented verifier actually accepts/refuses.
			reviewed342InnerPins(t, b)
			reviewed342Unchanged(t, b)
		})
	}
	if len(seen) != 101 || !reflect.DeepEqual(outcomes, map[string]int{"verified-proposal": 2, "no-change": 1, "refuse": 98}) || !reflect.DeepEqual(modes, map[string]int{"none": 27, "zip-envelope": 12, "receipt-envelope": 35, "operation-envelope": 20, "projection-envelope": 3, "readme-self-consistency-envelope": 1}) {
		t.Fatal("reviewed case/rebinding census changed")
	}
}
