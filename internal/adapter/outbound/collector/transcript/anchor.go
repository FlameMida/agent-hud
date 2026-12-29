package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const (
	// CandidateIncremental indicates a scan that inherited a prior cursor at BaseOffset > 0.
	// It is NEVER permitted to advance SourceGen.
	CandidateIncremental = "incremental"

	// CandidateTelemetryMigration indicates a scan from byte 0 over a live-continuous legacy v3
	// cursor (TelemetryFieldsVersion < 1) that rebuilds telemetry fields and aligned prefix hashes
	// while anchoring SourceGen deterministically without resetting billing watermarks.
	CandidateTelemetryMigration = "telemetry_migration"

	// CandidateFullRebuild indicates a scan started cleanly from byte 0 with zero inherited totals.
	CandidateFullRebuild = "full_rebuild"

	tailWindowSize       = 256
	sha256BlockSize      = 64
	sha256MarshaledBytes = 108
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

// alignedPrefixHasher maintains an incremental SHA-256 over [0, curOffset) while only ever
// marshaling the underlying sha256 state at exact 64-byte block boundaries so bytes [36..100)
// are guaranteed all 0x00 with zero raw transcript text residue.
type alignedPrefixHasher struct {
	h             hash.Hash
	alignedOffset int64
	pending       [sha256BlockSize]byte
	pendingLen    int
}

func newAlignedPrefixHasher() *alignedPrefixHasher {
	return &alignedPrefixHasher{
		h: sha256.New(),
	}
}

func isZeroAlignedHashState(state []byte) bool {
	if len(state) != sha256MarshaledBytes {
		return false
	}
	for i := 36; i < 100; i++ {
		if state[i] != 0 {
			return false
		}
	}
	return true
}

func (p *alignedPrefixHasher) Write(data []byte) {
	if len(data) == 0 {
		return
	}
	if p.pendingLen > 0 {
		need := sha256BlockSize - p.pendingLen
		if len(data) < need {
			copy(p.pending[p.pendingLen:], data)
			p.pendingLen += len(data)
			return
		}
		copy(p.pending[p.pendingLen:], data[:need])
		_, _ = p.h.Write(p.pending[:])
		p.alignedOffset += sha256BlockSize
		p.pendingLen = 0
		data = data[need:]
	}
	if full := (len(data) / sha256BlockSize) * sha256BlockSize; full > 0 {
		_, _ = p.h.Write(data[:full])
		p.alignedOffset += int64(full)
		data = data[full:]
	}
	if len(data) > 0 {
		copy(p.pending[:], data)
		p.pendingLen = len(data)
	}
}

func (p *alignedPrefixHasher) Snapshot() (alignedOffset int64, alignedState []byte, fullSHA256 string, err error) {
	bm, ok := p.h.(encoding.BinaryMarshaler)
	if !ok {
		return 0, nil, "", errors.New("sha256 missing BinaryMarshaler")
	}
	st, err := bm.MarshalBinary()
	if err != nil {
		return 0, nil, "", err
	}
	if !isZeroAlignedHashState(st) {
		return 0, nil, "", errors.New("sha256 marshaled state is not block-aligned zero-residue")
	}
	tmp := sha256.New()
	bu, ok := tmp.(encoding.BinaryUnmarshaler)
	if !ok {
		return 0, nil, "", errors.New("sha256 missing BinaryUnmarshaler")
	}
	if err := bu.UnmarshalBinary(st); err != nil {
		return 0, nil, "", err
	}
	if p.pendingLen > 0 {
		_, _ = tmp.Write(p.pending[:p.pendingLen])
	}
	return p.alignedOffset, st, hex.EncodeToString(tmp.Sum(nil)), nil
}

func restoreAlignedPrefixHasher(f *os.File, alignedOffset int64, alignedState []byte, curOffset int64, expectedFullSHA string) (*alignedPrefixHasher, error) {
	if curOffset == 0 {
		return newAlignedPrefixHasher(), nil
	}
	if alignedOffset < 0 || alignedOffset%sha256BlockSize != 0 || alignedOffset > curOffset || curOffset-alignedOffset >= sha256BlockSize {
		return nil, errors.New("invalid aligned prefix offset")
	}
	if !isZeroAlignedHashState(alignedState) || expectedFullSHA == "" {
		return nil, errors.New("invalid aligned prefix hash state")
	}
	h := sha256.New()
	bu, ok := h.(encoding.BinaryUnmarshaler)
	if !ok {
		return nil, errors.New("sha256 missing BinaryUnmarshaler")
	}
	if err := bu.UnmarshalBinary(alignedState); err != nil {
		return nil, err
	}
	ph := &alignedPrefixHasher{
		h:             h,
		alignedOffset: alignedOffset,
	}
	rem := int(curOffset - alignedOffset)
	if rem > 0 {
		n, err := f.ReadAt(ph.pending[:rem], alignedOffset)
		if n < rem {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		ph.pendingLen = rem
	}
	_, _, gotSHA, err := ph.Snapshot()
	if err != nil || gotSHA != expectedFullSHA {
		return nil, errors.New("restored prefix sha256 mismatch")
	}
	return ph, nil
}

func modelUsageMapsEqual(a, b map[string]hud.ModelTokenUsage) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

func computeExpectedMigratedCursor(disk CursorState, cand ScanCandidate) CursorState {
	next := cand.Cursor.clone()
	next.SchemaVersion = cursorSchemaVersion
	next.CorrelationEncodingVersion = cursorCorrelationEncodingVer
	next.SanitizationVersion = cursorSanitizationVer
	next.TelemetryFieldsVersion = cursorTelemetryFieldsVersion

	switch {
	case disk.SourceGen > 0 && !disk.SourceGenUnanchored:
		// Already anchored positive generation: preserve strictly without bumping.
		next.SourceGen = disk.SourceGen
		next.SourceGenUnanchored = false
		next.UnanchoredSawRebuild = false
	case disk.SourceGen > 0 && disk.SourceGenUnanchored:
		if cand.CostEnabled {
			if disk.UnanchoredSawRebuild {
				next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
			} else {
				next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
			}
			next.SourceGenUnanchored = false
			next.UnanchoredSawRebuild = false
		} else {
			next.SourceGen = disk.SourceGen
			next.SourceGenUnanchored = true
			next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
		}
	default:
		// Continuous zero-gen legacy v3 cursor (disk.SourceGen == 0).
		if cand.CostEnabled {
			if disk.UnanchoredSawRebuild {
				next.SourceGen = maxUint64(1, cand.PersistedSourceGen) + 1
			} else {
				next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
			}
			next.SourceGenUnanchored = false
			next.UnanchoredSawRebuild = false
		} else {
			next.SourceGen = 1
			next.SourceGenUnanchored = true
			next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
		}
	}
	return next
}

func isCompatibleMigrationWinner(disk, expected CursorState) bool {
	return disk.SourceGen == expected.SourceGen &&
		disk.SourceGenUnanchored == expected.SourceGenUnanchored &&
		disk.UnanchoredSawRebuild == expected.UnanchoredSawRebuild &&
		disk.InputTokens == expected.InputTokens &&
		disk.OutputTokens == expected.OutputTokens &&
		disk.CacheReadTokens == expected.CacheReadTokens &&
		disk.CacheWriteTokens == expected.CacheWriteTokens &&
		modelUsageMapsEqual(disk.ModelUsage, expected.ModelUsage)
}

func verifyTelemetryMigration(disk CursorState, hasDisk bool, cand ScanCandidate, liveF *os.File, liveSize int64, liveInode uint64) (next CursorState, needWrite bool, ok bool) {
	if cand.Kind != CandidateTelemetryMigration || !hasDisk {
		return disk, false, false
	}
	expected := computeExpectedMigratedCursor(disk, cand)

	// Concurrent winner check: converge idempotently ONLY when equal-offset, continuous,
	// valid aligned prefix hash state, AND compatible. If disk's AlignedPrefixHashState is
	// corrupted despite TelemetryFieldsVersion >= 1, fall through to repair disk state.
	if disk.TelemetryFieldsVersion >= cursorTelemetryFieldsVersion {
		if _, rErr := restoreAlignedPrefixHasher(liveF, disk.AlignedPrefixOffset, disk.AlignedPrefixHashState, disk.Offset, disk.FullPrefixSHA256); rErr == nil {
			if cand.ProbeOffset == disk.Offset &&
				isCursorContinuousWithFile(disk, liveF, liveSize, liveInode) &&
				isCompatibleMigrationWinner(disk, expected) {
				return disk, false, true
			}
			return disk, false, false
		}
	}

	if cand.BaseSourceGen != disk.SourceGen || cand.ProbeOffset < disk.Offset {
		return disk, false, false
	}
	if !isCursorContinuousWithFile(disk, liveF, liveSize, liveInode) {
		return disk, false, false
	}
	if cand.BaseOffset <= 0 || cand.BaseOffset > liveSize || cand.BaseOffset > cand.ProbeOffset {
		return disk, false, false
	}
	if !hasNewlineBefore(liveF, cand.BaseOffset) {
		return disk, false, false
	}
	baseTail, err := computeTailWindowAnchor(liveF, cand.BaseOffset)
	if err != nil || cand.BaseTailAnchor == "" || baseTail != cand.BaseTailAnchor {
		return disk, false, false
	}
	if !verifyCandidateScanAndProbeAnchors(cand, liveF, liveSize, liveInode) {
		return disk, false, false
	}
	return expected, true, true
}
