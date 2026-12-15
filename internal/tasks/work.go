package tasks

// This file decides which sessions are work and which are personal: by
// the git host and org of the repository a session ran in, with folders that
// are always personal.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"golang.org/x/sync/errgroup"
)

// NoRepo labels sessions that ran outside a repository with an origin remote.
const NoRepo = "no repo"

// WorkRules say which sessions are personal. With no orgs or folders set, and
// sessions outside a repository counted as work, nothing is personal.
type WorkRules struct {
	Orgs           []string
	NoRepoPersonal bool
	ExcludePaths   []string
}

// Active reports whether any session can be personal under these rules.
func (r WorkRules) Active() bool {
	return len(r.Orgs) > 0 || r.NoRepoPersonal || len(r.ExcludePaths) > 0
}

// Personal reports whether a session that ran in cwd, in a repository owned
// by org ("" outside one), is personal. Folders win over orgs, and are
// compared after resolving symlinks on both sides.
func (r WorkRules) Personal(cwd, org string) bool {
	if cwd != "" {
		cwd = fsutil.Absolute(cwd)
		for _, p := range r.ExcludePaths {
			if p != "" && inside(cwd, fsutil.Absolute(p)) {
				return true
			}
		}
	}
	if org == "" {
		return r.NoRepoPersonal
	}
	return len(r.Orgs) > 0 && !r.WorkOrg(org)
}

// inside reports whether path is in root, ignoring case where file systems
// do by default: on macOS and Windows.
func inside(path, root string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	return fsutil.Inside(path, root)
}

// WorkOrg reports whether org is one of the configured work orgs. A value
// without a slash is either an org on any host or a host with every org on
// it.
func (r WorkRules) WorkOrg(org string) bool {
	for _, o := range r.Orgs {
		o = strings.ToLower(strings.Trim(strings.TrimSpace(o), "/"))
		bare := o != "" && !strings.Contains(o, "/")
		if org == o || strings.HasSuffix(org, "/"+o) || bare && strings.HasPrefix(org, o+"/") {
			return true
		}
	}
	return false
}

func remoteOrg(remote string) string {
	segs := strings.SplitN(NormalizeRemote(remote), "/", 3)
	if len(segs) < 2 {
		return ""
	}
	return segs[0] + "/" + segs[1]
}

// OrgResolver finds the org a session's folder belongs to, asking git once per
// folder. With File set it keeps what it found between runs: a folder's org
// is asked again after a day, and a folder that no longer exists keeps the
// org it last had.
type OrgResolver struct {
	File string

	mu     sync.Mutex
	loaded bool
	dirty  bool
	orgs   map[string]seenOrg
}

type seenOrg struct {
	Org     string    `json:"org"`
	Checked time.Time `json:"checked"`
	// unsure is set when git failed without answering, such as on a
	// timeout, so the org is not saved.
	unsure bool
}

const (
	orgFresh   = 24 * time.Hour
	orgForget  = 180 * 24 * time.Hour
	orgWorkers = 8
	orgTimeout = 5 * time.Second
)

// Org is the host and org of the repository containing cwd, or "" when cwd
// is not in a repository with an origin remote. A folder that no longer
// exists, such as a removed worktree, is read from its nearest existing
// parent unless an earlier run saw it.
func (r *OrgResolver) Org(ctx context.Context, cwd string) string {
	if cwd == "" {
		return ""
	}
	r.Resolve(ctx, []string{cwd})
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.orgs[cwd].Org
}

// Resolve finds the orgs of many folders a few at a time, so that Org
// answers them without waiting on git.
func (r *OrgResolver) Resolve(ctx context.Context, cwds []string) {
	now := time.Now()
	r.mu.Lock()
	r.load()
	todo, seen := []string{}, map[string]bool{}
	for _, cwd := range cwds {
		if cwd != "" && !seen[cwd] && !r.known(cwd, now) {
			todo = append(todo, cwd)
		}
		seen[cwd] = true
	}
	r.mu.Unlock()
	var g errgroup.Group
	g.SetLimit(orgWorkers)
	for _, cwd := range todo {
		g.Go(func() error {
			org, sure := lookupOrg(ctx, cwd)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.orgs[cwd] = seenOrg{Org: org, Checked: now, unsure: !sure}
			r.dirty = r.dirty || sure
			return nil
		})
	}
	_ = g.Wait() // lookups report no errors
}

// known reports whether cwd's org needs no asking: it was checked within
// orgFresh, or the folder is gone and an earlier check is all there is.
func (r *OrgResolver) known(cwd string, now time.Time) bool {
	o, ok := r.orgs[cwd]
	if !ok {
		return false
	}
	if now.Sub(o.Checked) < orgFresh {
		return true
	}
	_, err := os.Stat(cwd)
	return err != nil && !o.unsure
}

func (r *OrgResolver) load() {
	if r.loaded {
		return
	}
	r.loaded, r.orgs = true, map[string]seenOrg{}
	if r.File == "" {
		return
	}
	saved := map[string]seenOrg{}
	if fsutil.ReadJSON(r.File, &saved) == nil {
		r.orgs = saved
	}
}

// Save writes what the resolver found to File, forgetting folders not seen
// in orgForget.
func (r *OrgResolver) Save() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.File == "" || !r.dirty {
		return nil
	}
	out := map[string]seenOrg{}
	for cwd, o := range r.orgs {
		if !o.unsure && time.Since(o.Checked) < orgForget {
			out[cwd] = o
		}
	}
	return fsutil.AtomicJSON(r.File, out)
}

// lookupOrg asks git for the org of cwd, or of its nearest existing parent.
// sure is false when git gave no answer, such as on a timeout.
func lookupOrg(ctx context.Context, cwd string) (org string, sure bool) {
	out, _, err := RunGit(ctx, orgTimeout, "-C", existingParent(cwd), "config", "--get", "remote.origin.url")
	if err != nil {
		var exit *exec.ExitError
		return "", errors.As(err, &exit) && exit.ExitCode() >= 0
	}
	return remoteOrg(out), true
}

// existingParent is dir, or its nearest parent that exists.
func existingParent(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
	}
}

// OrgLabel is how an org reads to a person: the org alone on github.com, the
// full host and org elsewhere, and NoRepo outside a repository.
func OrgLabel(org string) string {
	if org == "" {
		return NoRepo
	}
	return strings.TrimPrefix(org, "github.com/")
}
