package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactKeepsAToolCallsJSONWhole(t *testing.T) {
	for _, in := range []string{
		`{"file_path":"/r/a.tf","old_string":"api_key = \"abc","new_string":"api_key = \"def"}`,
		`{"content":"API_KEY=\"abc\nOTHER=1\n"}`,
		`{"new_string":"password = \"hunter2\"\n}"}`,
		`{"new_string":"token = 'x\nsecret = \"y\"\n"}`,
		`{"file_path":"/r/.env","old_string":"API_TOKEN=","new_string":"API_TOKEN=abc123"}`,
		`{"command":"export TOKEN=","description":"x"}`,
		`{"command":"SECRET='","description":"x'"}`,
		`{"command":"export TOKEN="}`,
	} {
		if got := Redact(in); !json.Valid([]byte(got)) {
			t.Errorf("Redact(%s) = %s, which does not parse", in, got)
		}
	}
}

func TestRedact(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Authorization: Bearer abc.def-123_x", "Authorization: Bearer [REDACTED]"},
		{"curl -H 'authorization: bearer\ttok3n' url", "curl -H 'authorization: bearer\t[REDACTED]' url"},
		{"key sk-abcdefghijkl end", "key [REDACTED] end"},
		{"ANTHROPIC_API_KEY=sk-ant-api03-AbC_dEf-123456", "ANTHROPIC_API_KEY=[REDACTED]"},
		{"ghp_abcdefghijklmno", "[REDACTED]"},
		{"gho_abcdefghijklmno", "[REDACTED]"},
		{"ghu_abcdefghijklmno", "[REDACTED]"},
		{"ghs_abcdefghijklmno", "[REDACTED]"},
		{"ghr_abcdefghijklmno", "[REDACTED]"},
		{"token: github_pat_11ABCDEFG_hijklmnop", "token: [REDACTED]"},
		{"two ghp_abcdefghijklmno and sk-abcdefghijklm", "two [REDACTED] and [REDACTED]"},
		{"sk-abcdefghijk", "sk-abcdefghijk"},
		{"risk-assessment-procedures", "risk-assessment-procedures"},
		{"ghp_abcdefghijklmn", "ghp_abcdefghijklmn"},
		{"ghx_abcdefghijklmnop", "ghx_abcdefghijklmnop"},
		{"github_pat_shorttoken", "github_pat_shorttoken"},
		{"the Bearer:", "the Bearer:"},
		{"plain prompt text", "plain prompt text"},
		{"git clone https://jo:s3cret@github.com/org/repo.git", "git clone https://[REDACTED]@github.com/org/repo.git"},
		{"GET https://api.example.com/v1?a=1&access_token=abc123&b=2", "GET https://api.example.com/v1?a=1&access_token=[REDACTED]&b=2"},
		{"export AWS_ACCESS_KEY_ID=AKIAABCDEFGHIJKLMNOP", "export AWS_ACCESS_KEY_ID=[REDACTED]"},
		{"aws_secret_access_key = abcdEFGHijklMNOPqrstUVWXyz0123456789+/AB", "aws_secret_access_key = [REDACTED]"},
		{"token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U ok", "token [REDACTED] ok"},
		{"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----\nafter", "[REDACTED PRIVATE KEY]\nafter"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEow", "[REDACTED PRIVATE KEY]"},
		// Prompts quote these as a person pastes them.
		{"use sk_live_abcdefghijkl0123 for now", "use [REDACTED] for now"},
		{"slack xoxb-1234567890-abcdefghij", "slack [REDACTED]"},
		{"key AIzaSyA1234567890abcdefghijklmnopqrstuv end", "key [REDACTED] end"},
		{"glpat-abcdefghij0123456789", "[REDACTED]"},
		{"npm_abcdefghijklmnopqrstuvwxyz0123456789", "[REDACTED]"},
		{"DB_PASSWORD=hunter2 ./run", "DB_PASSWORD=[REDACTED] ./run"},
		{`SECRET_TOKEN = "abc123"`, `SECRET_TOKEN = [REDACTED]`},
		{"the password field is required", "the password field is required"},
		// A tool call's JSON keeps its escapes, so it still parses.
		{`{"new_string":"password = var.db_password\n}\nresource \"x\" {"}`, `{"new_string":"password = [REDACTED-CODE]\n}\nresource \"x\" {"}`},
		// An unquoted value that reads as code gets a marker of its own.
		{`{"new_string":"API_KEY = os.environ[\"BILLING_API_KEY\"]"}`, `{"new_string":"API_KEY = [REDACTED-CODE]\"BILLING_API_KEY\"]"}`},
		{"max_tokens = 4096", "max_tokens = [REDACTED-CODE]"},
		{"password_hash = bcrypt(pw)", "password_hash = [REDACTED-CODE]"},
		{`if token == ""`, `if token =[REDACTED-CODE] ""`},
		{"API_KEY=sk-abcdefghijklmnop", "API_KEY=[REDACTED]"},
		{`{"new_string":"password = \"hunter2\"\n"}`, `{"new_string":"password = [REDACTED]\n"}`},
		{`{"command":"DB_PASSWORD=a\\b ./run"}`, `{"command":"DB_PASSWORD=[REDACTED] ./run"}`},
		// The price of keeping JSON escapes whole: in plain text, a value
		// holding a literal \t, \n or \r keeps what follows it.
		{`PASSWORD=ab\tcd`, `PASSWORD=[REDACTED]\tcd`},
		// An empty value is left as it is; the quote after it ends the JSON string.
		{`{"old_string":"API_TOKEN=","new_string":"API_TOKEN=abc123"}`, `{"old_string":"API_TOKEN=","new_string":"API_TOKEN=[REDACTED]"}`},
		// An escaped opening quote with no escaped closing one.
		{`{"old_string":"api_key = \"abc","new_string":"api_key = \"def"}`, `{"old_string":"api_key = [REDACTED]","new_string":"api_key = [REDACTED]"}`},
		{`{"content":"API_KEY=\"abc\nOTHER=1\n"}`, `{"content":"API_KEY=[REDACTED]\nOTHER=1\n"}`},
		// Tasks read remotes, branches and names from event text, so these stay.
		{"To git@github.com:org/repo.git", "To git@github.com:org/repo.git"},
		{"https://jo@github.com/org/repo", "https://jo@github.com/org/repo"},
		{"feat/TRK1377PublishReleasesFromProd2Env3", "feat/TRK1377PublishReleasesFromProd2Env3"},
		{"TestParseV2ConfigFromS3BucketWith3Retries", "TestParseV2ConfigFromS3BucketWith3Retries"},
		{"mail jo@example.com", "mail jo@example.com"},
	} {
		if got := Redact(c.in); got != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactPersonalMasksAddressesButNotRemotes(t *testing.T) {
	got := RedactPersonal("mail jo.bloggs+ci@example.co.uk or push to git@github.com:org/repo.git with sk-abcdefghijkl")
	if want := "mail [EMAIL] or push to git@github.com:org/repo.git with [REDACTED]"; got != want {
		t.Fatalf("got %q", got)
	}
}

func TestClipMasksACredentialThatCrossesTheCut(t *testing.T) {
	s := strings.Repeat("x", 10) + " sk-abcdefghijklmnopqrstuvwxyz"
	if got := Clip(s, 20); got != strings.Repeat("x", 10)+" [REDACTED" {
		t.Fatalf("got %q", got)
	}
}

func TestClipPersonalMasksAnEmailAcrossTheCut(t *testing.T) {
	s := strings.Repeat("a", 20) + " jo@example.com"
	if got := ClipPersonal(s, len(s)-2); strings.Contains(got, "jo") || strings.Contains(got, "example") {
		t.Fatalf("got %q", got)
	}
}

func TestTruncateMatchesRuneSlicing(t *testing.T) {
	for _, s := range []string{"", "abc", "日本語テキスト", "a\xffb\xfe日本", strings.Repeat("é", 50), "\xff\xff\xffabc"} {
		for n := 0; n <= 12; n++ {
			want := s
			if r := []rune(s); len(r) > n {
				want = string(r[:n])
			}
			if got := Truncate(s, n); got != want {
				t.Fatalf("Truncate(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}
}
