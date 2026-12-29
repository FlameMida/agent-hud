package agydb

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

type recordingSink struct {
	gens  []GenMetadataRow
	steps []StepRow
}

func (s *recordingSink) OnGen(r GenMetadataRow) error {
	cp := r
	if r.Data != nil {
		cp.Data = append([]byte(nil), r.Data...)
	}
	s.gens = append(s.gens, cp)
	return nil
}

func (s *recordingSink) OnStep(r StepRow) error {
	cp := r
	if r.Payload != nil {
		cp.Payload = append([]byte(nil), r.Payload...)
	}
	s.steps = append(s.steps, cp)
	return nil
}

type liveSQLite struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	reader *bufio.Reader
}

func openLiveSQLite(t *testing.T, dbPath string) *liveSQLite {
	t.Helper()
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Fatalf("sqlite3 CLI is required for differential tests: %v", err)
	}
	cmd := exec.Command(bin, "-batch", "-noheader", dbPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sqlite3: %v", err)
	}
	ls := &liveSQLite{cmd: cmd, stdin: stdin, reader: bufio.NewReader(stdout)}
	t.Cleanup(func() {
		_, _ = io.WriteString(stdin, ".quit\n")
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	return ls
}

func (ls *liveSQLite) exec(t *testing.T, sql string) []string {
	t.Helper()
	const sentinel = "__AGYDB_SYNC_SENTINEL__"
	if _, err := io.WriteString(ls.stdin, sql+"\nSELECT '"+sentinel+"';\n"); err != nil {
		t.Fatalf("write sqlite3 sql: %v", err)
	}
	var lines []string
	for {
		line, err := ls.reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read sqlite3 stdout after %q: %v", sql, err)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == sentinel {
			return lines
		}
		lines = append(lines, trimmed)
	}
}

type dirEntrySnap struct {
	name    string
	size    int64
	mtimeNs int64
	mode    os.FileMode
}

