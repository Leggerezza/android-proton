// SPDX-License-Identifier: GPL-3.0-or-later
package protonnode

import (
	"errors"
	"testing"
	"time"

	"github.com/leggerezza/android-proton/core/proton"
)

func TestRefreshRetryDelay(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{0, time.Minute},
		{1, time.Minute},
		{2, 2 * time.Minute},
		{3, 4 * time.Minute},
		{4, 8 * time.Minute},
		{5, 10 * time.Minute},
		{20, 10 * time.Minute},
	}
	for _, c := range cases {
		if got := refreshRetryDelay(c.failures); got != c.want {
			t.Errorf("refreshRetryDelay(%d) = %s, want %s", c.failures, got, c.want)
		}
	}
}

func TestIsUnrecoverableRefresh(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"rejected 400", &proton.APIError{Status: 400}, true},
		{"rejected 401", &proton.APIError{Status: 401}, true},
		{"rejected 422", &proton.APIError{Status: 422}, true},
		{"no refresh token", errors.New("no refresh token available"), true},
		{"500 retryable", &proton.APIError{Status: 500}, false},
		{"network retryable", errors.New("dial tcp: i/o timeout"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		if got := isUnrecoverableRefresh(c.err); got != c.want {
			t.Errorf("%s: isUnrecoverableRefresh = %v, want %v", c.name, got, c.want)
		}
	}
}
