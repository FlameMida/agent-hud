package agydb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func containsASCIIFold(haystack []byte, needleLower string) bool {
	n := len(needleLower)
	if n == 0 {
		return true
	}
	if len(haystack) < n {
		return false
	}
	limit := len(haystack) - n
	first := needleLower[0]
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != needleLower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

const (
	maxProtoDepth    = 32
	maxProtoFieldNum = (1 << 29) - 1
)

var errInvalidProto = errors.New("agydb: malformed protobuf wire data")

// DecodedGenMetadata holds the sanitized numeric and structural fields decoded from gen_metadata.data.
// Raw prompt/response text and raw error plaintext are never stored.
type DecodedGenMetadata struct {
	HasChatModel       bool
	ModelEnum          int64
	PlanModelEnum      int64
	ExecModelEnum      int64
	InputTokens        int64
	OutputTokens       int64
	CacheWriteTokens   int64
	CacheReadTokens    int64
	ThinkingTokens     int64
	ResponseTokens     int64
	CtxUsed            int64
	CtxMax             int64
	TruncationReason   int64
	Breakdown          *hud.ContextTokenBreakdown
	HasTTFT            bool
	TTFTValid          bool
	TTFTSec            float64
	HasStream          bool
	StreamValid        bool
	StreamSec          float64
	Retries            int64
	NonZeroOutAttempts int
	QuarantinedRate    bool
	ResponseModel      string
	DisplayName        string
	MaxStepIndex       int64
	HasStepIndex       bool
	Canceled           bool
}

type protoDuration struct {
	seconds int64
	nanos   int32
	present bool
}

func (d protoDuration) toValidSeconds() (sec float64, valid bool, err error) {
	if !d.present {
		return 0, false, nil
	}
	if d.nanos <= -1_000_000_000 || d.nanos >= 1_000_000_000 {
		return 0, false, fmt.Errorf("%w: duration nanos out of range %d", errInvalidProto, d.nanos)
	}
	if (d.seconds > 0 && d.nanos < 0) || (d.seconds < 0 && d.nanos > 0) {
		return 0, false, fmt.Errorf("%w: duration seconds/nanos sign mismatch", errInvalidProto)
	}
	if d.seconds < 0 || d.nanos < 0 {
		return 0, false, nil
	}
	if d.seconds > 900 || (d.seconds == 900 && d.nanos > 0) {
		return 0, false, nil
	}
	return float64(d.seconds) + float64(d.nanos)/1e9, true, nil
}

func readProtoTag(budget *OperationBudget, data []byte, pos int) (fieldNum uint64, wireType uint64, nextPos int, err error) {
	if err := budget.ChargeProtoField(); err != nil {
		return 0, 0, pos, err
	}
	tag, n := binary.Uvarint(data[pos:])
	if n <= 0 {
		return 0, 0, pos, fmt.Errorf("%w: invalid tag varint", errInvalidProto)
	}
	pos += n
	wireType = tag & 0x7
	fieldNum = tag >> 3
	if fieldNum < 1 || fieldNum > maxProtoFieldNum {
		return 0, 0, pos, fmt.Errorf("%w: invalid field number %d", errInvalidProto, fieldNum)
	}
	if wireType == 3 || wireType == 4 || wireType > 5 {
		return 0, 0, pos, fmt.Errorf("%w: disallowed wire type %d", errInvalidProto, wireType)
	}
	return fieldNum, wireType, pos, nil
}

func skipProtoField(data []byte, pos int, wireType uint64) (int, error) {
	switch wireType {
	case 0:
		_, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return pos, fmt.Errorf("%w: truncated varint", errInvalidProto)
		}
		return pos + n, nil
	case 1:
		if pos+8 > len(data) {
			return pos, fmt.Errorf("%w: truncated fixed64", errInvalidProto)
		}
		return pos + 8, nil
	case 2:
		l, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return pos, fmt.Errorf("%w: truncated length prefix", errInvalidProto)
		}
		pos += n
		rem := len(data) - pos
		if rem < 0 || l > uint64(rem) || l > uint64(MaxSingleBlobBytes) {
			return pos, fmt.Errorf("%w: length-delimited field out of bounds", errInvalidProto)
		}
		return pos + int(l), nil
	case 5:
		if pos+4 > len(data) {
			return pos, fmt.Errorf("%w: truncated fixed32", errInvalidProto)
		}
		return pos + 4, nil
	default:
		return pos, fmt.Errorf("%w: disallowed wire type %d", errInvalidProto, wireType)
	}
}

