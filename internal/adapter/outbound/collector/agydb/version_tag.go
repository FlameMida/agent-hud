package agydb

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/FlameMida/agent-hud/internal/port"
)

var sqliteMagic = []byte("SQLite format 3\x00")

// DBVersionIdentity freezes the exact file + WAL consistency identity for caching and scan verification.
// EqualForCache requires ScanConsistent && StableFileID && HasContentDigest (<= 16 MiB),
// while EqualForScanConsistency allows bounded streaming full scans of >16 MiB DBs or
// platforms without stable file IDs while still checking DBContentSHA256 whenever computed.
type DBVersionIdentity struct {
	ScanConsistent      bool   `json:"scanConsistent"`
	StableFileID        bool   `json:"stableFileId"`
	HasContentDigest    bool   `json:"hasContentDigest"`
	DBDev               uint64 `json:"dbDev"`
	DBIno               uint64 `json:"dbIno"`
	DBSize              int64  `json:"dbSize"`
	DBMtimeNs           int64  `json:"dbMtimeNs"`
	DBHeader100SHA256   string `json:"dbHeader100Sha256"`
	DBContentSHA256     string `json:"dbContentSha256,omitempty"`
	HasWAL              bool   `json:"hasWal"`
	WALDev              uint64 `json:"walDev,omitempty"`
	WALIno              uint64 `json:"walIno,omitempty"`
	WALSize             int64  `json:"walSize,omitempty"`
	WALMtimeNs          int64  `json:"walMtimeNs,omitempty"`
	WALSalt1            uint32 `json:"walSalt1,omitempty"`
	WALSalt2            uint32 `json:"walSalt2,omitempty"`
	MaxCommittedFrame   uint32 `json:"maxCommittedFrame,omitempty"`
	CommittedDBPages    uint32 `json:"committedDbPages,omitempty"`
	LastCommitChecksum0 uint32 `json:"lastCommitChecksum0,omitempty"`
	LastCommitChecksum1 uint32 `json:"lastCommitChecksum1,omitempty"`
	CommittedWALHash    string `json:"committedWalHash,omitempty"`
}

// EqualForCache reports whether cached scan results may be reused without traversing B-tree pages.
func (a DBVersionIdentity) EqualForCache(b DBVersionIdentity) bool {
	if !a.ScanConsistent || !b.ScanConsistent {
		return false
	}
	if !a.StableFileID || !b.StableFileID {
		return false
	}
	if !a.HasContentDigest || !b.HasContentDigest {
		return false
	}
	if a.DBContentSHA256 == "" || a.DBContentSHA256 != b.DBContentSHA256 {
		return false
	}
	return a.equalCoreFields(b)
}

// EqualForScanConsistency reports whether pre-scan and post-scan identities represent a consistent
// snapshot. Whenever both sides computed DBContentSHA256 (<= 16 MiB, regardless of StableFileID),
// the content digests MUST match.
func (a DBVersionIdentity) EqualForScanConsistency(b DBVersionIdentity) bool {
	if !a.ScanConsistent || !b.ScanConsistent {
		return false
	}
	if a.HasContentDigest != b.HasContentDigest {
		return false
	}
	if a.HasContentDigest && b.HasContentDigest {
		if a.DBContentSHA256 == "" || a.DBContentSHA256 != b.DBContentSHA256 {
			return false
		}
	}
	return a.equalCoreFields(b)
}

func (a DBVersionIdentity) equalCoreFields(b DBVersionIdentity) bool {
	if a.DBHeader100SHA256 == "" || a.DBHeader100SHA256 != b.DBHeader100SHA256 {
		return false
	}
	return a.DBDev == b.DBDev &&
		a.DBIno == b.DBIno &&
		a.DBSize == b.DBSize &&
		a.DBMtimeNs == b.DBMtimeNs &&
		a.HasWAL == b.HasWAL &&
		a.WALDev == b.WALDev &&
		a.WALIno == b.WALIno &&
		a.WALSize == b.WALSize &&
		a.WALMtimeNs == b.WALMtimeNs &&
		a.WALSalt1 == b.WALSalt1 &&
		a.WALSalt2 == b.WALSalt2 &&
		a.MaxCommittedFrame == b.MaxCommittedFrame &&
		a.CommittedDBPages == b.CommittedDBPages &&
		a.LastCommitChecksum0 == b.LastCommitChecksum0 &&
		a.LastCommitChecksum1 == b.LastCommitChecksum1 &&
		a.CommittedWALHash == b.CommittedWALHash
}