func snapshotDir(t *testing.T, dir string) []dirEntrySnap {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	out := make([]dirEntrySnap, 0, len(ents))
	for _, e := range ents {
		fi, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("Lstat(%s): %v", e.Name(), err)
		}
		out = append(out, dirEntrySnap{
			name:    e.Name(),
			size:    fi.Size(),
			mtimeNs: fi.ModTime().UnixNano(),
			mode:    fi.Mode(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func assertDirUnchanged(t *testing.T, dir string, before []dirEntrySnap) {
	t.Helper()
	after := snapshotDir(t, dir)
	if len(before) != len(after) {
		t.Fatalf("directory mutated! before=%+v after=%+v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("directory entry mutated! before=%+v after=%+v", before[i], after[i])
		}
	}
}

func makeConvLayout(t *testing.T) (cliDir, convDir string) {
	t.Helper()
	cliDir = t.TempDir()
	convDir = filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return cliDir, convDir
}

func TestSQLiteWALDiffLiveConnectionResetShrinkRecycleDefaultsPrimaryKeysAndRetryIsolation(t *testing.T) {
	// (a) Live WAL connection: Page 1 100B offset, 9B varint (negative/large rowid),
	// 3 local/overflow payload branches, >64 KiB BLOB, pageSize=65536, cellContentOffset=0.
	t.Run("a_live_wal_large_blobs_9b_varint_and_65536_pagesize", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-a"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `
			PRAGMA page_size=4096;
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
		`)
		// Local small, medium overflow (K<=X & K>X), >64 KiB BLOB, and 9-byte varint rowid (-42 and 1<<62).
		blobSmall := bytes.Repeat([]byte{0x11}, 128)
		blobMed1 := bytes.Repeat([]byte{0x22}, 4200)
		blobMed2 := bytes.Repeat([]byte{0x33}, 8100)
		blobBig := bytes.Repeat([]byte{0x44}, 70*1024)
		ls.exec(t, fmt.Sprintf(`
			INSERT INTO gen_metadata VALUES (1, X'%s');
			INSERT INTO gen_metadata VALUES (2, X'%s');
			INSERT INTO gen_metadata VALUES (3, X'%s');
			INSERT INTO gen_metadata VALUES (4611686018427387904, X'%s');
			INSERT INTO gen_metadata VALUES (-42, X'DEADBEEF');
			INSERT INTO steps VALUES (10, 23, 3, X'%s');
		`, hex.EncodeToString(blobSmall), hex.EncodeToString(blobMed1), hex.EncodeToString(blobMed2), hex.EncodeToString(blobBig), hex.EncodeToString(blobBig)))

		before := snapshotDir(t, convDir)
		budget := NewOperationBudget(context.Background())
		summary, sinkAny, err := ScanDatabase(budget, cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase live WAL failed: %v", err)
		}
		assertDirUnchanged(t, convDir, before)

		sink := sinkAny.(*recordingSink)
		if len(sink.gens) != 5 {
			t.Fatalf("got %d gen rows, want 5", len(sink.gens))
		}
		byIdx := make(map[int64][]byte, len(sink.gens))
		for _, g := range sink.gens {
			byIdx[g.Idx] = g.Data
		}
		if !bytes.Equal(byIdx[1], blobSmall) || !bytes.Equal(byIdx[2], blobMed1) || !bytes.Equal(byIdx[3], blobMed2) ||
			!bytes.Equal(byIdx[4611686018427387904], blobBig) || !bytes.Equal(byIdx[-42], []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
			t.Fatalf("decoded gen rows mismatch against sqlite3")
		}
		if len(sink.steps) != 1 || sink.steps[0].Idx != 10 || sink.steps[0].StepType != 23 || sink.steps[0].Status != 3 || !bytes.Equal(sink.steps[0].Payload, blobBig) {
			t.Fatalf("decoded steps mismatch: %+v", sink.steps)
		}
		if !summary.Identity.HasWAL || summary.Identity.MaxCommittedFrame == 0 {
			t.Fatalf("expected committed WAL frames in identity, got %+v", summary.Identity)
		}

		// Also test pageSize=65536 (rawPageSize==1) with cellContentOffset==0 edge.
		conv64 := "conv-64k"
		ls64 := openLiveSQLite(t, filepath.Join(convDir, conv64+".db"))
		ls64.exec(t, `
			PRAGMA page_size=65536;
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			INSERT INTO gen_metadata VALUES (1, X'CAFEBABE');
		`)
		before64 := snapshotDir(t, convDir)
		_, sink64Any, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, conv64, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase 65536 page_size failed: %v", err)
		}
		assertDirUnchanged(t, convDir, before64)
		sink64 := sink64Any.(*recordingSink)
		if len(sink64.gens) != 1 || !bytes.Equal(sink64.gens[0].Data, []byte{0xCA, 0xFE, 0xBA, 0xBE}) {
			t.Fatalf("65536 page_size row mismatch: %+v", sink64.gens)
		}
	})

	// (b) Uncommitted tail frames, old-salt tail frames, bad checksum frames, big/little-endian WAL magic,
	// and recycled WAL rewrite with unchanged physical size and tail bytes.
	t.Run("b_wal_uncommitted_oldsalt_corrupt_endian_and_recycled", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-wal"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `
			PRAGMA page_size=4096;
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			INSERT INTO gen_metadata VALUES (1, X'01020304');
		`)
		// Start an uncommitted transaction (writes frames to WAL without dbSize>0 commit frame).
		ls.exec(t, `BEGIN IMMEDIATE; INSERT INTO gen_metadata VALUES (99, X'99999999');`)

		_, sinkAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase with uncommitted WAL tail failed: %v", err)
		}
		sink := sinkAny.(*recordingSink)
		if len(sink.gens) != 1 || sink.gens[0].Idx != 1 {
			t.Fatalf("uncommitted row leaked! got %+v", sink.gens)
		}
		ls.exec(t, `ROLLBACK;`)

		// Commit several frames to establish a multi-frame WAL, then checkpoint and recycle WAL in-place!
		ls.exec(t, `
			INSERT INTO gen_metadata VALUES (2, zeroblob(6000));
			INSERT INTO gen_metadata VALUES (3, zeroblob(6000));
		`)
		idBeforeRecycle, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convID)
		if err != nil {
			t.Fatalf("ReadFileVersionTag before recycle: %v", err)
		}
		ls.exec(t, `PRAGMA wal_checkpoint(PASSIVE);`)
		// Rewrite frame 1 in recycled WAL (same physical WAL size & old-salt tail bytes remain untouched!).
		ls.exec(t, `INSERT INTO gen_metadata VALUES (4, X'AABBCCDD');`)
		idAfterRecycle, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convID)
		if err != nil {
			t.Fatalf("ReadFileVersionTag after recycle: %v", err)
		}
		if idBeforeRecycle.EqualForCache(idAfterRecycle) {
			t.Fatalf("recycled WAL rewrite MUST invalidate EqualForCache!")
		}
		_, sinkAfter, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase after recycled WAL failed: %v", err)
		}
		if len(sinkAfter.(*recordingSink).gens) != 4 {
			t.Fatalf("after recycled WAL expected 4 rows, got %d", len(sinkAfter.(*recordingSink).gens))
		}

		// Test big-endian WAL magic 0x377f0683 checksum verification directly via synthetic WAL rewrite.
		walPath := dbPath + "-wal"
		walRaw, err := os.ReadFile(walPath)
		if err != nil || len(walRaw) < 32 {
			t.Fatalf("read wal: %v len=%d", err, len(walRaw))
		}
		// Copy DB+WAL into isolated conv and re-encode WAL header + committed frames with big-endian magic 0x377f0683.
		convBE := "conv-be"
		dbBE := filepath.Join(convDir, convBE+".db")
		dbRaw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbBE, dbRaw, 0o600); err != nil {
			t.Fatal(err)
		}
		beWAL := reencodeWALWithMagic(t, walRaw, 0x377f0683, 4096)
		// Also append a corrupted-checksum tail frame that must be safely ignored.
		badFrame := make([]byte, 24+4096)
		binary.BigEndian.PutUint32(badFrame[0:4], 1)
		binary.BigEndian.PutUint32(badFrame[4:8], 99)
		copy(badFrame[8:16], beWAL[16:24]) // matching salt, wrong checksum
		beWAL = append(beWAL, badFrame...)
		if err := os.WriteFile(dbBE+"-wal", beWAL, 0o600); err != nil {
			t.Fatal(err)
		}
		_, sinkBE, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convBE, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase big-endian WAL (0x377f0683) failed: %v", err)
		}
		if len(sinkBE.(*recordingSink).gens) != 4 {
			t.Fatalf("big-endian WAL expected 4 rows, got %d", len(sinkBE.(*recordingSink).gens))
		}
	})

	// (c) Same-inode/same-size/same-mtime/same-100B-header Page 2 overwrite,
	// StableFileID=false content digest consistency check, and >16 MiB DB bounded scan.
	t.Run("c_page2_same_header_overwrite_unstable_id_and_over_16mib_scan", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-c"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `
			PRAGMA auto_vacuum=NONE;
			PRAGMA page_size=4096;
			PRAGMA journal_mode=DELETE;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			INSERT INTO gen_metadata VALUES (1, X'1111111111111111');
		`)
		// Ensure DB is a multi-page (pageSize=4096) file with data past Page 1.
		fi0, err := os.Stat(dbPath)
		if err != nil || fi0.Size() < 8192 || fi0.Size()%4096 != 0 {
			t.Fatalf("expected >=8192B page-aligned DB, got err=%v size=%d", err, fi0.Size())
		}
		id1, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convID)
		if err != nil {
			t.Fatalf("ReadFileVersionTag 1: %v", err)
		}
		if !id1.HasContentDigest || !id1.EqualForCache(id1) {
			t.Fatalf("expected valid content digest on 8192B DB: %+v", id1)
		}

		// Overwrite Page 2 payload in-place keeping EXACT same inode, 8192B size, mtime, and 100B header!
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		page2Idx := bytes.Index(raw[4096:], []byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11})
		if page2Idx < 0 {
			t.Fatalf("could not locate payload in Page 2")
		}
		f, err := os.OpenFile(dbPath, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22}, int64(4096+page2Idx)); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
		if err := os.Chtimes(dbPath, fi0.ModTime(), fi0.ModTime()); err != nil {
			t.Fatal(err)
		}

		id2, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convID)
		if err != nil {
			t.Fatalf("ReadFileVersionTag 2: %v", err)
		}
		if id1.DBHeader100SHA256 != id2.DBHeader100SHA256 || id1.DBSize != id2.DBSize || id1.DBMtimeNs != id2.DBMtimeNs {
			t.Fatalf("precondition failed: expected identical 100B header, size, and mtime")
		}
		if id1.EqualForCache(id2) {
			t.Fatalf("same-inode/same-size/same-mtime/same-100B-header Page 2 mutation MUST fail EqualForCache!")
		}

		// StableFileID=false on <=16 MiB DB: mismatched DBContentSHA256 MUST fail EqualForScanConsistency;
		// unchanged pair MUST have EqualForCache==false && EqualForScanConsistency==true.
		u1 := id1
		u2 := id2
		u1.StableFileID = false
		u2.StableFileID = false
		if u1.EqualForScanConsistency(u2) {
			t.Fatalf("StableFileID=false with differing DBContentSHA256 MUST fail EqualForScanConsistency!")
		}
		if u1.EqualForCache(u1) {
			t.Fatalf("StableFileID=false MUST prohibit EqualForCache!")
		}
		if !u1.EqualForScanConsistency(u1) {
			t.Fatalf("StableFileID=false unchanged small DB MUST allow EqualForScanConsistency!")
		}

		// > 16 MiB DB (1 valid early row + 1 >16 MiB oversized tail row):
		// EqualForCache==false, EqualForScanConsistency==true, ScanDatabase succeeds & yields early row!
		convBig := "conv-big"
		bigPath := filepath.Join(convDir, convBig+".db")
		lsBig := openLiveSQLite(t, bigPath)
		lsBig.exec(t, `
			PRAGMA page_size=4096;
			PRAGMA journal_mode=DELETE;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			INSERT INTO gen_metadata VALUES (1, X'55667788');
			INSERT INTO gen_metadata VALUES (2, zeroblob(17000000));
		`)
		idBig, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convBig)
		if err != nil {
			t.Fatalf("ReadFileVersionTag >16MiB: %v", err)
		}
		if idBig.HasContentDigest || idBig.EqualForCache(idBig) {
			t.Fatalf(">16 MiB DB must set HasContentDigest=false and EqualForCache=false: %+v", idBig)
		}
		if !idBig.EqualForScanConsistency(idBig) {
			t.Fatalf(">16 MiB unchanged DB must satisfy EqualForScanConsistency=true: %+v", idBig)
		}
		_, sinkBigAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convBig, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase >16 MiB DB failed: %v", err)
		}
		sinkBig := sinkBigAny.(*recordingSink)
		if len(sinkBig.gens) != 2 || !bytes.Equal(sinkBig.gens[0].Data, []byte{0x55, 0x66, 0x77, 0x88}) || sinkBig.gens[0].Oversized {
			t.Fatalf(">16 MiB early row mismatch: %+v", sinkBig.gens)
		}
		if sinkBig.gens[1].Idx != 2 || !sinkBig.gens[1].Oversized || sinkBig.gens[1].Data != nil {
			t.Fatalf(">16 MiB tail row expected Oversized=true, Data=nil, got: %+v", sinkBig.gens[1])
		}
	})

	// (d) Shrink eviction + regrow & WAL-only Page 1 table creation.
	t.Run("d_wal_shrink_eviction_and_wal_only_page1_ddl", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-shrink"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `
			PRAGMA page_size=4096;
			PRAGMA auto_vacuum=FULL;
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			INSERT INTO gen_metadata VALUES (1, zeroblob(20000));
			INSERT INTO gen_metadata VALUES (2, zeroblob(20000));
			DELETE FROM gen_metadata WHERE idx = 2;
			INSERT INTO gen_metadata VALUES (3, X'ABCDEF01');
		`)
		_, sinkAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase after shrink/regrow failed: %v", err)
		}
		sink := sinkAny.(*recordingSink)
		if len(sink.gens) != 2 || sink.gens[0].Idx != 1 || sink.gens[1].Idx != 3 || !bytes.Equal(sink.gens[1].Data, []byte{0xAB, 0xCD, 0xEF, 0x01}) {
			t.Fatalf("shrink/regrow rows mismatch: %+v", sink.gens)
		}
	})

	// (e) ALTER TABLE ADD COLUMN ... DEFAULT 3 fills missing trailing column for older rows.
	t.Run("e_alter_table_missing_trailing_default", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-def"
		ls := openLiveSQLite(t, filepath.Join(convDir, convID+".db"))
		ls.exec(t, `
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, step_payload BLOB);
			INSERT INTO steps VALUES (1, 23, X'0102');
			ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3;
			INSERT INTO steps VALUES (2, 15, X'0304', 5);
		`)
		_, sinkAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase with ALTER TABLE DEFAULT failed: %v", err)
		}
		sink := sinkAny.(*recordingSink)
		if len(sink.steps) != 2 || sink.steps[0].Status != 3 || sink.steps[1].Status != 5 {
			t.Fatalf("DEFAULT trailing column mismatch: %+v", sink.steps)
		}
	})

	// (f) All 4 SQLite primary key rules including sparse INT PRIMARY KEY inserts 1,2,5 then 3.
	t.Run("f_four_primary_key_variants_and_sparse_int_pk", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		cases := []struct {
			name string
			ddl  string
		}{
			{"integer_pk_col", `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);`},
			{"integer_pk_table", `CREATE TABLE gen_metadata (idx INTEGER, data BLOB, PRIMARY KEY (idx));`},
			{"integer_pk_desc", `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY DESC, data BLOB);`},
			{"int_pk_non_alias", `CREATE TABLE gen_metadata (idx INT PRIMARY KEY, data BLOB);`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				convID := "conv-pk-" + tc.name
				ls := openLiveSQLite(t, filepath.Join(convDir, convID+".db"))
				ls.exec(t, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; `+tc.ddl+`
					INSERT INTO gen_metadata VALUES (1, X'01');
					INSERT INTO gen_metadata VALUES (2, X'02');
					INSERT INTO gen_metadata VALUES (5, X'05');
					INSERT INTO gen_metadata VALUES (3, X'03');
				`)
				_, sinkAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
				if err != nil {
					t.Fatalf("ScanDatabase(%s) failed: %v", tc.name, err)
				}
				sink := sinkAny.(*recordingSink)
				got := make(map[int64][]byte, len(sink.gens))
				for _, g := range sink.gens {
					got[g.Idx] = g.Data
				}
				for _, want := range []struct {
					idx int64
					b   byte
				}{{1, 1}, {2, 2}, {3, 3}, {5, 5}} {
					if !bytes.Equal(got[want.idx], []byte{want.b}) {
						t.Fatalf("%s: idx=%d data=%x, want %x (all=%+v)", tc.name, want.idx, got[want.idx], want.b, sink.gens)
					}
				}
			})
		}
	})

	// (g) Attempt-local ScanSink isolation: attempt 1 sees row 999 then gets torn by a concurrent write,
	// attempt 2 succeeds without row 999 -> final sink MUST have ZERO leakage from attempt 1!
	t.Run("g_attempt_local_sink_isolation_zero_leakage", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-retry"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
			INSERT INTO gen_metadata VALUES (1, X'01');
			INSERT INTO gen_metadata VALUES (999, X'99');
			INSERT INTO steps VALUES (1, 23, 3, X'AA');
		`)

		attempts := 0
		prevHook := setTestBeforePostVerifyHook(func(attempt int) {
			attempts++
			if attempt == 0 {
				// Mutate DB mid-attempt so attempt 0 fails post-scan verification and must be discarded!
				ls.exec(t, `DELETE FROM gen_metadata WHERE idx = 999; DELETE FROM steps WHERE idx = 1;`)
			}
		})
		defer func() { setTestBeforePostVerifyHook(prevHook) }()

		_, sinkAny, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} })
		if err != nil {
			t.Fatalf("ScanDatabase retry failed: %v", err)
		}
		if attempts < 2 {
			t.Fatalf("expected >= 2 attempts, got %d", attempts)
		}
		sink := sinkAny.(*recordingSink)
		if len(sink.gens) != 1 || sink.gens[0].Idx != 1 || len(sink.steps) != 0 {
			t.Fatalf("rejected attempt 1 leaked into final sink! gens=%+v steps=%+v", sink.gens, sink.steps)
		}
	})
}

func TestSQLiteReaderFailClosedParentSwapJournalBudgetAndCancel(t *testing.T) {
	// 1. Directory swap race right after pinning <cliDir>: replace conversations with external symlink.
	if runtime.GOOS != "windows" {
		t.Run("directory_swap_after_pin_cli_root", func(t *testing.T) {
			cliDir, convDir := makeConvLayout(t)
			outsideDir := t.TempDir()
			convID := "conv-swap"
			ls := openLiveSQLite(t, filepath.Join(outsideDir, convID+".db"))
			ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB); INSERT INTO gen_metadata VALUES (1, X'01');`)

			prevHook := setTestAfterPinCLIRootHook(func() {
				_ = os.RemoveAll(convDir)
				_ = os.Symlink(outsideDir, convDir)
			})
			defer func() { setTestAfterPinCLIRootHook(prevHook) }()

			if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
				t.Fatalf("ScanDatabase followed symlinked conversations dir after pinning cliDir")
			}
		})

		t.Run("leaf_symlink_rejected", func(t *testing.T) {
			cliDir, convDir := makeConvLayout(t)
			outsideDB := filepath.Join(t.TempDir(), "real.db")
			ls := openLiveSQLite(t, outsideDB)
			ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);`)
			if err := os.Symlink(outsideDB, filepath.Join(convDir, "conv-sym.db")); err != nil {
				t.Fatal(err)
			}
			if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, "conv-sym", func() ScanSink { return &recordingSink{} }); err == nil {
				t.Fatalf("ScanDatabase followed leaf .db symlink")
			}
		})
	}

	// 2. Unsupported DDL: WITHOUT ROWID, generated column, non-constant DEFAULT.
	for _, tc := range []struct {
		name string
		ddl  string
	}{
		{"without_rowid", `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB) WITHOUT ROWID;`},
		{"generated_column", `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB, extra INT GENERATED ALWAYS AS (idx + 1) STORED);`},
		{"non_constant_default", `CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INT, status INT DEFAULT CURRENT_TIMESTAMP, step_payload BLOB);`},
	} {
		t.Run("unsupported_ddl_"+tc.name, func(t *testing.T) {
			cliDir, convDir := makeConvLayout(t)
			convID := "conv-" + tc.name
			ls := openLiveSQLite(t, filepath.Join(convDir, convID+".db"))
			ls.exec(t, tc.ddl)
			if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
				t.Fatalf("ScanDatabase accepted unsupported DDL (%s)", tc.name)
			}
		})
	}

	// 3. Non-empty -journal fails closed and FastChangeSignature returns ChangeSigInvalidate.
	t.Run("non_empty_journal_fails_closed_and_invalidates_sig", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-journal"
		dbPath := filepath.Join(convDir, convID+".db")
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB); INSERT INTO gen_metadata VALUES (1, X'01');`)
		if err := os.WriteFile(dbPath+"-journal", []byte("non-empty-rollback-journal"), 0o600); err != nil {
			t.Fatal(err)
		}
		sigRes := FastChangeSignature(NewOperationBudget(context.Background()), cliDir, convID)
		if sigRes.Status != port.ChangeSigInvalidate {
			t.Fatalf("FastChangeSignature with non-empty -journal = %+v, want ChangeSigInvalidate", sigRes)
		}
		if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("ScanDatabase succeeded despite non-empty -journal")
		}
	})

	// 4. Malicious page cycle rejected without infinite recursion.
	t.Run("malicious_page_cycle_rejected", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-cycle"
		dbPath := filepath.Join(convDir, convID+".db")
		// Craft a minimal 2-page SQLite DB where Page 1 interior table points back to Page 1!
		page := make([]byte, 8192)
		copy(page[0:16], "SQLite format 3\x00")
		binary.BigEndian.PutUint16(page[16:18], 4096)
		page[18], page[19] = 1, 1
		binary.BigEndian.PutUint32(page[28:32], 2)
		binary.BigEndian.PutUint32(page[56:60], 1) // UTF-8
		// Page 1 B-tree header at offset 100: interior table (0x05), 0 cells, right-most child = 1 (self cycle!).
		page[100] = 0x05
		binary.BigEndian.PutUint16(page[103:105], 0)
		binary.BigEndian.PutUint16(page[105:107], 4096)
		binary.BigEndian.PutUint32(page[108:112], 1)
		if err := os.WriteFile(dbPath, page, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("ScanDatabase succeeded on self-referential B-tree cycle")
		}
	})

	// 5. OperationBudget limits (read bytes, alloc bytes, pages, deadline, context cancel).
	t.Run("operation_budget_and_cancel_enforced", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convID := "conv-budget"
		ls := openLiveSQLite(t, filepath.Join(convDir, convID+".db"))
		ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB); INSERT INTO gen_metadata VALUES (1, X'01020304');`)

		// Canceled context.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err := ScanDatabase(NewOperationBudget(cctx), cliDir, convID, func() ScanSink { return &recordingSink{} }); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled context err = %v, want context.Canceled", err)
		}

		// Tiny read budget.
		bRead := NewOperationBudget(context.Background())
		bRead.MaxReadBytes = 50
		if _, _, err := ScanDatabase(bRead, cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("tiny MaxReadBytes unexpectedly succeeded")
		}

		// Tiny alloc budget.
		bAlloc := NewOperationBudget(context.Background())
		bAlloc.MaxAllocBytes = 100
		if _, _, err := ScanDatabase(bAlloc, cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("tiny MaxAllocBytes unexpectedly succeeded")
		}

		// Expired deadline.
		bDead := NewOperationBudget(context.Background())
		bDead.Deadline = time.Now().Add(-time.Second)
		if _, _, err := ScanDatabase(bDead, cliDir, convID, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("expired Deadline unexpectedly succeeded")
		}
	})

	// 6. Virtual table (rootpage==0) and out-of-range rootpage on gen_metadata/steps MUST fail closed!
	t.Run("virtual_table_and_corrupt_target_schema_fail_closed", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		convVirt := "conv-virtual"
		ls := openLiveSQLite(t, filepath.Join(convDir, convVirt+".db"))
		ls.exec(t, `CREATE VIRTUAL TABLE gen_metadata USING fts5(idx, data);`)
		if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convVirt, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("ScanDatabase silently ignored CREATE VIRTUAL TABLE gen_metadata (rootpage==0); expected fail-closed error")
		}

		convBadRoot := "conv-bad-rootpage"
		ls2 := openLiveSQLite(t, filepath.Join(convDir, convBadRoot+".db"))
		gotRoot := ls2.exec(t, "CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);\n"+
			".dbconfig defensive off\n"+
			"PRAGMA writable_schema=ON;\n"+
			"UPDATE sqlite_schema SET rootpage=99999 WHERE name='gen_metadata';\n"+
			"PRAGMA writable_schema=OFF;\n"+
			"SELECT rootpage FROM sqlite_schema WHERE name='gen_metadata';")
		if len(gotRoot) == 0 || strings.TrimSpace(gotRoot[len(gotRoot)-1]) != "99999" {
			t.Fatalf("failed to mutate rootpage in sqlite_schema: got=%v", gotRoot)
		}
		if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convBadRoot, func() ScanSink { return &recordingSink{} }); err == nil {
			t.Fatalf("ScanDatabase silently ignored out-of-range rootpage on gen_metadata; expected fail-closed error")
		}
	})

	// 7. Windows runtime directory junction (FILE_ATTRIBUTE_REPARSE_POINT) fail-closed verification.
	if runtime.GOOS == "windows" {
		t.Run("windows_junction_conversations_dir_rejected", func(t *testing.T) {
			cliDir := t.TempDir()
			outsideDir := t.TempDir()
			convID := "conv-junc"
			ls := openLiveSQLite(t, filepath.Join(outsideDir, convID+".db"))
			ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB); INSERT INTO gen_metadata VALUES (1, X'01');`)
			juncPath := filepath.Join(cliDir, "conversations")
			cmd := exec.Command("cmd", "/c", "mklink", "/J", juncPath, outsideDir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("mklink /J failed: %v\n%s", err, string(out))
			}
			if _, _, err := ScanDatabase(NewOperationBudget(context.Background()), cliDir, convID, func() ScanSink { return &recordingSink{} }); !errors.Is(err, ErrPathEscape) {
				t.Fatalf("Windows directory junction expected ErrPathEscape, got %v", err)
			}
		})
	}
}

