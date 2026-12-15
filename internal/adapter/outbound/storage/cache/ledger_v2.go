package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	ledgerV2FileName      = "daily-cost-v2.json"
	ledgerV1FileName      = "daily-cost.json"
	ledgerV2SchemaVersion = 2
	nanoPerUSD            = int64(1_000_000_000)
	maxTrackedSessionsV2  = 8192
	maxArchivedWatermarks = 16384
	maxAppliedCommitIDs   = 64
)

var errLedgerFutureSchema = errors.New("ledger file has unsupported future schemaVersion")

type dayContributionV2 struct {
	Nano       int64 `json:"nano"`
	Overflowed bool  `json:"overflowed,omitempty"`
}

type sessionRecordV2 struct {
	SessionID            string                       `json:"sessionId"`
	TotalNano            int64                        `json:"totalNano"`
	PrunedHistoricalNano int64                        `json:"prunedHistoricalNano,omitempty"`
	DayBreakdown         map[string]dayContributionV2 `json:"dayBreakdown,omitempty"`
	TrustTier            int                          `json:"trustTier,omitempty"`
	SourceGen            uint64                       `json:"sourceGen,omitempty"`
	ConfigDomainKey      string                       `json:"configDomainKey,omitempty"`
	ConfigSeq            uint64                       `json:"configSeq,omitempty"`
	BoundChannelHost     string                       `json:"boundChannelHost,omitempty"`
	LastAppliedCommitID  string                       `json:"lastAppliedCommitId,omitempty"`
	AppliedCommitIDs     []string                     `json:"appliedCommitIds,omitempty"`
	UpdatedAtUnix        int64                        `json:"updatedAtUnix"`
}

type archivedWatermarkV2 struct {
	TotalNano           int64            `json:"totalNano"`
	UnappliedCreditNano int64            `json:"unappliedCreditNano,omitempty"`
	UpdatedAtUnix       int64            `json:"updatedAtUnix"`
	RetainedDaysNano    map[string]int64 `json:"retainedDaysNano,omitempty"`
	TrustTier           int              `json:"trustTier,omitempty"`
	SourceGen           uint64           `json:"sourceGen,omitempty"`
	ConfigDomainKey     string           `json:"configDomainKey,omitempty"`
	ConfigSeq           uint64           `json:"configSeq,omitempty"`
	BoundChannelHost    string           `json:"boundChannelHost,omitempty"`
	LastAppliedCommitID string           `json:"lastAppliedCommitId,omitempty"`
	AppliedCommitIDs    []string         `json:"appliedCommitIds,omitempty"`
}

type configDomainLineageV2 struct {
	LastSeq         uint64 `json:"lastSeq"`
	CurrentFileHash string `json:"currentFileHash"`
}

type ledgerV2Payload struct {
	SchemaVersion             int                              `json:"schemaVersion"`
	LastWriteUnix             int64                            `json:"lastWriteUnix"`
	NextConfigSeq             uint64                           `json:"nextConfigSeq"`
	ConfigLineage             map[string]configDomainLineageV2 `json:"configLineage,omitempty"`
	Days                      map[string]map[string]int64      `json:"days"`
	Sessions                  map[string]*sessionRecordV2      `json:"sessions,omitempty"`
	ArchivedSessionWatermarks map[string]*archivedWatermarkV2  `json:"archivedSessionWatermarks,omitempty"`
}

// legacyLedgerV1Payload matches v1 daily-cost.json for read-only import seeding.
type legacyLedgerV1Payload struct {
	LastWriteUnix int64                         `json:"lastWriteUnix"`
	Days          map[string]map[string]float64 `json:"days"`
}

// USDToNano converts a non-negative finite USD amount into fixed-point int64 nanoUSD.
func USDToNano(usd float64) int64 {
	if usd <= 0 || math.IsNaN(usd) || math.IsInf(usd, 0) {
		return 0
	}
	return int64(math.Round(usd * float64(nanoPerUSD)))
}

// NanoToUSD converts fixed-point int64 nanoUSD to float64 USD.
func NanoToUSD(nano int64) float64 {
	return float64(nano) / float64(nanoPerUSD)
}

// FormatNanoUSD formats fixed-point nanoUSD as $X.YY using deterministic integer half-up rounding,
// eliminating IEEE-754 cent boundary drift (e.g. 505_000_000 -> "$0.51").
func FormatNanoUSD(nano int64) string {
	neg := nano < 0
	if neg {
		nano = -nano
	}
	cents := (nano + 5_000_000) / 10_000_000
	dollars := cents / 100
	remCents := cents % 100
	if neg {
		return fmt.Sprintf("-$%d.%02d", dollars, remCents)
	}
	return fmt.Sprintf("$%d.%02d", dollars, remCents)
}