// SignatureString returns a deterministic compact change signature token for cacheable identities,
// or "" if the identity cannot be verified for SWR/cache reuse.
func (a DBVersionIdentity) SignatureString() string {
	if !a.ScanConsistent || !a.StableFileID || !a.HasContentDigest || a.DBContentSHA256 == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "db:%d:%d:%d:%d:%s:%s|wal:%t:%d:%d:%d:%d:%d:%d:%d:%d:%d:%d:%s",
		a.DBDev, a.DBIno, a.DBSize, a.DBMtimeNs, a.DBHeader100SHA256, a.DBContentSHA256,
		a.HasWAL, a.WALDev, a.WALIno, a.WALSize, a.WALMtimeNs,
		a.WALSalt1, a.WALSalt2, a.MaxCommittedFrame, a.CommittedDBPages,
		a.LastCommitChecksum0, a.LastCommitChecksum1, a.CommittedWALHash,
	)
	return hex.EncodeToString(h.Sum(nil))
}

func parseDBPageSizeFromHeader(hdr []byte) (int, error) {
	if len(hdr) < 100 || !bytes.Equal(hdr[0:16], sqliteMagic) {
		return 0, errors.New("agydb: invalid SQLite3 header magic")
	}
	rawPS := int(binary.BigEndian.Uint16(hdr[16:18]))
	ps := rawPS
	if rawPS == 1 {
		ps = 65536
	}
	if !isValidSQLitePageSize(ps) {
		return 0, fmt.Errorf("agydb: invalid SQLite3 page size %d", ps)
	}
	reserved := int(hdr[20])
	if ps-reserved < 480 {
		return 0, fmt.Errorf("agydb: invalid usable page size %d", ps-reserved)
	}
	return ps, nil
}

type openDBSnapshot struct {
	identity DBVersionIdentity
	dbInfo   os.FileInfo
	walInfo  os.FileInfo
	pageSize int
	wal      walMeta
}

