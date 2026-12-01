package kinescopecompat_test

import (
	"testing"

	"media-service/internal/kinescopecompat/contracttest"
)

// This file sorts last, so its test runs after every host test of the package.

// TestContractCoverage: every operation of the contract is exercised (run after the host
// tests in the same package run), and the rest are explicitly pending.
func TestContractCoverage(t *testing.T) {
	if len(covered) == 0 {
		t.Skip("run together with TestContractAPIHost")
	}
	spec := contracttest.MustLoad(t)
	var ids []string
	for id := range covered {
		ids = append(ids, id)
	}
	uncovered, unknown := spec.Missing(append(ids, pendingOps...))
	if len(uncovered) > 0 || len(unknown) > 0 {
		t.Fatalf("operations without a contract test: %v; unknown operation ids: %v", uncovered, unknown)
	}
	for _, p := range pendingOps {
		if covered[p] {
			t.Errorf("%s is covered now: remove it from pendingOps", p)
		}
	}
}