func newEmptyLedgerV2() *ledgerV2Payload {
	return &ledgerV2Payload{
		SchemaVersion:             ledgerV2SchemaVersion,
		ConfigLineage:             make(map[string]configDomainLineageV2),
		Days:                      make(map[string]map[string]int64),
		Sessions:                  make(map[string]*sessionRecordV2),
		ArchivedSessionWatermarks: make(map[string]*archivedWatermarkV2),
	}
}

func ensureLedgerV2Maps(p *ledgerV2Payload) {
	if p.SchemaVersion == 0 {
		p.SchemaVersion = ledgerV2SchemaVersion
	}
	if p.ConfigLineage == nil {
		p.ConfigLineage = make(map[string]configDomainLineageV2)
	}
	if p.Days == nil {
		p.Days = make(map[string]map[string]int64)
	}
	if p.Sessions == nil {
		p.Sessions = make(map[string]*sessionRecordV2)
	}
	if p.ArchivedSessionWatermarks == nil {
		p.ArchivedSessionWatermarks = make(map[string]*archivedWatermarkV2)
	}
}

// loadLedgerV2FromDisk loads daily-cost-v2.json, or imports legacy daily-cost.json read-only when v2 is absent.
// Returns errLedgerFutureSchema if on-disk schemaVersion > 2.
func loadLedgerV2FromDisk(cacheDir string) (*ledgerV2Payload, error) {
	v2Path := filepath.Join(cacheDir, ledgerV2FileName)
	if raw, err := os.ReadFile(v2Path); err == nil {
		var p ledgerV2Payload
		if uErr := json.Unmarshal(raw, &p); uErr == nil {
			if p.SchemaVersion > ledgerV2SchemaVersion {
				return nil, fmt.Errorf("%w: %d", errLedgerFutureSchema, p.SchemaVersion)
			}
			ensureLedgerV2Maps(&p)
			return &p, nil
		}
		return newEmptyLedgerV2(), nil
	}

	// Read-only import seed from legacy v1 daily-cost.json.
	v1Path := filepath.Join(cacheDir, ledgerV1FileName)
	if raw, err := os.ReadFile(v1Path); err == nil {
		var v1 legacyLedgerV1Payload
		if uErr := json.Unmarshal(raw, &v1); uErr == nil && len(v1.Days) > 0 {
			return importLegacyV1Ledger(v1), nil
		}
	}

	return newEmptyLedgerV2(), nil
}

func importLegacyV1Ledger(v1 legacyLedgerV1Payload) *ledgerV2Payload {
	p := newEmptyLedgerV2()
	p.LastWriteUnix = v1.LastWriteUnix

	days := make([]string, 0, len(v1.Days))
	for d := range v1.Days {
		days = append(days, d)
	}
	sort.Strings(days)

	for _, day := range days {
		sessions := v1.Days[day]
		if len(sessions) == 0 {
			continue
		}
		if p.Days[day] == nil {
			p.Days[day] = make(map[string]int64, len(sessions))
		}
		for sid, usd := range sessions {
			nano := USDToNano(usd)
			if nano <= 0 {
				continue
			}
			p.Days[day][sid] = nano
			if sid == overflowSessionKey {
				continue
			}
			rec := p.Sessions[sid]
			if rec == nil {
				rec = &sessionRecordV2{
					SessionID:     sid,
					DayBreakdown:  make(map[string]dayContributionV2),
					UpdatedAtUnix: v1.LastWriteUnix,
				}
				p.Sessions[sid] = rec
			}
			dc := rec.DayBreakdown[day]
			dc.Nano += nano
			rec.DayBreakdown[day] = dc
			rec.TotalNano += nano
		}
	}
	return p
}

func mulDivFloor(a, b, denom int64) int64 {
	if a <= 0 || b <= 0 || denom <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(denom) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(denom))
	if q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

