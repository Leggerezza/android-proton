// SPDX-License-Identifier: GPL-3.0-or-later
// pincheck performs the same API TLS handshake the app does (including Proton's
// published SPKI pins) and prints the negotiated group. Diagnostic only.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
)

func main() {
	host := "api.protonmail.ch"
	if len(os.Args) > 1 {
		host = os.Args[1]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	group, err := proton.MeasureAPIKeyExchange(ctx, host)
	if err != nil {
		fmt.Println("FAIL:", err)
		os.Exit(1)
	}
	fmt.Printf("ok: %s negotiated %s (chain validated + SPKI pin matched)\n", host, group)
}
