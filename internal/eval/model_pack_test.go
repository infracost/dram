package eval

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestASecondPacksModelCasesAreJudgedByItsOwnVocabularyAndBar(t *testing.T) {
	r, err := Dir("testdata/model")
	require.NoError(t, err)
	assert.Equal(t, Green, r.Verdict())
	assert.Equal(t, 3, r.Passed())
	assert.Equal(t, "proposes alias/shell", outcome(t, r, "fixture/propose-runbooks", "pos-1").Got)
	assert.Equal(t, "proposes nothing", outcome(t, r, "fixture/propose-runbooks", "neg-1").Got)
	assert.Equal(t, "proposes nothing", outcome(t, r, "fixture/propose-runbooks", "neg-2").Got)
}
