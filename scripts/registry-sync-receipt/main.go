// registry-sync-receipt wraps the existing wfctl operation report with an
// exact local Git delta. It has no credentials, network or mutation client.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	repoID           = "1163950497"
	ownerID          = "66024440"
	repoName         = "GoCodeAlone/workflow-registry"
	workflowPath     = ".github/workflows/sync-registry-manifests.yml"
	generatorVersion = "v0.95.1"
	generatorSHA     = "0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c"
	limit            = 1 << 20
)

var (
	oidRE     = regexp.MustCompile("^[0-9a-f]{40}$")
	shaRE     = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
	pluginRE  = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}$")
	versionRE = regexp.MustCompile("^v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$")
	decimalRE = regexp.MustCompile("^[1-9][0-9]{0,19}$")
)

type operation struct {
	Schema       string      `json:"schema"`
	Plugin       string      `json:"plugin"`
	Repository   string      `json:"repository"`
	Source       string      `json:"source"`
	OldVersion   string      `json:"old_version"`
	NewVersion   string      `json:"new_version"`
	Tag          string      `json:"tag"`
	TagObjects   []tagObject `json:"tag_objects"`
	SourceSHA    string      `json:"source_sha"`
	SourceDigest string      `json:"source_digest"`
	Release      struct {
		ID              string `json:"id"`
		TagName         string `json:"tag_name"`
		TargetCommitish string `json:"target_commitish"`
		Immutable       bool   `json:"immutable"`
	} `json:"release"`
	Assets          []asset    `json:"assets"`
	Checksums       []checksum `json:"checksums"`
	ChecksumsDigest string     `json:"checksums_digest"`
	ChangedPaths    []string   `json:"changed_paths"`
	BaseTree        string     `json:"base_tree"`
	ResultTree      string     `json:"result_tree"`
	DiffDigest      string     `json:"diff_digest"`
}
type tagObject struct {
	Type string `json:"type"`
	SHA  string `json:"sha"`
}
type asset struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   string `json:"size"`
	URL    string `json:"url"`
	Digest string `json:"digest"`
}
type checksum struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}
type fileReceipt struct {
	Path   string `json:"path"`
	Before string `json:"before_blob"`
	After  string `json:"after_blob"`
	SHA256 string `json:"sha256"`
	Size   int    `json:"size"`
}
type receipt struct {
	Schema         string        `json:"schema"`
	CatalogProfile string        `json:"catalog_profile,omitempty"`
	Status         string        `json:"status"`
	Repository     string        `json:"repository"`
	RepoID         string        `json:"repository_id"`
	OwnerID        string        `json:"repository_owner_id"`
	Workflow       string        `json:"workflow_ref"`
	WorkflowBlob   string        `json:"workflow_blob"`
	RunID          string        `json:"run_id"`
	Attempt        string        `json:"run_attempt"`
	Event          string        `json:"event"`
	Ref            string        `json:"ref"`
	Base           string        `json:"base_commit"`
	BaseTree       string        `json:"base_tree"`
	Generator      string        `json:"generator_version"`
	GeneratorSHA   string        `json:"generator_sha256"`
	Plugin         string        `json:"plugin"`
	Target         string        `json:"target_version"`
	OperationSHA   string        `json:"operation_sha256"`
	OperationTree  string        `json:"operation_tree"`
	ResultTree     string        `json:"result_tree"`
	DiffDigest     string        `json:"diff_digest"`
	Files          []fileReceipt `json:"files"`
}
type input struct {
	root, report, out, plugin, target, base, run, attempt, repo, repoID, ownerID, ref, event, workflow string
}

func digest(data []byte) string {
	v := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(v[:])
}

func readBounded(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("missing/nonregular/oversize input")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open input")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit || int64(len(data)) != st.Size() {
		return nil, errors.New("input changed or oversized")
	}
	return data, nil
}

// Reject duplicate keys at every nesting level (encoding/json otherwise
// accepts duplicates), trailing data and non-string numbers. The wfctl report
// schema uses string-valued exact IDs/sizes.
func checkJSON(data []byte) error { return checkJSONShape(data, true) }

