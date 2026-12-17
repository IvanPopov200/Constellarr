package usenet

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"strings"
)

const (
	par2Magic          = "PAR2\x00PKT"
	par2MainType       = "PAR 2.0\x00Main\x00\x00\x00\x00"
	par2FileDescType   = "PAR 2.0\x00FileDesc"
	par2HeaderBytes    = 64
	par2RecoveryHeader = par2HeaderBytes + 4
	par2MaxBodyBytes   = 64 << 10
	par2MaxInspectSize = 16 << 20
)

// par2Budget holds verified PAR2 geometry used to abort downloads whose damage exceeds available recovery blocks.
type par2Budget struct {
	sliceSize         int64
	maxRecoveryBlocks int64
	valid             bool
}

// par2Meta summarizes the recovery set parsed from a PAR2 file's Main and FileDesc packets.
type par2Meta struct {
	setID     [16]byte
	hasSet    bool
	multiple  bool
	sliceSize int64
	fileSizes map[string]int64
}

// inspectPAR2 parses Main and FileDesc packets from an assembled PAR2 file's cached parts.
func inspectPAR2(partsDir string, st *fileState) par2Meta {
	if st == nil || st.missing > 0 || st.size <= 0 || st.size > par2MaxInspectSize {
		return par2Meta{}
	}
	raw := make([]byte, st.size)
	for _, part := range st.parts {
		cs, ok := readSegment(partsDir, part.MessageID)
		if !ok || cs.PartBegin < 0 || cs.PartBegin+int64(len(cs.Data)) > st.size {
			return par2Meta{}
		}
		copy(raw[cs.PartBegin:], cs.Data)
	}
	return parsePAR2Meta(raw)
}

func parsePAR2Meta(raw []byte) par2Meta {
	type descEntry struct {
		name string
		size int64
	}
	var (
		meta        par2Meta
		recoveryIDs = map[[16]byte]bool{}
		descs       = map[[16]byte]descEntry{}
		magic       = []byte(par2Magic)
	)
	for pos := 0; pos+par2HeaderBytes <= len(raw); {
		idx := bytes.Index(raw[pos:], magic)
		if idx < 0 {
			break
		}
		pos += idx
		if pos+par2HeaderBytes > len(raw) {
			break
		}
		size := binary.LittleEndian.Uint64(raw[pos+8 : pos+16])
		if size < par2HeaderBytes || size%4 != 0 || size > uint64(len(raw)-pos) {
			pos += len(magic)
			continue
		}
		pktType := string(raw[pos+48 : pos+64])
		bodyLen := int64(size) - par2HeaderBytes
		if (pktType != par2MainType && pktType != par2FileDescType) || bodyLen > par2MaxBodyBytes {
			pos += int(size)
			continue
		}
		digest := md5.Sum(raw[pos+32 : pos+int(size)])
		if !bytes.Equal(digest[:], raw[pos+16:pos+32]) {
			pos += len(magic)
			continue
		}
		var pktSet [16]byte
		copy(pktSet[:], raw[pos+32:pos+48])
		if !meta.hasSet {
			meta.setID = pktSet
			meta.hasSet = true
		} else if pktSet != meta.setID {
			meta.multiple = true
			return meta
		}
		body := raw[pos+par2HeaderBytes : pos+int(size)]
		switch pktType {
		case par2MainType:
			if len(body) >= 12 {
				if s := binary.LittleEndian.Uint64(body[:8]); s > 0 && s <= maxFileBytes {
					if meta.sliceSize == 0 || int64(s) < meta.sliceSize {
						meta.sliceSize = int64(s)
					}
				}
				count := binary.LittleEndian.Uint32(body[8:12])
				if uint64(12)+uint64(count)*16 <= uint64(len(body)) {
					for i := uint32(0); i < count; i++ {
						var id [16]byte
						off := 12 + int(i)*16
						copy(id[:], body[off:off+16])
						recoveryIDs[id] = true
					}
				}
			}
		case par2FileDescType:
			if len(body) >= 56 {
				var id [16]byte
				copy(id[:], body[:16])
				fileLen := binary.LittleEndian.Uint64(body[48:56])
				name := strings.ToLower(baseName(strings.TrimRight(string(body[56:]), "\x00")))
				if name != "" && fileLen <= maxFileBytes {
					descs[id] = descEntry{name: name, size: int64(fileLen)}
				}
			}
		}
		pos += int(size)
	}
	if len(recoveryIDs) > 0 && len(descs) > 0 {
		for id := range recoveryIDs {
			if d, ok := descs[id]; ok {
				if meta.fileSizes == nil {
					meta.fileSizes = make(map[string]int64, len(recoveryIDs))
				}
				meta.fileSizes[d.name] = d.size
			}
		}
	}
	return meta
}

// uncoveredSlices counts sliceSize-aligned blocks in [0, limit) not completely covered by sorted non-overlapping ranges.
func uncoveredSlices(ranges []partRange, limit, sliceSize int64) int64 {
	if limit <= 0 || sliceSize <= 0 {
		return 0
	}
	var damaged, pos int64
	lastDamaged := int64(-1)
	addGap := func(from, to int64) {
		if from >= to {
			return
		}
		first := max(from/sliceSize, lastDamaged+1)
		last := (to - 1) / sliceSize
		if first <= last {
			damaged += last - first + 1
			lastDamaged = last
		}
	}
	for _, r := range ranges {
		if r.begin >= limit {
			break
		}
		if r.begin > pos {
			addGap(pos, r.begin)
		}
		if r.end > pos {
			pos = min(r.end, limit)
		}
	}
	if pos < limit {
		addGap(pos, limit)
	}
	return damaged
}
