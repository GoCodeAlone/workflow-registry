package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func command(t *testing.T, root string, args ...string) string {
	t.Helper()
	b, e := stringGit(root, "", args...)
	must(t, e)
	return b
}
func put(t *testing.T, path string, data []byte) { t.Helper(); must(t, os.WriteFile(path, data, 0600)) }
func fixture(t *testing.T, changed bool) (input, operation) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	must(t, os.MkdirAll(filepath.Join(root, "plugins/foo"), 0700))
	must(t, os.MkdirAll(filepath.Join(root, ".github/workflows"), 0700))
	manifest := "plugins/foo/manifest.json"
	put(t, filepath.Join(root, manifest), []byte(`{"version":"1.0.0","repository":"https://github.com/org/foo"}`))
	put(t, filepath.Join(root, "README.md"), []byte("old\n"))
	put(t, filepath.Join(root, workflowPath), []byte("fixture\n"))
	command(t, root, "init", "-q")
	command(t, root, "add", ".")
	command(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture")
	base := command(t, root, "rev-parse", "HEAD")
	tree := command(t, root, "rev-parse", "HEAD^{tree}")
	var o operation
	o.Schema = "registry-sync-operation.v1"
	o.Plugin = "foo"
	o.Repository = "org/foo"
	o.Source = "https://github.com/org/foo"
	o.OldVersion = "1.0.0"
	o.NewVersion = "1.0.0"
	o.Tag = "v1.0.0"
	o.Release.ID = "123"
	o.Release.Immutable = true
	o.SourceSHA = base
	o.SourceDigest = digest([]byte("source"))
	o.ChecksumsDigest = digest([]byte("checksums"))
	o.TagObjects = []tagObject{{Type: "commit", SHA: base}}

	o.ChangedPaths = []string{}
	o.BaseTree = tree
	o.ResultTree = tree
	if changed {
		o.NewVersion = "1.0.1"
		o.Tag = "v1.0.1"
		o.ChangedPaths = []string{manifest}
		put(t, filepath.Join(root, manifest), []byte(`{"version":"1.0.1","repository":"https://github.com/org/foo"}`))
		command(t, root, "add", manifest)
		o.ResultTree = command(t, root, "write-tree")
		command(t, root, "reset", "-q", "HEAD", "--", manifest)
		put(t, filepath.Join(root, "README.md"), []byte("new\n"))
	}
	o.Release.TagName = o.Tag
	o.Release.TargetCommitish = "main"
	o.Assets = []asset{{ID: "1", Name: "checksums.txt", Size: "42", URL: "https://github.com/org/foo/releases/download/" + o.Tag + "/checksums.txt", Digest: o.ChecksumsDigest}, {ID: "2", Name: "foo_linux_amd64.tar.gz", Size: "42", URL: "https://github.com/org/foo/releases/download/" + o.Tag + "/foo_linux_amd64.tar.gz", Digest: digest([]byte("artifact"))}}
	o.Checksums = []checksum{{Name: "foo_linux_amd64.tar.gz", SHA256: o.Assets[1].Digest[len("sha256:"):]}}
	diff, e := gitDiff(root, tree, o.ResultTree)
	must(t, e)
	o.DiffDigest = digest(diff)
	in := input{root, filepath.Join(dir, "operation.json"), filepath.Join(dir, "out"), "foo", o.Tag, base, "1", "1", repoName, repoID, ownerID, "refs/heads/main", "workflow_dispatch", repoName + "/" + workflowPath + "@refs/heads/main"}
	writeOp(t, in, o)
	return in, o
}
func writeOp(t *testing.T, in input, o operation) {
	t.Helper()
	data, e := json.Marshal(o)
	must(t, e)
	put(t, in.report, data)
}
func TestExactProposalAndNoChange(t *testing.T) {
	for _, changed := range []bool{true, false} {
		t.Run(map[bool]string{true: "proposal", false: "noop"}[changed], func(t *testing.T) {
			in, o := fixture(t, changed)
			r, e := create(in)
			must(t, e)
			if r.OperationTree != o.ResultTree || r.Base != in.base || r.ResultTree == "" {
				t.Fatal("missing tree binding")
			}
			if changed {
				if r.Status != "inert-proposal" || len(r.Files) != 2 || r.Files[0].Path != "README.md" || r.ResultTree == r.OperationTree {
					t.Fatal("incorrect final two-file tree")
				}
			} else {
				if r.Status != "inert-no-change" || len(r.Files) != 0 || r.ResultTree != r.BaseTree {
					t.Fatal("incorrect no-op")
				}
			}
			if _, e = os.Stat(filepath.Join(in.out, "receipt.json")); e != nil {
				t.Fatal(e)
			}
			command(t, in.root, "diff", "--cached", "--quiet", "HEAD", "--")
		})
	}
}
func TestRejectInertReceipt(t *testing.T) {
	cases := map[string]func(*testing.T, *input, *operation){
		"run":             func(_ *testing.T, i *input, _ *operation) { i.run = "0" },
		"event":           func(_ *testing.T, i *input, _ *operation) { i.event = "pull_request_target" },
		"ref":             func(_ *testing.T, i *input, _ *operation) { i.ref = "refs/heads/evil" },
		"repo":            func(_ *testing.T, i *input, _ *operation) { i.repoID = "1" },
		"target":          func(_ *testing.T, i *input, _ *operation) { i.target = "latest" },
		"plugin":          func(_ *testing.T, i *input, _ *operation) { i.plugin = "../foo" },
		"base":            func(_ *testing.T, i *input, _ *operation) { i.base = "0000000000000000000000000000000000000000" },
		"wrong tree":      func(_ *testing.T, _ *input, o *operation) { o.ResultTree = o.BaseTree },
		"wrong diff":      func(_ *testing.T, _ *input, o *operation) { o.DiffDigest = digest(nil) },
		"wrong tag":       func(_ *testing.T, _ *input, o *operation) { o.Tag = "v1.0.2" },
		"mutable release": func(_ *testing.T, _ *input, o *operation) { o.Release.Immutable = false },
		"source":          func(_ *testing.T, _ *input, o *operation) { o.Repository = "foreign/foo" },
		"extra path":      func(t *testing.T, i *input, _ *operation) { put(t, filepath.Join(i.root, "evil"), []byte("x")) },
		"symlink": func(t *testing.T, i *input, _ *operation) {
			p := filepath.Join(i.root, "README.md")
			must(t, os.Remove(p))
			must(t, os.Symlink(i.report, p))
		},
		"mode": func(t *testing.T, i *input, _ *operation) {
			must(t, os.Chmod(filepath.Join(i.root, "README.md"), 0700))
		},
		"staged":                func(t *testing.T, i *input, _ *operation) { command(t, i.root, "add", "README.md") },
		"output inside":         func(_ *testing.T, i *input, _ *operation) { i.out = filepath.Join(i.root, "out") },
		"absent release assets": func(_ *testing.T, _ *input, o *operation) { o.Assets = nil },
	}
	for n, mutate := range cases {
		t.Run(n, func(t *testing.T) {
			in, o := fixture(t, true)
			mutate(t, &in, &o)
			writeOp(t, in, o)
			if _, e := create(in); e == nil {
				t.Fatal("accepted invalid envelope")
			}
			if _, e := os.Stat(in.out); !os.IsNotExist(e) {
				t.Fatal("unexpected output")
			}
		})
	}
}
func TestRejectReportJSON(t *testing.T) {
	for _, raw := range []string{`{"x":"1","x":"2"}`, `{"x":[{"y":"1","y":"2"}]}`, `{"x":1}`, `{} {}`} {
		if checkJSON([]byte(raw)) == nil {
			t.Fatal("accepted malformed report")
		}
	}
}