// json.Unmarshal matches struct keys by Unicode simple folding. Use the same
// equivalence class for duplicate detection, without mutating the original key.
func foldKey(key string) string {
	var normalized strings.Builder
	for _, r := range key {
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < smallest {
				smallest = next
			}
		}
		normalized.WriteRune(smallest)
	}
	return normalized.String()
}
func checkJSONShape(data []byte, operation bool) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var read func(int) error
	read = func(depth int) error {
		if depth > 32 {
			return errors.New("JSON too deep")
		}
		t, e := d.Token()
		if e != nil {
			return e
		}
		switch v := t.(type) {
		case json.Delim:
			switch v {
			case '{':
				keys := map[string]bool{}
				for d.More() {
					k, e := d.Token()
					key, ok := k.(string)
					if e != nil || !ok {
						return errors.New("invalid object key")
					}
					folded := foldKey(key)
					if keys[folded] {
						return errors.New("duplicate or invalid key")
					}
					keys[folded] = true
					if operation {
						for _, c := range key {
							if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
								return errors.New("noncanonical operation key")
							}
						}
					}
					if e = read(depth + 1); e != nil {
						return e
					}
				}
			case '[':
				for d.More() {
					if e = read(depth + 1); e != nil {
						return e
					}
				}
			default:
				return errors.New("invalid delimiter")
			}
			end, e := d.Token()
			if e != nil || (v == '{' && end != json.Delim('}')) || (v == '[' && end != json.Delim(']')) {
				return errors.New("invalid JSON close")
			}
		case json.Number:
			if operation {
				return errors.New("numeric report field")
			}
		}
		return nil
	}
	if err := read(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

// Validate the exact known nested schema, not remote release authority.
func validOperationEvidence(o operation) bool {
	if len(o.TagObjects) == 0 || len(o.TagObjects) > 9 || len(o.Assets) == 0 || len(o.Assets) > 128 || len(o.Checksums) == 0 || len(o.Checksums) > 128 || o.Release.TargetCommitish == "" || len(o.Release.TargetCommitish) > 256 || !versionRE.MatchString("v"+o.OldVersion) {
		return false
	}
	for i, t := range o.TagObjects {
		typ := "tag"
		if i == len(o.TagObjects)-1 {
			typ = "commit"
		}
		if t.Type != typ || !oidRE.MatchString(t.SHA) {
			return false
		}
	}
	if o.TagObjects[len(o.TagObjects)-1].SHA != o.SourceSHA {
		return false
	}
	sums := map[string]string{}
	ids := map[string]bool{}
	for i, c := range o.Checksums {
		if !pluginRE.MatchString(c.Name) || !shaRE.MatchString("sha256:"+c.SHA256) || (i > 0 && o.Checksums[i-1].Name >= c.Name) {
			return false
		}
		sums[c.Name] = "sha256:" + c.SHA256
	}
	haveChecksums := false
	for i, a := range o.Assets {
		u, e := url.Parse(a.URL)
		if e != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "/"+o.Repository+"/releases/download/"+o.Tag+"/"+a.Name || !pluginRE.MatchString(a.Name) || !decimalRE.MatchString(a.ID) || ids[a.ID] || !decimalRE.MatchString(a.Size) || (i > 0 && o.Assets[i-1].Name >= a.Name) || (a.Digest != "" && !shaRE.MatchString(a.Digest)) {
			return false
		}
		ids[a.ID] = true
		if a.Name == "checksums.txt" {
			haveChecksums = true
			if a.Digest != "" && a.Digest != o.ChecksumsDigest {
				return false
			}
		}
		if expected, ok := sums[a.Name]; ok && a.Digest != "" && a.Digest != expected {
			return false
		}
	}
	return haveChecksums
}

type projection struct{ Version, Repository, Source string }

// Registry manifests may legitimately contain numbers in nested schemas and
// config. Reject ambiguous keys throughout, then read the projection with
// exactly case-sensitive names, never struct-field case alias matching.
func manifestProjection(data []byte) (projection, error) {
	var p projection
	if err := checkJSONShape(data, false); err != nil {
		return p, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return p, errors.New("invalid manifest object")
	}
	for k := range fields {
		for _, expected := range []string{"version", "repository", "source"} {
			if k != expected && foldKey(k) == foldKey(expected) {
				return p, errors.New("noncanonical manifest projection key")
			}
		}
	}
	for key, dest := range map[string]*string{"version": &p.Version, "repository": &p.Repository, "source": &p.Source} {
		raw, exists := fields[key]
		if !exists {
			continue
		}
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, dest) != nil {
			return p, errors.New("invalid manifest projection field")
		}
	}
	if p.Version == "" || (p.Repository == "" && p.Source == "") {
		return p, errors.New("incomplete manifest projection")
	}
	return p, nil
}

