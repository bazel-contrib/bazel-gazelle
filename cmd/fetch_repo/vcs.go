/* Copyright 2019 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"

	"golang.org/x/tools/go/vcs"
)

func init() {
	// golang.org/x/tools/go/vcs uses http.DefaultClient for go-import
	// discovery and retries over plain HTTP if HTTPS fails. Refuse anything
	// other than HTTPS so the repository location can't be spoofed.
	http.DefaultClient.Transport = httpsOnlyTransport{http.DefaultTransport}
}

type httpsOnlyTransport struct{ rt http.RoundTripper }

func (t httpsOnlyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, fmt.Errorf("refusing insecure request to %s", r.URL.Redacted())
	}
	return t.rt.RoundTrip(r)
}

// fullHash matches a complete SHA-1 or SHA-256 commit id.
var fullHash = regexp.MustCompile(`^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$`)

func fetchRepo(dest, remote, cmd, importpath, rev string) error {
	root, err := getRepoRoot(remote, cmd, importpath)
	if err != nil {
		return err
	}
	if err := root.VCS.CreateAtRev(dest, root.Repo, rev); err != nil {
		return err
	}
	return verifyRev(root.VCS, dest, rev)
}

// verifyRev checks that the working copy in dest is at rev, if rev is a
// complete commit id. "git checkout <id>" and "hg update -r <id>" also accept
// a branch, tag, or bookmark named <id>, so a successful checkout doesn't
// prove that the pinned commit was checked out.
func verifyRev(v *vcs.Cmd, dest, rev string) error {
	if !fullHash.MatchString(rev) {
		return nil
	}
	var c *exec.Cmd
	switch v.Cmd {
	case "git":
		c = exec.Command("git", "rev-parse", "--verify", "HEAD^{commit}")
	case "hg":
		c = exec.Command("hg", "log", "-r", ".", "--template", "{node}")
	default:
		return fmt.Errorf("cannot verify revision for VCS %s", v.Name)
	}
	c.Dir = dest
	out, err := c.Output()
	if err != nil {
		return fmt.Errorf("verifying checked out revision: %w", err)
	}
	if got := strings.TrimSpace(string(out)); !strings.EqualFold(got, rev) {
		return fmt.Errorf("%s checked out revision %s, not the requested commit %s", v.Name, got, rev)
	}
	return nil
}

func getRepoRoot(remote, cmd, importpath string) (*vcs.RepoRoot, error) {
	r, err := getRepoRootUnchecked(remote, cmd, importpath)
	if err != nil {
		return nil, err
	}
	if r.VCS.Cmd != "git" && r.VCS.Cmd != "hg" {
		return nil, fmt.Errorf("%s: unsupported VCS %s; only git and hg are supported", importpath, r.VCS.Name)
	}
	return r, nil
}

func getRepoRootUnchecked(remote, cmd, importpath string) (*vcs.RepoRoot, error) {
	if (cmd == "") != (remote == "") {
		return nil, fmt.Errorf("--remote should be used with the --vcs flag. If this is an import path, use --importpath instead.")
	}

	if cmd != "" && remote != "" {
		v := vcs.ByCmd(cmd)
		if v == nil {
			return nil, fmt.Errorf("invalid VCS type: %s", cmd)
		}
		return &vcs.RepoRoot{
			VCS:  v,
			Repo: remote,
			Root: importpath,
		}, nil
	}

	// User did not give us complete information for VCS / Remote.
	// Try to figure out the information from the import path.
	verbose := false
	r, err := repoRootForImportPath(importpath, verbose)
	if err != nil {
		return nil, err
	}
	if importpath != r.Root {
		return nil, fmt.Errorf("not a root of a repository: %s", importpath)
	}
	if u, err := url.Parse(r.Repo); err != nil || !allowedSchemes[u.Scheme] || strings.HasPrefix(u.Host, "-") {
		return nil, fmt.Errorf("%s: refusing repository URL %q from go-import discovery; set remote and vcs to use it", importpath, r.Repo)
	}
	return r, nil
}

// allowedSchemes are the repository URL schemes accepted from go-import
// discovery. Other schemes like "file" and git remote helpers like "ext" are
// refused. Explicit remote URLs are not checked.
var allowedSchemes = map[string]bool{
	"https":   true,
	"http":    true,
	"git":     true,
	"ssh":     true,
	"git+ssh": true,
}
