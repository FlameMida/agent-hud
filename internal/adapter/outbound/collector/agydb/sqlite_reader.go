package agydb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"unicode/utf16"
)

const (
	maxScanAttempts = 4
	maxBTreeDepth   = 32
	maxRecordHdrLen = 64 * 1024
)

var (
	// ErrTornRead indicates repeated concurrent modifications prevented a consistent read across max attempts.
	ErrTornRead = errors.New("agydb: database changed during read (max attempts exceeded)")
	// ErrCorruptDB indicates structural B-tree, header, or record corruption.
	ErrCorruptDB = errors.New("agydb: corrupt SQLite3 structure")
)

// GenMetadataRow is a single row streamed from gen_metadata.
type GenMetadataRow struct {
	Idx       int64
	Data      []byte
	Oversized bool
}

// StepRow is a single row streamed from steps.
type StepRow struct {
	Idx       int64
	StepType  int64
	Status    int64
	Payload   []byte
	Oversized bool
}

// ScanSink receives streamed rows from one isolated scan attempt.
type ScanSink interface {
	OnGen(GenMetadataRow) error
	OnStep(StepRow) error
}

// ScanSummary summarizes a verified consistent database scan.
type ScanSummary struct {
	Identity         DBVersionIdentity
	PhysicalGenCount int64
	MaxGenIdx        int64
	BTreePagesRead   int
}

type logicalDBReader struct {
	budget       *OperationBudget
	dbFile       *os.File
	walFile      *os.File
	walOffsets   map[uint32]int64
	pageSize     int
	usableSize   int
	logicalPages uint32
	encoding     uint32
	pageBuf      []byte
	pagesRead    int
}

func (r *logicalDBReader) readPageInto(pgno uint32, dst []byte) error {
	if pgno == 0 || pgno > r.logicalPages {
		return fmt.Errorf("%w: page %d out of bounds (1..%d)", ErrCorruptDB, pgno, r.logicalPages)
	}
	if err := r.budget.ChargePage(); err != nil {
		return err
	}
	if err := r.budget.ChargeRead(int64(r.pageSize)); err != nil {
		return err
	}
	r.pagesRead++

	if off, ok := r.walOffsets[pgno]; ok && r.walFile != nil {
		if _, err := readFullAt(r.walFile, dst[:r.pageSize], off); err != nil {
			return err
		}
		return nil
	}
	fileOff := int64(pgno-1) * int64(r.pageSize)
	if _, err := readFullAt(r.dbFile, dst[:r.pageSize], fileOff); err != nil {
		return err
	}
	return nil
}

func (r *logicalDBReader) readOverflowNext(pgno uint32) (uint32, error) {
	if pgno == 0 || pgno > r.logicalPages {
		return 0, fmt.Errorf("%w: overflow page %d out of bounds", ErrCorruptDB, pgno)
	}
	if err := r.budget.ChargePage(); err != nil {
		return 0, err
	}
	if err := r.budget.ChargeRead(4); err != nil {
		return 0, err
	}
	r.pagesRead++
	var buf [4]byte
	if off, ok := r.walOffsets[pgno]; ok && r.walFile != nil {
		if _, err := readFullAt(r.walFile, buf[:], off); err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint32(buf[:]), nil
	}
	fileOff := int64(pgno-1) * int64(r.pageSize)
	if _, err := readFullAt(r.dbFile, buf[:], fileOff); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(buf[:]), nil
}

func (r *logicalDBReader) readOverflowChunk(pgno uint32, dst []byte) (nextPgno uint32, err error) {
	if pgno == 0 || pgno > r.logicalPages {
		return 0, fmt.Errorf("%w: overflow page %d out of bounds", ErrCorruptDB, pgno)
	}
	if err := r.budget.ChargePage(); err != nil {
		return 0, err
	}
	need := 4 + len(dst)
	if need > r.usableSize {
		return 0, fmt.Errorf("%w: overflow read exceeds usable size", ErrCorruptDB)
	}
	if err := r.budget.ChargeRead(int64(need)); err != nil {
		return 0, err
	}
	r.pagesRead++

	var baseOff int64
	f := r.dbFile
	if off, ok := r.walOffsets[pgno]; ok && r.walFile != nil {
		f = r.walFile
		baseOff = off
	} else {
		baseOff = int64(pgno-1) * int64(r.pageSize)
	}
	var hdr [4]byte
	if _, err := readFullAt(f, hdr[:], baseOff); err != nil {
		return 0, err
	}
	if len(dst) > 0 {
		if _, err := readFullAt(f, dst, baseOff+4); err != nil {
			return 0, err
		}
	}
	return binary.BigEndian.Uint32(hdr[:]), nil
}