// Catalog privacy is a distribution rule, not source repository visibility.
func catalogPrivateFlag(raw []byte) (bool, bool) {
	v, err := semanticJSON(raw, false)
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		return false, false
	}
	for k := range m {
		if k != "private" && strings.EqualFold(k, "private") {
			return false, false
		}
	}
	value, found := m["private"]
	if !found {
		return false, true
	}
	private, ok := value.(bool)
	return private, ok
}

func catalogProfileMatches(profile, plugin string, before, after []byte) bool {
	if profile == privatePublicSourceProfile {
		return privateCatalogManifestPair(plugin, before, after)
	}
	old, oldOK := catalogPrivateFlag(before)
	next, nextOK := catalogPrivateFlag(after)
	return profile == "" && oldOK && nextOK && !old && !next
}

// An exact private release update may change only its version and downloads.
// All other semantic fields, including license, capabilities and source,
// must be retained. No public/private reclassification is authorized.
func privateCatalogManifestPair(plugin string, before, after []byte) bool {
	read := func(raw []byte) (map[string]any, bool) {
		v, err := semanticJSON(raw, false)
		m, ok := v.(map[string]any)
		if err != nil || !ok {
			return nil, false
		}
		for key := range m {
			for _, expected := range []string{"name", "type", "private", "license", "repository", "source", "version", "downloads"} {
				if key != expected && strings.EqualFold(key, expected) {
					return nil, false
				}
			}
		}
		name, nameOK := m["name"].(string)
		license, licenseOK := m["license"].(string)
		version, versionOK := m["version"].(string)
		_, downloadsOK := m["downloads"].([]any)
		if !nameOK || name != plugin || !pluginRE.MatchString(name) || !licenseOK || license == "" ||
			!versionOK || !versionRE.MatchString("v"+version) || !downloadsOK ||
			m["type"] != "external" || m["private"] != true {
			return nil, false
		}
		delete(m, "version")
		delete(m, "downloads")
		return m, true
	}
	old, oldOK := read(before)
	next, nextOK := read(after)
	return oldOK && nextOK && reflect.DeepEqual(old, next)
}

func gitEnvironment(path string, index string) []string {
	env := []string{"PATH=" + path, "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0"}
	if index != "" {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	return env
}
func git(root, index string, body []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root, "--literal-pathspecs"}, args...)...)
	cmd.Env = gitEnvironment(os.Getenv("PATH"), index)
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("local Git %s failed", args[0])
	}
	return out, nil
}
func stringGit(root, index string, args ...string) (string, error) {
	b, e := git(root, index, nil, args...)
	return strings.TrimSpace(string(b)), e
}
func gitDiff(root, a, b string) ([]byte, error) {
	return git(root, "", nil, "diff-tree", "--no-commit-id", "-r", "-p", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", a, b, "--")
}
func exactPath(root, rel string) error {
	p := root
	for _, component := range strings.Split(rel, "/") {
		p = filepath.Join(p, component)
		st, e := os.Lstat(p)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe input component")
		}
	}
	return nil
}
func create(in input) (receipt, error) {
	return createWithReview(in, nil)
}

// Inert only. The existing positional entry cannot select this path.
func createReviewedV2(in input, review reviewedV2) (receipt, error) {
	return createWithCatalogProfile(in, &review, review.Expected.CatalogProfile)
}

func createWithReview(in input, review *reviewedV2) (receipt, error) {
	return createWithCatalogProfile(in, review, "")
}

const privatePublicSourceProfile = "private-public-source"

