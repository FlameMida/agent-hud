package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

const (
	// CandidateIncremental indicates a scan that inherited a prior cursor at BaseOffset > 0.
	// It is NEVER permitted to advance SourceGen.
	CandidateIncremental = "incremental"

	// CandidateFullRebuild indicates a scan started cleanly from byte 0 with zero inherited totals.
	CandidateFullRebuild = "full_rebuild"

	tailWindowSize = 256
)

var emptySHA256Hex = func() string {
	sum := sha256.Sum256(nil)
	return hex.EncodeToString(sum[:])
}()

// HeadAnchor captures O(1) prefix digests bounded to a specific file length/offset:
// FirstLineSHA256 (first complete '\n'-terminated line <= 4096B) and Prefix4KSHA256 (first <= 4096B).
type HeadAnchor struct {
	FirstLineSHA256 string
	Prefix4KSHA256  string
}

func formatHeadAnchor(h HeadAnchor) string {
	return h.FirstLineSHA256 + ":" + h.Prefix4KSHA256
}

// ScanCandidate captures a bounded scan result together with its starting range anchors and
// end-of-scan anchors for lock-guarded commit verification.
type ScanCandidate struct {
	Kind                 string      `json:"kind"`
	Path                 string      `json:"path"`
	BaseSourceGen        uint64      `json:"baseSourceGen"`
	BaseOffset           int64       `json:"baseOffset"`
	BaseTailAnchor       string      `json:"baseTailAnchor"`
	ScanInode            uint64      `json:"scanInode"`
	ScanEnd              int64       `json:"scanEnd"`
	ScanHeadAnchor       string      `json:"scanHeadAnchor"`
	ScanEndTailAnchor    string      `json:"scanEndTailAnchor"`
	ProbeOffset          int64       `json:"probeOffset"`
	ProbeHeadAnchor      string      `json:"probeHeadAnchor"`
	ProbeTailAnchor      string      `json:"probeTailAnchor"`
	TranscriptComplete   bool        `json:"transcriptComplete"`
	Cursor               CursorState `json:"cursor"`
	BytesScanned         int64       `json:"bytesScanned"`
	NoChange             bool        `json:"noChange"`
	NeedsSanitizeRewrite bool        `json:"needsSanitizeRewrite,omitempty"`
	NeedsAnchorCalibrate bool        `json:"needsAnchorCalibrate,omitempty"`
	CostEnabled          bool        `json:"costEnabled,omitempty"`
	PersistedSourceGen   uint64      `json:"persistedSourceGen,omitempty"`
}

// computeHeadAnchors computes FirstLineSHA256 and Prefix4KSHA256 over [0, min(limit, 4096)).
func computeHeadAnchors(f *os.File, limit int64) (HeadAnchor, error) {
	if limit <= 0 {
		return HeadAnchor{
			FirstLineSHA256: emptySHA256Hex,
			Prefix4KSHA256:  emptySHA256Hex,
		}, nil
	}
	want := limit
	if want > prefixHashSize {
		want = prefixHashSize
	}
	buf := make([]byte, want)
	n, err := f.ReadAt(buf, 0)
	if n < int(want) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return HeadAnchor{}, err
	}
	prefixSum := sha256.Sum256(buf)
	firstEnd := len(buf)
	if nl := bytes.IndexByte(buf, '\n'); nl >= 0 {
		firstEnd = nl + 1
	}
	firstSum := sha256.Sum256(buf[:firstEnd])
	return HeadAnchor{
		FirstLineSHA256: hex.EncodeToString(firstSum[:]),
		Prefix4KSHA256:  hex.EncodeToString(prefixSum[:]),
	}, nil
}

// computeTailWindowAnchor computes the SHA-256 hex of the last <= 256 bytes ending at offset.
// Returns an error if the file does not contain all bytes up to offset.
func computeTailWindowAnchor(f *os.File, offset int64) (string, error) {
	if offset <= 0 {
		return emptySHA256Hex, nil
	}
	start := offset - tailWindowSize
	if start < 0 {
		start = 0
	}
	want := int(offset - start)
	buf := make([]byte, want)
	n, err := f.ReadAt(buf, start)
	if n < want {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return "", err
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:]), nil
}

