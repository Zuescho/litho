package limits_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestBudget_ChargeOutputRefusesPastTheBound pins the output account: the
// bytes made add up to the bound and no further, the refusal wraps
// [limits.ErrOutputTooLarge] and [limits.ErrInputTooLarge], names what was
// written, cancels the conversion's context with it, and sticks, for
// memory charges too.
func TestBudget_ChargeOutputRefusesPastTheBound(t *testing.T) {
	t.Parallel()
	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertOutputBytes: 100})
	defer done()
	if err := b.ChargeOutput(60, "encoded pictures"); err != nil {
		t.Fatalf("60 of 100 bytes: %v", err)
	}
	if err := b.ChargeOutput(40, "the output streams"); err != nil {
		t.Fatalf("100 of 100 bytes: %v", err)
	}
	err := b.ChargeOutput(1, "the output streams")
	if !errors.Is(err, limits.ErrOutputTooLarge) || !errors.Is(err, limits.ErrInputTooLarge) || !strings.Contains(err.Error(), "the output streams") {
		t.Fatalf("101 of 100 bytes: %v, want ErrOutputTooLarge naming the output streams", err)
	}
	if !errors.Is(context.Cause(ctx), limits.ErrOutputTooLarge) {
		t.Errorf("context cause %v, want the refusal", context.Cause(ctx))
	}
	if err := b.Charge(1, "cells"); !errors.Is(err, limits.ErrOutputTooLarge) {
		t.Errorf("a memory charge after the refusal: %v, want the refusal", err)
	}
	if !limits.Stops(err) {
		t.Errorf("Stops(%v) = false", err)
	}
	var nilBudget *limits.Budget
	if err := nilBudget.ChargeOutput(1<<40, "x"); err != nil {
		t.Errorf("nil budget: %v", err)
	}
}

// TestBudget_LimitOutputCountsTheFile pins the writer of the file: it
// passes writes up to the bound exactly, counts apart from ChargeOutput,
// writes nothing of the write that would pass the bound, and refuses with
// [limits.ErrOutputTooLarge] as ChargeOutput does.
func TestBudget_LimitOutputCountsTheFile(t *testing.T) {
	t.Parallel()
	ctx, b, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertOutputBytes: 10})
	defer done()
	if err := b.ChargeOutput(10, "the output streams"); err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	w := b.LimitOutput(&dst)
	if n, err := w.Write([]byte("0123456")); n != 7 || err != nil {
		t.Fatalf("7 of 10 bytes: %d, %v", n, err)
	}
	if n, err := w.Write([]byte("789")); n != 3 || err != nil {
		t.Fatalf("10 of 10 bytes: %d, %v", n, err)
	}
	n, err := w.Write([]byte("A"))
	if n != 0 || !errors.Is(err, limits.ErrOutputTooLarge) || dst.String() != "0123456789" {
		t.Fatalf("11 of 10 bytes: %d, %v, %q, want 0, ErrOutputTooLarge and the ten bytes", n, err, dst.String())
	}
	if !errors.Is(context.Cause(ctx), limits.ErrOutputTooLarge) || !errors.Is(b.Err(), limits.ErrOutputTooLarge) {
		t.Errorf("cause %v, budget %v, want the refusal", context.Cause(ctx), b.Err())
	}
	var nilBudget *limits.Budget
	if got := nilBudget.LimitOutput(&dst); got != &dst {
		t.Errorf("nil budget wraps the writer")
	}
}