func TestRejectCaseAndUnicodeAliases(t *testing.T) {
	for _, raw := range []string{
		`{"schema":"one","SCHEMA":"two"}`, `{"Schema":"one"}`, `{"assets":[{"size":"1","ſize":"2"}]}`, `{"tag_objects":[{"ſha":"1"}]}`, `{"checksums":[{"name":"a","Name":"b"}]}`} {
		if checkJSON([]byte(raw)) == nil {
			t.Fatal("accepted operation key alias")
		}
	}
}
func TestManifestProjectionStrictAndNumericCompatible(t *testing.T) {
	valid := []byte(`{"version":"1.0.0","repository":"https://github.com/org/foo","config":{"n":123.5,"unicode":"λ"}}`)
	p, e := manifestProjection(valid)
	must(t, e)
	if p.Version != "1.0.0" {
		t.Fatal("incorrect projection")
	}
	for _, raw := range []string{
		`{"version":"1","version":"2","repository":"https://github.com/org/foo"}`,
		`{"version":"1","Version":"2","repository":"https://github.com/org/foo"}`,
		`{"Version":"1","repository":"https://github.com/org/foo"}`,
		`{"verſion":"1","repository":"https://github.com/org/foo"}`,
		`{"version":"1","repository":"https://github.com/org/foo","config":{"k":1,"K":2}}`,
		`{"version":1,"repository":"https://github.com/org/foo"}`,
		`{"version":"1","repository":null}`,
	} {
		if _, e := manifestProjection([]byte(raw)); e == nil {
			t.Fatal("accepted ambiguous manifest projection")
		}
	}
	invalid := append([]byte(`{"version":"1","repository":"https://github.com/org/foo","description":"`), 0xff)
	invalid = append(invalid, []byte(`"}`)...)
	if _, e := manifestProjection(invalid); e == nil {
		t.Fatal("accepted invalid UTF-8")
	}
}
func TestGitChildEnvironmentCredentialBoundary(t *testing.T) {
	t.Setenv("GH_TOKEN", "UNSAFE_CANARY")
	t.Setenv("GITHUB_TOKEN", "UNSAFE_CANARY")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "UNSAFE_CANARY")
	t.Setenv("GIT_CONFIG_COUNT", "99")
	env := gitEnvironment("/usr/bin", "/tmp/owned-index")
	for _, v := range env {
		if strings.Contains(v, "UNSAFE_CANARY") || strings.Contains(v, "TOKEN") || strings.HasPrefix(v, "GIT_CONFIG_COUNT=") {
			t.Fatal("credential or uncontrolled Git config inherited")
		}
	}
	if len(env) != 6 {
		t.Fatal("unexpected child environment")
	}
}

// These are independent synthetic observations, not a released generator or
// provider. No report or receipt under test supplies the expected pins.
type trial342V2 struct {
	in     input
	review reviewedV2
	base   reviewed342Baseline
}

func wire342V2(t *testing.T, o operationV2) []byte {
	t.Helper()
	var fields map[string]any
	must(t, json.Unmarshal(reviewed342JSON(t, o), &fields))
	// The fixture has string IDs/sizes and an HTML-sensitive commitish.
	return bytes.ReplaceAll(reviewed342JSON(t, fields), []byte(`\u0026`), []byte("&"))
}

