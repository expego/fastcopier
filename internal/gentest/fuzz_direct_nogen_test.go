//go:build fastcopier_no_gen

package gentest_test

import "testing"

// checkDirect has nothing to call without generated copiers.
func checkDirect(*testing.T, []byte) {}
