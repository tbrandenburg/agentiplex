package examples_test

import "fmt"

// agentOutcomeError marks a verifier miss caused by what a model-driven agent
// did or did not do (missing notes, altered guarded state, exhausted
// continuation). Product or infrastructure faults must never use it.
type agentOutcomeError struct{ err error }

func (e *agentOutcomeError) Error() string { return e.err.Error() }
func (e *agentOutcomeError) Unwrap() error { return e.err }

func agentMiss(format string, args ...any) error {
	return &agentOutcomeError{fmt.Errorf(format, args...)}
}
