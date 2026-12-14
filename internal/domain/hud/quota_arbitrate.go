package hud

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	QuotaSourceAuthoritative = "authoritative"
	QuotaSourceExplicit      = "explicit"
	QuotaSourcePassive       = "passive"
	QuotaSourceLegacyV1      = "legacy_v1"

	QuotaMaxObservationsPerBucket = 64
	QuotaExpiredPassiveCap        = 16
	QuotaExpiredPassiveRetention  = 30 * 60 // 30 minutes in seconds
	QuotaDefaultTTLSec            = 5 * 60  // 5 minutes in seconds
	QuotaLongWindowTolSec         = 120
	QuotaShortWindowTolSec        = 5
)

// QuotaObservation represents a single raw quota bucket observation retained in the
// lossless per-bucket observation set (up to 64 unique fresh observations per bucket).
type QuotaObservation struct {
	BucketID         string  `json:"bucketId"`
	Label            string  `json:"label,omitempty"`
	SourceKind       string  `json:"sourceKind"` // "authoritative" | "explicit" | "passive" | "legacy_v1"
	ObservedAtUnix   int64   `json:"observedAtUnix,omitempty"`
	SavedAtUnix      int64   `json:"savedAtUnix,omitempty"`
	ResetSource      string  `json:"resetSource,omitempty"` // "absolute" | "relative" | ""
	ResetAtUnix      int64   `json:"resetAtUnix,omitempty"`
	EffectiveResetAt int64   `json:"effectiveResetAt,omitempty"`
	ResetInSec       int64   `json:"resetInSec,omitempty"`
	ResetText        string  `json:"resetText,omitempty"`
	UsedPct          float64 `json:"usedPct,omitempty"`
	HasPct           bool    `json:"hasPct,omitempty"`
	Used             int64   `json:"used,omitempty"`
	Limit            int64   `json:"limit,omitempty"`
	HasLimit         bool    `json:"hasLimit,omitempty"`
	LeftText         string  `json:"leftText,omitempty"`
	Unit             string  `json:"unit,omitempty"`
	ContentHash      string  `json:"contentHash,omitempty"`
}

// QuotaBucketState holds the lossless observation set and expired passive fingerprints for one bucket ID.
type QuotaBucketState struct {
	BucketID             string             `json:"bucketId"`
	Observations         []QuotaObservation `json:"observations,omitempty"`
	ExpiredPassiveHashes map[string]int64   `json:"expiredPassiveHashes,omitempty"`
}

// QuotaBucketOrder returns a deterministic display ordering rank for a quota bucket ID.
func QuotaBucketOrder(id string) int {
	norm := strings.ToLower(strings.TrimSpace(id))
	switch norm {
	case "5h", "session", "5hour":
		return 10
	case "daily", "1d", "24h":
		return 20
	case "7d", "weekly", "week", "7day":
		return 30
	case "req", "requests", "rpm":
		return 40
	case "tok", "tokens", "tpm":
		return 50
	case "limit":
		return 60
	case "credits", "credit":
		return 70
	default:
		if strings.HasPrefix(norm, "5h") {
			return 15
		}
		if strings.HasPrefix(norm, "7d") || strings.HasPrefix(norm, "weekly") {
			return 35
		}
		if strings.HasPrefix(norm, "req") {
			return 45
		}
		if strings.HasPrefix(norm, "tok") {
			return 55
		}
		return 100
	}
}

// QuotaClusterToleranceSec returns the clustering tolerance (seconds) for a bucket family:
// Pi short windows (req/tok/limit) use 5s; long windows (5h/7d/weekly/daily/default) use 120s.
func QuotaClusterToleranceSec(bucketID string) int64 {
	norm := strings.ToLower(strings.TrimSpace(bucketID))
	switch {
	case norm == "req" || norm == "tok" || norm == "limit" ||
		strings.HasPrefix(norm, "req_") || strings.HasPrefix(norm, "req-") ||
		strings.HasPrefix(norm, "tok_") || strings.HasPrefix(norm, "tok-") ||
		strings.HasPrefix(norm, "limit_") || strings.HasPrefix(norm, "limit-"):
		return QuotaShortWindowTolSec
	default:
		return QuotaLongWindowTolSec
	}
}

func quotaSourcePriority(kind string) int {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case QuotaSourceAuthoritative:
		return 4
	case QuotaSourceExplicit:
		return 3
	case QuotaSourcePassive:
		return 2
	case QuotaSourceLegacyV1:
		return 1
	default:
		return 0
	}
}

