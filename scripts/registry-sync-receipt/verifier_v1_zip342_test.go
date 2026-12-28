package main

import (
	"archive/zip"
	"bytes"
	"hash/crc32"
	"io/fs"
	"maps"
	"slices"
	"testing"
)

// A2b proposes a pure readReviewedInertV1ZIP(envelope, approvedNames, archive)
// returning (map[string][]byte, error). Approved names must independently
// form one of the three exact sets below, regardless of order. They are
// never paths to open. Return detached member bytes only after complete,
// bounded reads and CRC checks. A refusal returns nil and a fixed reason.
// No extraction, JSON parsing, proposal or provider interface belongs here.
//
// Transport byte identity is checked before ZIP handling. The positive oracle
// compares exact member bytes and digests to the fixture. A2b itself must not
// preempt later receipt/operation schema errors with inner digest comparisons.
func reviewed342ZIPCall(t *testing.T, b reviewed342Baseline, i int, body []byte, names []string, reason string, want map[string][]byte) {
	t.Helper()
	f := reviewed342EnvelopeInputs(t, b, i)
	// V4 zip-envelope rebind: keep every approval except the transport
	// size and digest. All three copies must pass the actual A2a verifier.
	f.archive = bytes.Clone(body)
	p, a, l := reviewed342RebindTransport(b.PlanTransport, b.ArtifactObservation, b.ListingEntry, body)
	f.plan.ArtifactSize, f.plan.ArtifactDigest = p.Size, p.SHA256
	f.artifact.Size, f.artifact.SHA256 = a.Size, a.SHA256
	f.list.Entries[0].Size, f.list.Entries[0].SHA256 = l.Size, l.SHA256
	envelope, err := reviewed342EnvelopeCall(f)
	if reason == "artifact-authority" {
		if err == nil || inertV1EnvelopeReason(err) != reason || envelope != (inertV1EnvelopeReceipt{}) {
			t.Fatal("expected A2a to stop oversized transport before ZIP handling")
		}
		return
	}
	must(t, err)
	if envelope.ArtifactSize != len(body) || envelope.ArtifactDigest != digest(body) {
		t.Fatal("outer receipt lost archive identity")
	}
	got, err := readReviewedInertV1ZIP(envelope, slices.Clone(names), f.archive)
	if !bytes.Equal(f.archive, body) {
		t.Fatal("ZIP reader mutated its input")
	}
	if reason != "" {
		if err == nil || inertV1EnvelopeReason(err) != reason || got != nil {
			t.Fatalf("expected %s refusal without partial members", reason)
		}
		return
	}
	must(t, err)
	if len(got) != len(names) || len(want) != len(names) {
		t.Fatal("member count changed")
	}
	clear(f.archive)
	for _, name := range names {
		data, ok := got[name]
		expected, pinned := want[name]
		if !ok || !pinned || !bytes.Equal(data, expected) || digest(data) != digest(expected) {
			t.Fatalf("detached bytes differ for %s", name)
		}
	}
}

// Synthetic Store entries except for the decoded-limit control. Keep
// duplicate names representable. Compare CreateRaw metadata cases to
// stored-control, which has the same payload and valid size and CRC.
func reviewed342ZIPMutation(t *testing.T, payload map[string][]byte, id string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	write := func(h *zip.FileHeader, data []byte) {
		f, err := w.CreateHeader(h)
		must(t, err)
		_, err = f.Write(data)
		must(t, err)
	}
	for _, name := range slices.Sorted(maps.Keys(payload)) {
		data := payload[name]
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(0600)
		if id == "decoded-limit" && name == "README.md" {
			h.Method = zip.Deflate
		}
		if name == "manifest.json" {
			switch id {
			case "zip-traversal":
				h.Name = "../manifest.json"
			case "zip-case-alias":
				h.Name = "Manifest.json"
			case "zip-duplicate":
				duplicate := *h
				write(&duplicate, data)
			case "zip-directory":
				h.SetMode(fs.ModeDir | 0600)
			case "zip-symlink":
				h.SetMode(fs.ModeSymlink | 0600)
			case "fifo-mode":
				h.SetMode(fs.ModeNamedPipe | 0600)
			case "zip-executable":
				h.SetMode(0700)
			case "zip-encrypted":
				h.Flags |= 1
			case "zip-missing-payload":
				continue
			case "zip-bomb":
				// One byte over the decoded bound, no compression needed.
				data = make([]byte, (1<<20)+1)
			case "stored-control", "zip-crc-failure", "declared-length":
				h.ReaderVersion = 20
				h.CRC32 = crc32.ChecksumIEEE(data)
				h.CompressedSize64, h.UncompressedSize64 = uint64(len(data)), uint64(len(data))
				if id == "zip-crc-failure" {
					h.CRC32 ^= 1
				}
				if id == "declared-length" {
					h.UncompressedSize64++
				}
				f, err := w.CreateRaw(h)
				must(t, err)
				_, err = f.Write(data)
				must(t, err)
				continue
			}
		}
		write(h, data)
	}
	add := func(name, data string) {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(0600)
		write(h, []byte(data))
	}
	switch id {
	case "zip-extra-member", "fifth":
		add("unreviewed.txt", "fixture")
	case "readme-only-no-change":
		add("README.md", "unreviewed fixture text\n")
	}
	must(t, w.Close())
	return buf.Bytes()
}

