package agydb

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	DefaultBudgetTimeout    = 200 * time.Millisecond
	DefaultMaxReadBytes     = int64(128 << 20) // 128 MiB
	DefaultMaxAllocBytes    = int64(32 << 20)  // 32 MiB
	DefaultMaxPages         = 32_768
	DefaultMaxRows          = 100_000
	DefaultMaxProtoFields   = 65_536
	MaxSingleBlobBytes      = int64(16 << 20) // 16 MiB
	MaxCacheEntryBytes      = int64(4 << 20)  // 4 MiB
	MaxContentHashedDBBytes = int64(16 << 20) // 16 MiB
)

// ErrBudgetExceeded indicates an OperationBudget limit (deadline, read, alloc, pages, rows, or fields) was exhausted.
var ErrBudgetExceeded = errors.New("agydb: operation budget exceeded")

// OperationBudget enforces shared time, read-byte, allocation-byte, page, row, and protobuf-field
// limits across change-signature probes, bounded cache reads, WAL validation, B-tree scans, and decoding.
type OperationBudget struct {
	mu              sync.Mutex
	Ctx             context.Context
	Deadline        time.Time
	MaxReadBytes    int64
	UsedReadBytes   int64
	MaxAllocBytes   int64
	UsedAllocBytes  int64
	MaxPages        int
	UsedPages       int
	MaxRows         int
	UsedRows        int
	MaxProtoFields  int
	UsedProtoFields int
}

// NewOperationBudget constructs an OperationBudget with default hard caps and deadline.
func NewOperationBudget(ctx context.Context) *OperationBudget {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(DefaultBudgetTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	return &OperationBudget{
		Ctx:            ctx,
		Deadline:       deadline,
		MaxReadBytes:   DefaultMaxReadBytes,
		MaxAllocBytes:  DefaultMaxAllocBytes,
		MaxPages:       DefaultMaxPages,
		MaxRows:        DefaultMaxRows,
		MaxProtoFields: DefaultMaxProtoFields,
	}
}

type budgetContextKey struct{}

// WithBudget attaches budget to ctx so ChangeSignature probes and subsequent Collect calls share one budget.
func WithBudget(ctx context.Context, budget *OperationBudget) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if budget == nil {
		return ctx
	}
	return context.WithValue(ctx, budgetContextKey{}, budget)
}

// BudgetFromContext extracts a shared OperationBudget bound to ctx, if any.
func BudgetFromContext(ctx context.Context) (*OperationBudget, bool) {
	if ctx == nil {
		return nil, false
	}
	b, ok := ctx.Value(budgetContextKey{}).(*OperationBudget)
	return b, ok && b != nil
}

// Check verifies context cancellation, deadline, and all numeric caps.
func (b *OperationBudget) Check() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.checkLocked()
}

func (b *OperationBudget) checkLocked() error {
	if b.Ctx != nil {
		if err := b.Ctx.Err(); err != nil {
			return err
		}
	}
	if !b.Deadline.IsZero() && time.Now().After(b.Deadline) {
		return ErrBudgetExceeded
	}
	if b.MaxReadBytes > 0 && b.UsedReadBytes > b.MaxReadBytes {
		return ErrBudgetExceeded
	}
	if b.MaxAllocBytes > 0 && b.UsedAllocBytes > b.MaxAllocBytes {
		return ErrBudgetExceeded
	}
	if b.MaxPages > 0 && b.UsedPages > b.MaxPages {
		return ErrBudgetExceeded
	}
	if b.MaxRows > 0 && b.UsedRows > b.MaxRows {
		return ErrBudgetExceeded
	}
	if b.MaxProtoFields > 0 && b.UsedProtoFields > b.MaxProtoFields {
		return ErrBudgetExceeded
	}
	return nil
}