func release342V2(t *testing.T, tag string) (operationV2, []byte) {
	t.Helper()
	const repo = "GoCodeAlone/workflow-plugin-github"
	const origin = "https://github.com/" + repo
	prefix := origin + "/releases/download/" + tag + "/"
	version := strings.TrimPrefix(tag, "v")
	v := operationV2{Artifact: "workflow-plugin-github", MetadataFile: "plugin.json"}
	v.Schema, v.Plugin, v.Repository, v.Source = "registry-sync-operation.v2", "github", repo, origin
	v.OldVersion, v.NewVersion, v.Tag = "1.1.4", version, tag
	v.Release.ID, v.Release.TagName, v.Release.TargetCommitish, v.Release.Immutable = "101", tag, "main&fixture", true
	v.SourceSHA = strings.Repeat("a", 40)
	v.TagObjects = []tagObject{{"tag", strings.Repeat("b", 40)}, {"commit", v.SourceSHA}}
	v.SourceDigest = digest([]byte(`{"name":"workflow-plugin-github","version":"0.0.0"}`))
	var sums strings.Builder
	var downloads []map[string]string
	for _, family := range []string{"github", "workflow-plugin-github"} {
		for _, platform := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
			goos, arch, _ := strings.Cut(platform, "-")
			name := family + "-" + platform + ".tar.gz"
			body := []byte("synthetic bytes " + name)
			d := digest(body)
			id, size := strconv.Itoa(200+len(v.Assets)), strconv.Itoa(len(body))
			v.Assets = append(v.Assets, asset{id, name, size, prefix + name, d})
			v.Checksums = append(v.Checksums, checksum{name, d[7:]})
			sums.WriteString(d[7:] + "  " + name + "\n")
			if family == "workflow-plugin-github" {
				member := digest([]byte("synthetic stamped manifest " + platform))
				v.Selected = append(v.Selected, selectionV2{id, name, goos, arch, size, d, v.SourceDigest, member})
				downloads = append(downloads, map[string]string{"os": goos, "arch": arch, "url": prefix + name, "sha256": d[7:]})
			}
		}
	}
	v.ChecksumsDigest = digest([]byte(sums.String()))
	v.Assets = append([]asset{{"199", "checksums.txt", strconv.Itoa(sums.Len()), prefix + "checksums.txt", v.ChecksumsDigest}}, v.Assets...)
	m := map[string]any{
		"name": "github", "version": version, "type": "external", "private": false,
		"repository": origin, "source": "github.com/" + repo, "downloads": downloads,
		"opaque_counter": json.Number("9007199254740993"),
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	must(t, err)
	raw = append(raw, '\n')
	v.ManifestDigest = digest(raw)
	return v, raw
}

func releasePrivateTemplateV2(t *testing.T, tag string) (operationV2, []byte) {
	t.Helper()
	const repo = "GoCodeAlone/workflow-plugin-agent"
	const plugin = "workflow-plugin-agent"
	const origin = "https://github.com/" + repo
	prefix := origin + "/releases/download/" + tag + "/"
	version := strings.TrimPrefix(tag, "v")
	v := operationV2{Artifact: plugin, MetadataFile: "plugin.json", CatalogProfile: privatePublicSourceProfile}
	v.Schema, v.Plugin, v.Repository, v.Source = "registry-sync-operation.v2", plugin, repo, origin
	v.OldVersion, v.NewVersion, v.Tag = "1.1.4", version, tag
	v.Release.ID, v.Release.TagName, v.Release.TargetCommitish, v.Release.Immutable = "101", tag, "main", true
	v.SourceSHA = strings.Repeat("a", 40)
	v.TagObjects = []tagObject{{"commit", v.SourceSHA}}
	v.SourceDigest = digest([]byte(`{"name":"workflow-plugin-agent","version":"0.0.0","private":true}`))
	var sums strings.Builder
	var downloads []map[string]string
	for _, platform := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		goos, arch, _ := strings.Cut(platform, "-")
		name := plugin + "_" + version + "_" + goos + "_" + arch + ".tar.gz"
		body := []byte("synthetic bytes " + name)
		d := digest(body)
		id, size := strconv.Itoa(200+len(v.Assets)), strconv.Itoa(len(body))
		v.Assets = append(v.Assets, asset{id, name, size, prefix + name, d})
		v.Checksums = append(v.Checksums, checksum{name, d[7:]})
		sums.WriteString(d[7:] + "  " + name + "\n")
		v.Selected = append(v.Selected, selectionV2{id, name, goos, arch, size, d, v.SourceDigest, digest([]byte("synthetic stamped manifest"))})
		downloads = append(downloads, map[string]string{"os": goos, "arch": arch, "url": prefix + name, "sha256": d[7:]})
	}
	v.ChecksumsDigest = digest([]byte(sums.String()))
	v.Assets = append([]asset{{"199", "checksums.txt", strconv.Itoa(sums.Len()), prefix + "checksums.txt", v.ChecksumsDigest}}, v.Assets...)
	m := map[string]any{
		"name": plugin, "version": version, "type": "external", "private": true, "license": "Proprietary",
		"repository": origin, "source": "github.com/" + repo, "downloads": downloads,
		"capabilities": map[string]any{"steps": []string{"step.catalog"}}, "opaque_counter": json.Number("9007199254740993"),
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	must(t, err)
	raw = append(raw, '\n')
	v.ManifestDigest = digest(raw)
	return v, raw
}

