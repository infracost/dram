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
	if got := ProjectRoot(plain); got != plain {
		t.Fatalf("a directory outside any repository is its own project: got %q", got)
	}
}

func TestSnapshotKeepsDenyRulesHooksAndCIHitsOnly(t *testing.T) {
	home := t.TempDir()
	account := filepath.Join(home, ".claude")
	write(t, filepath.Join(account, "settings.json"), `{"permissions":{"deny":["Bash(terraform apply -auto-approve:*)"]},"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"tf-guard.sh"},{"type":"prompt","prompt":"Review terraform changes"}]}]}}`)
	write(t, filepath.Join(account, "CLAUDE.md"), "Not part of the snapshot.\n")
	project := filepath.Join(home, "code", "infra")
	write(t, filepath.Join(project, ".claude", "settings.json"), `{"permissions":{"deny":["Bash(aws s3 rm:*)"]}}`)
	write(t, filepath.Join(project, ".gitlab-ci.yml"), "script: infracost diff\n")
	bare := filepath.Join(home, "code", "bare")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	got := ReadSetup([]string{account}, []string{project, bare, home}).Snapshot([]string{"infracost"}, at)
	want := &collected.Setup{
		ReadAt: at,
		Accounts: map[string]collected.Config{account: {
			Deny:  []string{"Bash(terraform apply -auto-approve:*)"},
			Hooks: []collected.Hook{{Command: "tf-guard.sh", Event: "PreToolUse", Matcher: "Bash"}},
		}},
		Projects: map[string]collected.Config{
			project: {
				CI:   []collected.CIHit{{Tool: "infracost", Where: collected.CIGitLab}},
				Deny: []string{"Bash(aws s3 rm:*)"},
			},
			bare: {},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadManagedReadsThePolicyFileAndItsDropIns(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "managed-settings.json"), `{"permissions":{"deny":["Bash(terraform apply -auto-approve:*)"]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", "10-guard.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"tf-guard.sh"}]}]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", ".hidden.json"), `{"permissions":{"deny":["Bash(rm:*)"]}}`)
	write(t, filepath.Join(dir, "managed-settings.d", "notes.txt"), `{"permissions":{"deny":["Bash(ls:*)"]}}`)

	inv := readManaged(dir)
	if !reflect.DeepEqual(inv.Permissions.Deny, []string{"Bash(terraform apply -auto-approve:*)"}) {
		t.Fatalf("deny %v", inv.Permissions.Deny)
	}
	if len(inv.Hooks) != 1 || inv.Hooks[0].Command != "tf-guard.sh" {
		t.Fatalf("hooks %+v", inv.Hooks)
	}
	if got := readManaged(""); len(got.Permissions.Deny)+len(got.Hooks) != 0 {
		t.Fatalf("no managed directory read something: %+v", got)
	}
}
