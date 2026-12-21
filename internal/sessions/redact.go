package sessions

import (
	"regexp"
	"strings"
)

var (
	bearer = regexp.MustCompile(`(?i)(bearer\s+)[\w.\-]+`)
	secret = regexp.MustCompile(`\b(?:sk-[\w-]{12,}|sk_(?:live|test)_\w{12,}|gh[pousr]_[\w]{15,}|github_pat_[\w_]{15,}|xox[abposr]-[\w-]{10,}|AIza[\w-]{35}|glpat-[\w-]{20,}|npm_\w{36})`)
	// assigned is a value after a credential name. It stops at a JSON escape,
	// and a quote followed by , or } may end a JSON string, so is left alone.
	assigned = regexp.MustCompile(`(?i)\b(\w*(?:password|passwd|secret|token|api_?key)\w*\s*=\s*)(?:\\"(?:[^"\\]|\\[^"n])*\\"|"[^"\\,}][^"\\]*"|\\'(?:[^'\\]|\\[^'n])*\\'|'[^'"\\]+'|\\["'](?:[^\s"'&\\]|\\[^nrt"'])*|["'](?:[^\s"'&\\,}]|\\[^nrt"'])(?:[^\s"'&\\]|\\[^nrt"'])*|(?:[^\s"'&\\]|\\[^nrt"'])+)`)
	// codeLike is an unquoted value that reads as code, not a literal.
	codeLike = regexp.MustCompile(`^(=|\d+$)|[.(\[]`)
	// privateKey is a PEM private key block, or its start when the text was
	// cut before the end line.
	privateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?s:.*?)(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)
	awsKey     = regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA|ANVA|AIPA)[A-Z0-9]{16}\b`)
	// awsSecret is a 40 character secret after a name that says what it is.
	awsSecret = regexp.MustCompile(`(?i)(aws_?secret_?access_?key["']?\s*[:=]\s*["']?)[A-Za-z0-9/+=]{40}`)
	jwt       = regexp.MustCompile(`\beyJ[\w-]{8,}\.eyJ[\w-]{8,}\.[\w-]{8,}`)
	// urlPassword is the user:password part of a URL.
	urlPassword = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)[^\s/@:]+:[^\s/@]+@`)
	// urlToken is a query parameter whose name says it holds a credential.
	urlToken = regexp.MustCompile(`(?i)([?&](?:access_token|token|api_key|apikey|key|secret|password|sig|signature|x-amz-signature|x-amz-credential|x-amz-security-token)=)[^&\s#"']+`)
	email    = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
)

// Redact masks credentials in s: bearer tokens, API keys, AWS keys, JWTs,
// private keys and credentials in URLs. It leaves the rest of the text as
// written, since tasks read git remotes and branch names from it.
func Redact(s string) string {
	s = privateKey.ReplaceAllString(s, "[REDACTED PRIVATE KEY]")
	s = bearer.ReplaceAllString(s, "${1}[REDACTED]")
	s = secret.ReplaceAllString(s, "[REDACTED]")
	s = maskAssigned(s)
	s = awsSecret.ReplaceAllString(s, "${1}[REDACTED]")
	s = awsKey.ReplaceAllString(s, "[REDACTED]")
	s = jwt.ReplaceAllString(s, "[REDACTED]")
	s = urlPassword.ReplaceAllString(s, "${1}[REDACTED]@")
	return urlToken.ReplaceAllString(s, "${1}[REDACTED]")
}

// maskAssigned masks each value after a credential name. An unquoted value
// that reads as code, such as os.environ[...], bcrypt(pw), 4096 or the second
// = of ==, reads [REDACTED-CODE], so a check can tell it from a literal.
func maskAssigned(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range assigned.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:m[3]])
		switch v := s[m[3]:m[1]]; {
		case strings.HasPrefix(v, "[REDACTED"):
			b.WriteString(v)
		case !strings.ContainsAny(v[:1], `"'\`) && codeLike.MatchString(v):
			b.WriteString("[REDACTED-CODE]")
		default:
			b.WriteString("[REDACTED]")
		}
		last = m[1]
	}
	return b.String() + s[last:]
}

// RedactPersonal is Redact that also masks email addresses, for text sent to
// a model. A git remote's user@host: is not an address and is kept.
func RedactPersonal(s string) string {
	s = Redact(s)
	out, last := []byte{}, 0
	for _, m := range email.FindAllStringIndex(s, -1) {
		if m[1] < len(s) && s[m[1]] == ':' {
			continue
		}
		out = append(append(out, s[last:m[0]]...), "[EMAIL]"...)
		last = m[1]
	}
	return string(append(out, s[last:]...))
}

// clipMargin is how far past a cut Clip and ClipPersonal read, so a
// credential or address that crosses the cut is still whole when it is
// masked.
const clipMargin = 256

// Clip keeps the first n runes of s with its credentials masked.
func Clip(s string, n int) string {
	return Truncate(Redact(Truncate(s, n+clipMargin)), n)
}

// ClipPersonal keeps the first n runes of s with its credentials and email
// addresses masked, for text sent to a model.
func ClipPersonal(s string, n int) string {
	return Truncate(RedactPersonal(Truncate(s, n+clipMargin)), n)
}

// Truncate keeps the first n runes of s.
func Truncate(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return string([]rune(s[:i]))
		}
		count++
	}
	return s
}
