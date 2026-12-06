package schema

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fakeDB records every statement and fails the ones containing a marker.
type fakeDB struct {
	ran    []string
	failOn []string
}

func (f *fakeDB) Exec(sql string) error {
	f.ran = append(f.ran, sql)
	for _, marker := range f.failOn {
		if strings.Contains(sql, marker) {
			return errors.New("boom: " + marker)
		}
	}
	return nil
}

var threeSteps = []Step{
	{Forward: "F1", Revert: "R1"},
	{Forward: "F2", Revert: ""},
	{Forward: "F3", Revert: "R3"},
}

func TestApply_Outcomes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		failOn        []string
		wantRan       []string
		wantStep      int // 0 = success
		wantRevertErr int
	}{
		{"all steps succeed", nil, []string{"F1", "F2", "F3"}, 0, 0},
		{"first step fails, nothing to revert", []string{"F1"}, []string{"F1"}, 1, 0},
		{"last step fails, earlier ones reverted in reverse, empty reverts skipped", []string{"F3"}, []string{"F1", "F2", "F3", "R1"}, 3, 0},
		{"revert fails too", []string{"F3", "R1"}, []string{"F1", "F2", "F3", "R1"}, 3, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := &fakeDB{failOn: tt.failOn}
			err := Apply(db, threeSteps)
			if !reflect.DeepEqual(db.ran, tt.wantRan) {
				t.Errorf("ran %v, want %v", db.ran, tt.wantRan)
			}
			if tt.wantStep == 0 {
				if err != nil {
					t.Fatalf("expected success, got %v", err)
				}
				return
			}
			var applyErr *ApplyError
			if !errors.As(err, &applyErr) {
				t.Fatalf("expected *ApplyError, got %v", err)
			}
			if applyErr.Step != tt.wantStep {
				t.Errorf("failed step = %d, want %d", applyErr.Step, tt.wantStep)
			}
			if len(applyErr.RevertErrors) != tt.wantRevertErr {
				t.Errorf("revert errors = %v, want %d", applyErr.RevertErrors, tt.wantRevertErr)
			}
			if applyErr.RevertedCleanly() != (tt.wantRevertErr == 0) {
				t.Errorf("RevertedCleanly() = %v", applyErr.RevertedCleanly())
			}
			if tt.wantRevertErr > 0 && !strings.Contains(err.Error(), "REVERT FAILED") {
				t.Errorf("message must flag the failed revert: %q", err.Error())
			}
		})
	}
}

func TestApply_NoSteps(t *testing.T) {
	t.Parallel()
	db := &fakeDB{}
	if err := Apply(db, nil); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if len(db.ran) != 0 {
		t.Errorf("ran %v, want nothing", db.ran)
	}
}
