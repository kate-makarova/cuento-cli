package schema

import (
	"fmt"
	"strings"
)

// Executor runs SQL against one database.
type Executor interface {
	Exec(sql string) error
}

// ExecFunc adapts a function to Executor.
type ExecFunc func(sql string) error

func (f ExecFunc) Exec(sql string) error { return f(sql) }

// ApplyError is returned by Apply when a step fails. The steps before it were reverted; RevertErrors
// lists the reverts that failed too, so an empty list means the database is back where it started.
type ApplyError struct {
	Step         int // 1-indexed
	Err          error
	RevertErrors []error
}

func (e *ApplyError) Error() string {
	msg := fmt.Sprintf("migration step %d failed: %v", e.Step, e.Err)
	if len(e.RevertErrors) == 0 {
		return msg + " (applied steps reverted)"
	}
	parts := make([]string, len(e.RevertErrors))
	for i, err := range e.RevertErrors {
		parts[i] = err.Error()
	}
	return msg + "; REVERT FAILED, the database is partly migrated: " + strings.Join(parts, "; ")
}

func (e *ApplyError) Unwrap() error { return e.Err }

// RevertedCleanly reports whether every applied step was undone.
func (e *ApplyError) RevertedCleanly() bool { return len(e.RevertErrors) == 0 }

// Apply runs steps in order. When one fails, the steps already applied are reverted in reverse order
// and an *ApplyError is returned.
func Apply(db Executor, steps []Step) error {
	for i, step := range steps {
		if err := db.Exec(step.Forward); err != nil {
			return &ApplyError{Step: i + 1, Err: err, RevertErrors: revert(db, steps[:i])}
		}
	}
	return nil
}

func revert(db Executor, applied []Step) []error {
	var errs []error
	for j := len(applied) - 1; j >= 0; j-- {
		if applied[j].Revert == "" {
			continue
		}
		if err := db.Exec(applied[j].Revert); err != nil {
			errs = append(errs, fmt.Errorf("revert of step %d: %w", j+1, err))
		}
	}
	return errs
}
