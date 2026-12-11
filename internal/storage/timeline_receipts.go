package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/document"
)

func receiptValue(raw []byte) (any, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) {
		return nil, errors.New("原时间线操作回执无效")
	}
	if err := d.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}
func receiptNumber(value any) (*big.Rat, bool) {
	if b, ok := value.(bool); ok {
		if b {
			return big.NewRat(1, 1), true
		}
		return big.NewRat(0, 1), true
	}
	n, ok := value.(json.Number)
	if !ok || len(n) > 4096 {
		return nil, false
	}
	s := string(n)
	if index := strings.IndexAny(s, "eE"); index >= 0 {
		power, err := strconv.ParseInt(s[index+1:], 10, 32)
		if err != nil || power < -10000 || power > 10000 {
			return nil, false
		}
	}
	result, ok := new(big.Rat).SetString(s)
	return result, ok
}

// The old provider compares parsed Python JSON, where 1 and 1.0 (and booleans)
// compare equal. Never round historical revisions through float64. Oversized
// exponents are compared literally rather than allocating an unbounded integer.
func sameReceiptValue(a, b any) bool {
	if n, ok := a.(json.Number); ok {
		if m, ok := b.(json.Number); ok && n == m {
			return true
		}
	}
	if x, ok := receiptNumber(a); ok {
		if y, ok := receiptNumber(b); ok {
			return x.Cmp(y) == 0
		}
		return false
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameReceiptValue(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for key, value := range x {
			other, ok := y[key]
			if !ok || !sameReceiptValue(value, other) {
				return false
			}
		}
		return true
	}
	return false
}
func replayTimeline(ctx context.Context, q query, owner, id string, batch document.Batch) (bool, error) {
	var base int64
	var raw string
	err := q.QueryRowContext(ctx, `SELECT base_revision,operations FROM video_editor_operation_batches WHERE owner_user_id=? AND project_id=? AND request_id=?`, owner, id, batch.Request).Scan(&base, &raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected, err := batch.OperationsJSON()
	if err != nil {
		return false, err
	}
	old, err := receiptValue([]byte(raw))
	if err != nil {
		return false, err
	}
	incoming, err := receiptValue(expected)
	if err != nil {
		return false, err
	}
	if base != batch.Expected || !sameReceiptValue(old, incoming) {
		return false, fault.New(422, "request_id_reused", "requestId 已用于不同操作")
	}
	return true, nil
}
func (s *Projects) ReplayTimeline(ctx context.Context, owner, id string, batch document.Batch) (bool, error) {
	return replayTimeline(ctx, s.db, owner, id, batch)
}
