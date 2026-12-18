package fsutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommentsKeepsOnlyCode(t *testing.T) {
	lines := []string{
		`# note`, `// note`, `bucket = "a"`,
		`/*`, `resource "aws_s3_bucket" "old" {`, `}`, `*/`,
		`/* one line */`, `tags = local.tags`,
		`cidr_blocks = ["10.0.0.0/8"] # not 0.0.0.0/0`,
		`acl = "private" // was public-read`,
		`/* old */ resource "aws_vpc" "x" {`,
		`url = "https://example.com/#a"`,
		`name = "a\"#b"`,
		`locals {} /*`, `resource "aws_vpc" "gone" {`, `*/ resource "aws_vpc" "kept" {`,
		`Resource: arn:aws:s3:::logs/*`, `- CidrIp: 0.0.0.0/0`, `url: https://example.com/a#b`,
	}
	var c Comments
	var code []string
	for _, l := range lines {
		code = append(code, c.Code(l))
	}
	assert.Equal(t, []string{
		"", "", `bucket = "a"`,
		"", "", "", "",
		"", `tags = local.tags`,
		`cidr_blocks = ["10.0.0.0/8"]`,
		`acl = "private"`,
		`resource "aws_vpc" "x" {`,
		`url = "https://example.com/#a"`,
		`name = "a\"#b"`,
		`locals {}`, "", `resource "aws_vpc" "kept" {`,
		`Resource: arn:aws:s3:::logs/*`, `- CidrIp: 0.0.0.0/0`, `url: https://example.com/a#b`,
	}, code)
}