// The private profile is explicit and only changes distribution custody.
// Public source visibility and signed tag/source are observed by the owning
// workflow; this local verifier does not manufacture remote authority.
func createWithCatalogProfile(in input, review *reviewedV2, profile string) (receipt, error) {
	if profile == "public" {
		profile = ""
	}
	if (profile != "" && profile != privatePublicSourceProfile) || (review != nil && profile != review.Expected.CatalogProfile) {
		return receipt{}, errors.New("invalid catalog profile")
	}
	r := receipt{Files: []fileReceipt{}}
	fail := func(reason string) (receipt, error) { return receipt{}, errors.New(reason) }
	if in.repo != repoName || in.repoID != repoID || in.ownerID != ownerID || in.ref != "refs/heads/main" || in.event != "workflow_dispatch" || in.workflow != repoName+"/"+workflowPath+"@refs/heads/main" || !oidRE.MatchString(in.base) || !decimalRE.MatchString(in.run) || !decimalRE.MatchString(in.attempt) || !pluginRE.MatchString(in.plugin) || !versionRE.MatchString(in.target) {
		return fail("invalid exact source or event binding")
	}
	head, e := stringGit(in.root, "", "rev-parse", "HEAD")
	if e != nil || head != in.base {
		return fail("base commit mismatch")
	}
	tree, e := stringGit(in.root, "", "rev-parse", "HEAD^{tree}")
	if e != nil || !oidRE.MatchString(tree) {
		return fail("base tree unavailable")
	}
	wf, e := stringGit(in.root, "", "rev-parse", "HEAD:"+workflowPath)
	if e != nil || !oidRE.MatchString(wf) {
		return fail("workflow blob unavailable")
	}
	rootAbs, e := filepath.Abs(in.root)
	if e != nil {
		return fail("invalid checkout path")
	}
	rootAbs, e = filepath.EvalSymlinks(rootAbs)
	if e != nil {
		return fail("invalid checkout path")
	}
	for _, p := range []string{in.report, in.out} {
		abs, e := filepath.Abs(p)
		if e != nil {
			return fail("invalid custody path")
		}
		parent, e := filepath.EvalSymlinks(filepath.Dir(abs))
		if e != nil {
			return fail("invalid custody parent")
		}
		rel, e := filepath.Rel(rootAbs, filepath.Join(parent, filepath.Base(abs)))
		if e != nil || filepath.IsLocal(rel) {
			return fail("custody path inside checkout")
		}
	}
	if _, e := git(in.root, "", nil, "diff", "--cached", "--quiet", "HEAD", "--"); e != nil {
		return fail("unexpected staged checkout changes")
	}
	raw, e := readBounded(in.report)
	if e != nil || checkJSON(raw) != nil {
		return fail("invalid operation report")
	}
	var o operation
	if review != nil {
		o, e = decodeReviewedV2(raw, *review)
		if e != nil || !review.matchesBase(tree) {
			return fail("unapproved operation or base")
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if e = dec.Decode(&o); e != nil {
			return fail("unrecognized operation report")
		}
	}
	manifest := "plugins/" + in.plugin + "/manifest.json"
	if !validOperationEvidence(o) {
		return fail("invalid operation evidence shape")
	}

	if (review == nil && o.Schema != "registry-sync-operation.v1") || o.Plugin != in.plugin || o.Tag != in.target || o.NewVersion != strings.TrimPrefix(in.target, "v") || o.Release.TagName != in.target || !o.Release.Immutable || !decimalRE.MatchString(o.Release.ID) || o.BaseTree != tree || !oidRE.MatchString(o.ResultTree) || !oidRE.MatchString(o.SourceSHA) || !shaRE.MatchString(o.SourceDigest) || !shaRE.MatchString(o.ChecksumsDigest) || !shaRE.MatchString(o.DiffDigest) || o.ChangedPaths == nil || len(o.ChangedPaths) > 1 || (len(o.ChangedPaths) == 1 && o.ChangedPaths[0] != manifest) {
		return fail("operation bindings mismatch")
	}
	// This is a custody envelope for the pinned wfctl report, NOT an
	// independent proof of upstream release identity or eligibility.
	for _, a := range [][]string{{"diff", "--name-only", "-z", "--no-renames", "HEAD", "--"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
		b, e := git(in.root, "", nil, a...)
		if e != nil {
			return fail("cannot enumerate changes")
		}
		for _, p := range strings.Split(string(b), "\x00") {
			if p != "" && p != manifest && p != "README.md" {
				return fail("out-of-scope checkout difference")
			}
		}
	}
	temp, e := os.MkdirTemp("", "registry-receipt-index-")
	if e != nil {
		return fail("cannot create private index")
	}
	defer os.RemoveAll(temp)
	idx := filepath.Join(temp, "index")
	if _, e = git(in.root, idx, nil, "read-tree", "HEAD"); e != nil {
		return fail("cannot initialize private index")
	}
	payload := map[string][]byte{}
	for _, p := range []string{manifest, "README.md"} {
		if exactPath(in.root, p) != nil {
			return fail("missing or unsafe changed path")
		}
		info, e := os.Lstat(filepath.Join(in.root, p))
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 {
			return fail("nonregular or executable file")
		}
		b, e := readBounded(filepath.Join(in.root, p))
		if e != nil {
			return fail("invalid file bytes")
		}
		before, e := stringGit(in.root, "", "ls-tree", "HEAD", "--", p)
		fields := strings.Fields(before)
		if e != nil || len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || !oidRE.MatchString(fields[2]) || fields[3] != p {
			return fail("expected existing regular base file")
		}
		newBlob, e := git(in.root, idx, b, "hash-object", "-w", "--stdin")
		after := strings.TrimSpace(string(newBlob))
		if e != nil || !oidRE.MatchString(after) {
			return fail("blob hash failure")
		}
		if after != fields[2] {
			if _, e = git(in.root, idx, nil, "update-index", "--cacheinfo", "100644,"+after+","+p); e != nil {
				return fail("private index update failed")
			}
			r.Files = append(r.Files, fileReceipt{p, fields[2], after, digest(b), len(b)})
			name := "README.md"
			if p == manifest {
				name = "manifest.json"
			}
			payload[name] = b
		}
		if p == manifest {
			baseData, e := git(in.root, "", nil, "show", "HEAD:"+manifest)
			if e != nil || len(baseData) > limit {
				return fail("base manifest unavailable")
			}
			if review != nil && !review.matchesManifest(baseData, b) {
				return fail("unapproved registry manifest")
			}
			if !catalogProfileMatches(profile, in.plugin, baseData, b) {
				return fail("catalog distribution or metadata drift")
			}
			old, oldErr := manifestProjection(baseData)
			new, newErr := manifestProjection(b)
			if oldErr != nil || newErr != nil || old.Version != o.OldVersion || new.Version != o.NewVersion || old.Repository != new.Repository || old.Source != new.Source {
				return fail("manifest release binding mismatch")
			}

			repository := old.Repository
			if repository == "" {
				repository = old.Source
			}
			if repository != o.Source || strings.TrimSuffix(strings.TrimPrefix(repository, "https://github.com/"), ".git") != o.Repository {
				return fail("manifest source mismatch")
			}
			opTree, e := stringGit(in.root, idx, "write-tree")
			if e != nil || opTree != o.ResultTree || (after != fields[2]) != (len(o.ChangedPaths) == 1) {
				return fail("operation tree differs from actual manifest")
			}
			diff, e := gitDiff(in.root, tree, opTree)
			if e != nil || digest(diff) != o.DiffDigest {
				return fail("operation diff digest mismatch")
			}
		}
	}
	// A no-op release cannot independently propose unrelated README drift.
	if len(o.ChangedPaths) == 0 && len(r.Files) > 0 {
		return fail("unexpected README-only drift")
	}
	result, e := stringGit(in.root, idx, "write-tree")
	if e != nil {
		return fail("result tree failure")
	}
	diff, e := gitDiff(in.root, tree, result)
	if e != nil {
		return fail("result diff failure")
	}
	slices.SortFunc(r.Files, func(a, b fileReceipt) int { return strings.Compare(a.Path, b.Path) })
	r.Schema = "registry-sync-custody.v1"
	r.CatalogProfile = profile
	r.Status = "inert-proposal"
	if len(r.Files) == 0 {
		r.Status = "inert-no-change"
	}
	r.Repository = in.repo
	r.RepoID = in.repoID
	r.OwnerID = in.ownerID
	r.Workflow = in.workflow
	r.WorkflowBlob = wf
	r.RunID = in.run
	r.Attempt = in.attempt
	r.Event = in.event
	r.Ref = in.ref
	r.Base = in.base
	r.BaseTree = tree
	r.Generator = generatorVersion
	r.GeneratorSHA = "sha256:" + generatorSHA
	if review != nil {
		r.Generator, r.GeneratorSHA = review.Generator, review.GeneratorSHA
	}
	r.Plugin = in.plugin
	r.Target = in.target
	r.OperationSHA = digest(raw)
	r.OperationTree = o.ResultTree
	r.ResultTree = result
	r.DiffDigest = digest(diff)
	if e = os.Mkdir(in.out, 0700); e != nil {
		return fail("output must be a fresh directory")
	}
	// Only these fixed files are emitted; do not place it in the checkout.
	if e = os.WriteFile(filepath.Join(in.out, "operation.json"), raw, 0600); e != nil {
		return fail("operation output failed")
	}
	for name, b := range payload {
		if e = os.WriteFile(filepath.Join(in.out, name), b, 0600); e != nil {
			return fail("file output failed")
		}
	}
	encoded, e := json.Marshal(r)
	if e != nil {
		return fail("receipt encoding failed")
	}
	if e = os.WriteFile(filepath.Join(in.out, "receipt.json"), encoded, 0600); e != nil {
		return fail("receipt output failed")
	}
	return r, nil
}
func main() {
	if len(os.Args) != 6 && len(os.Args) != 7 {
		fmt.Fprintln(os.Stderr, "usage: registry-sync-receipt <checkout> <operation.json> <fresh-output> <plugin> <target-version> [independent-reviewed-v2-pins.json]")
		os.Exit(2)
	}
	in := input{os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Getenv("GITHUB_SHA"), os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT"), os.Getenv("GITHUB_REPOSITORY"), os.Getenv("GITHUB_REPOSITORY_ID"), os.Getenv("GITHUB_REPOSITORY_OWNER_ID"), os.Getenv("GITHUB_REF"), os.Getenv("GITHUB_EVENT_NAME"), os.Getenv("GITHUB_WORKFLOW_REF")}
	var e error
	profile := os.Getenv("REGISTRY_CATALOG_PROFILE")
	if len(os.Args) == 7 {
		_, e = createFromReviewedV2PinsWithProfile(in, os.Args[6], profile)
	} else {
		_, e = createWithCatalogProfile(in, nil, profile)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "registry custody: "+e.Error())
		os.Exit(1)
	}
}

// This is the signed Workflow #1321 operation wire shape, not a new
// custody envelope. The selected member digests describe stamped archive
// members. The outer manifest digest covers the exact Registry postimage.
type operationV2 struct {
	operation
	Artifact       string        `json:"artifact"`
	MetadataFile   string        `json:"metadata_file"`
	Selected       []selectionV2 `json:"selected"`
	CatalogProfile string        `json:"catalog_profile,omitempty"`
	ManifestDigest string        `json:"manifest_digest"`
}

type selectionV2 struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	Size           string `json:"size"`
	ArchiveDigest  string `json:"archive_digest"`
	SourceDigest   string `json:"source_digest"`
	ManifestDigest string `json:"manifest_digest"`
}

const (
	v2Repo = "GoCodeAlone/workflow-plugin-github"
)

// The registered role is closed and matches the Workflow owner operation.
// Existing public GitHub role retains its original unversioned archive names.
// The versioned private-catalog role has no standalone CLI archive.
type templateV2Role struct {
	plugin, repo, artifact, profile string
	versioned                       bool
}

func (v operationV2) registeredRole() (templateV2Role, bool) {
	var role templateV2Role
	switch v.Plugin {
	case "github":
		role = templateV2Role{plugin: "github", repo: v2Repo, artifact: "workflow-plugin-github"}
	case "workflow-plugin-agent":
		role = templateV2Role{plugin: "workflow-plugin-agent", repo: "GoCodeAlone/workflow-plugin-agent", artifact: "workflow-plugin-agent", profile: privatePublicSourceProfile, versioned: true}
	default:
		return role, false
	}
	return role, v.Repository == role.repo && v.Source == "https://github.com/"+role.repo &&
		v.Artifact == role.artifact && v.MetadataFile == "plugin.json" && v.CatalogProfile == role.profile
}

func (r templateV2Role) origin() string {
	return "https://github.com/" + r.repo
}

func (r templateV2Role) archiveName(version, goos, arch string) string {
	if r.versioned {
		return r.artifact + "_" + version + "_" + goos + "_" + arch + ".tar.gz"
	}
	return r.artifact + "-" + goos + "-" + arch + ".tar.gz"
}

// Trusted inputs supplied independently of the candidate. The reviewer
// pins a qualified generator, signed peeled commit observation, complete
// release and selected evidence, and actual base and approved bytes. The
// report itself does not attest a signature. Production requires explicit
// independent reviewed pins; the unreviewed candidate never supplies them.
type reviewedV2 struct {
	Generator        string      `json:"generator"`
	GeneratorSHA     string      `json:"generator_sha256"`
	SourceSHA        string      `json:"source_sha"`
	Verified         bool        `json:"verified"`
	Reason           string      `json:"reason"`
	Expected         operationV2 `json:"expected"`
	BaseTree         string      `json:"base_tree"`
	BaseBlob         string      `json:"base_blob"`
	Trees            [3][]byte   `json:"trees"` // raw root, plugins and exact registered catalog
	BaseManifest     []byte      `json:"base_manifest"`
	ApprovedManifest []byte      `json:"approved_manifest"`
}

const templateGeneratorVersion = "v0.100.0"
const templateGeneratorSHA = "sha256:4b853391c744a652f71386d47a4ca47603fb376b990f50c2a5c13da54a63e3a4"

const privateTemplateGeneratorVersion = "v0.101.2"
const privateTemplateGeneratorSHA = "sha256:b056b9eb1f8a0f75dca7f8037e5337c81fc806281e9da235544251d929afdead"

type reviewedV2Pins struct {
	Schema     string     `json:"schema"`
	BaseCommit string     `json:"base_commit"`
	Review     reviewedV2 `json:"review"`
}

// Only the independently reviewed workflow input may supply authority.
// Neither the operation report nor candidate archive is a pin source.
func createFromReviewedV2Pins(in input, path string) (receipt, error) {
	return createFromReviewedV2PinsWithProfile(in, path, "")
}

func createFromReviewedV2PinsWithProfile(in input, path, profile string) (receipt, error) {
	if profile == "public" {
		profile = ""
	}
	var p reviewedV2Pins
	raw, err := readBounded(path)
	if err != nil || !strictSemanticRecord(raw, &p, true) ||
		p.Schema != "registry-sync-reviewed-v2-pins.v1" || p.BaseCommit != in.base ||
		p.Review.Expected.Plugin != in.plugin || p.Review.Expected.Tag != in.target ||
		p.Review.Expected.CatalogProfile != profile {
		return receipt{}, errors.New("invalid independent reviewed v2 pins")
	}
	role, registered := p.Review.Expected.registeredRole()
	if !registered {
		return receipt{}, errors.New("invalid independent reviewed v2 pins")
	}
	version, sha := templateGeneratorVersion, templateGeneratorSHA
	if role.profile == privatePublicSourceProfile {
		version, sha = privateTemplateGeneratorVersion, privateTemplateGeneratorSHA
	}
	if p.Review.Generator != version || p.Review.GeneratorSHA != sha {
		return receipt{}, errors.New("invalid independent reviewed v2 pins")
	}
	return createReviewedV2(in, p.Review)
}

func decodeReviewedV2(raw []byte, review reviewedV2) (operation, error) {
	var v operationV2
	invalid := errors.New("unapproved v2 operation")
	if !strictSemanticRecord(raw, &v, true) || v.Schema != "registry-sync-operation.v2" ||
		!validOperationEvidence(v.operation) || v.ChangedPaths == nil || !reflect.DeepEqual(v, review.Expected) {
		return operation{}, invalid
	}
	// Strict shape above rejects numbers, aliases and unknown/missing keys.
	// Re-encode the JSON value (sorted map keys), not Go struct order.
	value, err := semanticJSON(raw, true)
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err != nil || encoder.Encode(value) != nil || !bytes.Equal(bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), raw) {
		return operation{}, invalid
	}
	_, registered := v.registeredRole()
	if !registered || !versionRE.MatchString(review.Generator) || review.Generator == generatorVersion ||
		!shaRE.MatchString(review.GeneratorSHA) || review.GeneratorSHA == "sha256:"+generatorSHA ||
		!review.Verified || review.Reason != "valid" || review.SourceSHA != v.SourceSHA ||
		!versionRE.MatchString(v.Tag) || v.Tag == "v0.0.0" ||
		v.BaseTree != review.BaseTree || !shaRE.MatchString(v.ManifestDigest) || !v.validSelection() {
		return operation{}, invalid
	}
	return v.operation, nil
}