func round60(sec int64) int64 {
	if sec <= 0 {
		return 0
	}
	return ((sec + 30) / 60) * 60
}

func formatPctKey(pct float64) string {
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return "0.00"
	}
	return fmt.Sprintf("%.2f", pct)
}

// NormalizeQuotaObservation applies the mixed time-anchor rules and ensures ContentHash is computed.
// Timeless passive relative observations (ObservedAtUnix == 0) NEVER bake wall-clock now into ResetAtUnix.
func NormalizeQuotaObservation(obs QuotaObservation) QuotaObservation {
	obs.BucketID = strings.TrimSpace(obs.BucketID)
	obs.SourceKind = strings.ToLower(strings.TrimSpace(obs.SourceKind))
	if obs.SourceKind == "" {
		obs.SourceKind = QuotaSourcePassive
	}
	obs.ResetSource = strings.ToLower(strings.TrimSpace(obs.ResetSource))
	if math.IsNaN(obs.UsedPct) || math.IsInf(obs.UsedPct, 0) {
		obs.UsedPct = 0
		obs.HasPct = false
	}

	switch obs.ResetSource {
	case "absolute":
		if obs.ResetAtUnix > 0 {
			obs.EffectiveResetAt = obs.ResetAtUnix
		} else if obs.EffectiveResetAt > 0 {
			obs.ResetAtUnix = obs.EffectiveResetAt
		} else {
			obs.EffectiveResetAt = 0
		}
	case "relative":
		if obs.ResetAtUnix > 0 {
			// Already anchored from a trusted ObservedAtUnix (e.g. Pi normalizer); never recompute from ticked ResetInSec.
			obs.EffectiveResetAt = obs.ResetAtUnix
		} else if obs.EffectiveResetAt > 0 {
			obs.ResetAtUnix = obs.EffectiveResetAt
		} else if obs.ObservedAtUnix > 0 && obs.ResetInSec > 0 {
			obs.EffectiveResetAt = obs.ObservedAtUnix + obs.ResetInSec
			obs.ResetAtUnix = obs.EffectiveResetAt
		} else {
			// Timeless passive relative: never bake now into EffectiveResetAt or ResetAtUnix.
			obs.EffectiveResetAt = 0
			obs.ResetAtUnix = 0
		}
	default:
		if obs.ResetAtUnix > 0 {
			obs.ResetSource = "absolute"
			obs.EffectiveResetAt = obs.ResetAtUnix
		} else if obs.EffectiveResetAt > 0 {
			obs.ResetSource = "absolute"
			obs.ResetAtUnix = obs.EffectiveResetAt
		} else if obs.ResetInSec > 0 {
			obs.ResetSource = "relative"
			if obs.ObservedAtUnix > 0 {
				obs.EffectiveResetAt = obs.ObservedAtUnix + obs.ResetInSec
				obs.ResetAtUnix = obs.EffectiveResetAt
			} else {
				obs.EffectiveResetAt = 0
				obs.ResetAtUnix = 0
			}
		} else {
			obs.EffectiveResetAt = 0
		}
	}

	// Anchored observations derive countdown dynamically from EffectiveResetAt; clear transient ResetInSec
	// so ticking display countdowns never mutate ContentHash, PassiveFingerprint, or dedup tuples.
	if obs.EffectiveResetAt > 0 {
		obs.ResetInSec = 0
	}

	obs.ContentHash = QuotaObservationContentHash(obs)
	return obs
}

