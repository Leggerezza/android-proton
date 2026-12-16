// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestStageErrorCodes(t *testing.T) {
	base := errors.New("boom")
	wrapped := stageErr("scan", base)
	if failureCode(wrapped) != "scan" {
		t.Fatalf("failureCode(stageErr) = %q, want scan", failureCode(wrapped))
	}
	if failureCode(fmt.Errorf("outer: %w", wrapped)) != "scan" {
		t.Fatalf("failureCode must find a wrapped stage error")
	}
	if failureCode(base) != "error" {
		t.Fatalf("failureCode(plain) = %q, want error", failureCode(base))
	}
	if failureCode(stageErr("handshake", context.DeadlineExceeded)) != "handshake" {
		t.Fatalf("a staged deadline must keep its stage (data probe timeout is a data failure)")
	}
	if failureCode(context.DeadlineExceeded) != "budget" {
		t.Fatalf("an untagged deadline must be reported as budget")
	}
	if failureCode(nil) != "" {
		t.Fatalf("failureCode(nil) must be empty")
	}
	if stageErr("scan", nil) != nil {
		t.Fatal("stageErr(nil) must stay nil")
	}
	if got := wrapped.Error(); got != "scan: boom" {
		t.Fatalf("Error() = %q, want scan: boom", got)
	}
	if !errors.Is(wrapped, base) {
		t.Fatal("stageError must unwrap to the original error")
	}
}