var platformV2 = regexp.MustCompile(`[-_](darwin|linux|windows)[-_](amd64|arm64|386)(\.tar\.gz|\.tgz)?$`)

func positiveV2(s string) bool {
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == s
}

// Called only after validOperationEvidence has checked the Registry's
// independent 128-entry bounds, tag chain, ordering and unique IDs.
func (v operationV2) validSelection() bool {
	role, registered := v.registeredRole()
	if !registered || len(v.Selected) != 6 || !positiveV2(v.Release.ID) {
		return false
	}
	sums := make(map[string]string)
	for _, c := range v.Checksums {
		sums[c.Name] = "sha256:" + c.SHA256
	}
	assets := make(map[string]asset)
	seen := make(map[string]bool)
	for _, a := range v.Assets {
		key := strings.ToLower(a.Name)
		if seen[key] || !positiveV2(a.ID) || !positiveV2(a.Size) ||
			a.URL != role.origin()+"/releases/download/"+v.Tag+"/"+a.Name ||
			(platformV2.MatchString(a.Name) && sums[a.Name] == "") {
			return false
		}
		seen[key] = true
		assets[a.Name] = a
	}
	checks := assets["checksums.txt"]
	size, err := strconv.ParseInt(checks.Size, 10, 64)
	if err != nil || size > limit || checks.Digest != v.ChecksumsDigest {
		return false
	}
	for i, platform := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		// The public GitHub release has six standalone CLI siblings.
		// Their metadata and sums remain required, but never selected.
		if !role.versioned {
			if _, ok := assets["github-"+platform+".tar.gz"]; !ok {
				return false
			}
		}
		goos, arch, _ := strings.Cut(platform, "-")
		name := role.archiveName(v.NewVersion, goos, arch)
		p, a := v.Selected[i], assets[name]
		size, err := strconv.ParseInt(a.Size, 10, 64)
		if err != nil || size > 64<<20 || p.Name != name || p.OS != goos || p.Arch != arch ||
			p.ID != a.ID || p.Size != a.Size || p.SourceDigest != v.SourceDigest ||
			p.ArchiveDigest != a.Digest || p.ArchiveDigest != sums[name] || !shaRE.MatchString(p.ManifestDigest) {
			return false
		}
	}
	return true
}

