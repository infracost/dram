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

func TestCodeDropsCommentsOutsideQuotes(t *testing.T) {
	for in, want := range map[string]string{
		`cidr_blocks = ["10.0.0.0/8"] # not 0.0.0.0/0`: `cidr_blocks = ["10.0.0.0/8"]`,
		`acl = "private" // was public-read`:           `acl = "private"`,
		`/* old */ resource "aws_vpc" "x" {`:           `resource "aws_vpc" "x" {`,
		`url = "https://example.com/#a"`:               `url = "https://example.com/#a"`,
		`name = "a\"#b"`:                               `name = "a\"#b"`,
		`x = 1 /* open`:                                `x = 1`,
	} {
		assert.Equal(t, want, Code(in), in)
	}
	var c Comments
	assert.False(t, c.Skip(`/* old */ resource "aws_vpc" "x" {`))
}
