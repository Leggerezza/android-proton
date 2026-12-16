// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"errors"
	"testing"
)

// Start must never let a second supervisor run beside the existing one.
func TestStartRejectsSecondRun(t *testing.T) {
	if err := Init(t.TempDir()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	eng.mu.Lock()
	old := eng.run
	eng.run = &runState{}
	eng.mu.Unlock()
	t.Cleanup(func() {
		eng.mu.Lock()
		eng.run = old
		eng.mu.Unlock()
	})
	if _, err := Start(`{"socksPort":1080}`); !errors.Is(err, errAlreadyRunning) {
		t.Fatalf("Start with a live run: err = %v, want errAlreadyRunning", err)
	}
}