func validManifestValueV2(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == "" || strings.IndexFunc(key, func(r rune) bool { return r < 32 || r > 126 }) >= 0 || !validManifestValueV2(child) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !validManifestValueV2(child) {
				return false
			}
		}
	case string:
		return !strings.ContainsRune(v, utf8.RuneError)
	}
	return true
}

func manifestV2ForRole(raw []byte, role templateV2Role) (map[string]any, bool) {
	value, err := semanticJSON(raw, false)
	m, ok := value.(map[string]any)
	if err != nil || !ok || !validManifestValueV2(m) || m["name"] != role.plugin || m["type"] != "external" || m["repository"] != role.origin() {
		return nil, false
	}
	for key := range m {
		switch strings.ToLower(key) {
		case "name", "version", "repository", "source", "downloads", "type", "private":
			if key != strings.ToLower(key) {
				return nil, false
			}
		}
	}
	private, exists := m["private"]
	if role.profile == privatePublicSourceProfile {
		license, ok := m["license"].(string)
		if !exists || private != true || !ok || license == "" {
			return nil, false
		}
	} else if exists && private != false {
		return nil, false
	}
	// Both fields exist in the reviewed catalog. The secondary spelling
	// may differ from repository but must identify the same exact source.
	s, ok := m["source"].(string)
	switch strings.TrimSuffix(s, ".git") {
	case role.origin(), "github.com/" + role.repo, role.repo:
		return m, ok
	default:
		return nil, false
	}
}

