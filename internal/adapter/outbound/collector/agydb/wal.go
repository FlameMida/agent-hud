package agydb

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	walMagicLE      uint32 = 0x377f0682
	walMagicBE      uint32 = 0x377f0683
	walFormatVer    uint32 = 3007000
	walHeaderSize   int64  = 32
	walFrameHdrSize int64  = 24
)

var errInvalidWAL = errors.New("agydb: invalid WAL header")

type walMeta struct {
	Salt1               uint32
	Salt2               uint32
	MaxCommittedFrame   uint32
	CommittedDBPages    uint32
	LastCommitChecksum0 uint32
	LastCommitChecksum1 uint32
	CommittedWALHash    string
	PageOffsets         map[uint32]int64 // pgno -> file byte offset of page data inside -wal
}

func walChecksum(bigEndian bool, data []byte, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		var x0, x1 uint32
		if bigEndian {
			x0 = binary.BigEndian.Uint32(data[i : i+4])
			x1 = binary.BigEndian.Uint32(data[i+4 : i+8])
		} else {
			x0 = binary.LittleEndian.Uint32(data[i : i+4])
			x1 = binary.LittleEndian.Uint32(data[i+4 : i+8])
		}
		s0 += x0 + s1
		s1 += x1 + s0
	}
	return s0, s1
}

type pendingWALFrame struct {
	pgno           uint32
	pageDataOffset int64
}

func parseWALFile(budget *OperationBudget, walFile *os.File, walSize int64, expectedPageSize int, collectOffsets bool) (walMeta, error) {
	if walSize == 0 {
		return walMeta{}, nil
	}
	if walSize < walHeaderSize {
		return walMeta{}, fmt.Errorf("%w: truncated header (%d bytes)", errInvalidWAL, walSize)
	}
	if err := budget.ChargeRead(walHeaderSize); err != nil {
		return walMeta{}, err
	}
	var hdr [walHeaderSize]byte
	if _, err := readFullAt(walFile, hdr[:], 0); err != nil {
		return walMeta{}, err
	}

	magic := binary.BigEndian.Uint32(hdr[0:4])
	var bigEndian bool
	switch magic {
	case walMagicLE:
		bigEndian = false
	case walMagicBE:
		bigEndian = true
	default:
		return walMeta{}, fmt.Errorf("%w: unknown magic 0x%08x", errInvalidWAL, magic)
	}

	if ver := binary.BigEndian.Uint32(hdr[4:8]); ver != walFormatVer {
		return walMeta{}, fmt.Errorf("%w: unsupported format version %d", errInvalidWAL, ver)
	}
	walPageSize := int(binary.BigEndian.Uint32(hdr[8:12]))
	if walPageSize != expectedPageSize || !isValidSQLitePageSize(walPageSize) {
		return walMeta{}, fmt.Errorf("%w: page size mismatch (%d != %d)", errInvalidWAL, walPageSize, expectedPageSize)
	}
	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])
	hdrS0 := binary.BigEndian.Uint32(hdr[24:28])
	hdrS1 := binary.BigEndian.Uint32(hdr[28:32])

	calcS0, calcS1 := walChecksum(bigEndian, hdr[0:24], 0, 0)
	if calcS0 != hdrS0 || calcS1 != hdrS1 {
		return walMeta{}, fmt.Errorf("%w: header checksum mismatch", errInvalidWAL)
	}

	hasher := sha256.New()
	_, _ = hasher.Write(hdr[:])

	meta := walMeta{
		Salt1:            salt1,
		Salt2:            salt2,
		CommittedWALHash: hex.EncodeToString(hasher.Sum(nil)),
	}
	if collectOffsets {
		meta.PageOffsets = make(map[uint32]int64)
	}

	frameSize := walFrameHdrSize + int64(walPageSize)
	if walSize < walHeaderSize+frameSize {
		return meta, nil
	}

	if err := budget.ChargeAlloc(frameSize); err != nil {
		return walMeta{}, err
	}
	frameBuf := make([]byte, frameSize)

	prevS0, prevS1 := hdrS0, hdrS1
	var pending []pendingWALFrame
	var frameNum uint32

	for off := walHeaderSize; off+frameSize <= walSize; off += frameSize {
		if err := budget.ChargeRead(frameSize); err != nil {
			return walMeta{}, err
		}
		n, err := readFullAt(walFile, frameBuf, off)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return walMeta{}, err
		}
		if int64(n) < frameSize {
			break
		}

		pgno := binary.BigEndian.Uint32(frameBuf[0:4])
		dbSize := binary.BigEndian.Uint32(frameBuf[4:8])
		fSalt1 := binary.BigEndian.Uint32(frameBuf[8:12])
		fSalt2 := binary.BigEndian.Uint32(frameBuf[12:16])
		fS0 := binary.BigEndian.Uint32(frameBuf[16:20])
		fS1 := binary.BigEndian.Uint32(frameBuf[20:24])

		if pgno == 0 || fSalt1 != salt1 || fSalt2 != salt2 {
			// End of valid WAL frames (e.g. old-salt tail from recycled WAL).
			break
		}

		s0, s1 := walChecksum(bigEndian, frameBuf[0:8], prevS0, prevS1)
		s0, s1 = walChecksum(bigEndian, frameBuf[walFrameHdrSize:], s0, s1)
		if s0 != fS0 || s1 != fS1 {
			// Corrupt or unflushed tail frame: stop scanning frames safely.
			break
		}

		frameNum++
		prevS0, prevS1 = s0, s1
		_, _ = hasher.Write(frameBuf)
		pending = append(pending, pendingWALFrame{
			pgno:           pgno,
			pageDataOffset: off + walFrameHdrSize,
		})

		if dbSize > 0 {
			// Commit frame: apply pending transaction atomically and evict pages beyond dbSize (shrink).
			meta.MaxCommittedFrame = frameNum
			meta.CommittedDBPages = dbSize
			meta.LastCommitChecksum0 = s0
			meta.LastCommitChecksum1 = s1
			meta.CommittedWALHash = hex.EncodeToString(hasher.Sum(nil))
			if collectOffsets {
				for _, pf := range pending {
					if pf.pgno <= dbSize {
						meta.PageOffsets[pf.pgno] = pf.pageDataOffset
					}
				}
				for p := range meta.PageOffsets {
					if p > dbSize {
						delete(meta.PageOffsets, p)
					}
				}
			}
			pending = pending[:0]
		}
	}

	return meta, nil
}

func readFullAt(f *os.File, buf []byte, off int64) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := f.ReadAt(buf[total:], off+int64(total))
		total += n
		if err != nil {
			if errors.Is(err, io.EOF) && total == len(buf) {
				return total, nil
			}
			return total, err
		}
		if n == 0 {
			return total, io.ErrUnexpectedEOF
		}
	}
	return total, nil
}

func isValidSQLitePageSize(sz int) bool {
	return sz >= 512 && sz <= 65536 && (sz&(sz-1)) == 0
}
