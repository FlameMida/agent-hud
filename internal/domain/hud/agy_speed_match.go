package hud

import "sort"

// PiBranchProof carries Pi's forward and reverse session-tree ancestry proof for
// monotonic revision and fork adjudication in CostResolver.
type PiBranchProof struct {
	BaseStateRevision    uint64   `json:"baseStateRevision,omitempty"`
	BaseLeafEntryID      string   `json:"baseLeafEntryId,omitempty"`
	LeafEntryID          string   `json:"leafEntryId,omitempty"`
	BranchDepth          int      `json:"branchDepth,omitempty"`
	BranchPathHash       string   `json:"branchPathHash,omitempty"`
	RecentAncestorIDs    []string `json:"recentAncestorIds,omitempty"`
	BaseLeafFoundAtDepth int      `json:"baseLeafFoundAtDepth"`
	BaseLeafPrefixHash   string   `json:"baseLeafPrefixHash,omitempty"`
	BranchScanComplete   bool     `json:"branchScanComplete,omitempty"`
	TargetIsBaseAncestor bool     `json:"targetIsBaseAncestor,omitempty"`
	ReverseScanComplete  bool     `json:"reverseScanComplete,omitempty"`
}

// AgyInvocationWindow describes one Agy PreInvocation/PostInvocation step & time window.
type AgyInvocationWindow struct {
	InvocationNum   int
	InitialNumSteps int
	StartedAtMs     int64
	EndedAtMs       int64
	HasError        bool
}

// AgyStepObservation describes one main-agent PLANNER_RESPONSE entry from Agy's transcript.
type AgyStepObservation struct {
	StepIndex    int
	HasStepIndex bool
	OutputTokens int64
	TimestampMs  int64
}

// AgyMatchedInvocation is an unambiguously matched Agy invocation speed observation.
type AgyMatchedInvocation struct {
	InvocationNum  int
	OutputTokens   int64
	EffectiveGenMs int64
	SpanMs         int64
	CompletedAtMs  int64
}

const (
	agyOpenUpperGuardBeforeMs int64 = 1000
	agyOpenUpperGuardAfterMs  int64 = 5000
)

// MatchAgyInvocationSteps deterministically matches completed non-error Agy Hook invocations
// against main-agent PLANNER_RESPONSE steps using:
//   - bounded step intervals [S_k, S_{k+1}) when invocation k+1's InitialNumSteps is known and > S_k, OR
//   - open upper bound >= S_k guarded by timestamp window [StartedAtMs - 1000, EndedAtMs + 5000].
//
// Any invocation matching 0 or >1 steps (ambiguous) is discarded.
func MatchAgyInvocationSteps(invocations []AgyInvocationWindow, steps []AgyStepObservation) []AgyMatchedInvocation {
	if len(invocations) == 0 || len(steps) == 0 {
		return nil
	}
	sortedInv := append([]AgyInvocationWindow(nil), invocations...)
	sort.Slice(sortedInv, func(i, j int) bool {
		return sortedInv[i].InvocationNum < sortedInv[j].InvocationNum
	})

	var matches []AgyMatchedInvocation
	for i, inv := range sortedInv {
		if inv.InvocationNum < 0 || inv.HasError {
			continue
		}
		if inv.StartedAtMs <= 0 || inv.EndedAtMs <= inv.StartedAtMs {
			continue
		}
		durMs := inv.EndedAtMs - inv.StartedAtMs
		if durMs <= 0 || durMs > SpeedMaxResponseSpanMs {
			continue
		}

		lowerStep := inv.InitialNumSteps
		hasUpper := false
		upperStep := 0
		if i+1 < len(sortedInv) &&
			sortedInv[i+1].InvocationNum == inv.InvocationNum+1 &&
			sortedInv[i+1].InitialNumSteps > lowerStep {
			hasUpper = true
			upperStep = sortedInv[i+1].InitialNumSteps
		}

		minTs := inv.StartedAtMs - agyOpenUpperGuardBeforeMs
		maxTs := inv.EndedAtMs + agyOpenUpperGuardAfterMs

		var hit AgyStepObservation
		hitCount := 0
		for _, st := range steps {
			if !st.HasStepIndex || st.StepIndex < lowerStep {
				continue
			}
			if hasUpper {
				if st.StepIndex >= upperStep {
					continue
				}
			} else {
				// Open upper bound strictly requires timestamp guard [StartedAtMs-1000, EndedAtMs+5000].
				if st.TimestampMs <= 0 || st.TimestampMs < minTs || st.TimestampMs > maxTs {
					continue
				}
			}
			hitCount++
			if hitCount == 1 {
				hit = st
			} else {
				break // Ambiguous (>1 matching step) -> discard this invocation.
			}
		}

		if hitCount == 1 && hit.OutputTokens > 0 {
			matches = append(matches, AgyMatchedInvocation{
				InvocationNum:  inv.InvocationNum,
				OutputTokens:   hit.OutputTokens,
				EffectiveGenMs: durMs,
				SpanMs:         durMs,
				CompletedAtMs:  inv.EndedAtMs,
			})
		}
	}
	return matches
}