func newTrial342V2(t *testing.T, variant string) trial342V2 {
	t.Helper()
	plugin := "github"
	if strings.HasPrefix(variant, "private-") {
		plugin = "workflow-plugin-agent"
		variant = strings.TrimPrefix(variant, "private-")
	}
	path := "plugins/" + plugin + "/manifest.json"
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	must(t, os.MkdirAll(filepath.Join(root, "plugins", plugin), 0700))
	must(t, os.MkdirAll(filepath.Join(root, ".github/workflows"), 0700))
	tag := "v1.2.0"
	if variant == "next-target" {
		tag = "v2.3.4"
	}
	v, after := release342V2(t, tag)
	if plugin == "workflow-plugin-agent" {
		v, after = releasePrivateTemplateV2(t, tag)
	}
	if variant == "rebound" {
		after = semantic342Raw(t, after, "9007199254740993", "9007199254740994")
		v.ManifestDigest = digest(after)
	}
	before := bytes.ReplaceAll(after, []byte(v.NewVersion), []byte("1.1.4"))
	v.ChangedPaths = []string{path}
	if variant == "no-change" || variant == "rebound" {
		v.OldVersion = v.NewVersion
		before = bytes.Clone(after)
		v.ChangedPaths = []string{}
	}
	put(t, filepath.Join(root, path), before)
	readme := []byte("original\n")
	put(t, filepath.Join(root, "README.md"), readme)
	put(t, filepath.Join(root, workflowPath), []byte("fixture\n"))
	command(t, root, "init", "-q")
	command(t, root, "add", ".")
	command(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture")
	head := command(t, root, "rev-parse", "HEAD")
	v.BaseTree = command(t, root, "rev-parse", "HEAD^{tree}")
	review := reviewedV2{
		Generator: "v9.9.9", GeneratorSHA: digest([]byte("synthetic generator only")),
		SourceSHA: v.SourceSHA, Verified: true, Reason: "valid",
		BaseTree: v.BaseTree, BaseBlob: command(t, root, "rev-parse", "HEAD:"+path),
		BaseManifest: bytes.Clone(before), ApprovedManifest: bytes.Clone(after),
	}
	for i, ref := range []string{"HEAD^{tree}", "HEAD:plugins", "HEAD:plugins/" + plugin} {
		tree, err := git(root, "", nil, "cat-file", "tree", ref)
		must(t, err)
		review.Trees[i] = tree
	}
	put(t, filepath.Join(root, path), after)
	command(t, root, "add", path)
	v.ResultTree = command(t, root, "write-tree")
	diff, err := gitDiff(root, v.BaseTree, v.ResultTree)
	must(t, err)
	v.DiffDigest = digest(diff)
	review.Expected = v
	if variant == "manifest-and-readme" {
		readme = []byte("updated\n")
		put(t, filepath.Join(root, "README.md"), readme)
		command(t, root, "add", "README.md")
	}
	final := command(t, root, "write-tree")
	finalDiff, err := gitDiff(root, v.BaseTree, final)
	must(t, err)
	raw := wire342V2(t, v)
	in := input{root, filepath.Join(dir, "operation.json"), filepath.Join(dir, "out"), plugin, v.Tag, head, "400", "1", repoName, repoID, ownerID, "refs/heads/main", "workflow_dispatch", repoName + "/" + workflowPath + "@refs/heads/main"}
	put(t, in.report, raw)
	r := receipt{
		Schema: "registry-sync-custody.v1", CatalogProfile: v.CatalogProfile, Status: "inert-no-change", Repository: repoName, RepoID: repoID, OwnerID: ownerID,
		Workflow: in.workflow, WorkflowBlob: command(t, root, "rev-parse", "HEAD:"+workflowPath),
		RunID: "400", Attempt: "1", Event: in.event, Ref: in.ref, Base: head, BaseTree: v.BaseTree,
		Generator: review.Generator, GeneratorSHA: review.GeneratorSHA, Plugin: plugin, Target: v.Tag,
		OperationSHA: digest(raw), OperationTree: v.ResultTree, ResultTree: final, DiffDigest: digest(finalDiff), Files: []fileReceipt{},
	}
	payload := map[string][]byte{"operation.json": raw}
	work := map[string][]byte{path: after, "README.md": readme}
	for _, file := range []string{"README.md", path} {
		old := command(t, root, "rev-parse", "HEAD:"+file)
		blob := command(t, root, "rev-parse", ":"+file)
		if old != blob {
			r.Status = "inert-proposal"
			r.Files = append(r.Files, fileReceipt{file, old, blob, digest(work[file]), len(work[file])})
			payload[filepath.Base(file)] = bytes.Clone(work[file])
		}
	}
	command(t, root, "reset", "-q", "HEAD", "--", path, "README.md")
	payload["receipt.json"] = reviewed342JSON(t, r)
	b := reviewed342Baseline{
		PlanReceipt: r, PlanOperation: v.operation, Payload: payload, SourceBytes: bytes.Clone(after),
		OperationBytes: raw, ReceiptBytes: payload["receipt.json"], Archive: reviewed342Archive(t, payload),
		Root: root, WorktreeBytes: work,
	}
	b.FilesBefore, err = git(root, "", nil, "status", "--porcelain", "-z")
	must(t, err)
	b.IndexBefore, err = os.ReadFile(filepath.Join(root, ".git/index"))
	must(t, err)
	return trial342V2{in, review, b}
}

func TestReviewedV2Create342(t *testing.T) {
	for _, variant := range []string{"manifest-only", "manifest-and-readme", "no-change"} {
		t.Run(variant, func(t *testing.T) {
			f := newTrial342V2(t, variant)
			got, err := createReviewedV2(f.in, f.review)
			must(t, err)
			entries, err := os.ReadDir(f.in.out)
			must(t, err)
			if !reflect.DeepEqual(got, f.base.PlanReceipt) || len(entries) != len(f.base.Payload) {
				t.Fatal("receipt or file census mismatch")
			}
			for name, want := range f.base.Payload {
				got, err := os.ReadFile(filepath.Join(f.in.out, name))
				must(t, err)
				if !bytes.Equal(got, want) {
					t.Fatalf("wrong %s bytes", name)
				}
			}
			reviewed342Unchanged(t, f.base)
		})
	}
}

func TestReviewedV2CreateRefusals342(t *testing.T) {
	f := newTrial342V2(t, "no-change")
	for _, name := range []string{"v1-entry", "v1-generator", "v1-binary", "unsigned", "invalid-reason", "other-commit", "no-review", "downgrade", "unapproved-member", "wrong-noop-digest", "readme-only"} {
		t.Run(name, func(t *testing.T) {
			in, review := f.in, f.review
			in.out = filepath.Join(t.TempDir(), "out")
			raw := f.base.OperationBytes
			var v operationV2
			must(t, json.Unmarshal(raw, &v))
			switch name {
			case "v1-generator":
				review.Generator = generatorVersion
			case "v1-binary":
				review.GeneratorSHA = "sha256:" + generatorSHA
			case "unsigned":
				review.Verified = false
			case "invalid-reason":
				review.Reason = "unknown_key"
			case "other-commit":
				review.SourceSHA = strings.Repeat("c", 40)
			case "no-review":
				review = reviewedV2{}
			case "downgrade":
				v.Schema = "registry-sync-operation.v1"
				raw = reviewed342JSON(t, v.operation)
			case "unapproved-member":
				v.Selected[3].ManifestDigest = digest([]byte("other stamped bytes"))
				raw = wire342V2(t, v)
			case "wrong-noop-digest":
				v.ManifestDigest = digest([]byte("not the checkout"))
				review.Expected = v
				raw = wire342V2(t, v)
			case "readme-only":
				p := filepath.Join(in.root, "README.md")
				put(t, p, []byte("unrelated\n"))
				defer put(t, p, f.base.WorktreeBytes["README.md"])
			}
			put(t, in.report, raw)
			var got receipt
			var err error
			if name == "v1-entry" {
				got, err = create(in)
			} else {
				got, err = createReviewedV2(in, review)
			}
			if err == nil || !reflect.DeepEqual(got, receipt{}) {
				t.Fatal("invalid review produced receipt")
			}
			if _, err := os.Stat(in.out); !os.IsNotExist(err) {
				t.Fatal("unexpected output")
			}
		})
	}
	reviewed342Unchanged(t, f.base)
}

func TestReviewedV2Wire342(t *testing.T) {
	f := newTrial342V2(t, "manifest-only")
	for _, name := range []string{
		"control", "assets-128", "assets-129", "sums-128", "sums-129", "name-128", "name-129",
		"wrong-schema", "sibling-role", "metadata", "missing", "duplicate", "reordered", "wrong-os", "wrong-arch", "wrong-id",
		"wrong-size", "wrong-archive", "wrong-source", "bad-member", "wrong-sum", "missing-cli-sum", "missing-cli-asset", "checksum-digest",
		"oversize-archive", "overflow", "numeric", "aliased", "duplicate-key", "extra", "trailing", "whitespace", "escaped-html",
	} {
		t.Run(name, func(t *testing.T) {
			var v operationV2
			must(t, json.Unmarshal(f.base.OperationBytes, &v))
			pass := false
			switch name {
			case "control":
				pass = true
			case "assets-128", "assets-129":
				pass = name == "assets-128"
				for len(v.Assets) < map[bool]int{true: 128, false: 129}[pass] {
					id := strconv.Itoa(1000 + len(v.Assets))
					filename := "z-" + id + ".txt"
					v.Assets = append(v.Assets, asset{id, filename, "1", v.Source + "/releases/download/" + v.Tag + "/" + filename, ""})
				}
			case "sums-128", "sums-129":
				pass = name == "sums-128"
				for len(v.Checksums) < map[bool]int{true: 128, false: 129}[pass] {
					v.Checksums = append(v.Checksums, checksum{"z-" + strconv.Itoa(1000+len(v.Checksums)), strings.Repeat("1", 64)})
				}
			case "name-128", "name-129":
				pass = name == "name-128"
				v.Checksums = append(v.Checksums, checksum{strings.Repeat("z", map[bool]int{true: 128, false: 129}[pass]), strings.Repeat("1", 64)})
			case "wrong-schema":
				v.Schema = "registry-sync-operation.v1"
			case "sibling-role":
				v.Artifact = "github"
			case "metadata":
				v.MetadataFile = "plugin.atlas.json"
			case "missing":
				v.Selected = v.Selected[:5]
			case "duplicate":
				v.Selected[1] = v.Selected[0]
			case "reordered":
				v.Selected[0], v.Selected[1] = v.Selected[1], v.Selected[0]
			case "wrong-os":
				v.Selected[0].OS = "linux"
			case "wrong-arch":
				v.Selected[0].Arch = "arm64"
			case "wrong-id":
				v.Selected[0].ID = "1"
			case "wrong-size":
				v.Selected[0].Size = "1"
			case "wrong-archive":
				v.Selected[0].ArchiveDigest = v.Assets[1].Digest
			case "wrong-source":
				v.Selected[0].SourceDigest = v.Assets[1].Digest
			case "bad-member":
				v.Selected[0].ManifestDigest = ""
			case "wrong-sum":
				v.Checksums[6].SHA256 = v.Checksums[0].SHA256
			case "missing-cli-sum":
				v.Checksums = v.Checksums[1:]
			case "missing-cli-asset":
				v.Assets = append(v.Assets[:1], v.Assets[2:]...)
			case "checksum-digest":
				v.Assets[0].Digest = ""
			case "oversize-archive":
				v.Assets[7].Size = "67108865"
				v.Selected[0].Size = v.Assets[7].Size
			case "overflow":
				v.Release.ID = "9223372036854775808"
			}
			raw := wire342V2(t, v)
			switch name {
			case "numeric":
				raw = semantic342Raw(t, raw, `"id":"101"`, `"id":101`)
			case "aliased":
				raw = semantic342Raw(t, raw, `"artifact":`, `"Artifact":`)
			case "duplicate-key":
				raw = semantic342Raw(t, raw, `"artifact":`, `"artifact":"workflow-plugin-github","artifact":`)
			case "extra":
				raw = semantic342Raw(t, raw, `"artifact":`, `"extra":true,"artifact":`)
			case "trailing":
				raw = append(raw, []byte("{}")...)
			case "whitespace":
				raw = append(raw, '\n')
			case "escaped-html":
				raw = semantic342Raw(t, raw, "main&fixture", `main\u0026fixture`)
			}
			// Rebind expected fields to exercise structural checks independently.
			review := f.review
			review.Expected = v
			_, err := decodeReviewedV2(raw, review)
			if (err == nil) != pass {
				t.Fatalf("accepted=%v, want %v", err == nil, pass)
			}
		})
	}
}

func TestReviewedV2ExplicitProductionPins(t *testing.T) {
	for _, name := range []string{"current-target", "next-target", "missing", "duplicate", "unknown", "wrong-generator", "wrong-binary", "wrong-base", "wrong-target", "wrong-source", "wrong-release", "other-plugin", "unsigned"} {
		t.Run(name, func(t *testing.T) {
			variant := "manifest-only"
			if name == "next-target" {
				variant = name
			}
			f := newTrial342V2(t, variant)
			p := reviewedV2Pins{Schema: "registry-sync-reviewed-v2-pins.v1", BaseCommit: f.in.base, Review: f.review}
			p.Review.Generator, p.Review.GeneratorSHA = templateGeneratorVersion, templateGeneratorSHA
			switch name {
			case "wrong-generator":
				p.Review.Generator = "v0.100.1"
			case "wrong-binary":
				p.Review.GeneratorSHA = digest([]byte("wrong"))
			case "wrong-base":
				p.BaseCommit = strings.Repeat("c", 40)
			case "wrong-target":
				p.Review.Expected.Tag = "v1.2.1"
			case "wrong-source":
				p.Review.SourceSHA = strings.Repeat("c", 40)
			case "wrong-release":
				p.Review.Expected.Release.ID = "102"
			case "other-plugin":
				f.in.plugin = "other"
			case "unsigned":
				p.Review.Verified = false
			}
			raw, err := json.Marshal(p)
			must(t, err)
			path := filepath.Join(t.TempDir(), "pins.json")
			switch name {
			case "duplicate":
				raw = append([]byte(`{"schema":"registry-sync-reviewed-v2-pins.v1",`), raw[1:]...)
			case "unknown":
				raw = append([]byte(`{"unknown":true,`), raw[1:]...)
			}
			if name != "missing" {
				put(t, path, raw)
			}
			r, err := createFromReviewedV2Pins(f.in, path)
			if name == "current-target" || name == "next-target" {
				must(t, err)
				if r.Generator != templateGeneratorVersion || r.GeneratorSHA != templateGeneratorSHA || r.Target != f.in.target {
					t.Fatal("wrong production generator or target binding")
				}
			} else {
				if err == nil || !reflect.DeepEqual(r, receipt{}) {
					t.Fatal("unapproved pins produced custody")
				}
				if _, err := os.Stat(f.in.out); !os.IsNotExist(err) {
					t.Fatal("unexpected receipt output")
				}
			}
		})
	}
}

func TestPrivateCatalogManifestPair(t *testing.T) {
	old := []byte(`{"name":"foo","type":"external","private":true,"license":"Proprietary","repository":"https://github.com/org/foo","version":"1.0.0","downloads":[]}`)
	next := []byte(`{"name":"foo","type":"external","private":true,"license":"Proprietary","repository":"https://github.com/org/foo","version":"1.0.1","downloads":[{"os":"linux","arch":"amd64"}]}`)
	if !privateCatalogManifestPair("foo", old, next) || !privateCatalogManifestPair("foo", old, old) {
		t.Fatal("private release-only update or no-op refused")
	}
	for _, mutate := range []struct{ from, to string }{
		{`"private":true`, `"private":false`},
		{`"private":true,`, ""},
		{`"private":true`, `"private":null`},
		{`"private":true`, `"Private":true`},
		{`"private":true`, `"private":true,"Private":false`},
		{`"license":"Proprietary"`, `"license":"MIT"`},
		{`"name":"foo"`, `"name":"other"`},
		{`"type":"external"`, `"type":"core"`},
		{`https://github.com/org/foo`, `https://github.com/org/bar`},
		{`"downloads":[{"os":"linux","arch":"amd64"}]`, `"downloads":null`},
	} {
		t.Run(mutate.to, func(t *testing.T) {
			bad := bytes.Replace(next, []byte(mutate.from), []byte(mutate.to), 1)
			if bytes.Equal(next, bad) || privateCatalogManifestPair("foo", old, bad) {
				t.Fatal("private catalog drift accepted")
			}
		})
	}
	public := bytes.Replace(old, []byte(`"private":true`), []byte(`"private":false`), 1)
	if privateCatalogManifestPair("foo", public, next) {
		t.Fatal("private profile accepts public predecessor")
	}
	aliasOld := bytes.Replace(old, []byte(`"name":"foo"`), []byte(`"name":"alias"`), 1)
	aliasNext := bytes.Replace(next, []byte(`"name":"foo"`), []byte(`"name":"alias"`), 1)
	if privateCatalogManifestPair("foo", aliasOld, aliasNext) {
		t.Fatal("matched foreign manifest names accepted for catalog foo")
	}
	if !privateCatalogManifestPair("alias", aliasOld, aliasNext) {
		t.Fatal("generic identity validation rejected exact selected name")
	}
}

func TestPrivateCatalogReceiptProfile(t *testing.T) {
	in, _ := fixture(t, false)
	if _, err := createWithCatalogProfile(in, nil, "private-public-source"); err == nil {
		t.Fatal("private profile accepted public fixture")
	}
	if _, err := createWithCatalogProfile(in, nil, "unknown"); err == nil {
		t.Fatal("unknown profile accepted")
	}
	if _, err := create(in); err != nil {
		t.Fatal("existing default receipt changed:", err)
	}
}

// Actual local Git custody of an independently supplied synthetic private
// manifest. No hosted/public source observation is implied by this fixture.
func TestPrivateCatalogExactNoChange(t *testing.T) {
	in, o := fixture(t, false)
	manifest := "plugins/foo/manifest.json"
	put(t, filepath.Join(in.root, manifest), []byte(`{"name":"foo","type":"external","private":true,"license":"Proprietary","version":"1.0.0","repository":"https://github.com/org/foo","downloads":[]}`))
	command(t, in.root, "add", manifest)
	command(t, in.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "private fixture")
	in.base = command(t, in.root, "rev-parse", "HEAD")
	o.BaseTree = command(t, in.root, "rev-parse", "HEAD^{tree}")
	o.ResultTree = o.BaseTree
	o.SourceSHA = in.base
	o.TagObjects[0].SHA = in.base
	writeOp(t, in, o)
	if _, err := create(in); err == nil {
		t.Fatal("default receipt accepted private catalog")
	}
	r, err := createWithCatalogProfile(in, nil, "private-public-source")
	must(t, err)
	if r.CatalogProfile != "private-public-source" || r.Status != "inert-no-change" || r.ResultTree != o.BaseTree || len(r.Files) != 0 {
		t.Fatal("private receipt profile or no-change custody differs")
	}
	var decoded receipt
	data, err := os.ReadFile(filepath.Join(in.out, "receipt.json"))
	must(t, err)
	if !strictSemanticRecord(data, &decoded, false) || !reflect.DeepEqual(r, decoded) {
		t.Fatal("private receipt wire did not bind exact profile")
	}
	// Assemble the independent expected receipt from fixture observations,
	// not the generated receipt. A detached semantic check must retain the
	// explicitly reviewed private profile and reject a rebound public one.
	operationRaw, err := os.ReadFile(in.report)
	must(t, err)
	baseRaw, err := os.ReadFile(filepath.Join(in.root, manifest))
	must(t, err)
	wf := command(t, in.root, "rev-parse", "HEAD:"+workflowPath)
	expected := receipt{
		Schema: "registry-sync-custody.v1", CatalogProfile: "private-public-source", Status: "inert-no-change",
		Repository: repoName, RepoID: repoID, OwnerID: ownerID, Workflow: in.workflow, WorkflowBlob: wf,
		RunID: in.run, Attempt: in.attempt, Event: in.event, Ref: in.ref, Base: in.base, BaseTree: o.BaseTree,
		Generator: generatorVersion, GeneratorSHA: "sha256:" + generatorSHA, Plugin: in.plugin, Target: in.target,
		OperationSHA: digest(operationRaw), OperationTree: o.ResultTree, ResultTree: o.BaseTree,
		DiffDigest: digest(nil), Files: []fileReceipt{},
	}
	approvedRaw, err := json.Marshal(expected)
	must(t, err)
	if !bytes.Equal(data, approvedRaw) {
		t.Fatal("private receipt differs from fixture pins")
	}
	plan := inertV1SemanticPlan{Receipt: expected, Operation: o, ReceiptSHA: digest(approvedRaw),
		Before: map[string][]byte{}, After: map[string][]byte{}, ApprovedManifest: baseRaw}
	envelope := inertV1EnvelopeReceipt{RunID: in.run, Attempt: in.attempt, WorkflowBlob: wf, BaseCommit: in.base, BaseTree: o.BaseTree}
	members := map[string][]byte{"receipt.json": data, "operation.json": operationRaw}
	got, err := verifyReviewedInertV1Semantic(plan, envelope, members)
	must(t, err)
	if got.CatalogProfile != "private-public-source" || len(got.Files) != 0 {
		t.Fatal("semantic private profile lost")
	}
	aliasPlan := plan
	aliasPlan.ApprovedManifest = bytes.Replace(baseRaw, []byte(`"name":"foo"`), []byte(`"name":"alias"`), 1)
	if _, err := verifyReviewedInertV1Semantic(aliasPlan, envelope, members); err == nil {
		t.Fatal("detached private receipt accepted matched alias name")
	}
	expected.CatalogProfile = ""
	without, err := json.Marshal(expected)
	must(t, err)
	plan.Receipt, plan.ReceiptSHA, members["receipt.json"] = expected, digest(without), without
	if _, err := verifyReviewedInertV1Semantic(plan, envelope, members); err == nil {
		t.Fatal("private manifest accepted after profile erased")
	}
	// Recommit the matched alias as the exact local predecessor/postimage;
	// all operation tree identities rebind, but the requested directory
	// identity is unchanged and therefore cannot authorize this alias.
	put(t, filepath.Join(in.root, manifest), aliasPlan.ApprovedManifest)
	command(t, in.root, "add", manifest)
	command(t, in.root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "alias fixture")
	in.base = command(t, in.root, "rev-parse", "HEAD")
	o.BaseTree = command(t, in.root, "rev-parse", "HEAD^{tree}")
	o.ResultTree, o.SourceSHA, o.TagObjects[0].SHA = o.BaseTree, in.base, in.base
	in.out = filepath.Join(filepath.Dir(in.out), "alias-out")
	writeOp(t, in, o)
	if _, err := createWithCatalogProfile(in, nil, "private-public-source"); err == nil {
		t.Fatal("local private receipt accepted matched alias name")
	}
	if _, err := os.Stat(in.out); !os.IsNotExist(err) {
		t.Fatal("alias refusal unexpectedly wrote output")
	}
}

func TestReviewedPrivateTemplateV2Custody(t *testing.T) {
	for _, variant := range []string{"private-manifest-only", "private-no-change"} {
		t.Run(variant, func(t *testing.T) {
			f := newTrial342V2(t, variant)
			got, err := createReviewedV2(f.in, f.review)
			must(t, err)
			if !reflect.DeepEqual(got, f.base.PlanReceipt) || got.CatalogProfile != privatePublicSourceProfile {
				t.Fatal("private reviewed custody mismatch")
			}
			for name, want := range f.base.Payload {
				actual, err := os.ReadFile(filepath.Join(f.in.out, name))
				must(t, err)
				if !bytes.Equal(actual, want) {
					t.Fatalf("private payload mismatch: %s", name)
				}
			}
			reviewed342Unchanged(t, f.base)
			plan := semantic342Plan(t, f.base)
			envelope, members := semantic342Payload(t, f.base, 0)
			detached, err := verifyReviewedInertV2Semantic(plan, f.review, envelope, members)
			must(t, err)
			if detached.CatalogProfile != privatePublicSourceProfile || detached.Plugin != f.in.plugin {
				t.Fatal("private detached custody mismatch")
			}
		})
	}
}

func TestReviewedPrivateTemplateV2RefusesReboundScope(t *testing.T) {
	for _, mode := range []string{"profile", "role", "stamp", "private", "license", "capabilities", "tree", "public-receipt", "wrong-public-generator"} {
		t.Run(mode, func(t *testing.T) {
			f := newTrial342V2(t, "private-manifest-only")
			v := f.review.Expected
			switch mode {
			case "profile":
				v.CatalogProfile = ""
			case "role":
				v.Plugin = "github"
			case "stamp":
				v.Selected[0].Name = "workflow-plugin-agent-darwin-amd64.tar.gz"
			case "private", "license", "capabilities":
				var old, next []byte
				old = f.review.BaseManifest
				next = f.review.ApprovedManifest
				if mode == "private" {
					next = bytes.Replace(next, []byte(`"private": true`), []byte(`"private": false`), 1)
				} else if mode == "license" {
					next = bytes.Replace(next, []byte("Proprietary"), []byte("MIT"), 1)
				} else {
					next = bytes.Replace(next, []byte("step.catalog"), []byte("step.foreign"), 1)
				}
				v.ManifestDigest = digest(next)
				f.review.Expected = v
				f.review.ApprovedManifest = next
				if f.review.matchesManifest(old, next) {
					t.Fatal("rebound private metadata drift admitted")
				}
				return
			case "tree":
				f.review.Trees[1] = bytes.Replace(f.review.Trees[1], []byte("workflow-plugin-agent"), []byte("workflow-plugin-other"), 1)
			case "public-receipt":
				if _, err := createWithCatalogProfile(f.in, &f.review, ""); err == nil {
					t.Fatal("private operation admitted with a public profile")
				}
				return
			case "wrong-public-generator":
				pins := reviewedV2Pins{Schema: "registry-sync-reviewed-v2-pins.v1", BaseCommit: f.in.base, Review: f.review}
				pins.Review.Generator, pins.Review.GeneratorSHA = templateGeneratorVersion, templateGeneratorSHA
				data, err := json.Marshal(pins)
				must(t, err)
				path := filepath.Join(t.TempDir(), "pins.json")
				put(t, path, data)
				if _, err := createFromReviewedV2PinsWithProfile(f.in, path, privatePublicSourceProfile); err == nil {
					t.Fatal("private template admitted the public generator pin")
				}
				return
			}
			f.review.Expected = v
			put(t, f.in.report, wire342V2(t, v))
			if got, err := createReviewedV2(f.in, f.review); err == nil || !reflect.DeepEqual(got, receipt{}) {
				t.Fatal("invalid private review produced custody")
			}
			if _, err := os.Stat(f.in.out); !os.IsNotExist(err) {
				t.Fatal("unexpected private custody output")
			}
		})
	}
}

func TestReviewedPrivateTemplateV2ProductionPins(t *testing.T) {
	for _, name := range []string{"exact", "no-change", "missing-profile", "public-profile", "unknown-profile", "wrong-generator", "wrong-binary", "wrong-base", "wrong-target", "wrong-plugin", "wrong-role", "wrong-profile", "unsigned"} {
		t.Run(name, func(t *testing.T) {
			variant := "private-manifest-only"
			if name == "no-change" {
				variant = "private-no-change"
			}
			f := newTrial342V2(t, variant)
			profile := privatePublicSourceProfile
			p := reviewedV2Pins{Schema: "registry-sync-reviewed-v2-pins.v1", BaseCommit: f.in.base, Review: f.review}
			p.Review.Generator, p.Review.GeneratorSHA = privateTemplateGeneratorVersion, privateTemplateGeneratorSHA
			switch name {
			case "missing-profile":
				profile = ""
			case "public-profile":
				profile = "public"
			case "unknown-profile":
				profile = "unknown"
			case "wrong-generator":
				p.Review.Generator = templateGeneratorVersion
			case "wrong-binary":
				p.Review.GeneratorSHA = templateGeneratorSHA
			case "wrong-base":
				p.BaseCommit = strings.Repeat("c", 40)
			case "wrong-target":
				p.Review.Expected.Tag = "v1.2.1"
			case "wrong-plugin":
				f.in.plugin = "github"
			case "wrong-role":
				p.Review.Expected.Artifact = "workflow-plugin-other"
			case "wrong-profile":
				p.Review.Expected.CatalogProfile = ""
			case "unsigned":
				p.Review.Verified = false
			}
			raw, err := json.Marshal(p)
			must(t, err)
			path := filepath.Join(t.TempDir(), "pins.json")
			put(t, path, raw)
			got, err := createFromReviewedV2PinsWithProfile(f.in, path, profile)
			if name == "exact" || name == "no-change" {
				must(t, err)
				if got.Generator != privateTemplateGeneratorVersion || got.GeneratorSHA != privateTemplateGeneratorSHA || got.CatalogProfile != privatePublicSourceProfile || got.Plugin != f.in.plugin || got.Target != f.in.target {
					t.Fatal("wrong production private generator, profile or identity")
				}
			} else {
				if err == nil || !reflect.DeepEqual(got, receipt{}) {
					t.Fatal("unapproved private pins produced custody")
				}
				if _, err := os.Stat(f.in.out); !os.IsNotExist(err) {
					t.Fatal("unexpected private output")
				}
			}
		})
	}
}