func readVersionTagOnPinned(budget *OperationBudget, pinned *pinnedConvDir, collectWALOffsets bool) (openDBSnapshot, *os.File, *os.File, error) {
	if err := budget.Check(); err != nil {
		return openDBSnapshot{}, nil, nil, err
	}
	if err := pinned.checkNoNonEmptyJournal(); err != nil {
		return openDBSnapshot{}, nil, nil, err
	}

	dbFile, dbInfo, err := pinned.openRegularRO(pinned.convID + ".db")
	if err != nil {
		return openDBSnapshot{}, nil, nil, err
	}
	closeDB := true
	defer func() {
		if closeDB && dbFile != nil {
			_ = dbFile.Close()
		}
	}()

	dbSize := dbInfo.Size()
	if dbSize < 100 {
		return openDBSnapshot{}, nil, nil, fmt.Errorf("agydb: database too small (%d bytes)", dbSize)
	}

	var hdr [100]byte
	var contentSHA string
	hasContentDigest := false

	if dbSize <= MaxContentHashedDBBytes {
		const chunkSize = 32 << 10
		if err := budget.ChargeAlloc(chunkSize); err != nil {
			return openDBSnapshot{}, nil, nil, err
		}
		buf := make([]byte, chunkSize)
		h := sha256.New()
		var off int64
		for off < dbSize {
			toRead := int64(chunkSize)
			if dbSize-off < toRead {
				toRead = dbSize - off
			}
			if err := budget.ChargeRead(toRead); err != nil {
				return openDBSnapshot{}, nil, nil, err
			}
			n, rErr := readFullAt(dbFile, buf[:toRead], off)
			if rErr != nil {
				return openDBSnapshot{}, nil, nil, rErr
			}
			if off == 0 {
				copy(hdr[:], buf[:100])
			}
			_, _ = h.Write(buf[:n])
			off += int64(n)
		}
		contentSHA = hex.EncodeToString(h.Sum(nil))
		hasContentDigest = true
	} else {
		if err := budget.ChargeRead(100); err != nil {
			return openDBSnapshot{}, nil, nil, err
		}
		if _, err := readFullAt(dbFile, hdr[:], 0); err != nil {
			return openDBSnapshot{}, nil, nil, err
		}
	}

	pageSize, err := parseDBPageSizeFromHeader(hdr[:])
	if err != nil {
		return openDBSnapshot{}, nil, nil, err
	}
	hdrSum := sha256.Sum256(hdr[:])
	dbDev, dbIno, dbStable := extractFileDevIno(dbInfo, dbFile)

	id := DBVersionIdentity{
		ScanConsistent:    true,
		StableFileID:      dbStable,
		HasContentDigest:  hasContentDigest,
		DBDev:             dbDev,
		DBIno:             dbIno,
		DBSize:            dbSize,
		DBMtimeNs:         dbInfo.ModTime().UnixNano(),
		DBHeader100SHA256: hex.EncodeToString(hdrSum[:]),
		DBContentSHA256:   contentSHA,
	}

	// Inspect optional WAL file through the exact same pinned convRoot handle.
	var walFile *os.File
	var walInfo os.FileInfo
	var wm walMeta
	closeWAL := true
	defer func() {
		if closeWAL && walFile != nil {
			_ = walFile.Close()
		}
	}()

	wf, wi, wErr := pinned.openRegularRO(pinned.convID + ".db-wal")
	if wErr == nil {
		walFile = wf
		walInfo = wi
		wm, err = parseWALFile(budget, walFile, walInfo.Size(), pageSize, collectWALOffsets)
		if err != nil {
			return openDBSnapshot{}, nil, nil, err
		}
		walDev, walIno, walStable := extractFileDevIno(walInfo, walFile)
		id.HasWAL = true
		id.StableFileID = dbStable && walStable
		id.WALDev = walDev
		id.WALIno = walIno
		id.WALSize = walInfo.Size()
		id.WALMtimeNs = walInfo.ModTime().UnixNano()
		id.WALSalt1 = wm.Salt1
		id.WALSalt2 = wm.Salt2
		id.MaxCommittedFrame = wm.MaxCommittedFrame
		id.CommittedDBPages = wm.CommittedDBPages
		id.LastCommitChecksum0 = wm.LastCommitChecksum0
		id.LastCommitChecksum1 = wm.LastCommitChecksum1
		id.CommittedWALHash = wm.CommittedWALHash
	} else if !errors.Is(wErr, os.ErrNotExist) {
		return openDBSnapshot{}, nil, nil, wErr
	}

	if err := pinned.verifyDirsUnchanged(); err != nil {
		return openDBSnapshot{}, nil, nil, err
	}

	closeDB = false
	closeWAL = false
	return openDBSnapshot{
		identity: id,
		dbInfo:   dbInfo,
		walInfo:  walInfo,
		pageSize: pageSize,
		wal:      wm,
	}, dbFile, walFile, nil
}

// ReadFileVersionTag computes the frozen DBVersionIdentity for <cliDir>/conversations/<convID>.db
// (charging all reads and allocations to budget and verifying pinned directory identity).
func ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (DBVersionIdentity, error) {
	if err := budget.Check(); err != nil {
		return DBVersionIdentity{}, err
	}
	pinned, err := openPinnedConvDir(cliDir, convID)
	if err != nil {
		return DBVersionIdentity{}, err
	}
	defer pinned.Close()

	snap, dbFile, walFile, err := readVersionTagOnPinned(budget, pinned, false)
	if dbFile != nil {
		_ = dbFile.Close()
	}
	if walFile != nil {
		_ = walFile.Close()
	}
	if err != nil {
		return DBVersionIdentity{}, err
	}
	return snap.identity, nil
}

// FastChangeSignature performs a fast budget-bound probe for SWR invalidation.
// Non-empty -journal, path escapes, corrupt headers, or budget exhaustion return
// ChangeSigInvalidate (forbidding stale reuse and aborting); consistent but uncacheable
// identities (>16 MiB or unstable inode) return ChangeSigUncacheable so SWR invalidates
// stale entries, skips caching, and still allows a bounded foreground scan.
func FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult {
	id, err := ReadFileVersionTag(budget, cliDir, convID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.ChangeSignatureResult{Status: port.ChangeSigAbsent}
		}
		return port.ChangeSignatureResult{Status: port.ChangeSigInvalidate}
	}
	if !id.ScanConsistent {
		return port.ChangeSignatureResult{Status: port.ChangeSigInvalidate}
	}
	sig := id.SignatureString()
	if sig == "" {
		return port.ChangeSignatureResult{Status: port.ChangeSigUncacheable}
	}
	return port.ChangeSignatureResult{
		Status:    port.ChangeSigValid,
		Signature: sig,
	}
}
