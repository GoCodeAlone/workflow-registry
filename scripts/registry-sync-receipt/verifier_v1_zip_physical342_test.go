package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
)

// Owned two-member no-change fixture, deliberately written in reverse
// lexical order. Both entries have a marker-prefixed data descriptor.
func physical342Archive(t *testing.T, payload map[string][]byte, first []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"receipt.json", "operation.json"} {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(0600)
		data := payload[name]
		if name == "receipt.json" {
			h.Method = zip.Deflate
			data = first
		}
		f, err := w.CreateHeader(h)
		must(t, err)
		_, err = f.Write(data)
		must(t, err)
	}
	must(t, w.Close())
	return buf.Bytes()
}

func TestReviewedV1Fixture342ZIPPhysical(t *testing.T) {
	reviewed342Load(t)
	b := reviewed342Build(t, "no-change", 2)
	t.Cleanup(func() { reviewed342Unchanged(t, b) })
	names := []string{"operation.json", "receipt.json"}
	original := physical342Archive(t, b.Payload, b.Payload["receipt.json"])
	le := binary.LittleEndian
	end := len(original) - 22
	central := int(le.Uint32(original[end+16:]))
	next := central + 46 + len("receipt.json")
	second := int(le.Uint32(original[next+42:]))
	descriptor := second - 16
	if le.Uint32(original[descriptor:]) != 0x08074b50 || le.Uint32(original[next:]) != 0x02014b50 ||
		le.Uint32(original[second:]) != 0x04034b50 || le.Uint16(original[6:])&8 == 0 {
		t.Fatal("expected two classic ZIP records with deferred fields")
	}
	t.Run("mixed-methods", func(t *testing.T) {
		reviewed342ZIPCall(t, b, 2, original, names, "", b.Payload)
	})
	t.Run("shuffled-directory", func(t *testing.T) {
		body := slices.Concat(original[:central], original[next:end], original[central:next], original[end:])
		reviewed342ReadArchive(t, body, b.Payload)
		reviewed342ZIPCall(t, b, 2, body, []string{"receipt.json", "operation.json"}, "", b.Payload)
	})

	// Synthetic uploader metadata on the first member only. The creator's
	// version (45) and the required reader version (20) are independent.
	for _, tc := range []struct {
		name           string
		madeBy, needed uint16
		attrs          uint32
		reason         string
	}{
		{"uploader-unix-regular", 0x032d, 20, 0x81800020, ""},
		{"unsupported-reader-version", 0x032d, 45, 0x81800020, "zip-shape"},
		{"unknown-creator-symlink", 0xff2d, 20, 0xa1800020, "zip-shape"},
		{"unknown-creator-regular", 0xff2d, 20, 0x81800020, "zip-shape"},
		{"dos-creator", 0x002d, 20, 0x81800020, "zip-shape"},
		{"unix-zero-type", 0x032d, 20, 0x01800020, "zip-shape"},
		{"unix-unrecognized-type", 0x032d, 20, 0xf1800020, "zip-shape"},
		{"dos-directory-conflict", 0x032d, 20, 0x81800030, "zip-shape"},
		{"unix-setuid", 0x032d, 20, 0x89800020, "zip-shape"},
		{"unix-setgid", 0x032d, 20, 0x85800020, "zip-shape"},
		{"unix-sticky", 0x032d, 20, 0x83800020, "zip-shape"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Clone(original)
			le.PutUint16(body[central+4:], tc.madeBy)
			le.PutUint32(body[central+38:], tc.attrs)
			le.PutUint16(body[central+6:], tc.needed)
			le.PutUint16(body[4:], tc.needed)
			reviewed342ZIPCall(t, b, 2, body, names, tc.reason, b.Payload)
		})
	}

	// Field offsets here refer only to the known fixture above. Change a
	// single field unless both headers must agree to isolate a later check.
	for _, tc := range []struct {
		name    string
		offsets []int
	}{
		{"local-magic", []int{0}},
		{"local-version", []int{4}},
		{"local-flags", []int{7}},
		{"local-method", []int{8}},
		{"local-time", []int{10}},
		{"local-date", []int{12}},
		{"local-name-length", []int{26}},
		{"local-extra", []int{28}},
		{"local-name", []int{30}},
		{"unsupported-method", []int{8, central + 10}},
		{"unsupported-flags", []int{6, central + 8}},
		{"deferred-crc", []int{14}},
		{"deferred-compressed", []int{18}},
		{"deferred-decoded", []int{22}},
		{"descriptor-marker", []int{descriptor}},
		{"descriptor-crc", []int{descriptor + 4}},
		{"descriptor-compressed", []int{descriptor + 8}},
		{"descriptor-decoded", []int{descriptor + 12}},
		{"central-magic", []int{central}},
		{"central-extra", []int{central + 30}},
		{"central-comment", []int{central + 32}},
		{"central-disk", []int{central + 34}},
		{"end-disk", []int{end + 4}},
		{"end-directory-disk", []int{end + 6}},
		{"inconsistent-count", []int{end + 8}},
		{"central-length", []int{end + 12}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Clone(original)
			for _, offset := range tc.offsets {
				body[offset] ^= 1
			}
			reviewed342ZIPCall(t, b, 2, body, names, "zip-shape", nil)
		})
	}
	for _, tc := range []struct {
		name   string
		offset int
		value  uint32
	}{
		{"duplicate-offset", next + 42, 0},
		{"overlap", next + 42, uint32(second - 1)},
		{"outside-local", next + 42, 0xfffffffe},
		{"outside-central", end + 16, 0xfffffffe},
		{"zip64-offset", end + 16, 0xffffffff},
		{"zip64-member", central + 20, 0xffffffff},
		{"excess-count", end + 8, 5<<16 | 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Clone(original)
			le.PutUint32(body[tc.offset:], tc.value)
			reason := "zip-shape"
			if tc.name == "excess-count" {
				reason = "zip-bounds"
			}
			reviewed342ZIPCall(t, b, 2, body, names, reason, nil)
		})
	}
	for _, id := range []string{"prefix", "gap", "compressed-suffix", "archive-comment", "trailer"} {
		t.Run(id, func(t *testing.T) {
			body := bytes.Clone(original)
			at := second
			switch id {
			case "prefix":
				at = 0
				le.PutUint32(body[central+42:], 1)
			case "compressed-suffix":
				// Account for the byte in both physical lengths. The first
				// Deflate stream ends one byte before its assigned range.
				at = descriptor
				size := le.Uint32(body[central+20:]) + 1
				le.PutUint32(body[central+20:], size)
				le.PutUint32(body[descriptor+8:], size)
			case "archive-comment":
				le.PutUint16(body[end+20:], 1)
				at = len(body)
			case "trailer":
				at = len(body)
			}
			if at <= second {
				le.PutUint32(body[next+42:], uint32(second+1))
				le.PutUint32(body[end+16:], uint32(central+1))
			}
			body = slices.Insert(body, at, byte('x'))
			reviewed342ZIPCall(t, b, 2, body, names, "zip-shape", nil)
		})
	}
	t.Run("observed-decoded-limit", func(t *testing.T) {
		body := physical342Archive(t, b.Payload, bytes.Repeat([]byte("x"), (1<<20)+1))
		c := int(le.Uint32(body[len(body)-6:]))
		d := int(le.Uint32(body[c+46+len("receipt.json")+42:])) - 16
		for _, field := range []int{c + 24, d + 12} {
			if le.Uint32(body[field:]) != (1<<20)+1 {
				t.Fatal("expected over-limit original length")
			}
			le.PutUint32(body[field:], 1<<20)
		}
		reviewed342ZIPCall(t, b, 2, body, names, "zip-bounds", nil)
	})

	// The sealed stored-control manifest is first and has no descriptor.
	m := reviewed342Build(t, "manifest-only", 0)
	t.Cleanup(func() { reviewed342Unchanged(t, m) })
	raw := reviewed342ZIPMutation(t, m.Payload, "stored-control")
	if le.Uint16(raw[6:])&8 != 0 || string(raw[30:30+len("manifest.json")]) != "manifest.json" {
		t.Fatal("expected first manifest with inline metadata")
	}
	for _, tc := range []struct {
		name   string
		offset int
	}{
		{"inline-crc", 14}, {"inline-compressed", 18}, {"inline-decoded", 22},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Clone(raw)
			body[tc.offset] ^= 1
			reviewed342ZIPCall(t, m, 0, body, append(slices.Clone(names), "manifest.json"), "zip-shape", nil)
		})
	}
}