func containsCommitID(ids []string, target string) bool {
	if target == "" {
		return false
	}
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

func appendAppliedCommitID(ids []string, commitID string) []string {
	if commitID == "" || containsCommitID(ids, commitID) {
		return ids
	}
	ids = append(ids, commitID)
	if len(ids) > maxAppliedCommitIDs {
		ids = ids[len(ids)-maxAppliedCommitIDs:]
	}
	return ids
}

type applyOutcome struct {
	changed            bool
	isBrandNewSession  bool
	isCriticalRevision bool
	acked              bool
}

// resolveCommitConfigPolicy verifies pure-disk ConfigFileHash via verifier (when non-nil) and
// advances the ledger's global monotonic NextConfigSeq when a valid config file hash changes.
// Returns (effectiveSeq, isCurrentDiskConfig, staleConfigRejected).
func resolveCommitConfigPolicy(p *ledgerV2Payload, c port.LedgerOutboxCommit, verifier port.PricingPolicyVerifier) (uint64, bool, bool) {
	if c.ConfigDomainKey == "" && c.ConfigFileHash == "" {
		return c.ConfigSeq, true, false
	}
	domainKey := c.ConfigDomainKey
	if domainKey == "" {
		domainKey = "default"
	}

	isCurrent := true
	if verifier != nil && c.ConfigFileHash != "" {
		liveHash, valid := verifier.VerifyCurrentFileHash(domainKey)
		if !valid || liveHash != c.ConfigFileHash {
			isCurrent = false
		}
	}

	lineage, existed := p.ConfigLineage[domainKey]
	if !isCurrent {
		// Stale process holding outdated disk config hash -> reject conflicting overwrite.
		return c.ConfigSeq, false, true
	}

	if c.ConfigFileHash != "" {
		if !existed || lineage.CurrentFileHash != c.ConfigFileHash {
			p.NextConfigSeq++
			lineage = configDomainLineageV2{
				LastSeq:         p.NextConfigSeq,
				CurrentFileHash: c.ConfigFileHash,
			}
			p.ConfigLineage[domainKey] = lineage
		} else if lineage.LastSeq == 0 {
			p.NextConfigSeq++
			lineage.LastSeq = p.NextConfigSeq
			p.ConfigLineage[domainKey] = lineage
		}
	}

	effSeq := lineage.LastSeq
	if c.ConfigSeq > effSeq {
		effSeq = c.ConfigSeq
		if effSeq > p.NextConfigSeq {
			p.NextConfigSeq = effSeq
		}
	}
	return effSeq, true, false
}

// isHistoricalOutboxSuperseded reports whether a stale-config Outbox commit in a multi-commit
// causal batch has already been superseded on the ledger by a newer applied config generation.
// When false (e.g., Day 1 pending commit under hash H1 while ledger lineage is still at H1 and
// Day 2's H2 commit follows immediately in the same batch), the historical commit must still
// attribute its positive delta to its own UTCDay before the newer H2 commit applies.
func isHistoricalOutboxSuperseded(p *ledgerV2Payload, sessConfigSeq uint64, c port.LedgerOutboxCommit) bool {
	if c.ConfigSeq > 0 && sessConfigSeq > c.ConfigSeq {
		return true
	}
	domainKey := c.ConfigDomainKey
	if domainKey == "" {
		domainKey = "default"
	}
	if lineage, ok := p.ConfigLineage[domainKey]; ok &&
		lineage.CurrentFileHash != "" && c.ConfigFileHash != "" &&
		lineage.CurrentFileHash != c.ConfigFileHash {
		return true
	}
	return false
}

// applyCommitToLedgerV2 applies a single LedgerOutboxCommit onto p using exact fixed-point int64 nanoUSD arithmetic.
func applyCommitToLedgerV2(p *ledgerV2Payload, c port.LedgerOutboxCommit, now time.Time, verifier port.PricingPolicyVerifier) applyOutcome {
	return applyCommitToLedgerV2WithContext(p, c, now, verifier, false)
}

func applyCommitToLedgerV2WithContext(p *ledgerV2Payload, c port.LedgerOutboxCommit, now time.Time, verifier port.PricingPolicyVerifier, hasLaterCurrentConfig bool) applyOutcome {
	ensureLedgerV2Maps(p)
	if c.SessionID == "" {
		c.SessionID = "_anonymous"
	}
	if c.TotalNano < 0 {
		c.TotalNano = 0
	}
	nowUTC := now.UTC()
	nowUnix := nowUTC.Unix()
	dayKey := c.UTCDay
	if dayKey == "" {
		dayKey = nowUTC.Format("2006-01-02")
	}

	// Prune expired (>14d) days BEFORE applying active or archived mutations so retained-day
	// accounting and UnappliedCreditNano behave identically regardless of session order.
	pruneOldDaysV2(p, nowUTC, ledgerRetainDays)

	// Check if session is already archived.
	if arch, isArchived := p.ArchivedSessionWatermarks[c.SessionID]; isArchived && arch != nil {
		return applyCommitToArchivedSession(p, arch, c, dayKey, nowUnix, verifier, hasLaterCurrentConfig)
	}

	sess, existed := p.Sessions[c.SessionID]
	lastApplied := ""
	if existed && sess != nil {
		// Idempotent CommitID prefix check.
		if c.CommitID != "" && containsCommitID(sess.AppliedCommitIDs, c.CommitID) {
			return applyOutcome{acked: true}
		}
		lastApplied = sess.LastAppliedCommitID
	}
	// Strict causal predecessor check even when session does not yet exist or LastAppliedCommitID is empty.
	if c.PrevCommitID != "" && c.PrevCommitID != lastApplied {
		return applyOutcome{acked: false}
	}

	effSeq, isCurrentDisk, staleRejected := resolveCommitConfigPolicy(p, c, verifier)
	if staleRejected {
		if !hasLaterCurrentConfig {
			// Standalone stale process P1 with obsolete ConfigFileHash is rejected without corrupting newer state.
			return applyOutcome{acked: c.CommitID != ""}
		}
		if existed && sess != nil && isHistoricalOutboxSuperseded(p, sess.ConfigSeq, c) {
			var skipOut applyOutcome
			skipOut.acked = true
			if c.CommitID != "" {
				sess.AppliedCommitIDs = appendAppliedCommitID(sess.AppliedCommitIDs, c.CommitID)
				sess.LastAppliedCommitID = c.CommitID
				sess.UpdatedAtUnix = nowUnix
				skipOut.changed = true
			}
			return skipOut
		}
		isCurrentDisk = false
		effSeq = c.ConfigSeq
	}

	// BoundChannelHost anti-ping-pong check.
	if existed && sess != nil && sess.BoundChannelHost != "" && c.BoundChannelHost != "" &&
		!strings.EqualFold(sess.BoundChannelHost, c.BoundChannelHost) {
		return applyOutcome{acked: c.CommitID != ""}
	}

	var outcome applyOutcome
	outcome.acked = true

	if !existed || sess == nil {
		sess = &sessionRecordV2{
			SessionID:        c.SessionID,
			DayBreakdown:     make(map[string]dayContributionV2),
			TrustTier:        c.TrustTier,
			SourceGen:        c.SourceGen,
			ConfigDomainKey:  c.ConfigDomainKey,
			ConfigSeq:        effSeq,
			BoundChannelHost: c.BoundChannelHost,
			UpdatedAtUnix:    nowUnix,
		}
		p.Sessions[c.SessionID] = sess
		outcome.isBrandNewSession = true
	}

	if sess.DayBreakdown == nil {
		sess.DayBreakdown = make(map[string]dayContributionV2)
	}
	if sess.BoundChannelHost == "" && c.BoundChannelHost != "" {
		sess.BoundChannelHost = c.BoundChannelHost
	}

	prevTotal := sess.TotalNano
	newTotal := c.TotalNano

	downwardAuthorized := c.SourceGen > sess.SourceGen ||
		c.TrustTier > sess.TrustTier ||
		(isCurrentDisk && effSeq > sess.ConfigSeq)

	if newTotal < prevTotal && !downwardAuthorized {
		// Ordinary non-authorized lower reading: keep existing watermark without regressing,
		// and persist causal LastAppliedCommitID so subsequent Outbox commits never deadlock.
		if c.CommitID != "" {
			sess.AppliedCommitIDs = appendAppliedCommitID(sess.AppliedCommitIDs, c.CommitID)
			sess.LastAppliedCommitID = c.CommitID
			outcome.changed = true
		}
		sess.UpdatedAtUnix = nowUnix
		return outcome
	}

	delta := newTotal - prevTotal
	if delta > 0 {
		if p.Days[dayKey] == nil {
			p.Days[dayKey] = make(map[string]int64)
		}
		dayMap := p.Days[dayKey]
		dc := sess.DayBreakdown[dayKey]
		_, hasDirectKey := dayMap[c.SessionID]
		if !hasDirectKey && c.SessionID != overflowSessionKey && (dc.Overflowed || countNonOverflowKeysV2(dayMap) >= maxSessionsPerDay) {
			dayMap[overflowSessionKey] += delta
			dc.Nano += delta
			dc.Overflowed = true
			outcome.isBrandNewSession = false
		} else {
			dayMap[c.SessionID] += delta
			dc.Nano += delta
		}
		sess.DayBreakdown[dayKey] = dc
		sess.TotalNano = newTotal
		outcome.changed = true
	} else if delta < 0 {
		applyProportionalActiveReduction(p, sess, -delta)
		sess.TotalNano = newTotal
		outcome.changed = true
		outcome.isCriticalRevision = true
	} else if outcome.isBrandNewSession {
		// Brand-new $0 session: record key without adding zero spend.
		if p.Days[dayKey] == nil {
			p.Days[dayKey] = make(map[string]int64)
		}
		if countNonOverflowKeysV2(p.Days[dayKey]) < maxSessionsPerDay {
			p.Days[dayKey][c.SessionID] = 0
		}
		outcome.changed = true
	}

	if c.SourceGen > sess.SourceGen {
		sess.SourceGen = c.SourceGen
		outcome.isCriticalRevision = true
		outcome.changed = true
	}
	if isCurrentDisk && effSeq > sess.ConfigSeq {
		sess.ConfigSeq = effSeq
		sess.ConfigDomainKey = c.ConfigDomainKey
		sess.TrustTier = c.TrustTier
		outcome.isCriticalRevision = true
		outcome.changed = true
	} else if c.TrustTier > sess.TrustTier {
		sess.TrustTier = c.TrustTier
		outcome.changed = true
	}
	if c.CommitID != "" {
		sess.AppliedCommitIDs = appendAppliedCommitID(sess.AppliedCommitIDs, c.CommitID)
		sess.LastAppliedCommitID = c.CommitID
		outcome.changed = true
	}
	sess.UpdatedAtUnix = nowUnix

	if c.ForceFlush {
		outcome.isCriticalRevision = true
	}

	capAllDaysV2(p, dayKey, c.SessionID, maxSessionsPerDay)
	archiveOverflowSessionsV2(p, c.SessionID)
	pruneOldDaysV2(p, nowUTC, ledgerRetainDays)
	capArchivedWatermarksV2(p)

	return outcome
}

// applyProportionalActiveReduction reduces sess's PrunedHistoricalNano and DayBreakdown entries
// proportionally in exact int64 arithmetic, assigning any 1-nano rounding remainder to the latest
// retained day first so PrunedHistoricalNano + sum(DayBreakdown[*].Nano) == newTotalNano holds bit-for-bit.
func applyProportionalActiveReduction(p *ledgerV2Payload, sess *sessionRecordV2, reduce int64) {
	if reduce <= 0 {
		return
	}
	days := make([]string, 0, len(sess.DayBreakdown))
	var breakdownSum int64
	for d, dc := range sess.DayBreakdown {
		if dc.Nano > 0 {
			days = append(days, d)
			breakdownSum += dc.Nano
		}
	}
	sort.Strings(days) // ascending; days[len-1] is the latest retained day

	totalAvail := sess.PrunedHistoricalNano + breakdownSum
	if totalAvail <= 0 {
		return
	}
	if reduce >= totalAvail {
		for _, d := range days {
			dc := sess.DayBreakdown[d]
			deductDayBucketV2(p.Days, d, sess.SessionID, dc.Overflowed, dc.Nano)
			delete(sess.DayBreakdown, d)
		}
		sess.PrunedHistoricalNano = 0
		return
	}

	cutPruned := mulDivFloor(sess.PrunedHistoricalNano, reduce, totalAvail)
	cuts := make([]int64, len(days))
	allocated := cutPruned
	for i, d := range days {
		c := mulDivFloor(sess.DayBreakdown[d].Nano, reduce, totalAvail)
		cuts[i] = c
		allocated += c
	}

	rem := reduce - allocated
	// Assign remaining 1-nano remainders deterministically starting from the latest retained day.
	for i := len(days) - 1; i >= 0 && rem > 0; i-- {
		capRem := sess.DayBreakdown[days[i]].Nano - cuts[i]
		if capRem > 0 {
			add := capRem
			if add > rem {
				add = rem
			}
			cuts[i] += add
			rem -= add
		}
	}
	if rem > 0 && sess.PrunedHistoricalNano > cutPruned {
		add := sess.PrunedHistoricalNano - cutPruned
		if add > rem {
			add = rem
		}
		cutPruned += add
	}

	sess.PrunedHistoricalNano -= cutPruned
	for i, d := range days {
		if cuts[i] <= 0 {
			continue
		}
		dc := sess.DayBreakdown[d]
		deductDayBucketV2(p.Days, d, sess.SessionID, dc.Overflowed, cuts[i])
		dc.Nano -= cuts[i]
		if dc.Nano <= 0 {
			delete(sess.DayBreakdown, d)
		} else {
			sess.DayBreakdown[d] = dc
		}
	}
}

func deductDayBucketV2(days map[string]map[string]int64, day, sid string, overflowed bool, amount int64) {
	if amount <= 0 || days == nil || days[day] == nil {
		return
	}
	key := sid
	if overflowed {
		key = overflowSessionKey
	} else if _, ok := days[day][sid]; !ok {
		// Session day entry was previously folded into _overflow.
		key = overflowSessionKey
	}
	cur := days[day][key]
	if amount >= cur {
		days[day][key] = 0
	} else {
		days[day][key] = cur - amount
	}
}

func applyCommitToArchivedSession(p *ledgerV2Payload, arch *archivedWatermarkV2, c port.LedgerOutboxCommit, dayKey string, nowUnix int64, verifier port.PricingPolicyVerifier, hasLaterCurrentConfig bool) applyOutcome {
	if c.CommitID != "" && containsCommitID(arch.AppliedCommitIDs, c.CommitID) {
		return applyOutcome{acked: true}
	}
	if c.PrevCommitID != "" && c.PrevCommitID != arch.LastAppliedCommitID {
		return applyOutcome{acked: false}
	}

	effSeq, isCurrentDisk, staleRejected := resolveCommitConfigPolicy(p, c, verifier)
	if staleRejected {
		if !hasLaterCurrentConfig {
			return applyOutcome{acked: c.CommitID != ""}
		}
		if isHistoricalOutboxSuperseded(p, arch.ConfigSeq, c) {
			var skipOut applyOutcome
			skipOut.acked = true
			if c.CommitID != "" {
				arch.AppliedCommitIDs = appendAppliedCommitID(arch.AppliedCommitIDs, c.CommitID)
				arch.LastAppliedCommitID = c.CommitID
				arch.UpdatedAtUnix = nowUnix
				skipOut.changed = true
			}
			return skipOut
		}
		isCurrentDisk = false
		effSeq = c.ConfigSeq
	}
	if arch.BoundChannelHost != "" && c.BoundChannelHost != "" &&
		!strings.EqualFold(arch.BoundChannelHost, c.BoundChannelHost) {
		return applyOutcome{acked: c.CommitID != ""}
	}

	outcome := applyOutcome{acked: true}
	delta := c.TotalNano - arch.TotalNano

	downwardAuthorized := c.SourceGen > arch.SourceGen ||
		c.TrustTier > arch.TrustTier ||
		(isCurrentDisk && effSeq > arch.ConfigSeq)

	if delta < 0 {
		if !downwardAuthorized {
			if c.CommitID != "" {
				arch.AppliedCommitIDs = appendAppliedCommitID(arch.AppliedCommitIDs, c.CommitID)
				arch.LastAppliedCommitID = c.CommitID
				outcome.changed = true
			}
			arch.UpdatedAtUnix = nowUnix
			capArchivedWatermarksV2(p)
			return outcome
		}
		remaining := -delta
		// Deduct ONLY from this session's own RetainedDaysNano in descending day order.
		if len(arch.RetainedDaysNano) > 0 {
			rdays := make([]string, 0, len(arch.RetainedDaysNano))
			for d := range arch.RetainedDaysNano {
				rdays = append(rdays, d)
			}
			sort.Sort(sort.Reverse(sort.StringSlice(rdays)))
			for _, d := range rdays {
				if remaining <= 0 {
					break
				}
				avail := arch.RetainedDaysNano[d]
				if avail <= 0 {
					delete(arch.RetainedDaysNano, d)
					continue
				}
				deduct := avail
				if deduct > remaining {
					deduct = remaining
				}
				arch.RetainedDaysNano[d] = avail - deduct
				if arch.RetainedDaysNano[d] <= 0 {
					delete(arch.RetainedDaysNano, d)
				}
				deductDayBucketV2(p.Days, d, c.SessionID, true, deduct)
				remaining -= deduct
			}
		}
		if remaining > 0 {
			arch.UnappliedCreditNano += remaining
		}
		arch.TotalNano = c.TotalNano
		outcome.changed = true
		outcome.isCriticalRevision = true
	} else if delta > 0 {
		remaining := delta
		if arch.UnappliedCreditNano > 0 {
			offset := arch.UnappliedCreditNano
			if offset > remaining {
				offset = remaining
			}
			arch.UnappliedCreditNano -= offset
			remaining -= offset
		}
		if remaining > 0 {
			if p.Days[dayKey] == nil {
				p.Days[dayKey] = make(map[string]int64)
			}
			p.Days[dayKey][overflowSessionKey] += remaining
			if arch.RetainedDaysNano == nil {
				arch.RetainedDaysNano = make(map[string]int64)
			}
			arch.RetainedDaysNano[dayKey] += remaining
		}
		arch.TotalNano = c.TotalNano
		outcome.changed = true
	}

	if c.SourceGen > arch.SourceGen {
		arch.SourceGen = c.SourceGen
		outcome.isCriticalRevision = true
		outcome.changed = true
	}
	if isCurrentDisk && effSeq > arch.ConfigSeq {
		arch.ConfigSeq = effSeq
		arch.ConfigDomainKey = c.ConfigDomainKey
		arch.TrustTier = c.TrustTier
		outcome.isCriticalRevision = true
		outcome.changed = true
	} else if c.TrustTier > arch.TrustTier {
		arch.TrustTier = c.TrustTier
		outcome.changed = true
	}
	if c.CommitID != "" {
		arch.AppliedCommitIDs = appendAppliedCommitID(arch.AppliedCommitIDs, c.CommitID)
		arch.LastAppliedCommitID = c.CommitID
		outcome.changed = true
	}
	if c.ForceFlush {
		outcome.isCriticalRevision = true
	}
	arch.UpdatedAtUnix = nowUnix
	capArchivedWatermarksV2(p)
	return outcome
}

func countNonOverflowKeysV2(dayMap map[string]int64) int {
	n := len(dayMap)
	if _, has := dayMap[overflowSessionKey]; has {
		n--
	}
	return n
}

func capAllDaysV2(p *ledgerV2Payload, protectDay, protectKey string, limit int) {
	if limit <= 0 {
		return
	}
	for day, dayMap := range p.Days {
		if countNonOverflowKeysV2(dayMap) <= limit {
			continue
		}
		keys := make([]string, 0, len(dayMap))
		for k := range dayMap {
			if k == overflowSessionKey || (day == protectDay && k == protectKey) {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		keepLimit := limit
		if day == protectDay && protectKey != "" && protectKey != overflowSessionKey {
			if _, has := dayMap[protectKey]; has && keepLimit > 0 {
				keepLimit--
			}
		}
		if len(keys) <= keepLimit {
			continue
		}
		for _, k := range keys[keepLimit:] {
			val := dayMap[k]
			if val > 0 {
				dayMap[overflowSessionKey] += val
			}
			delete(dayMap, k)
			if sess := p.Sessions[k]; sess != nil && sess.DayBreakdown != nil {
				if dc, ok := sess.DayBreakdown[day]; ok {
					dc.Overflowed = true
					sess.DayBreakdown[day] = dc
				}
			}
		}
	}
}

func archiveOverflowSessionsV2(p *ledgerV2Payload, protectSID string) {
	if len(p.Sessions) <= maxTrackedSessionsV2 {
		return
	}
	type sessAge struct {
		sid       string
		updatedAt int64
	}
	list := make([]sessAge, 0, len(p.Sessions))
	for sid, rec := range p.Sessions {
		if sid == protectSID || rec == nil {
			continue
		}
		list = append(list, sessAge{sid: sid, updatedAt: rec.UpdatedAtUnix})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].updatedAt != list[j].updatedAt {
			return list[i].updatedAt < list[j].updatedAt
		}
		return list[i].sid < list[j].sid
	})
	excess := len(p.Sessions) - maxTrackedSessionsV2
	if excess > len(list) {
		excess = len(list)
	}
	for i := 0; i < excess; i++ {
		sid := list[i].sid
		sess := p.Sessions[sid]
		if sess == nil {
			delete(p.Sessions, sid)
			continue
		}
		arch := &archivedWatermarkV2{
			TotalNano:           sess.TotalNano,
			UpdatedAtUnix:       sess.UpdatedAtUnix,
			RetainedDaysNano:    make(map[string]int64, len(sess.DayBreakdown)),
			TrustTier:           sess.TrustTier,
			SourceGen:           sess.SourceGen,
			ConfigDomainKey:     sess.ConfigDomainKey,
			ConfigSeq:           sess.ConfigSeq,
			BoundChannelHost:    sess.BoundChannelHost,
			LastAppliedCommitID: sess.LastAppliedCommitID,
			AppliedCommitIDs:    append([]string(nil), sess.AppliedCommitIDs...),
		}
		for day, dc := range sess.DayBreakdown {
			if dc.Nano <= 0 {
				continue
			}
			if !dc.Overflowed && p.Days[day] != nil {
				if directVal, ok := p.Days[day][sid]; ok {
					p.Days[day][overflowSessionKey] += directVal
					delete(p.Days[day], sid)
				}
			}
			arch.RetainedDaysNano[day] = dc.Nano
		}
		p.ArchivedSessionWatermarks[sid] = arch
		delete(p.Sessions, sid)
	}
}

func capArchivedWatermarksV2(p *ledgerV2Payload) {
	if len(p.ArchivedSessionWatermarks) <= maxArchivedWatermarks {
		return
	}
	type archAge struct {
		sid       string
		updatedAt int64
	}
	list := make([]archAge, 0, len(p.ArchivedSessionWatermarks))
	for sid, rec := range p.ArchivedSessionWatermarks {
		var ts int64
		if rec != nil {
			ts = rec.UpdatedAtUnix
		}
		list = append(list, archAge{sid: sid, updatedAt: ts})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].updatedAt != list[j].updatedAt {
			return list[i].updatedAt < list[j].updatedAt
		}
		return list[i].sid < list[j].sid
	})
	excess := len(p.ArchivedSessionWatermarks) - maxArchivedWatermarks
	for i := 0; i < excess; i++ {
		delete(p.ArchivedSessionWatermarks, list[i].sid)
	}
}