func readProtoVarint(data []byte, pos int) (uint64, int, error) {
	v, n := binary.Uvarint(data[pos:])
	if n <= 0 {
		return 0, pos, fmt.Errorf("%w: invalid varint", errInvalidProto)
	}
	return v, pos + n, nil
}

func readProtoBytes(data []byte, pos int) ([]byte, int, error) {
	l, n := binary.Uvarint(data[pos:])
	if n <= 0 {
		return nil, pos, fmt.Errorf("%w: invalid length varint", errInvalidProto)
	}
	pos += n
	rem := len(data) - pos
	if rem < 0 || l > uint64(rem) || l > uint64(MaxSingleBlobBytes) {
		return nil, pos, fmt.Errorf("%w: bytes length %d exceeds buffer %d", errInvalidProto, l, len(data)-pos)
	}
	return data[pos : pos+int(l)], pos + int(l), nil
}

// DecodeGenMetadataBlob decodes a single gen_metadata.data protobuf blob under OperationBudget.
func DecodeGenMetadataBlob(budget *OperationBudget, data []byte) (*DecodedGenMetadata, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty blob", errInvalidProto)
	}
	if int64(len(data)) > MaxSingleBlobBytes {
		return nil, ErrBudgetExceeded
	}
	out := &DecodedGenMetadata{}
	var ttftDur, streamDur protoDuration
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		switch fnum {
		case 1: // ChatModel (merge repeated embedded messages)
			if wt != 2 {
				return nil, fmt.Errorf("%w: ChatModel wrong wire type %d", errInvalidProto, wt)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return nil, err
			}
			pos = npos
			out.HasChatModel = true
			if err := decodeChatModel(budget, sub, 1, out, &ttftDur, &streamDur); err != nil {
				return nil, err
			}
		case 2: // step_indices (unpacked varint or packed LEN)
			switch wt {
			case 0:
				v, npos, err := readProtoVarint(data, pos)
				if err != nil {
					return nil, err
				}
				pos = npos
				if sv, ok := CheckedUint64ToInt64(v); ok {
					out.recordStepIndex(sv)
				}
			case 2:
				sub, npos, err := readProtoBytes(data, pos)
				if err != nil {
					return nil, err
				}
				pos = npos
				p := 0
				for p < len(sub) {
					if err := budget.ChargeProtoField(); err != nil {
						return nil, err
					}
					v, np, err := readProtoVarint(sub, p)
					if err != nil {
						return nil, err
					}
					p = np
					if sv, ok := CheckedUint64ToInt64(v); ok {
						out.recordStepIndex(sv)
					}
				}
			default:
				return nil, fmt.Errorf("%w: step_indices wrong wire type %d", errInvalidProto, wt)
			}
		case 3: // PlannerConfig (merge repeated)
			if wt != 2 {
				return nil, fmt.Errorf("%w: PlannerConfig wrong wire type %d", errInvalidProto, wt)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return nil, err
			}
			pos = npos
			if err := decodePlannerConfig(budget, sub, 1, out); err != nil {
				return nil, err
			}
		case 5: // generationError (inspect only for cancel/abort; NEVER persist plaintext!)
			if wt == 2 {
				sub, npos, err := readProtoBytes(data, pos)
				if err != nil {
					return nil, err
				}
				pos = npos
				if containsASCIIFold(sub, "cancel") || containsASCIIFold(sub, "abort") {
					out.Canceled = true
				}
			} else {
				npos, err := skipProtoField(data, pos, wt)
				if err != nil {
					return nil, err
				}
				pos = npos
			}
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return nil, err
			}
			pos = npos
		}
	}

	if ttftDur.present {
		sec, valid, err := ttftDur.toValidSeconds()
		if err != nil {
			return nil, err
		}
		out.HasTTFT = true
		out.TTFTValid = valid
		out.TTFTSec = sec
	}
	if streamDur.present {
		sec, valid, err := streamDur.toValidSeconds()
		if err != nil {
			return nil, err
		}
		out.HasStream = true
		out.StreamValid = valid
		out.StreamSec = sec
	}
	if out.NonZeroOutAttempts >= 2 {
		out.QuarantinedRate = true
	}
	return out, nil
}

