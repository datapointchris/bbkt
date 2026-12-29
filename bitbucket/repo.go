package bitbucket

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// Repo identifies a repository within a Bitbucket Data Center instance. Unlike
// GitHub's two-level owner/name, Bitbucket is three-level: host, project key,
// repository slug.
type Repo struct {
	Project string
	Slug    string
}

// String writes the repository as PROJECT/slug, the form ParseSpec reads.
func (r Repo) String() string { return r.Project + "/" + r.Slug }

// Is reports whether both name one repository. Case is ignored, because an HTTP
// clone URL writes the project key in lowercase and the API writes it in upper.
func (r Repo) Is(other Repo) bool {
	return strings.EqualFold(r.Project, other.Project) && strings.EqualFold(r.Slug, other.Slug)
}

// Bitbucket Data Center serves HTTP clones under /scm/ and SSH on port 7999.
// An instance serving SSH on port 22 hands out git's scp form instead,
// host:PROJECT/slug, which carries no scheme and no port. git reads a remote as
// that form when a colon comes before any slash, so its host contains neither a
// colon nor a slash.
// Personal forks use a ~username project key, which is a valid key and needs no
// special handling beyond surviving the character class.
var remotePatterns = []*regexp.Regexp{
	regexp.MustCompile(`^(?:https?://)?(?:[^@/]+@)?[^/]+/scm/([^/]+)/([^/]+?)(?:\.git)?$`),
	regexp.MustCompile(`^ssh://(?:[^@]+@)?[^/]+(?::\d+)?/([^/]+)/([^/]+?)(?:\.git)?$`),
	regexp.MustCompile(`^(?:[^@/:]+@)?[^/:]+:([^/]+)/([^/]+?)(?:\.git)?$`),
}

// ParseRemote extracts the project key and repository slug from a Bitbucket
// remote URL.
func ParseRemote(remote string) (Repo, error) {
	remote = strings.TrimSpace(remote)
	for _, re := range remotePatterns {
		if m := re.FindStringSubmatch(remote); m != nil {
			return Repo{Project: m[1], Slug: m[2]}, nil
		}
	}
	return Repo{}, fmt.Errorf("cannot parse Bitbucket project/slug from remote %q", remote)
}

// ParseSpec reads an explicit PROJECT/SLUG override.
func ParseSpec(spec string) (Repo, error) {
	parts := strings.Split(spec, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Repo{}, fmt.Errorf("expected PROJECT/SLUG, got %q", spec)
	}
	return Repo{Project: parts[0], Slug: parts[1]}, nil
}

// CurrentRepo resolves the repository from the git remote in the working
// directory.
func CurrentRepo(ctx context.Context, remoteName string) (Repo, error) {
	out, err := git(ctx, "remote", "get-url", remoteName)
	if err != nil {
		return Repo{}, fmt.Errorf("reading git remote %q: %w", remoteName, err)
	}
	return ParseRemote(out)
}

// CurrentBranch reports the checked-out branch, erroring on a detached HEAD
// rather than returning the literal "HEAD" as a branch name.
func CurrentBranch(ctx context.Context) (string, error) {
	out, err := git(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("reading the current branch: %w", err)
	}
	if out == "HEAD" {
		return "", fmt.Errorf("HEAD is detached; check out a branch first")
	}
	return out, nil
}

// WorkTreePrefix reports the current directory's path from the root of its git
// work tree, ending in a slash. It is empty at the root and outside a
// repository.
func WorkTreePrefix(ctx context.Context) string {
	out, err := git(ctx, "rev-parse", "--show-prefix")
	if err != nil {
		return ""
	}
	return out
}

// No trailing \b: an underscore is a word character, so it would refuse to match
// DATA-7 in DATA-7_null_handling. The greedy \d+ already stops the match at the
// end of the number.
var issueKeyPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9]*-\d+`)

// SplitIssueKey separates a Jira work item key from the rest of a branch name,
// returning the key uppercased. Bitbucket Data Center's Jira integration links a
// pull request by finding the key in the branch name, commit message, or PR
// title, so carrying it through to the title is what populates the development
// panel. An empty key means the branch carries none.
func SplitIssueKey(name string) (key, rest string) {
	loc := issueKeyPattern.FindStringIndex(name)
	if loc == nil {
		return "", name
	}
	return strings.ToUpper(name[loc[0]:loc[1]]), name[loc[1]:]
}

// git runs git and returns its trimmed stdout. A failure carries what was
// observed: git's own first line of stderr when git ran and refused, such as a
// missing remote or a directory outside any repository, and exec's error when
// git could not be started at all.
func git(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		command := "git " + strings.Join(args, " ")
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if line := firstLine(exit.Stderr); line != "" {
				return "", fmt.Errorf("%s: %s", command, line)
			}
		}
		return "", fmt.Errorf("%s: %w", command, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// firstLine is the first line of text that holds more than whitespace.
func firstLine(text []byte) string {
	for line := range strings.SplitSeq(string(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