func pruneOldDaysV2(p *ledgerV2Payload, nowUTC time.Time, retain int) {
	cutoff := nowUTC.AddDate(0, 0, -retain).Format("2006-01-02")
	for day := range p.Days {
		if day < cutoff {
			delete(p.Days, day)
		}
	}
	for _, sess := range p.Sessions {
		if sess == nil || len(sess.DayBreakdown) == 0 {
			continue
		}
		for day, dc := range sess.DayBreakdown {
			if day < cutoff {
				sess.PrunedHistoricalNano += dc.Nano
				delete(sess.DayBreakdown, day)
			}
		}
	}
	for _, arch := range p.ArchivedSessionWatermarks {
		if arch == nil || len(arch.RetainedDaysNano) == 0 {
			continue
		}
		for day := range arch.RetainedDaysNano {
			if day < cutoff {
				delete(arch.RetainedDaysNano, day)
			}
		}
	}
}

func summarizeDaysV2(days map[string]map[string]int64, nowUTC time.Time) (todayNano, weekNano int64) {
	todayKey := nowUTC.Format("2006-01-02")
	weekCutoff := nowUTC.AddDate(0, 0, -6).Format("2006-01-02")
	for day, sessions := range days {
		var sum int64
		for _, v := range sessions {
			sum += v
		}
		if day == todayKey {
			todayNano += sum
		}
		if day >= weekCutoff && day <= todayKey {
			weekNano += sum
		}
	}
	return todayNano, weekNano
}

