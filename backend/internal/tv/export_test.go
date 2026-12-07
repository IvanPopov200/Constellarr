package tv

import (
	"testing"
	"time"
)

// SetApprovalLoadBudget shortens the provider budget of season approvals for one test.
func SetApprovalLoadBudget(t *testing.T, budget time.Duration) {
	previous := tvApprovalLoadBudget
	tvApprovalLoadBudget = budget
	t.Cleanup(func() { tvApprovalLoadBudget = previous })
}
