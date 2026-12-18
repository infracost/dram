package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSetSpinnerTitleWithoutSpinnerReportsFalse(t *testing.T) {
	assert.False(t, SetSpinnerTitle("x"))
}

// Tests run with stderr not a terminal: the action runs, and its error comes
// back unchanged.
func TestRunWithSpinnerErrRunsTheAction(t *testing.T) {
	boom := errors.New("boom")
	ran := false
	err := RunWithSpinnerErr(context.Background(), "Working", func(context.Context) error {
		ran = true
		assert.False(t, SetSpinnerTitle("no terminal, so no spinner to title"))
		return boom
	})
	assert.True(t, ran)
	assert.ErrorIs(t, err, boom)
}
