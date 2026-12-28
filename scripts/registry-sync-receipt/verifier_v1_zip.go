package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/flate"
	"encoding/binary"
	"hash/crc32"
	"io"
	"slices"
)

const (
	zipShape        inertV1EnvelopeRefusal = "zip-shape"
	zipBounds       inertV1EnvelopeRefusal = "zip-bounds"
	zipRead         inertV1EnvelopeRefusal = "zip-read"
	zipWireLimit                           = 4 << 20
	zipDecodedLimit                        = 4 << 20
)

type inertV1Member struct {
	name    string
	offset  uint32
	central []byte
	data    []byte
}

// The caller supplies A2a's receipt and independently approved names, and
// keeps inputs stable during this call. Only the owned snapshot is parsed.
// Success transfers detached bytes. Schema, plan and Git checks come later.
func readReviewedInertV1ZIP(envelope inertV1EnvelopeReceipt, approvedNames []string, archive []byte) (map[string][]byte, error) {
	const authority inertV1EnvelopeRefusal = "artifact-authority"
	if len(archive) == 0 || len(archive) > zipWireLimit || len(archive) != envelope.ArtifactSize {
		return nil, authority
	}
	body := bytes.Clone(archive)
	if digest(body) != envelope.ArtifactDigest {
		return nil, authority
	}
	members, err := inertV1Frames(body, approvedNames)
	if err != nil {
		return nil, err
	}
	result := make(map[string][]byte, len(members))
	remaining := zipDecodedLimit
	for _, m := range members {
		payload, err := m.decode(min(remaining, limit))
		if err != nil {
			return nil, err
		}
		remaining -= len(payload)
		result[m.name] = payload
	}
	return result, nil
}