func cloneLedgerV2(src *ledgerV2Payload) *ledgerV2Payload {
	if src == nil {
		return newEmptyLedgerV2()
	}
	cp := &ledgerV2Payload{
		SchemaVersion:             src.SchemaVersion,
		LastWriteUnix:             src.LastWriteUnix,
		NextConfigSeq:             src.NextConfigSeq,
		ConfigLineage:             make(map[string]configDomainLineageV2, len(src.ConfigLineage)),
		Days:                      make(map[string]map[string]int64, len(src.Days)),
		Sessions:                  make(map[string]*sessionRecordV2, len(src.Sessions)),
		ArchivedSessionWatermarks: make(map[string]*archivedWatermarkV2, len(src.ArchivedSessionWatermarks)),
	}
	for k, v := range src.ConfigLineage {
		cp.ConfigLineage[k] = v
	}
	for day, sessions := range src.Days {
		cp.Days[day] = make(map[string]int64, len(sessions))
		for sid, v := range sessions {
			cp.Days[day][sid] = v
		}
	}
	for sid, rec := range src.Sessions {
		if rec == nil {
			continue
		}
		rc := *rec
		rc.DayBreakdown = make(map[string]dayContributionV2, len(rec.DayBreakdown))
		for d, dc := range rec.DayBreakdown {
			rc.DayBreakdown[d] = dc
		}
		rc.AppliedCommitIDs = append([]string(nil), rec.AppliedCommitIDs...)
		cp.Sessions[sid] = &rc
	}
	for sid, arch := range src.ArchivedSessionWatermarks {
		if arch == nil {
			continue
		}
		ac := *arch
		if arch.RetainedDaysNano != nil {
			ac.RetainedDaysNano = make(map[string]int64, len(arch.RetainedDaysNano))
			for d, v := range arch.RetainedDaysNano {
				ac.RetainedDaysNano[d] = v
			}
		}
		ac.AppliedCommitIDs = append([]string(nil), arch.AppliedCommitIDs...)
		cp.ArchivedSessionWatermarks[sid] = &ac
	}
	return cp
}