func TestReviewedV1Fixture342ZIP(t *testing.T) {
	contract := reviewed342Load(t) // A1 pins the entire V4 fixture by digest.
	variants := []string{"manifest-only", "manifest-and-readme", "no-change"}
	names := [][]string{
		{"operation.json", "receipt.json", "manifest.json"},
		{"operation.json", "receipt.json", "manifest.json", "README.md"},
		{"operation.json", "receipt.json"},
	}
	bases := make([]reviewed342Baseline, len(variants))
	for i, variant := range variants {
		b := reviewed342Build(t, variant, i)
		bases[i] = b
		t.Cleanup(func() { reviewed342Unchanged(t, b) })
		t.Run(variant, func(t *testing.T) {
			reviewed342ZIPCall(t, b, i, b.Archive, names[i], "", b.Payload)
		})
	}

	// Every reviewed ZIP mutation has a dedicated constructor above. A1
	// separately fixes the full 101-case census and reason inventory.
	seen := map[string]bool{}
	for _, c := range contract.Cases {
		if len(c.Mutation) == 0 || c.Mutation[0].Target != "zip" {
			continue
		}
		i := slices.Index(variants, c.Variant)
		if seen[c.ID] || i < 0 || len(c.Mutation) != 1 || c.Mutation[0].Rebind != "zip-envelope" || c.Expected != "refuse" {
			t.Fatal("invalid reviewed ZIP case")
		}
		seen[c.ID] = true
		reason := "zip-shape"
		switch c.ID {
		case "zip-bomb":
			reason = "zip-bounds"
		case "zip-crc-failure":
			reason = "zip-read"
		}
		if len(c.Checks) != 4 || c.Checks[0] != "reason:"+reason {
			t.Fatal("reviewed ZIP reason differs")
		}
		t.Run(c.ID, func(t *testing.T) {
			b := bases[i]
			body := reviewed342ZIPMutation(t, b.Payload, c.ID)
			if bytes.Equal(body, b.Archive) {
				t.Fatal("ZIP case did not change the baseline")
			}
			reviewed342ZIPCall(t, b, i, body, names[i], reason, nil)
		})
	}
	if len(seen) != 12 {
		t.Fatal("expected all twelve V4 ZIP mutations")
	}

	for _, tc := range []struct {
		id, reason string
		index      int
	}{
		{"stored-control", "", 0},
		{"declared-length", "zip-read", 0},
		{"fifo-mode", "zip-shape", 0},
		{"fifth", "zip-bounds", 1},
		{"truncated", "zip-shape", 0},
		{"missing-operation", "zip-shape", 2},
		{"missing-receipt", "zip-shape", 2},
		{"missing-readme", "zip-shape", 1},
		{"unexpected-readme", "zip-shape", 0},
		{"opaque-receipt", "", 0},
	} {
		t.Run("supplemental/"+tc.id, func(t *testing.T) {
			i := tc.index
			b := bases[i]
			payload := maps.Clone(b.Payload)
			switch tc.id {
			case "missing-operation":
				delete(payload, "operation.json")
			case "missing-receipt":
				delete(payload, "receipt.json")
			case "missing-readme":
				delete(payload, "README.md")
			case "unexpected-readme":
				payload["README.md"] = []byte("extra")
			case "opaque-receipt":
				payload["receipt.json"] = []byte("{")
			}
			body := reviewed342ZIPMutation(t, payload, tc.id)
			if tc.id == "truncated" {
				body = body[:len(body)-1]
			}
			reviewed342ZIPCall(t, b, i, body, names[i], tc.reason, payload)
		})
	}

	// Matching a caller's list alone is insufficient. The producer always
	// emits both JSON files. A README is legal only alongside a manifest.
	for _, tc := range []struct {
		id       string
		approved []string
		add      string
	}{
		{"nil-names", nil, ""},
		{"duplicate-names", []string{"operation.json", "receipt.json", "receipt.json"}, ""},
		{"unreviewed-name", []string{"operation.json", "receipt.json", "note.txt"}, "note.txt"},
		{"readme-without-manifest", []string{"operation.json", "receipt.json", "README.md"}, "README.md"},
	} {
		t.Run("supplemental/"+tc.id, func(t *testing.T) {
			b := bases[2]
			payload := maps.Clone(b.Payload)
			if tc.add != "" {
				payload[tc.add] = []byte("unreviewed")
			}
			reviewed342ZIPCall(t, b, 2, reviewed342Archive(t, payload), tc.approved, "zip-shape", nil)
		})
	}

	t.Run("supplemental/stale-envelope-size", func(t *testing.T) {
		f := reviewed342EnvelopeInputs(t, bases[0], 0)
		envelope, err := reviewed342EnvelopeCall(f)
		must(t, err)
		envelope.ArtifactSize++
		got, err := readReviewedInertV1ZIP(envelope, slices.Clone(names[0]), f.archive)
		if err == nil || inertV1EnvelopeReason(err) != "artifact-authority" || got != nil {
			t.Fatal("expected stale size refusal despite matching digest")
		}
	})

	t.Run("supplemental/replaced-after-envelope", func(t *testing.T) {
		b := bases[1]
		f := reviewed342EnvelopeInputs(t, b, 1)
		envelope, err := reviewed342EnvelopeCall(f)
		must(t, err)
		payload := maps.Clone(b.Payload)
		payload["README.md"] = bytes.Repeat([]byte("x"), len(payload["README.md"]))
		body := reviewed342Archive(t, payload)
		if len(body) != envelope.ArtifactSize || digest(body) == envelope.ArtifactDigest {
			t.Fatal("expected a same-length replacement with its own CRC")
		}
		got, err := readReviewedInertV1ZIP(envelope, slices.Clone(names[1]), bytes.Clone(body))
		if err == nil || inertV1EnvelopeReason(err) != "artifact-authority" || got != nil {
			t.Fatal("accepted different bytes after A2a")
		}
		// The replacement itself is structurally sound under a fresh envelope.
		reviewed342ZIPCall(t, b, 1, body, names[1], "", payload)
	})

	// Four members at 1 MiB each imply the 4 MiB decoded limit. There
	// is no independent +1 case without exceeding a member or count cap.
	for _, id := range []string{"wire-limit", "wire-limit-plus-one", "decoded-limit"} {
		t.Run("supplemental/"+id, func(t *testing.T) {
			const maxWire = 4 << 20
			payload := make(map[string][]byte)
			for _, name := range names[1] {
				payload[name] = nil
			}
			overhead := len(reviewed342Archive(t, payload))
			for _, name := range names[1] {
				payload[name] = bytes.Repeat([]byte{name[0]}, 1<<20)
			}
			reason := ""
			if id != "decoded-limit" {
				size := (1 << 20) - overhead
				if id == "wire-limit-plus-one" {
					size++
					reason = "artifact-authority"
				}
				payload["README.md"] = payload["README.md"][:size]
			}
			body := reviewed342ZIPMutation(t, payload, id)
			if id == "wire-limit" && len(body) != maxWire || id == "wire-limit-plus-one" && len(body) != maxWire+1 ||
				id == "decoded-limit" && len(body) >= maxWire {
				t.Fatal("synthetic archive missed the intended boundary")
			}
			reviewed342ZIPCall(t, bases[1], 1, body, names[1], reason, payload)
		})
	}
}