// The producer always emits both JSON records. README is possible only
// alongside a changed manifest. Neither archive nor plan order matters.
func inertV1Names(names []string) bool {
	allowed := [...]string{"operation.json", "receipt.json", "manifest.json", "README.md"}
	if len(names) < 2 || len(names) > len(allowed) {
		return false
	}
	for _, name := range allowed[:len(names)] {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

// Preflight the exact classic single-disk ZIP profile before opening any
// streams. Every variable range is bounded by the remaining snapshot before
// slicing, including on 32-bit hosts. No directory scanning or extraction.
func inertV1Frames(body []byte, names []string) ([]inertV1Member, error) {
	le := binary.LittleEndian
	if len(body) < 22 {
		return nil, zipShape
	}
	end := body[len(body)-22:]
	if le.Uint32(end) != 0x06054b50 || le.Uint32(end[4:]) != 0 || le.Uint16(end[20:]) != 0 || le.Uint16(end[8:]) != le.Uint16(end[10:]) {
		return nil, zipShape
	}
	count := int(le.Uint16(end[10:]))
	if count > 4 {
		return nil, zipBounds
	}
	start, size := le.Uint32(end[16:]), le.Uint32(end[12:])
	if count != len(names) || !inertV1Names(names) || uint64(start)+uint64(size) != uint64(len(body)-22) {
		return nil, zipShape
	}
	directory := body[start : len(body)-22]
	members := make([]inertV1Member, count)
	var seen [4]bool
	remaining := zipDecodedLimit
	for i := range members {
		if len(directory) < 46 {
			return nil, zipShape
		}
		h := directory[:46]
		n := int(le.Uint16(h[28:]))
		// No extra fields, comments, disk numbers, encryption or ZIP64.
		if le.Uint32(h) != 0x02014b50 || n > len(directory)-46 || le.Uint32(h[30:]) != 0 || le.Uint16(h[34:]) != 0 ||
			le.Uint16(h[8:])&^0x0808 != 0 || le.Uint32(h[20:]) == 0xffffffff || le.Uint32(h[24:]) == 0xffffffff {
			return nil, zipShape
		}
		method, version := le.Uint16(h[10:]), le.Uint16(h[6:])
		if (method != zip.Store && method != zip.Deflate) || (version != 20 && !(version == 10 && method == zip.Store)) {
			return nil, zipShape
		}
		name := string(directory[46 : 46+n])
		index := slices.Index(names, name)
		if index < 0 || seen[index] {
			return nil, zipShape
		}
		seen[index] = true
		// The creator OS is the high byte of "made by". Its low byte
		// can be 45 even for a classic archive requiring reader 20.
		// Require explicit Unix S_IFREG before interpreting permissions.
		attrs := le.Uint32(h[38:])
		mode := attrs >> 16
		if h[5] != 3 || mode&0o170000 != 0o100000 || mode&0o7111 != 0 || attrs&0x10 != 0 {
			return nil, zipShape
		}
		decoded := le.Uint32(h[24:])
		if decoded > uint32(min(remaining, limit)) {
			return nil, zipBounds
		}
		remaining -= int(decoded)
		members[i] = inertV1Member{name: name, offset: le.Uint32(h[42:]), central: h}
		directory = directory[46+n:]
	}
	if len(directory) != 0 {
		return nil, zipShape
	}

	// A contiguous walk by physical offset proves a bijection even when
	// directory entries are shuffled. Each record must start at the cursor.
	slices.SortFunc(members, func(a, b inertV1Member) int { return cmp.Compare(a.offset, b.offset) })
	local := body[:start]
	for i := range members {
		m := &members[i]
		if m.offset != start-uint32(len(local)) {
			return nil, zipShape
		}
		consumed, ok := m.bindLocal(local)
		if !ok {
			return nil, zipShape
		}
		local = local[consumed:]
	}
	if len(local) != 0 {
		return nil, zipShape
	}
	return members, nil
}

func (m *inertV1Member) bindLocal(local []byte) (int, bool) {
	le := binary.LittleEndian
	h := m.central
	pos := 30 + len(m.name)
	// Compare required version, flags, method, DOS time and date together.
	if len(local) < pos || le.Uint32(local) != 0x04034b50 || !bytes.Equal(local[4:14], h[6:16]) ||
		le.Uint16(local[26:]) != uint16(len(m.name)) || le.Uint16(local[28:]) != 0 || string(local[30:pos]) != m.name {
		return 0, false
	}
	compressed := le.Uint32(h[20:])
	if compressed > uint32(len(local)-pos) {
		return 0, false
	}
	m.data = local[pos : pos+int(compressed)]
	pos += int(compressed)
	if le.Uint16(h[8:])&8 == 0 {
		return pos, bytes.Equal(local[14:26], h[16:28])
	}
	// Deferred CRC and both sizes are zero in the local header and
	// repeated exactly after the required four-byte descriptor marker.
	if !bytes.Equal(local[14:26], make([]byte, 12)) || len(local)-pos < 16 ||
		le.Uint32(local[pos:]) != 0x08074b50 || !bytes.Equal(local[pos+4:pos+16], h[16:28]) {
		return 0, false
	}
	return pos + 16, true
}

func (m inertV1Member) decode(maxBytes int) ([]byte, error) {
	le := binary.LittleEndian
	// bytes.Reader supplies ReadByte so flate does not buffer past its
	// stream. Any unused compressed bytes are outside the approved framing.
	raw := bytes.NewReader(m.data)
	stream := io.NopCloser(raw)
	if le.Uint16(m.central[10:]) == zip.Deflate {
		stream = flate.NewReader(raw)
	}
	data, err := io.ReadAll(io.LimitReader(stream, int64(maxBytes)+1))
	closeErr := stream.Close()
	if len(data) > maxBytes {
		return nil, zipBounds
	}
	if err != nil || closeErr != nil {
		return nil, zipRead
	}
	if raw.Len() != 0 {
		return nil, zipShape
	}
	if uint32(len(data)) != le.Uint32(m.central[24:]) || crc32.ChecksumIEEE(data) != le.Uint32(m.central[16:]) {
		return nil, zipRead
	}
	return data, nil
}
