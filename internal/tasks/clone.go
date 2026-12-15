package tasks

// This file fetches a remote repository. Unlike the rest of the git helpers it
// reaches the network, so it pins the transport and refuses anything else.

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// CloneTimeout bounds a fetch, so an unreachable host fails rather than hangs.
const CloneTimeout = 2 * time.Minute

// repoName is host/owner/name, the only form Clone takes. A repository is
// named, never given as a URL, so no other transport can be asked for.
var repoName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*\.[a-z]{2,}/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

// sha is a full commit id, which is fetched differently from a named ref.
var sha = regexp.MustCompile(`^[0-9a-f]{40}$`)

// abbrev is a commit id written short. No server serves one, so it is tried
// as a branch first and resolved in a full clone only when that fails.
var abbrev = regexp.MustCompile(`^[0-9a-f]{7,39}$`)

// refName is what a ref may be made of. git reads a leading dash as an
// option, so a name that could be one is refused.
var refName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// cloneConfig allows the two transports that fetch a remote, and no others:
// ext:: runs a command. insteadOf rewriting commonly turns https into ssh.
var cloneConfig = append([]string{
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "protocol.ssh.allow=always",
	"-c", "credential.interactive=false",
}, fetchConfig...)

// Clone copies repo, named host/owner/name, into dest at ref: a branch, a tag,
// a full commit id, or empty for the default branch. It reports the commit.
func Clone(ctx context.Context, repo, ref, dest string) (string, error) {
	if !repoName.MatchString(repo) {
		return "", fmt.Errorf("%s is not a repository name, which is host/owner/name", repo)
	}
	if ref != "" && !refName.MatchString(ref) {
		return "", fmt.Errorf("%s is not a branch, tag or commit", ref)
	}
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return "", err
	}
	if err := fetchInto(ctx, dest, "https://"+repo+".git", ref); err != nil {
		return "", err
	}
	out, stderr, err := runGit(ctx, CloneTimeout, cloneConfig, "-C", dest, "rev-parse", "HEAD")
	if err != nil {
		return "", gitErr("read the commit of "+repo, stderr, err)
	}
	return strings.TrimSpace(out), nil
}

// fetchInto takes the one commit asked for. A commit id cannot be cloned
// directly, so that case initializes a repository and fetches into it.
func fetchInto(ctx context.Context, dest, url, ref string) error {
	if sha.MatchString(ref) {
		for _, args := range [][]string{
			{"-C", dest, "init", "--quiet"},
			{"-C", dest, "fetch", "--quiet", "--depth", "1", "--no-tags", url, ref},
			{"-C", dest, "checkout", "--quiet", "FETCH_HEAD"},
		} {
			if _, stderr, err := runGit(ctx, CloneTimeout, cloneConfig, args...); err != nil {
				return gitErr("fetch "+url+" at "+ref, stderr, err)
			}
		}
		return nil
	}
	args := []string{"clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, "--", url, dest)
	if _, stderr, err := runGit(ctx, CloneTimeout, cloneConfig, args...); err != nil {
		// No server serves an abbreviated id, so it was tried as a branch
		// first. Failing that, resolve it in a clone that has the history.
		if abbrev.MatchString(ref) {
			return fetchAbbrev(ctx, dest, url, ref)
		}
		return gitErr("clone "+url, stderr, err)
	}
	return nil
}

// fetchAbbrev takes a commit named by the first few characters of its id. The
// abbreviation can only be resolved where the history is, so the clone is full.
func fetchAbbrev(ctx context.Context, dest, url, ref string) error {
	if _, stderr, err := runGit(ctx, CloneTimeout, cloneConfig,
		"clone", "--quiet", "--no-checkout", "--filter=blob:none", "--", url, dest); err != nil {
		return gitErr("clone "+url, stderr, err)
	}
	out, _, err := runGit(ctx, CloneTimeout, cloneConfig, "-C", dest, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return fmt.Errorf("clone %s at %s: %s is neither a branch, a tag nor a commit in that repository", url, ref, ref)
	}
	full := strings.TrimSpace(out)
	if _, stderr, err := runGit(ctx, CloneTimeout, cloneConfig, "-C", dest, "checkout", "--quiet", full); err != nil {
		return gitErr("check out "+full, stderr, err)
	}
	return nil
}

// gitErr keeps git's own message, which says what a caller can act on far
// better than the exit status does.
func gitErr(what, stderr string, err error) error {
	if stderr == "" {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s: %s", what, stderr)
}