// findLastCompleteLineOffset scans backwards from fileSize to return the byte offset immediately
// after the final '\n' (or 0 if no complete line exists in [0, fileSize)).
func findLastCompleteLineOffset(f *os.File, fileSize int64) (int64, error) {
	if fileSize <= 0 {
		return 0, nil
	}
	const chunkSize int64 = 4096
	buf := make([]byte, chunkSize)
	pos := fileSize
	for pos > 0 {
		start := pos - chunkSize
		if start < 0 {
			start = 0
		}
		want := int(pos - start)
		n, err := f.ReadAt(buf[:want], start)
		if n < want {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		if idx := bytes.LastIndexByte(buf[:want], '\n'); idx >= 0 {
			return start + int64(idx) + 1, nil
		}
		pos = start
	}
	return 0, nil
}

func hasNewlineBefore(f *os.File, offset int64) bool {
	if offset <= 0 {
		return true
	}
	var b [1]byte
	n, _ := f.ReadAt(b[:], offset-1)
	return n == 1 && b[0] == '\n'
}

// isCursorContinuousWithFile checks whether a persisted v3 cursor still matches the live file
// up to cur.Offset (schema, inode, offset bounds, newline boundary, head anchors, and tail window).
func isCursorContinuousWithFile(cur CursorState, f *os.File, fileSize int64, inode uint64) bool {
	if cur.SchemaVersion != cursorSchemaVersion {
		return false
	}
	if cur.Offset <= 0 || cur.Offset > fileSize {
		return false
	}
	if inode != 0 && cur.Inode != 0 && cur.Inode != inode {
		return false
	}
	if !hasNewlineBefore(f, cur.Offset) {
		return false
	}
	head, err := computeHeadAnchors(f, cur.Offset)
	if err != nil {
		return false
	}
	if cur.FirstLineSHA256 == "" || cur.FirstLineSHA256 != head.FirstLineSHA256 {
		return false
	}
	if cur.Prefix4KSHA256 == "" || cur.Prefix4KSHA256 != head.Prefix4KSHA256 {
		return false
	}
	tail, err := computeTailWindowAnchor(f, cur.Offset)
	if err != nil {
		return false
	}
	if cur.TailWindowSHA256 == "" || cur.TailWindowSHA256 != tail {
		return false
	}
	return true
}

func verifyCandidateScanAndProbeAnchors(cand ScanCandidate, f *os.File, liveSize int64, liveInode uint64) bool {
	if liveSize < cand.ScanEnd || liveSize < cand.ProbeOffset || cand.ProbeOffset > cand.ScanEnd {
		return false
	}
	if liveInode != 0 && cand.ScanInode != 0 && liveInode != cand.ScanInode {
		return false
	}
	if cand.ProbeOffset > 0 && !hasNewlineBefore(f, cand.ProbeOffset) {
		return false
	}
	scanHead, err := computeHeadAnchors(f, cand.ScanEnd)
	if err != nil || formatHeadAnchor(scanHead) != cand.ScanHeadAnchor {
		return false
	}
	scanEndTail, err := computeTailWindowAnchor(f, cand.ScanEnd)
	if err != nil || scanEndTail != cand.ScanEndTailAnchor {
		return false
	}
	probeHead, err := computeHeadAnchors(f, cand.ProbeOffset)
	if err != nil || formatHeadAnchor(probeHead) != cand.ProbeHeadAnchor {
		return false
	}
	probeTail, err := computeTailWindowAnchor(f, cand.ProbeOffset)
	if err != nil || probeTail != cand.ProbeTailAnchor {
		return false
	}
	return true
}

// verifyFiveWayIncremental enforces all 5 lock-held invariants before committing an incremental candidate:
//  1. BaseSourceGen == disk.SourceGen && ProbeOffset > disk.Offset
//  2. Live file satisfies disk's continuity at disk.Offset
//  3. Live file satisfies candidate's inherited BaseOffset tail anchor
//  4. Live file still matches ScanEnd range & ScanEndTailAnchor (no mid-scan shrink/rewrite)
//  5. Live file matches candidate's ProbeHeadAnchor & ProbeTailAnchor at ProbeOffset
func verifyFiveWayIncremental(disk CursorState, cand ScanCandidate, f *os.File, liveSize int64, liveInode uint64) bool {
	if cand.Kind != CandidateIncremental {
		return false
	}
	// 1. Same SourceGen and strictly advancing offset.
	if cand.BaseSourceGen == 0 || cand.BaseSourceGen != disk.SourceGen || cand.ProbeOffset <= disk.Offset {
		return false
	}
	// 2. Live file satisfies current disk anchor continuity.
	if !isCursorContinuousWithFile(disk, f, liveSize, liveInode) {
		return false
	}
	// 3. Live file satisfies the candidate's inherited baseOffset anchor.
	if cand.BaseOffset <= 0 || cand.BaseOffset > liveSize || cand.BaseOffset > cand.ProbeOffset {
		return false
	}
	if !hasNewlineBefore(f, cand.BaseOffset) {
		return false
	}
	baseTail, err := computeTailWindowAnchor(f, cand.BaseOffset)
	if err != nil || cand.BaseTailAnchor == "" || baseTail != cand.BaseTailAnchor {
		return false
	}
	// 4 & 5. Live file satisfies ScanEnd and ProbeOffset anchors.
	return verifyCandidateScanAndProbeAnchors(cand, f, liveSize, liveInode)
}

// verifyZeroDeltaSanitize validates an equal-offset rewrite (for dirty cursor sanitization or
// unanchored SourceGen calibration) while keeping verifyFiveWayIncremental strictly advancing.
func verifyZeroDeltaSanitize(disk CursorState, cand ScanCandidate, f *os.File, liveSize int64, liveInode uint64) bool {
	if cand.Kind != CandidateIncremental {
		return false
	}
	if cand.BaseSourceGen == 0 || cand.BaseSourceGen != disk.SourceGen || cand.ProbeOffset != disk.Offset {
		return false
	}
	if !isCursorContinuousWithFile(disk, f, liveSize, liveInode) {
		return false
	}
	return verifyCandidateScanAndProbeAnchors(cand, f, liveSize, liveInode)
}

// verifyFullRebuild verifies that a full-from-byte-0 rebuild candidate may replace disk and advance SourceGen:
//   - disk continuity is genuinely broken (or disk had no committed lines yet), AND
//   - live file still matches ScanEnd, ScanEndTailAnchor, ProbeHeadAnchor, and ProbeTailAnchor.
func verifyFullRebuild(disk CursorState, hasDisk bool, cand ScanCandidate, f *os.File, liveSize int64, liveInode uint64) bool {
	if cand.Kind != CandidateFullRebuild {
		return false
	}
	if hasDisk && disk.Offset > 0 && isCursorContinuousWithFile(disk, f, liveSize, liveInode) {
		// Disk cursor is still continuous with the live file; reject redundant/stale full rebuild.
		return false
	}
	return verifyCandidateScanAndProbeAnchors(cand, f, liveSize, liveInode)
}
