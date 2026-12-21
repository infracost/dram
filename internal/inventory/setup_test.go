package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/infracost/dram/internal/collected"
)

func TestReadCIListsNamedToolsByWhere(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".github", "workflows", "plan.yml"), "steps:\n  - uses: infracost/actions/setup@v3\n  - run: copa scan\n")
	write(t, filepath.Join(dir, ".github", "workflows", "lint.yaml"), "steps:\n  - run: tfsec .\n  # - run: checkov -d . (dropped)\n")
	write(t, filepath.Join(dir, ".gitlab-ci.yml"), "script: [\"Checkov -d .\"]\n")
	write(t, filepath.Join(dir, ".pre-commit-config.yaml"), "hooks:\n  - id: terraform_tfsec\n")

	got := ReadCI(dir, []string{"infracost", "tfsec", "checkov", "opa"})
	want := []collected.CIHit{
		{Tool: "infracost", Where: collected.CIGitHubActions},
		{Tool: "tfsec", Where: collected.CIGitHubActions},
		{Tool: "checkov", Where: collected.CIGitLab},
		{Tool: "tfsec", Where: collected.CIPreCommit},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadCIDoesNotFollowALinkOutOfTheProject(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "ci.yml")
	write(t, outside, "run: infracost breakdown\n")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".github", "workflows", "linked.yml")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if got := ReadCI(dir, []string{"infracost"}); len(got) != 0 {
		t.Fatalf("read a file outside the project: %+v", got)
	}
}

func TestProjectRootIsTheRepositoryAboveADirectory(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "modules", "lambda")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, dir, want string }{
		{"subdirectory", sub, repo},
		{"root", repo, repo},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProjectRoot(tc.dir); got != tc.want {
				t.Fatalf("ProjectRoot(%q) = %q, want %q", tc.dir, got, tc.want)
			}
		})
	}
	plain := t.TempDir()
	if got := ProjectRoot(plain); got != "" {
		t.Fatalf("a directory outside any repository is no project: got %q", got)
	}
	if got := ProjectRoot(filepath.Join(plain, "removed")); got != "" {
		t.Fatalf("a directory removed since is no project: got %q", got)
	}
}

func TestReadNestedAddsInstructionsBetweenTheWorkingDirectoryAndTheRoot(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(repo, "svc", "CLAUDE.md"), "Run make test.\n")
	write(t, filepath.Join(repo, "other", "AGENTS.md"), "Not on the path.\n")
	sub := filepath.Join(repo, "svc", "api")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir string
		want      int
	}{
		{"a session below svc reads svc/CLAUDE.md", sub, 1},
		{"a session at the root reads no nested file", repo, 0},
		{"a session in other reads other/AGENTS.md", filepath.Join(repo, "other"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadSetup(nil, []string{repo})
			s.ReadNested(tc.dir, repo)
			if got := len(s.Projects[repo].Instructions); got != tc.want {
				t.Fatalf("instruction files = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSnapshotKeepsDenyRulesHooksAndCIHitsOnly(t *testing.T) {
	home := t.TempDir()
	account := filepath.Join(home, ".claude")
	write(t, filepath.Join(account, "settings.json"), `{"permissions":{"allow":["Bash(go test:*)","Bash(*"],"deny":["Bash(terraform apply -auto-approve:*)"]},"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"tf-guard.sh"},{"type":"prompt","prompt":"Review terraform changes"}]}]}}`)
	write(t, filepath.Join(account, "CLAUDE.md"), "Its text is not part of the snapshot.\n")
	project := filepath.Join(home, "code", "infra")
	write(t, filepath.Join(project, ".claude", "settings.json"), `{"permissions":{"deny":["Bash(aws s3 rm:*)"]}}`)
	write(t, filepath.Join(project, ".claude", "settings.local.json"), `{"permissions":{"allow":["Bash(curl https://internal.example:*)","Bash( *:*)"]}}`)
	write(t, filepath.Join(project, ".gitlab-ci.yml"), "script: infracost diff\n")
	write(t, filepath.Join(project, ".github", "copilot-instructions.md"), "Run the tests.\n")
	bare := filepath.Join(home, "code", "bare")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	s := ReadSetup([]string{account}, []string{project, bare, home})
	s.Managed[account] = managedFiles
	got := s.Snapshot([]string{"infracost"}, nil, at)
	// Allow rules are reduced to UnscopedAllow; the rules themselves are not
	// kept. The malformed "Bash(*" names nothing.
	want := &collected.Setup{
		ReadAt: at,
		Accounts: map[string]collected.Config{account: {
			Deny:         []string{"Bash(terraform apply -auto-approve:*)"},
			Hooks:        []collected.Hook{{Command: "tf-guard.sh", Event: "PreToolUse", Matcher: "Bash"}},
			Managed:      managedFiles,
			Instructions: true,
		}},
		Projects: map[string]collected.Config{
			project: {
				CI:            []collected.CIHit{{Tool: "infracost", Where: collected.CIGitLab}},
				Deny:          []string{"Bash(aws s3 rm:*)"},
				Instructions:  true,
				UnscopedAllow: true,
			},
			bare: {},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadFilesKeepsOnlyTheQueriesThatMatched(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(dir, "stack", "provider.tf"), "provider \"aws\" {\n  default_tags {\n    tags = local.tags\n  }\n}\n")
	write(t, filepath.Join(dir, "stack", "old.tf"), "# instance_type = \"m5.large\"\n")
	write(t, filepath.Join(dir, ".terraform", "modules", "vpc", "main.tf"), "resource \"aws_vpc\" \"x\" {}\n")
	write(t, filepath.Join(dir, "node_modules", "x", "y.yaml"), "a: b\n")

	got := ReadFiles(dir, []collected.FileHit{
		{Glob: "**/*.tf"},
		{Glob: "**/*.tf", Contains: `default_tags\s*\{`},
		{Glob: "**/*.tf", Contains: `instance_type`},
		{Glob: "**/*.tf", Contains: `^resource\s`},
		{Glob: "**/*.yaml"},
		{Glob: "**/*.tf", Contains: "("},
	})
	want := []collected.FileHit{{Glob: "**/*.tf"}, {Glob: "**/*.tf", Contains: `default_tags\s*\{`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadFilesFollowsSymlinksInsideTheProject(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(dir, "_common", "provider.txt"), "provider \"aws\" {\n  default_tags {\n  }\n}\n")
	write(t, filepath.Join(outside, "secret.txt"), "default_tags {\n")
	if err := os.MkdirAll(filepath.Join(dir, "env", "prod"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "_common", "provider.txt"), filepath.Join(dir, "env", "prod", "provider.tf")); err != nil {
		t.Skip("symlinks not supported:", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "env", "prod", "other.yaml")); err != nil {
		t.Fatal(err)
	}

	got := ReadFiles(dir, []collected.FileHit{{Glob: "**/*.tf", Contains: `default_tags\s*\{`}, {Glob: "**/*.yaml"}})
	want := []collected.FileHit{{Glob: "**/*.tf", Contains: `default_tags\s*\{`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	link := filepath.Join(t.TempDir(), "harbour")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if got := ReadFiles(link, []collected.FileHit{{Glob: "**/*.tf"}}); len(got) != 1 {
		t.Fatalf("a symlinked project directory read %+v", got)
	}
}

func TestReadFilesReadsOnlyAGitRepository(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a", "main.tf"), "resource \"aws_vpc\" \"x\" {}\n")
	if got := ReadFiles(dir, []collected.FileHit{{Glob: "**/*.tf"}}); got != nil {
		t.Fatalf("a directory outside git read %+v", got)
	}
}