// ScanDatabase performs a zero-mutation, budget-enforced streaming scan of gen_metadata and steps
// inside an attempt-local ScanSink with up to 4 pre/post consistency retries.
func ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error) {
	if newSink == nil {
		return nil, nil, errors.New("agydb: newSink is required")
	}
	if err := budget.Check(); err != nil {
		return nil, nil, err
	}

	var lastTorn error
	for attempt := 0; attempt < maxScanAttempts; attempt++ {
		if err := budget.Check(); err != nil {
			return nil, nil, err
		}
		summary, sink, retryable, err := scanOnce(budget, cliDir, convID, newSink, attempt)
		if err == nil {
			return summary, sink, nil
		}
		if !retryable {
			return nil, nil, err
		}
		lastTorn = err
	}
	if lastTorn != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrTornRead, lastTorn)
	}
	return nil, nil, ErrTornRead
}

func scanOnce(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink, attempt int) (*ScanSummary, ScanSink, bool, error) {
	pinned, err := openPinnedConvDir(cliDir, convID)
	if err != nil {
		return nil, nil, false, err
	}
	defer pinned.Close()

	preSnap, dbFile, walFile, err := readVersionTagOnPinned(budget, pinned, true)
	if dbFile != nil {
		defer func() { _ = dbFile.Close() }()
	}
	if walFile != nil {
		defer func() { _ = walFile.Close() }()
	}
	if err != nil {
		return nil, nil, false, err
	}

	// Allocate single reusable page buffer for the attempt.
	if err := budget.ChargeAlloc(int64(preSnap.pageSize)); err != nil {
		return nil, nil, false, err
	}
	pageBuf := make([]byte, preSnap.pageSize)

	rawPages := preSnap.identity.DBSize / int64(preSnap.pageSize)
	if rawPages < 0 || rawPages > math.MaxUint32 {
		return nil, nil, false, fmt.Errorf("%w: invalid logical page count %d", ErrCorruptDB, rawPages)
	}
	logicalPages := uint32(rawPages)
	if preSnap.identity.HasWAL && preSnap.identity.CommittedDBPages > 0 {
		logicalPages = preSnap.identity.CommittedDBPages
	}
	if logicalPages == 0 {
		return nil, nil, false, fmt.Errorf("%w: zero logical pages", ErrCorruptDB)
	}

	reader := &logicalDBReader{
		budget:       budget,
		dbFile:       dbFile,
		walFile:      walFile,
		walOffsets:   preSnap.wal.PageOffsets,
		pageSize:     preSnap.pageSize,
		usableSize:   preSnap.pageSize,
		logicalPages: logicalPages,
		encoding:     1,
		pageBuf:      pageBuf,
	}

	// Re-parse authoritative 100B DB header from committed logical Page 1 (may live in WAL!).
	if err := reader.readPageInto(1, pageBuf); err != nil {
		return nil, nil, true, err
	}
	p1PageSize, err := parseDBPageSizeFromHeader(pageBuf[:100])
	if err != nil {
		return nil, nil, true, err
	}
	if p1PageSize != preSnap.pageSize {
		return nil, nil, true, fmt.Errorf("%w: committed page 1 page size changed", ErrCorruptDB)
	}
	reserved := int(pageBuf[20])
	usable := p1PageSize - reserved
	if usable < 480 {
		return nil, nil, false, fmt.Errorf("%w: usable page size %d < 480", ErrCorruptDB, usable)
	}
	reader.usableSize = usable
	reader.encoding = binary.BigEndian.Uint32(pageBuf[56:60])
	if reader.encoding == 0 {
		reader.encoding = 1
	}

	// 1. Scan sqlite_schema rooted at Page 1 to locate gen_metadata and steps.
	type schemaEntry struct {
		rootPage uint32
		schema   *tableSchema
	}
	tables := make(map[string]schemaEntry)
	err = reader.walkTableBTree(1, make(map[uint32]struct{}), 0, func(rowid int64, cell *cellPayload) error {
		cols, err := cell.parseHeader()
		if err != nil {
			return err
		}
		if len(cols) < 5 {
			return nil
		}
		typStr, ok, err := cell.readText(cols, 0, reader.encoding)
		if err != nil || !ok || !strings.EqualFold(typStr, "table") {
			return err
		}
		tblName, ok, err := cell.readText(cols, 1, reader.encoding)
		if err != nil || !ok {
			return err
		}
		lowerName := strings.ToLower(tblName)
		if lowerName != "gen_metadata" && lowerName != "steps" {
			return nil
		}
		sqlStr, ok, err := cell.readText(cols, 4, reader.encoding)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: target table %s missing sql DDL", ErrCorruptDB, lowerName)
		}
		ts, ddlErr := parseCreateTableDDL(sqlStr)
		if ddlErr != nil {
			return ddlErr
		}
		rootPg, ok, err := cell.readInt(cols, 3)
		if err != nil {
			return err
		}
		if !ok || rootPg < 1 || rootPg > int64(reader.logicalPages) || rootPg > math.MaxUint32 {
			return fmt.Errorf("%w: target table %s invalid rootpage %d", ErrCorruptDB, lowerName, rootPg)
		}
		tables[lowerName] = schemaEntry{rootPage: uint32(rootPg), schema: ts}
		return nil
	})
	if err != nil {
		return nil, nil, shouldRetryMidScanErr(budget, pinned, preSnap, err), err
	}

	var genSchema *tableSchema
	if ent, ok := tables["gen_metadata"]; ok {
		genSchema = ent.schema
	}
	var stepsSchema *tableSchema
	if ent, ok := tables["steps"]; ok {
		stepsSchema = ent.schema
	}

	// Fresh attempt-local ScanSink (completely discarded if post-scan verification fails).
	sink := newSink()
	var physicalGenCount int64
	var maxGenIdx int64
	hasGenIdx := false

	// 2. Scan gen_metadata if present.
	if genSchema != nil {
		ent := tables["gen_metadata"]
		idxCol := genSchema.columnIndex("idx")
		dataCol := genSchema.columnIndex("data")
		err = reader.walkTableBTree(ent.rootPage, make(map[uint32]struct{}), 0, func(rowid int64, cell *cellPayload) error {
			if err := budget.ChargeRow(); err != nil {
				return err
			}
			cols, err := cell.parseHeader()
			if err != nil {
				return err
			}
			idxVal, err := readTableIntColumn(genSchema, cols, idxCol, rowid, cell)
			if err != nil {
				return err
			}
			dataVal, oversized, err := readTableBlobColumn(genSchema, cols, dataCol, cell)
			if err != nil {
				return err
			}
			physicalGenCount++
			if !hasGenIdx || idxVal > maxGenIdx {
				maxGenIdx = idxVal
				hasGenIdx = true
			}
			return sink.OnGen(GenMetadataRow{
				Idx:       idxVal,
				Data:      dataVal,
				Oversized: oversized,
			})
		})
		if err != nil {
			return nil, nil, shouldRetryMidScanErr(budget, pinned, preSnap, err), err
		}
	}

	// 3. Scan steps if present.
	if stepsSchema != nil {
		ent := tables["steps"]
		idxCol := stepsSchema.columnIndex("idx")
		typeCol := stepsSchema.columnIndex("step_type")
		statusCol := stepsSchema.columnIndex("status")
		payloadCol := stepsSchema.columnIndex("step_payload")
		err = reader.walkTableBTree(ent.rootPage, make(map[uint32]struct{}), 0, func(rowid int64, cell *cellPayload) error {
			if err := budget.ChargeRow(); err != nil {
				return err
			}
			cols, err := cell.parseHeader()
			if err != nil {
				return err
			}
			idxVal, err := readTableIntColumn(stepsSchema, cols, idxCol, rowid, cell)
			if err != nil {
				return err
			}
			typeVal, err := readTableIntColumn(stepsSchema, cols, typeCol, rowid, cell)
			if err != nil {
				return err
			}
			statusVal, err := readTableIntColumn(stepsSchema, cols, statusCol, rowid, cell)
			if err != nil {
				return err
			}
			payloadVal, oversized, err := readTableBlobColumn(stepsSchema, cols, payloadCol, cell)
			if err != nil {
				return err
			}
			return sink.OnStep(StepRow{
				Idx:       idxVal,
				StepType:  typeVal,
				Status:    statusVal,
				Payload:   payloadVal,
				Oversized: oversized,
			})
		})
		if err != nil {
			return nil, nil, shouldRetryMidScanErr(budget, pinned, preSnap, err), err
		}
	}

	runTestBeforePostVerifyHook(attempt)

	// 4. Post-scan verification: re-verify pinned directories, absence of -journal, os.SameFile,
	// and EqualForScanConsistency (which enforces DBContentSHA256 equality whenever computed).
	postSnap, postDB, postWAL, err := readVersionTagOnPinned(budget, pinned, false)
	if postDB != nil {
		_ = postDB.Close()
	}
	if postWAL != nil {
		_ = postWAL.Close()
	}
	if err != nil {
		if errors.Is(err, ErrNonEmptyJournal) || errors.Is(err, ErrPathEscape) || errors.Is(err, ErrBudgetExceeded) {
			return nil, nil, false, err
		}
		return nil, nil, true, err
	}
	if !os.SameFile(preSnap.dbInfo, postSnap.dbInfo) {
		return nil, nil, true, errors.New("db file identity changed during scan")
	}
	if preSnap.identity.HasWAL != postSnap.identity.HasWAL {
		return nil, nil, true, errors.New("wal presence changed during scan")
	}
	if preSnap.identity.HasWAL && !os.SameFile(preSnap.walInfo, postSnap.walInfo) {
		return nil, nil, true, errors.New("wal file identity changed during scan")
	}
	if !preSnap.identity.EqualForScanConsistency(postSnap.identity) {
		return nil, nil, true, errors.New("database snapshot changed during scan")
	}

	return &ScanSummary{
		Identity:         postSnap.identity,
		PhysicalGenCount: physicalGenCount,
		MaxGenIdx:        maxGenIdx,
		BTreePagesRead:   reader.pagesRead,
	}, sink, false, nil
}