// QuotaObservationContentHash computes the deterministic fingerprint for deduplication and
// expired passive anti-resurrection tracking.
func QuotaObservationContentHash(obs QuotaObservation) string {
	var raw string
	if obs.ResetSource == "relative" && obs.ObservedAtUnix == 0 {
		// Timeless passive relative fingerprint: (ID, UsedPct, LeftText, round60(ResetInSec)).
		raw = fmt.Sprintf("rel|%s|%s|%s|%d",
			obs.BucketID, formatPctKey(obs.UsedPct), strings.TrimSpace(obs.LeftText), round60(obs.ResetInSec))
	} else {
		resetSec := obs.ResetInSec
		if obs.EffectiveResetAt > 0 {
			resetSec = 0
		}
		raw = fmt.Sprintf("obs|%s|%s|%d|%d|%s|%d|%s|%t|%d|%d|%t|%s|%d",
			obs.BucketID, obs.SourceKind, obs.ObservedAtUnix, obs.SavedAtUnix,
			obs.ResetSource, obs.EffectiveResetAt, formatPctKey(obs.UsedPct), obs.HasPct,
			obs.Used, obs.Limit, obs.HasLimit, strings.TrimSpace(obs.LeftText), resetSec)
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

// QuotaObservationPassiveFingerprint computes the content-only fingerprint used to recognize
// replayed expired passive observations regardless of their newer SavedAtUnix or ticking ResetInSec.
func QuotaObservationPassiveFingerprint(obs QuotaObservation) string {
	obs = NormalizeQuotaObservation(obs)
	if obs.ResetSource == "relative" && obs.ObservedAtUnix == 0 {
		return obs.ContentHash
	}
	resetPart := int64(0)
	if obs.EffectiveResetAt == 0 {
		resetPart = round60(obs.ResetInSec)
	}
	raw := fmt.Sprintf("pf|%s|%s|%d|%s|%s|%d",
		obs.BucketID, obs.ResetSource, obs.EffectiveResetAt,
		formatPctKey(obs.UsedPct), strings.TrimSpace(obs.LeftText), resetPart)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func quotaFreshnessAnchor(obs QuotaObservation) int64 {
	if obs.ObservedAtUnix > 0 {
		return obs.ObservedAtUnix
	}
	return obs.SavedAtUnix
}

// IsQuotaObservationFresh reports whether an observation is within TTL and its reset window.
func IsQuotaObservationFresh(obs QuotaObservation, nowUnix, ttlSec, tolSec int64) bool {
	if nowUnix > 0 && ttlSec > 0 {
		anchor := quotaFreshnessAnchor(obs)
		if anchor > 0 && nowUnix-anchor > ttlSec {
			return false
		}
	}
	if nowUnix > 0 && obs.EffectiveResetAt > 0 {
		if tolSec < 0 {
			tolSec = 0
		}
		if nowUnix > obs.EffectiveResetAt+tolSec {
			return false
		}
	}
	return true
}

type quotaExactTuple struct {
	bucketID         string
	sourceKind       string
	observedAtUnix   int64
	savedAtUnix      int64
	resetSource      string
	effectiveResetAt int64
	usedPctBits      uint64
	hasPct           bool
	used             int64
	limit            int64
	hasLimit         bool
	leftText         string
	resetInSec       int64
}

func toExactTuple(o QuotaObservation) quotaExactTuple {
	return quotaExactTuple{
		bucketID:         o.BucketID,
		sourceKind:       o.SourceKind,
		observedAtUnix:   o.ObservedAtUnix,
		savedAtUnix:      o.SavedAtUnix,
		resetSource:      o.ResetSource,
		effectiveResetAt: o.EffectiveResetAt,
		usedPctBits:      math.Float64bits(o.UsedPct),
		hasPct:           o.HasPct,
		used:             o.Used,
		limit:            o.Limit,
		hasLimit:         o.HasLimit,
		leftText:         o.LeftText,
		resetInSec:       o.ResetInSec,
	}
}

func canonicalObsLess(a, b QuotaObservation) bool {
	if a.EffectiveResetAt != b.EffectiveResetAt {
		return a.EffectiveResetAt < b.EffectiveResetAt
	}
	pa, pb := quotaSourcePriority(a.SourceKind), quotaSourcePriority(b.SourceKind)
	if pa != pb {
		return pa > pb
	}
	if a.ObservedAtUnix != b.ObservedAtUnix {
		return a.ObservedAtUnix > b.ObservedAtUnix
	}
	if a.SavedAtUnix != b.SavedAtUnix {
		return a.SavedAtUnix > b.SavedAtUnix
	}
	if a.UsedPct != b.UsedPct {
		return a.UsedPct > b.UsedPct
	}
	if a.ResetInSec != b.ResetInSec {
		return a.ResetInSec > b.ResetInSec
	}
	if a.LeftText != b.LeftText {
		return a.LeftText < b.LeftText
	}
	return a.ContentHash < b.ContentHash
}

func normalizeFilterDedup(obs []QuotaObservation, nowUnix, ttlSec, tolSec int64) []QuotaObservation {
	if len(obs) == 0 {
		return nil
	}
	seen := make(map[quotaExactTuple]struct{}, len(obs))
	out := make([]QuotaObservation, 0, len(obs))
	for _, raw := range obs {
		n := NormalizeQuotaObservation(raw)
		if !IsQuotaObservationFresh(n, nowUnix, ttlSec, tolSec) {
			continue
		}
		key := toExactTuple(n)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		return canonicalObsLess(out[i], out[j])
	})
	return out
}

func betterExplicitOrAuth(a, b QuotaObservation) bool {
	if a.ObservedAtUnix != b.ObservedAtUnix {
		return a.ObservedAtUnix > b.ObservedAtUnix
	}
	if a.UsedPct != b.UsedPct {
		return a.UsedPct > b.UsedPct
	}
	if a.EffectiveResetAt != b.EffectiveResetAt {
		return a.EffectiveResetAt > b.EffectiveResetAt
	}
	if a.SavedAtUnix != b.SavedAtUnix {
		return a.SavedAtUnix > b.SavedAtUnix
	}
	return a.ContentHash < b.ContentHash
}

func betterPassive(a, b QuotaObservation) bool {
	if a.UsedPct != b.UsedPct {
		return a.UsedPct > b.UsedPct
	}
	if a.ObservedAtUnix != b.ObservedAtUnix {
		return a.ObservedAtUnix > b.ObservedAtUnix
	}
	if a.SavedAtUnix != b.SavedAtUnix {
		return a.SavedAtUnix > b.SavedAtUnix
	}
	if a.EffectiveResetAt != b.EffectiveResetAt {
		return a.EffectiveResetAt > b.EffectiveResetAt
	}
	return a.ContentHash < b.ContentHash
}

func selectClusterWinner(cluster []QuotaObservation) (QuotaObservation, bool) {
	if len(cluster) == 0 {
		return QuotaObservation{}, false
	}
	var bestAuth, bestExplicit, bestPassive, bestLegacy QuotaObservation
	var hasAuth, hasExplicit, hasPassive, hasLegacy bool

	for _, o := range cluster {
		switch o.SourceKind {
		case QuotaSourceAuthoritative:
			if !hasAuth || betterExplicitOrAuth(o, bestAuth) {
				bestAuth = o
				hasAuth = true
			}
		case QuotaSourceExplicit:
			if !hasExplicit || betterExplicitOrAuth(o, bestExplicit) {
				bestExplicit = o
				hasExplicit = true
			}
		case QuotaSourcePassive:
			if !hasPassive || betterPassive(o, bestPassive) {
				bestPassive = o
				hasPassive = true
			}
		default:
			if !hasLegacy || betterPassive(o, bestLegacy) {
				bestLegacy = o
				hasLegacy = true
			}
		}
	}

	if hasAuth {
		if hasExplicit && bestExplicit.ObservedAtUnix > bestAuth.ObservedAtUnix {
			return bestExplicit, true
		}
		return bestAuth, true
	}
	if hasExplicit {
		return bestExplicit, true
	}
	if hasPassive {
		return bestPassive, true
	}
	return bestLegacy, hasLegacy
}

func findLatestClusterAndWinner(fresh []QuotaObservation, tolSec int64) (latestCluster []QuotaObservation, winner QuotaObservation, hasWinner bool) {
	if len(fresh) == 0 {
		return nil, QuotaObservation{}, false
	}
	if tolSec < 0 {
		tolSec = 0
	}

	anchored := make([]QuotaObservation, 0, len(fresh))
	unanchored := make([]QuotaObservation, 0)
	for _, o := range fresh {
		if o.EffectiveResetAt > 0 {
			anchored = append(anchored, o)
		} else {
			unanchored = append(unanchored, o)
		}
	}

	if len(anchored) == 0 {
		w, ok := selectClusterWinner(unanchored)
		return unanchored, w, ok
	}

	// anchored is already sorted by EffectiveResetAt ascending via canonicalObsLess.
	var clusters [][]QuotaObservation
	start := 0
	for i := 1; i < len(anchored); i++ {
		if anchored[i].EffectiveResetAt-anchored[i-1].EffectiveResetAt > tolSec {
			clusters = append(clusters, anchored[start:i])
			start = i
		}
	}
	clusters = append(clusters, anchored[start:])

	// The last cluster has the maximum EffectiveResetAt.
	latest := clusters[len(clusters)-1]
	w, ok := selectClusterWinner(latest)
	return latest, w, ok
}

// BoundQuotaObservations normalizes, filters fresh, and deduplicates raw observations.
// When <= 64 unique fresh observations exist, ZERO pruning is performed (preserving exact
// commutativity, associativity, idempotency, bridges, and multi-step TTL fallbacks).
// Above 64, slot 0 locks the current projection winner of the latest cluster and the
// remaining 63 slots are filled by a deterministic total order.
func BoundQuotaObservations(obs []QuotaObservation, nowUnix, ttlSec, tolSec int64) []QuotaObservation {
	fresh := normalizeFilterDedup(obs, nowUnix, ttlSec, tolSec)
	if len(fresh) <= QuotaMaxObservationsPerBucket {
		return fresh
	}

	latestCluster, winner, hasWinner := findLatestClusterAndWinner(fresh, tolSec)
	inLatest := make(map[quotaExactTuple]bool, len(latestCluster))
	for _, o := range latestCluster {
		inLatest[toExactTuple(o)] = true
	}
	winnerKey := toExactTuple(winner)

	rest := make([]QuotaObservation, 0, len(fresh))
	var lockedWinner *QuotaObservation
	for i := range fresh {
		o := fresh[i]
		if hasWinner && lockedWinner == nil && toExactTuple(o) == winnerKey {
			cp := o
			lockedWinner = &cp
			continue
		}
		rest = append(rest, o)
	}

	sort.Slice(rest, func(i, j int) bool {
		a, b := rest[i], rest[j]
		aIn, bIn := inLatest[toExactTuple(a)], inLatest[toExactTuple(b)]
		if aIn != bIn {
			return aIn
		}
		pa, pb := quotaSourcePriority(a.SourceKind), quotaSourcePriority(b.SourceKind)
		if pa != pb {
			return pa > pb
		}
		if a.ObservedAtUnix != b.ObservedAtUnix {
			return a.ObservedAtUnix > b.ObservedAtUnix
		}
		aExp := quotaFreshnessAnchor(a) + ttlSec
		bExp := quotaFreshnessAnchor(b) + ttlSec
		if aExp != bExp {
			return aExp > bExp
		}
		if a.EffectiveResetAt != b.EffectiveResetAt {
			return a.EffectiveResetAt > b.EffectiveResetAt
		}
		if a.UsedPct != b.UsedPct {
			return a.UsedPct > b.UsedPct
		}
		return a.ContentHash < b.ContentHash
	})

	out := make([]QuotaObservation, 0, QuotaMaxObservationsPerBucket)
	if lockedWinner != nil {
		out = append(out, *lockedWinner)
	}
	remain := QuotaMaxObservationsPerBucket - len(out)
	if len(rest) > remain {
		rest = rest[:remain]
	}
	out = append(out, rest...)
	sort.Slice(out, func(i, j int) bool {
		return canonicalObsLess(out[i], out[j])
	})
	return out
}

// ProjectQuotaBucket clusters fresh anchored observations (or falls back to unanchored
// observations when no anchored cluster exists) and projects the winning QuotaBucket.
func ProjectQuotaBucket(obs []QuotaObservation, nowUnix, ttlSec, tolSec int64) (QuotaBucket, bool) {
	fresh := normalizeFilterDedup(obs, nowUnix, ttlSec, tolSec)
	if len(fresh) == 0 {
		return QuotaBucket{}, false
	}
	_, winner, ok := findLatestClusterAndWinner(fresh, tolSec)
	if !ok {
		return QuotaBucket{}, false
	}

	label := winner.Label
	if label == "" {
		label = winner.BucketID
	}
	b := QuotaBucket{
		ID:    winner.BucketID,
		Label: label,
		Ratio: MetricRatio{
			Used:     winner.Used,
			Limit:    winner.Limit,
			HasLimit: winner.HasLimit,
			UsedPct:  winner.UsedPct,
			HasPct:   winner.HasPct,
			LeftText: winner.LeftText,
			Unit:     winner.Unit,
		},
		Authoritative: winner.SourceKind == QuotaSourceAuthoritative,
		ResetSource:   winner.ResetSource,
	}

	if winner.EffectiveResetAt > 0 {
		b.ResetAtUnix = winner.EffectiveResetAt
		if nowUnix > 0 {
			rem := winner.EffectiveResetAt - nowUnix
			if rem < 0 {
				rem = 0
			}
			b.ResetInSec = rem
			b.ResetText = ""
		} else {
			b.ResetInSec = winner.ResetInSec
			b.ResetText = winner.ResetText
		}
	} else {
		b.ResetAtUnix = 0
		b.ResetInSec = winner.ResetInSec
		b.ResetText = winner.ResetText
	}
	return b, true
}