// ChargeRead accounts n bytes read against MaxReadBytes using overflow-safe addition.
func (b *OperationBudget) ChargeRead(n int64) error {
	if b == nil {
		return nil
	}
	if n < 0 {
		return ErrBudgetExceeded
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkLocked(); err != nil {
		return err
	}
	next, ok := CheckedAddInt64(b.UsedReadBytes, n)
	if !ok {
		b.UsedReadBytes = math.MaxInt64
		return ErrBudgetExceeded
	}
	b.UsedReadBytes = next
	if b.MaxReadBytes > 0 && b.UsedReadBytes > b.MaxReadBytes {
		return ErrBudgetExceeded
	}
	return nil
}

// ChargeAlloc accounts n allocated bytes against MaxAllocBytes using overflow-safe addition.
func (b *OperationBudget) ChargeAlloc(n int64) error {
	if b == nil {
		return nil
	}
	if n < 0 {
		return ErrBudgetExceeded
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkLocked(); err != nil {
		return err
	}
	next, ok := CheckedAddInt64(b.UsedAllocBytes, n)
	if !ok {
		b.UsedAllocBytes = math.MaxInt64
		return ErrBudgetExceeded
	}
	b.UsedAllocBytes = next
	if b.MaxAllocBytes > 0 && b.UsedAllocBytes > b.MaxAllocBytes {
		return ErrBudgetExceeded
	}
	return nil
}

// ChargePage increments the B-tree/overflow page counter against MaxPages.
func (b *OperationBudget) ChargePage() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkLocked(); err != nil {
		return err
	}
	b.UsedPages++
	if b.MaxPages > 0 && b.UsedPages > b.MaxPages {
		return ErrBudgetExceeded
	}
	return nil
}

// ChargeRow increments the scanned row counter against MaxRows.
func (b *OperationBudget) ChargeRow() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkLocked(); err != nil {
		return err
	}
	b.UsedRows++
	if b.MaxRows > 0 && b.UsedRows > b.MaxRows {
		return ErrBudgetExceeded
	}
	return nil
}

// ChargeProtoField increments the decoded protobuf field counter against MaxProtoFields.
func (b *OperationBudget) ChargeProtoField() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkLocked(); err != nil {
		return err
	}
	b.UsedProtoFields++
	if b.MaxProtoFields > 0 && b.UsedProtoFields > b.MaxProtoFields {
		return ErrBudgetExceeded
	}
	return nil
}

// RemainingReadBytes returns remaining byte capacity under MaxReadBytes (0 if exhausted).
func (b *OperationBudget) RemainingReadBytes() int64 {
	if b == nil {
		return DefaultMaxReadBytes
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.MaxReadBytes <= 0 {
		return DefaultMaxReadBytes
	}
	rem := b.MaxReadBytes - b.UsedReadBytes
	if rem < 0 {
		return 0
	}
	return rem
}

// RemainingAllocBytes returns remaining byte capacity under MaxAllocBytes (0 if exhausted).
func (b *OperationBudget) RemainingAllocBytes() int64 {
	if b == nil {
		return DefaultMaxAllocBytes
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.MaxAllocBytes <= 0 {
		return DefaultMaxAllocBytes
	}
	rem := b.MaxAllocBytes - b.UsedAllocBytes
	if rem < 0 {
		return 0
	}
	return rem
}

// EffectiveCacheReadCap returns min(staticMax, RemainingReadBytes()-1, RemainingAllocBytes()),
// reserving 1 byte for the BoundedCacheStore overflow sentinel read so total read bytes never
// exceed MaxReadBytes. Returns 0 when no safe read can fit within remaining budget.
func (b *OperationBudget) EffectiveCacheReadCap(staticMax int64) int64 {
	if staticMax <= 0 {
		return 0
	}
	if b == nil {
		return staticMax
	}
	if b.Check() != nil {
		return 0
	}
	remRead := b.RemainingReadBytes() - 1
	remAlloc := b.RemainingAllocBytes()
	eff := staticMax
	if remRead < eff {
		eff = remRead
	}
	if remAlloc < eff {
		eff = remAlloc
	}
	if eff <= 0 {
		return 0
	}
	return eff
}

// CheckedAddInt64 adds a + b and returns false on signed 64-bit overflow or underflow.
func CheckedAddInt64(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, false
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, false
	}
	return a + b, true
}

// CheckedUint64ToInt64 converts u to int64, returning false if u > math.MaxInt64.
func CheckedUint64ToInt64(u uint64) (int64, bool) {
	if u > math.MaxInt64 {
		return 0, false
	}
	return int64(u), true
}