func (d *DecodedGenMetadata) recordStepIndex(v int64) {
	if !d.HasStepIndex || v > d.MaxStepIndex {
		d.MaxStepIndex = v
		d.HasStepIndex = true
	}
}

func decodeChatModel(budget *OperationBudget, data []byte, depth int, out *DecodedGenMetadata, ttftDur, streamDur *protoDuration) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 1, 2, 8, 10, 16:
			// O(1) wire-level skip of heavy prompt/response payload fields.
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		case 3: // modelEnum
			if wt != 0 {
				return fmt.Errorf("%w: modelEnum wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if sv, ok := CheckedUint64ToInt64(v); ok {
				out.ModelEnum = sv
			}
		case 4: // Usage (merge repeated)
			if wt != 2 {
				return fmt.Errorf("%w: Usage wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeUsage(budget, sub, depth+1, out); err != nil {
				return err
			}
		case 9: // wrapper -> field 10 CtxWindow
			if wt != 2 {
				return fmt.Errorf("%w: field 9 wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeCtxWrapper(budget, sub, depth+1, out); err != nil {
				return err
			}
		case 11: // ttft Duration (merge repeated)
			if wt != 2 {
				return fmt.Errorf("%w: ttft wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeDuration(budget, sub, depth+1, ttftDur); err != nil {
				return err
			}
		case 12: // stream Duration (merge repeated)
			if wt != 2 {
				return fmt.Errorf("%w: stream wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeDuration(budget, sub, depth+1, streamDur); err != nil {
				return err
			}
		case 14: // retries
			if wt != 0 {
				return fmt.Errorf("%w: retries wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if sv, ok := CheckedUint64ToInt64(v); ok {
				out.Retries = sv
			}
		case 17: // repeated RetryInfo{2.3=out, 3=errorText}
			if wt != 2 {
				return fmt.Errorf("%w: RetryInfo wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			retryOut, err := decodeRetryInfoOut(budget, sub, depth+1)
			if err != nil {
				return err
			}
			if retryOut > 0 {
				out.NonZeroOutAttempts++
			}
		case 19: // responseModel
			if wt != 2 {
				return fmt.Errorf("%w: responseModel wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			out.ResponseModel = string(sub)
		case 20: // repeated KeyValue{1=key, 2=value}
			if wt != 2 {
				return fmt.Errorf("%w: KeyValue wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			k, v, err := decodeKeyValue(budget, sub, depth+1)
			if err != nil {
				return err
			}
			switch k {
			case "last_step_index":
				if idx, pErr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); pErr == nil {
					out.recordStepIndex(idx)
				}
			case "model_enum":
				if ev, pErr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); pErr == nil && out.ModelEnum == 0 {
					out.ModelEnum = ev
				}
			}
		case 21: // displayName
			if wt != 2 {
				return fmt.Errorf("%w: displayName wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			out.DisplayName = string(sub)
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

func decodeUsage(budget *OperationBudget, data []byte, depth int, out *DecodedGenMetadata) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 2, 3, 4, 5, 9, 10:
			if wt != 0 {
				return fmt.Errorf("%w: Usage field %d wrong wire type", errInvalidProto, fnum)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			sv, ok := CheckedUint64ToInt64(v)
			if !ok {
				return fmt.Errorf("%w: Usage field %d int64 overflow", errInvalidProto, fnum)
			}
			switch fnum {
			case 2:
				out.InputTokens = sv
			case 3:
				out.OutputTokens = sv
			case 4:
				out.CacheWriteTokens = sv
			case 5:
				out.CacheReadTokens = sv
			case 9:
				out.ThinkingTokens = sv
			case 10:
				out.ResponseTokens = sv
			}
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

func decodeCtxWrapper(budget *OperationBudget, data []byte, depth int, out *DecodedGenMetadata) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		if fnum == 10 {
			if wt != 2 {
				return fmt.Errorf("%w: CtxWindow wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeCtxWindow(budget, sub, depth+1, out); err != nil {
				return err
			}
		} else {
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

func decodeCtxWindow(budget *OperationBudget, data []byte, depth int, out *DecodedGenMetadata) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 1, 2, 4:
			if wt != 0 {
				return fmt.Errorf("%w: CtxWindow field %d wrong wire type", errInvalidProto, fnum)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			sv, ok := CheckedUint64ToInt64(v)
			if !ok {
				return fmt.Errorf("%w: CtxWindow field %d int64 overflow", errInvalidProto, fnum)
			}
			switch fnum {
			case 1:
				out.CtxUsed = sv
			case 2:
				out.TruncationReason = sv
			case 4:
				out.CtxMax = sv
			}
		case 3: // TokenBreakdown (merge repeated)
			if wt != 2 {
				return fmt.Errorf("%w: TokenBreakdown wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if out.Breakdown == nil {
				out.Breakdown = &hud.ContextTokenBreakdown{Source: "agy_db"}
			}
			if err := DecodeTokenBreakdown(budget, sub, depth+1, out.Breakdown); err != nil {
				return err
			}
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

// DecodeTokenBreakdown decodes the 10-category TokenBreakdown message (1.9.10.3), splitting
// mcp_* child subgroups inside Tools(2) into MCP(4) and computing FixedOverhead and Total.
func DecodeTokenBreakdown(budget *OperationBudget, data []byte, depth int, bd *hud.ContextTokenBreakdown) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		if fnum == 1 {
			if wt != 2 {
				return fmt.Errorf("%w: TokenBreakdown entry wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if err := decodeBreakdownCategory(budget, sub, depth+1, bd); err != nil {
				return err
			}
		} else {
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	// Recompute FixedOverhead (9 non-Messages categories) and Total using checked arithmetic.
	fixed := int64(0)
	for _, v := range []int64{bd.System, bd.Tools, bd.MCP, bd.Rules, bd.Skills, bd.Subagents, bd.Workflows, bd.Plugins, bd.Flows} {
		sum, ok := CheckedAddInt64(fixed, v)
		if !ok {
			return fmt.Errorf("%w: TokenBreakdown fixed overhead overflow", errInvalidProto)
		}
		fixed = sum
	}
	tot, ok := CheckedAddInt64(fixed, bd.Messages)
	if !ok {
		return fmt.Errorf("%w: TokenBreakdown total overflow", errInvalidProto)
	}
	bd.Source = "agy_db"
	bd.FixedOverhead = fixed
	bd.Total = tot
	return nil
}

func decodeBreakdownCategory(budget *OperationBudget, data []byte, depth int, bd *hud.ContextTokenBreakdown) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	var catEnum int64
	var tokens int64
	var mcpChildTokens int64

	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 1: // categoryEnum
			if wt != 0 {
				return fmt.Errorf("%w: category enum wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if sv, ok := CheckedUint64ToInt64(v); ok {
				catEnum = sv
			}
		case 2: // tokens
			if wt != 0 {
				return fmt.Errorf("%w: category tokens wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			sv, ok := CheckedUint64ToInt64(v)
			if !ok {
				return fmt.Errorf("%w: category tokens overflow", errInvalidProto)
			}
			tokens = sv
		case 3: // subgroup entry {1=name, 2=tokens}
			if wt != 2 {
				return fmt.Errorf("%w: subgroup wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			name, stoks, err := decodeSubgroup(budget, sub, depth+1)
			if err != nil {
				return err
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "mcp_") && stoks > 0 {
				sum, ok := CheckedAddInt64(mcpChildTokens, stoks)
				if !ok {
					return fmt.Errorf("%w: mcp subgroup overflow", errInvalidProto)
				}
				mcpChildTokens = sum
			}
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}

	if tokens <= 0 {
		return nil
	}
	addField := func(dst *int64, delta int64) error {
		if delta <= 0 {
			return nil
		}
		sum, ok := CheckedAddInt64(*dst, delta)
		if !ok {
			return fmt.Errorf("%w: breakdown field overflow", errInvalidProto)
		}
		*dst = sum
		return nil
	}

	switch catEnum {
	case 1:
		return addField(&bd.System, tokens)
	case 2: // Tools: split mcp_* subgroups into MCP(4)
		split := mcpChildTokens
		if split > tokens {
			split = tokens
		}
		if err := addField(&bd.Tools, tokens-split); err != nil {
			return err
		}
		return addField(&bd.MCP, split)
	case 3:
		return addField(&bd.Rules, tokens)
	case 4:
		return addField(&bd.MCP, tokens)
	case 5:
		return addField(&bd.Skills, tokens)
	case 6:
		return addField(&bd.Subagents, tokens)
	case 7:
		return addField(&bd.Messages, tokens)
	case 8:
		return addField(&bd.Workflows, tokens)
	case 9:
		return addField(&bd.Plugins, tokens)
	case 10:
		return addField(&bd.Flows, tokens)
	default:
		return nil
	}
}

func decodeSubgroup(budget *OperationBudget, data []byte, depth int) (name string, tokens int64, err error) {
	if depth > maxProtoDepth {
		return "", 0, fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return "", 0, err
		}
		pos = next
		switch fnum {
		case 1:
			if wt != 2 {
				return "", 0, fmt.Errorf("%w: subgroup name wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return "", 0, err
			}
			pos = npos
			name = string(sub)
		case 2:
			if wt != 0 {
				return "", 0, fmt.Errorf("%w: subgroup tokens wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return "", 0, err
			}
			pos = npos
			sv, ok := CheckedUint64ToInt64(v)
			if !ok {
				return "", 0, fmt.Errorf("%w: subgroup tokens overflow", errInvalidProto)
			}
			tokens = sv
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return "", 0, err
			}
			pos = npos
		}
	}
	return name, tokens, nil
}

func decodeDuration(budget *OperationBudget, data []byte, depth int, dst *protoDuration) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	dst.present = true
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 1:
			if wt != 0 {
				return fmt.Errorf("%w: duration seconds wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			dst.seconds = int64(v) //nolint:gosec // Protobuf int64 wire encoding uses two's-complement 64-bit varint.
		case 2:
			if wt != 0 {
				return fmt.Errorf("%w: duration nanos wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			iv := int64(v) //nolint:gosec // Protobuf int32 wire encoding uses sign-extended two's-complement 64-bit varint.
			if iv < math.MinInt32 || iv > math.MaxInt32 {
				return fmt.Errorf("%w: duration nanos int32 overflow", errInvalidProto)
			}
			dst.nanos = int32(iv)
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

func decodeRetryInfoOut(budget *OperationBudget, data []byte, depth int) (int64, error) {
	if depth > maxProtoDepth {
		return 0, fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	var outTok int64
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return 0, err
		}
		pos = next
		switch fnum {
		case 2: // RetryUsage -> field 3 = outputTokens
			if wt != 2 {
				return 0, fmt.Errorf("%w: RetryInfo.usage wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return 0, err
			}
			pos = npos
			p := 0
			for p < len(sub) {
				sf, swt, snext, err := readProtoTag(budget, sub, p)
				if err != nil {
					return 0, err
				}
				p = snext
				if sf == 3 {
					if swt != 0 {
						return 0, fmt.Errorf("%w: RetryInfo.usage.out wrong wire type", errInvalidProto)
					}
					v, np, err := readProtoVarint(sub, p)
					if err != nil {
						return 0, err
					}
					p = np
					sv, ok := CheckedUint64ToInt64(v)
					if !ok {
						return 0, fmt.Errorf("%w: RetryInfo.usage.out overflow", errInvalidProto)
					}
					outTok = sv
				} else {
					np, err := skipProtoField(sub, p, swt)
					if err != nil {
						return 0, err
					}
					p = np
				}
			}
		case 3: // errorText: skip safely, NEVER store plaintext!
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return 0, err
			}
			pos = npos
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return 0, err
			}
			pos = npos
		}
	}
	return outTok, nil
}

func decodeKeyValue(budget *OperationBudget, data []byte, depth int) (string, string, error) {
	if depth > maxProtoDepth {
		return "", "", fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	var k, v string
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return "", "", err
		}
		pos = next
		switch fnum {
		case 1:
			if wt != 2 {
				return "", "", fmt.Errorf("%w: kv key wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return "", "", err
			}
			pos = npos
			k = string(sub)
		case 2:
			if wt != 2 {
				return "", "", fmt.Errorf("%w: kv val wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return "", "", err
			}
			pos = npos
			v = string(sub)
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return "", "", err
			}
			pos = npos
		}
	}
	return k, v, nil
}

func decodePlannerConfig(budget *OperationBudget, data []byte, depth int, out *DecodedGenMetadata) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 1: // planModelEnum
			if wt != 0 {
				return fmt.Errorf("%w: PlannerConfig.planModel wrong wire type", errInvalidProto)
			}
			v, npos, err := readProtoVarint(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			if sv, ok := CheckedUint64ToInt64(v); ok {
				out.PlanModelEnum = sv
			}
		case 60: // nested -> field 1 = execModelEnum
			if wt != 2 {
				return fmt.Errorf("%w: PlannerConfig.60 wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			p := 0
			for p < len(sub) {
				sf, swt, snext, err := readProtoTag(budget, sub, p)
				if err != nil {
					return err
				}
				p = snext
				if sf == 1 {
					if swt != 0 {
						return fmt.Errorf("%w: PlannerConfig.60.1 wrong wire type", errInvalidProto)
					}
					v, np, err := readProtoVarint(sub, p)
					if err != nil {
						return err
					}
					p = np
					if sv, ok := CheckedUint64ToInt64(v); ok {
						out.ExecModelEnum = sv
					}
				} else {
					np, err := skipProtoField(sub, p, swt)
					if err != nil {
						return err
					}
					p = np
				}
			}
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

// DecodeCheckpointPayloadBytes returns the total UTF-8 byte count across checkpoint fields
// 30.5 (scalar last-wins across merged field 30 messages), all 30.30.1, and all 30.31.1
// (scalar last-wins inside each embedded message, summed across repeated 30.30/30.31 entries)
// without retaining any summary plaintext.
func DecodeCheckpointPayloadBytes(budget *OperationBudget, data []byte) (int64, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if int64(len(data)) > MaxSingleBlobBytes {
		return 0, ErrBudgetExceeded
	}
	var field5Len int64
	var repeatedSum int64
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return 0, err
		}
		pos = next
		if fnum == 30 {
			if wt != 2 {
				return 0, fmt.Errorf("%w: checkpoint.30 wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return 0, err
			}
			pos = npos
			if err := decodeCheckpointInnerBytes(budget, sub, 1, &field5Len, &repeatedSum); err != nil {
				return 0, err
			}
		} else {
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return 0, err
			}
			pos = npos
		}
	}
	total, ok := CheckedAddInt64(field5Len, repeatedSum)
	if !ok {
		return 0, fmt.Errorf("%w: checkpoint byte sum overflow", errInvalidProto)
	}
	return total, nil
}

func decodeCheckpointInnerBytes(budget *OperationBudget, data []byte, depth int, field5Len, repeatedSum *int64) error {
	if depth > maxProtoDepth {
		return fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch fnum {
		case 5: // 30.5 (scalar string -> last-wins)
			if wt != 2 {
				return fmt.Errorf("%w: checkpoint.30.5 wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			*field5Len = int64(len(sub))
		case 30, 31: // repeated 30.30 / 30.31 messages -> sum each entry's scalar field 1
			if wt != 2 {
				return fmt.Errorf("%w: checkpoint.30.%d wrong wire type", errInvalidProto, fnum)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return err
			}
			pos = npos
			n, err := decodeNestedField1Bytes(budget, sub, depth+1)
			if err != nil {
				return err
			}
			sum, ok := CheckedAddInt64(*repeatedSum, n)
			if !ok {
				return fmt.Errorf("%w: checkpoint sum overflow", errInvalidProto)
			}
			*repeatedSum = sum
		default:
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return err
			}
			pos = npos
		}
	}
	return nil
}

func decodeNestedField1Bytes(budget *OperationBudget, data []byte, depth int) (int64, error) {
	if depth > maxProtoDepth {
		return 0, fmt.Errorf("%w: max recursion depth exceeded", errInvalidProto)
	}
	var lastLen int64
	pos := 0
	for pos < len(data) {
		fnum, wt, next, err := readProtoTag(budget, data, pos)
		if err != nil {
			return 0, err
		}
		pos = next
		if fnum == 1 {
			if wt != 2 {
				return 0, fmt.Errorf("%w: checkpoint nested field 1 wrong wire type", errInvalidProto)
			}
			sub, npos, err := readProtoBytes(data, pos)
			if err != nil {
				return 0, err
			}
			pos = npos
			lastLen = int64(len(sub))
		} else {
			npos, err := skipProtoField(data, pos, wt)
			if err != nil {
				return 0, err
			}
			pos = npos
		}
	}
	return lastLen, nil
}
