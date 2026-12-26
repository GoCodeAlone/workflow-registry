package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
