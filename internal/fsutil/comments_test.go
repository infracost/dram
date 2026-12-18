package fsutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommentsSkipsWholeLineAndBlockComments(t *testing.T) {
	lines := []string{
		`# note`, `// note`, `bucket = "a"`,
		`/*`, `resource "aws_s3_bucket" "old" {`, `}`, `*/`,
		`/* one line */`, `tags = local.tags`,
	}
	var c Comments
	var code []string
	for _, l := range lines {
		if !c.Skip(l) {
			code = append(code, l)
		}
	}
	assert.Equal(t, []string{`bucket = "a"`, `tags = local.tags`}, code)
}