func shouldRetryMidScanErr(budget *OperationBudget, pinned *pinnedConvDir, preSnap openDBSnapshot, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrBudgetExceeded) || errors.Is(err, ErrPathEscape) || errors.Is(err, ErrNonEmptyJournal) || errors.Is(err, errUnsupportedDDL) {
		return false
	}
	if budget.Check() != nil {
		return false
	}
	postSnap, postDB, postWAL, pErr := readVersionTagOnPinned(budget, pinned, false)
	if postDB != nil {
		_ = postDB.Close()
	}
	if postWAL != nil {
		_ = postWAL.Close()
	}
	if pErr != nil {
		return false
	}
	if !os.SameFile(preSnap.dbInfo, postSnap.dbInfo) {
		return true
	}
	if preSnap.identity.HasWAL != postSnap.identity.HasWAL {
		return true
	}
	if preSnap.identity.HasWAL && !os.SameFile(preSnap.walInfo, postSnap.walInfo) {
		return true
	}
	return !preSnap.identity.EqualForScanConsistency(postSnap.identity)
}

func (r *logicalDBReader) walkTableBTree(
	pgno uint32,
	visited map[uint32]struct{},
	depth int,
	onRow func(rowid int64, cell *cellPayload) error,
) error {
	if depth > maxBTreeDepth {
		return fmt.Errorf("%w: b-tree depth exceeded", ErrCorruptDB)
	}
	if _, dup := visited[pgno]; dup {
		return fmt.Errorf("%w: cycle detected at page %d", ErrCorruptDB, pgno)
	}
	visited[pgno] = struct{}{}

	if err := r.readPageInto(pgno, r.pageBuf); err != nil {
		return err
	}

	hdrOff := 0
	if pgno == 1 {
		hdrOff = 100
	}
	if hdrOff+8 > r.usableSize {
		return fmt.Errorf("%w: page header exceeds usable size", ErrCorruptDB)
	}

	pageType := r.pageBuf[hdrOff]
	cellCount := int(binary.BigEndian.Uint16(r.pageBuf[hdrOff+3 : hdrOff+5]))
	cellContentOff := int(binary.BigEndian.Uint16(r.pageBuf[hdrOff+5 : hdrOff+7]))
	if cellContentOff == 0 {
		cellContentOff = 65536
	}

	switch pageType {
	case 0x05: // Interior table B-tree page.
		if hdrOff+12 > r.usableSize {
			return fmt.Errorf("%w: interior page header truncated", ErrCorruptDB)
		}
		rightMost := binary.BigEndian.Uint32(r.pageBuf[hdrOff+8 : hdrOff+12])
		ptrOff := hdrOff + 12
		if ptrOff+cellCount*2 > r.usableSize {
			return fmt.Errorf("%w: interior cell pointer array out of bounds", ErrCorruptDB)
		}
		// Extract all child page numbers before releasing reusable pageBuf for recursion.
		children := make([]uint32, 0, cellCount+1)
		for i := 0; i < cellCount; i++ {
			cp := int(binary.BigEndian.Uint16(r.pageBuf[ptrOff+i*2 : ptrOff+i*2+2]))
			if cp < ptrOff+cellCount*2 || cp+4 > r.usableSize {
				return fmt.Errorf("%w: interior cell pointer %d out of bounds", ErrCorruptDB, cp)
			}
			child := binary.BigEndian.Uint32(r.pageBuf[cp : cp+4])
			children = append(children, child)
		}
		children = append(children, rightMost)
		for _, child := range children {
			if err := r.walkTableBTree(child, visited, depth+1, onRow); err != nil {
				return err
			}
		}
		return nil

	case 0x0d: // Leaf table B-tree page.
		ptrOff := hdrOff + 8
		if ptrOff+cellCount*2 > r.usableSize {
			return fmt.Errorf("%w: leaf cell pointer array out of bounds", ErrCorruptDB)
		}
		// Pin a copy of the leaf page ONLY if a cell overflows? No: overflow reads use readOverflowChunk
		// directly from disk/WAL without touching r.pageBuf, so r.pageBuf stays valid across all cells!
		if r.usableSize < 480 {
			return fmt.Errorf("%w: invalid usable page size %d", ErrCorruptDB, r.usableSize)
		}
		U := uint64(r.usableSize)
		X := U - 35
		M := ((U - 12) * 32 / 255) - 23

		for i := 0; i < cellCount; i++ {
			if err := r.budget.Check(); err != nil {
				return err
			}
			cp := int(binary.BigEndian.Uint16(r.pageBuf[ptrOff+i*2 : ptrOff+i*2+2]))
			if cp < ptrOff+cellCount*2 || cp >= r.usableSize {
				return fmt.Errorf("%w: leaf cell pointer %d out of bounds", ErrCorruptDB, cp)
			}
			if cellContentOff <= r.usableSize && cp < cellContentOff {
				return fmt.Errorf("%w: leaf cell pointer %d before cell content area %d", ErrCorruptDB, cp, cellContentOff)
			}

			pos := cp
			P, n1, ok := readSQLiteVarint(r.pageBuf[pos:r.usableSize])
			if !ok {
				return fmt.Errorf("%w: truncated cell payload size", ErrCorruptDB)
			}
			pos += n1
			rawRowid, n2, ok := readSQLiteVarint(r.pageBuf[pos:r.usableSize])
			if !ok {
				return fmt.Errorf("%w: truncated cell rowid", ErrCorruptDB)
			}
			pos += n2

			// Exact 3 SQLite local/overflow branches.
			var localLen uint64
			hasOverflow := false
			if P <= X {
				localLen = P
			} else {
				hasOverflow = true
				K := M + ((P - M) % (U - 4))
				if K <= X {
					localLen = K
				} else {
					localLen = M
				}
			}
			availSpace := r.usableSize - pos
			if availSpace < 0 || localLen > uint64(availSpace) || localLen > math.MaxInt {
				return fmt.Errorf("%w: local payload %d exceeds usable page space", ErrCorruptDB, localLen)
			}
			localBytes := int(localLen)
			local := r.pageBuf[pos : pos+localBytes]
			pos += localBytes

			var firstOverflow uint32
			if hasOverflow {
				if pos+4 > r.usableSize {
					return fmt.Errorf("%w: truncated overflow page pointer", ErrCorruptDB)
				}
				firstOverflow = binary.BigEndian.Uint32(r.pageBuf[pos : pos+4])
			}

			cell := &cellPayload{
				reader:        r,
				local:         local,
				totalSize:     P,
				firstOverflow: firstOverflow,
			}
			if err := onRow(int64(rawRowid), cell); err != nil { //nolint:gosec // SQLite 9-byte rowid varint is signed two's-complement int64.
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("%w: unexpected table b-tree page type 0x%02x", ErrCorruptDB, pageType)
	}
}

func readSQLiteVarint(b []byte) (val uint64, n int, ok bool) {
	for i := 0; i < 8; i++ {
		if i >= len(b) {
			return 0, 0, false
		}
		c := b[i]
		val = (val << 7) | uint64(c&0x7f)
		if c&0x80 == 0 {
			return val, i + 1, true
		}
	}
	if len(b) < 9 {
		return 0, 0, false
	}
	val = (val << 8) | uint64(b[8])
	return val, 9, true
}

type recordColSpec struct {
	serialType uint64
	offset     uint64 // byte offset within payload
	length     uint64
}

type cellPayload struct {
	reader        *logicalDBReader
	local         []byte
	totalSize     uint64
	firstOverflow uint32
	// Lazily resolved overflow chain page numbers (index 0 = firstOverflow).
	overflowPages []uint32
	overflowSeen  map[uint32]struct{}
	overflowDone  bool
}

func (c *cellPayload) overflowPageAt(idx int) (uint32, error) {
	if c.firstOverflow == 0 {
		return 0, fmt.Errorf("%w: unexpected end of overflow chain", ErrCorruptDB)
	}
	if len(c.overflowPages) == 0 {
		c.overflowPages = []uint32{c.firstOverflow}
		c.overflowSeen = map[uint32]struct{}{c.firstOverflow: {}}
	}
	for len(c.overflowPages) <= idx {
		if c.overflowDone {
			return 0, fmt.Errorf("%w: overflow chain shorter than payload", ErrCorruptDB)
		}
		last := c.overflowPages[len(c.overflowPages)-1]
		next, err := c.reader.readOverflowNext(last)
		if err != nil {
			return 0, err
		}
		if next == 0 {
			c.overflowDone = true
			return 0, fmt.Errorf("%w: premature overflow chain termination", ErrCorruptDB)
		}
		if _, dup := c.overflowSeen[next]; dup {
			return 0, fmt.Errorf("%w: overflow page cycle at %d", ErrCorruptDB, next)
		}
		c.overflowSeen[next] = struct{}{}
		c.overflowPages = append(c.overflowPages, next)
	}
	return c.overflowPages[idx], nil
}

// readSlice reads exactly length bytes starting at payload offset off into a newly allocated slice
// (charged against OperationBudget). Callers must check length <= MaxSingleBlobBytes first.
func (c *cellPayload) readSlice(off, length uint64) ([]byte, error) {
	if length == 0 {
		return nil, nil
	}
	if off > c.totalSize || length > c.totalSize-off {
		return nil, fmt.Errorf("%w: record field [%d..%d) exceeds payload %d", ErrCorruptDB, off, off+length, c.totalSize)
	}
	if length > uint64(MaxSingleBlobBytes) {
		return nil, ErrBudgetExceeded
	}
	if err := c.reader.budget.ChargeAlloc(int64(length)); err != nil {
		return nil, err
	}
	out := make([]byte, length)
	if err := c.readInto(off, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *cellPayload) readInto(off uint64, dst []byte) error {
	if len(dst) == 0 {
		return nil
	}
	if off > c.totalSize || uint64(len(dst)) > c.totalSize-off {
		return fmt.Errorf("%w: read out of cell payload bounds", ErrCorruptDB)
	}
	localLen := uint64(len(c.local))
	written := 0
	curOff := off

	if curOff < localLen {
		delta := localLen - curOff
		take := len(dst)
		if delta < uint64(take) {
			take = int(delta) //nolint:gosec // Bounded strictly below len(dst) (positive int).
		}
		copy(dst[:take], c.local[curOff:curOff+uint64(take)])
		written += take
		curOff += uint64(take)
	}

	if written == len(dst) {
		return nil
	}

	if c.reader.usableSize < 5 {
		return fmt.Errorf("%w: invalid overflow chunk size", ErrCorruptDB)
	}
	chunkCapInt := c.reader.usableSize - 4
	chunkCap := uint64(chunkCapInt)

	for written < len(dst) {
		if err := c.reader.budget.Check(); err != nil {
			return err
		}
		rel := curOff - localLen
		pageIdxU := rel / chunkCap
		if pageIdxU > math.MaxInt {
			return fmt.Errorf("%w: overflow page index overflow", ErrCorruptDB)
		}
		pageIdx := int(pageIdxU)
		inPageOff := int(rel % chunkCap) //nolint:gosec // Bounded strictly below chunkCap <= 65532.
		pgno, err := c.overflowPageAt(pageIdx)
		if err != nil {
			return err
		}
		avail := chunkCapInt - inPageOff
		take := len(dst) - written
		if avail < take {
			take = avail
		}
		if inPageOff == 0 {
			nextPg, err := c.reader.readOverflowChunk(pgno, dst[written:written+take])
			if err != nil {
				return err
			}
			// Cache next overflow page pointer opportunistically to avoid redundant reads.
			if len(c.overflowPages) == pageIdx+1 {
				if nextPg == 0 {
					c.overflowDone = true
				} else {
					if _, dup := c.overflowSeen[nextPg]; dup {
						return fmt.Errorf("%w: overflow page cycle at %d", ErrCorruptDB, nextPg)
					}
					c.overflowSeen[nextPg] = struct{}{}
					c.overflowPages = append(c.overflowPages, nextPg)
				}
			}
		} else {
			// Read slice starting at inPageOff inside overflow page.
			if err := c.reader.budget.ChargePage(); err != nil {
				return err
			}
			if err := c.reader.budget.ChargeRead(int64(take)); err != nil {
				return err
			}
			c.reader.pagesRead++
			var baseOff int64
			f := c.reader.dbFile
			if walOff, ok := c.reader.walOffsets[pgno]; ok && c.reader.walFile != nil {
				f = c.reader.walFile
				baseOff = walOff
			} else {
				baseOff = int64(pgno-1) * int64(c.reader.pageSize)
			}
			if _, err := readFullAt(f, dst[written:written+take], baseOff+4+int64(inPageOff)); err != nil {
				return err
			}
		}
		written += take
		curOff += uint64(take)
	}
	return nil
}

func (c *cellPayload) parseHeader() ([]recordColSpec, error) {
	if c.totalSize == 0 {
		return nil, fmt.Errorf("%w: empty record", ErrCorruptDB)
	}
	var headPrefix [9]byte
	preLen := uint64(9)
	if c.totalSize < preLen {
		preLen = c.totalSize
	}
	if err := c.readInto(0, headPrefix[:preLen]); err != nil {
		return nil, err
	}
	hdrSize, n1, ok := readSQLiteVarint(headPrefix[:preLen])
	if !ok || n1 < 0 || hdrSize < uint64(n1) || hdrSize > c.totalSize || hdrSize > maxRecordHdrLen {
		return nil, fmt.Errorf("%w: invalid record header size %d", ErrCorruptDB, hdrSize)
	}

	var hdrBuf []byte
	if hdrSize <= uint64(len(c.local)) {
		hdrBuf = c.local[:hdrSize]
	} else {
		var err error
		hdrBuf, err = c.readSlice(0, hdrSize)
		if err != nil {
			return nil, err
		}
	}

	var cols []recordColSpec
	pos := n1
	dataOff := hdrSize
	for pos < int(hdrSize) {
		st, n, ok := readSQLiteVarint(hdrBuf[pos:])
		if !ok {
			return nil, fmt.Errorf("%w: truncated record serial type", ErrCorruptDB)
		}
		pos += n
		sz, err := serialTypeLength(st)
		if err != nil {
			return nil, err
		}
		if dataOff > c.totalSize || sz > c.totalSize-dataOff {
			return nil, fmt.Errorf("%w: record body exceeds cell payload", ErrCorruptDB)
		}
		cols = append(cols, recordColSpec{
			serialType: st,
			offset:     dataOff,
			length:     sz,
		})
		dataOff += sz
	}
	return cols, nil
}

func serialTypeLength(st uint64) (uint64, error) {
	switch st {
	case 0, 8, 9:
		return 0, nil
	case 1:
		return 1, nil
	case 2:
		return 2, nil
	case 3:
		return 3, nil
	case 4:
		return 4, nil
	case 5:
		return 6, nil
	case 6, 7:
		return 8, nil
	case 10, 11:
		return 0, fmt.Errorf("%w: reserved serial type %d", ErrCorruptDB, st)
	default:
		if st%2 == 0 {
			return (st - 12) / 2, nil
		}
		return (st - 13) / 2, nil
	}
}

func (c *cellPayload) readInt(cols []recordColSpec, idx int) (int64, bool, error) {
	if idx < 0 || idx >= len(cols) {
		return 0, false, nil
	}
	col := cols[idx]
	switch col.serialType {
	case 0:
		return 0, false, nil
	case 8:
		return 0, true, nil
	case 9:
		return 1, true, nil
	case 1, 2, 3, 4, 5, 6:
		var buf [8]byte
		if err := c.readInto(col.offset, buf[:col.length]); err != nil {
			return 0, false, err
		}
		return decodeSignedBE(buf[:col.length]), true, nil
	case 7:
		var buf [8]byte
		if err := c.readInto(col.offset, buf[:8]); err != nil {
			return 0, false, err
		}
		f := math.Float64frombits(binary.BigEndian.Uint64(buf[:]))
		return int64(f), true, nil
	default:
		return 0, false, nil
	}
}

func (c *cellPayload) readText(cols []recordColSpec, idx int, encoding uint32) (string, bool, error) {
	if idx < 0 || idx >= len(cols) {
		return "", false, nil
	}
	col := cols[idx]
	if col.serialType < 13 || col.serialType%2 == 0 {
		return "", false, nil
	}
	if col.length == 0 {
		return "", true, nil
	}
	raw, err := c.readSlice(col.offset, col.length)
	if err != nil {
		return "", false, err
	}
	switch encoding {
	case 2: // UTF-16LE
		return decodeUTF16(raw, false), true, nil
	case 3: // UTF-16BE
		return decodeUTF16(raw, true), true, nil
	default:
		return string(raw), true, nil
	}
}

func decodeUTF16(b []byte, bigEndian bool) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		if bigEndian {
			u[i] = binary.BigEndian.Uint16(b[i*2 : i*2+2])
		} else {
			u[i] = binary.LittleEndian.Uint16(b[i*2 : i*2+2])
		}
	}
	return string(utf16.Decode(u))
}

func decodeSignedBE(b []byte) int64 {
	if len(b) == 0 {
		return 0
	}
	var v int64
	if b[0]&0x80 != 0 {
		v = -1
	}
	for _, x := range b {
		v = (v << 8) | int64(x)
	}
	return v
}

func readTableIntColumn(ts *tableSchema, cols []recordColSpec, colIdx int, rowid int64, cell *cellPayload) (int64, error) {
	if colIdx < 0 || colIdx >= len(ts.Columns) {
		return 0, nil
	}
	if ts.Columns[colIdx].IsRowidAlias {
		return rowid, nil
	}
	if colIdx >= len(cols) {
		if ts.Columns[colIdx].HasDefault {
			switch ts.Columns[colIdx].Default.kind {
			case defaultInt:
				return ts.Columns[colIdx].Default.intVal, nil
			case defaultFloat:
				return int64(ts.Columns[colIdx].Default.fltVal), nil
			}
		}
		return 0, nil
	}
	v, ok, err := cell.readInt(cols, colIdx)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	return v, nil
}

func readTableBlobColumn(ts *tableSchema, cols []recordColSpec, colIdx int, cell *cellPayload) ([]byte, bool, error) {
	if colIdx < 0 || colIdx >= len(ts.Columns) {
		return nil, false, nil
	}
	if colIdx >= len(cols) {
		if ts.Columns[colIdx].HasDefault {
			switch ts.Columns[colIdx].Default.kind {
			case defaultBlob:
				return append([]byte(nil), ts.Columns[colIdx].Default.blbVal...), false, nil
			case defaultString:
				return []byte(ts.Columns[colIdx].Default.strVal), false, nil
			}
		}
		return nil, false, nil
	}
	col := cols[colIdx]
	if col.serialType == 0 {
		return nil, false, nil
	}
	if col.serialType < 12 {
		return nil, false, nil
	}
	if col.length > uint64(MaxSingleBlobBytes) {
		// Row-level oversized BLOB: skip allocating/reading overflow pages and flag Oversized=true.
		return nil, true, nil
	}
	if col.length == 0 {
		return []byte{}, false, nil
	}
	data, err := cell.readSlice(col.offset, col.length)
	if err != nil {
		return nil, false, err
	}
	return data, false, nil
}