func FuzzSQLiteWALReader(f *testing.F) {
	f.Add([]byte("SQLite format 3\x00"), []byte{})
	f.Add(make([]byte, 4096), make([]byte, 64))
	f.Fuzz(func(t *testing.T, dbBytes, walBytes []byte) {
		if len(dbBytes) > 256*1024 || len(walBytes) > 256*1024 {
			return
		}
		cliDir := t.TempDir()
		convDir := filepath.Join(cliDir, "conversations")
		if err := os.MkdirAll(convDir, 0o700); err != nil {
			return
		}
		_ = os.WriteFile(filepath.Join(convDir, "fuzz.db"), dbBytes, 0o600)
		if len(walBytes) > 0 {
			_ = os.WriteFile(filepath.Join(convDir, "fuzz.db-wal"), walBytes, 0o600)
		}
		b := NewOperationBudget(context.Background())
		b.MaxReadBytes = 1 << 20
		b.MaxAllocBytes = 1 << 20
		b.MaxPages = 128
		b.MaxRows = 512
		_, _, _ = ScanDatabase(b, cliDir, "fuzz", func() ScanSink { return &recordingSink{} })
	})
}

func reencodeWALWithMagic(t *testing.T, src []byte, magic uint32, pageSize int) []byte {
	t.Helper()
	out := append([]byte(nil), src...)
	binary.BigEndian.PutUint32(out[0:4], magic)
	be := magic == 0x377f0683
	s0, s1 := walChecksum(be, out[0:24], 0, 0)
	binary.BigEndian.PutUint32(out[24:28], s0)
	binary.BigEndian.PutUint32(out[28:32], s1)
	salt1 := binary.BigEndian.Uint32(out[16:20])
	salt2 := binary.BigEndian.Uint32(out[20:24])
	frameLen := 24 + pageSize
	for off := 32; off+frameLen <= len(out); off += frameLen {
		fSalt1 := binary.BigEndian.Uint32(out[off+8 : off+12])
		fSalt2 := binary.BigEndian.Uint32(out[off+12 : off+16])
		if fSalt1 != salt1 || fSalt2 != salt2 {
			break
		}
		s0, s1 = walChecksum(be, out[off:off+8], s0, s1)
		s0, s1 = walChecksum(be, out[off+24:off+frameLen], s0, s1)
		binary.BigEndian.PutUint32(out[off+16:off+20], s0)
		binary.BigEndian.PutUint32(out[off+20:off+24], s1)
	}
	return out
}