func (p reviewedV2) matchesManifest(before, after []byte) bool {
	v := p.Expected
	role, registered := v.registeredRole()
	if !registered || !bytes.Equal(before, p.BaseManifest) || !bytes.Equal(after, p.ApprovedManifest) ||
		len(v.Selected) != 6 || digest(after) != v.ManifestDigest {
		return false
	}
	old, ok := manifestV2ForRole(before, role)
	if !ok || old["version"] != v.OldVersion {
		return false
	}
	m, ok := manifestV2ForRole(after, role)
	if !ok || m["version"] != v.NewVersion || m["source"] != old["source"] ||
		!catalogProfileMatches(role.profile, role.plugin, before, after) {
		return false
	}
	pretty, err := json.MarshalIndent(m, "", "  ")
	rows, ok := m["downloads"].([]any)
	if err != nil || !bytes.Equal(append(pretty, '\n'), after) || !ok || len(rows) != 6 {
		return false
	}
	for i, row := range rows {
		d, ok := row.(map[string]any)
		a := v.Selected[i]
		if !ok || len(d) != 4 || d["os"] != a.OS || d["arch"] != a.Arch ||
			d["url"] != role.origin()+"/releases/download/"+v.Tag+"/"+a.Name ||
			d["sha256"] != strings.TrimPrefix(a.ArchiveDigest, "sha256:") {
			return false
		}
	}
	return true
}
