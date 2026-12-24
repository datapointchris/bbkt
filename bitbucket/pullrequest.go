package bitbucket

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// The states a pull request listing filters on. StateAll is not a state a pull
// request holds, but the word a listing takes for every state.
const (
	StateOpen     = "OPEN"
	StateMerged   = "MERGED"
	StateDeclined = "DECLINED"
	StateAll      = "ALL"
)

// ListStates is every word a pull request listing takes as its state, in the
// order help text names them.
var ListStates = []string{StateOpen, StateMerged, StateDeclined, StateAll}

// The review statuses a participant sets on a pull request.
const (
	StatusApproved   = "APPROVED"
	StatusUnapproved = "UNAPPROVED"
	StatusNeedsWork  = "NEEDS_WORK"
)

// RoleAuthor is the participant role that narrows a listing to the pull
// requests the authenticated user opened.
const RoleAuthor = "AUTHOR"

// User is a Bitbucket account. Name is the slug the API addresses it by.
type User struct {
	Name         string `json:"name"`
	DisplayName  string `json:"displayName"`
	EmailAddress string `json:"emailAddress"`
}

// Participant is a user's place on a pull request: author or reviewer, and the
// review status they set.
type Participant struct {
	User     User   `json:"user"`
	Role     string `json:"role"`
	Approved bool   `json:"approved"`
	Status   string `json:"status"`
}

// Ref is one end of a pull request: a branch and the repository it lives in.
// DisplayID is the bare branch name, ID the full refs/heads/ form, and
// LatestCommit the full id of the commit the branch points at.
type Ref struct {
	ID           string  `json:"id"`
	DisplayID    string  `json:"displayId"`
	LatestCommit string  `json:"latestCommit"`
	Repository   RepoRef `json:"repository"`
}

// RepoRef names a repository by its slug and its project's key.
type RepoRef struct {
	Slug    string `json:"slug"`
	Project struct {
		Key string `json:"key"`
	} `json:"project"`
}

// Repo names the same repository as a Repo.
func (r RepoRef) Repo() Repo { return Repo{Project: r.Project.Key, Slug: r.Slug} }

// PullRequest is one pull request. Version is the counter a merge must echo
// back; the dates are milliseconds since the Unix epoch.
type PullRequest struct {
	ID          int           `json:"id"`
	Version     int           `json:"version"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	State       string        `json:"state"`
	Open        bool          `json:"open"`
	CreatedDate int64         `json:"createdDate"`
	UpdatedDate int64         `json:"updatedDate"`
	FromRef     Ref           `json:"fromRef"`
	ToRef       Ref           `json:"toRef"`
	Author      Participant   `json:"author"`
	Reviewers   []Participant `json:"reviewers"`
	Links       Links         `json:"links"`
}

// Links holds a pull request's browser links; URL reads the first.
type Links struct {
	Self []struct {
		Href string `json:"href"`
	} `json:"self"`
}

// URL returns the browser URL Bitbucket reports for the pull request.
func (p PullRequest) URL() string {
	if len(p.Links.Self) > 0 {
		return p.Links.Self[0].Href
	}
	return ""
}

// Repo reports the repository the pull request targets, which is the one that
// owns it even when the source is a fork.
func (p PullRequest) Repo() Repo {
	return p.ToRef.Repository.Repo()
}

// Updated reports when the pull request last changed.
func (p PullRequest) Updated() time.Time {
	return time.UnixMilli(p.UpdatedDate)
}

// ApprovalCount reports approvals and total reviewers.
func (p PullRequest) ApprovalCount() (approved, total int) {
	for _, r := range p.Reviewers {
		total++
		if r.Approved {
			approved++
		}
	}
	return approved, total
}

func prPath(r Repo) string {
	return fmt.Sprintf("/projects/%s/repos/%s/pull-requests", r.Project, r.Slug)
}

// ListOptions narrows a listing of pull requests.
//
// Limit is how many rows to return. A nil Limit returns every row, which is the
// ordinary reading of an option nobody set, and it is the only way to say so —
// no number means "all". A Limit of zero returns none and issues no request.
//
// The pointer is what keeps those two answers apart. An int would spend its
// zero on one of them, and whichever it spent would silently become the answer
// for every caller that left the field out of a struct literal.
//
// SourceBranch, a bare branch name, keeps the pull requests opened from that
// branch of the repository. Bitbucket reads it relative to the source, so the
// listing holds pull requests into other repositories and none from a fork.
type ListOptions struct {
	State        string
	Role         string
	SourceBranch string
	Limit        *int
}

// ListPullRequests returns pull requests for one repository, and reports
// whether opts.Limit left rows behind.
func (c *Client) ListPullRequests(ctx context.Context, r Repo, opts ListOptions) ([]PullRequest, bool, error) {
	q := url.Values{}
	if opts.State != "" {
		q.Set("state", opts.State)
	}
	if opts.Role != "" {
		q.Set("role", opts.Role)
	}
	if opts.SourceBranch != "" {
		q.Set("direction", "OUTGOING")
		q.Set("at", "refs/heads/"+opts.SourceBranch)
	}
	return c.collectPullRequests(ctx, prPath(r), q, opts.Limit)
}

// ListInbox returns pull requests across every repository where the
// authenticated user is a reviewer, and reports whether limit left rows behind.
// Bitbucket answers this server-side, so no local repository registry is needed.
//
// A nil limit returns every row; a limit of zero returns none.
func (c *Client) ListInbox(ctx context.Context, limit *int) ([]PullRequest, bool, error) {
	return c.collectPullRequests(ctx, "/inbox/pull-requests", url.Values{}, limit)
}

// ListDashboard returns pull requests across every repository the authenticated
// user authored or reviews, and reports whether limit left rows behind.
//
// A nil limit returns every row; a limit of zero returns none. StateAll is
// sent as no state, because the dashboard's state parameter names only OPEN,
// DECLINED and MERGED, and its absence is how the dashboard says every state.
func (c *Client) ListDashboard(ctx context.Context, state string, role string, limit *int) ([]PullRequest, bool, error) {
	q := url.Values{}
	if state != "" && state != StateAll {
		q.Set("state", state)
	}
	if role != "" {
		q.Set("role", role)
	}
	return c.collectPullRequests(ctx, "/dashboard/pull-requests", q, limit)
}

// collectPullRequests gathers each page into one slice, stopping at the limit.
//
// The slice starts empty rather than nil, because a nil one marshals to JSON's
// null and a caller's `jq '.[]'` cannot iterate that. A list read answers with a
// list whether or not it found anything.
func (c *Client) collectPullRequests(ctx context.Context, path string, q url.Values, limit *int) ([]PullRequest, bool, error) {
	out := []PullRequest{}
	truncated, err := paged(ctx, c, path, q, limit, func(batch []PullRequest) int {
		kept := 0
		for _, pr := range batch {
			if limit != nil && len(out) >= *limit {
				break
			}
			out = append(out, pr)
			kept++
		}
		return kept
	})
	return out, truncated, err
}

// GetPullRequest reads one pull request of r by its id.
func (c *Client) GetPullRequest(ctx context.Context, r Repo, id int) (*PullRequest, error) {
	var pr PullRequest
	path := fmt.Sprintf("%s/%d", prPath(r), id)
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

// CreateOptions is a new pull request: its text, its two branch names, and the
// usernames asked to review it.
type CreateOptions struct {
	Title        string
	Description  string
	SourceBranch string
	TargetBranch string
	Reviewers    []string
}

// CreatePullRequest opens a pull request in r from one of its branches to
// another, and returns it as Bitbucket recorded it.
func (c *Client) CreatePullRequest(ctx context.Context, r Repo, opts CreateOptions) (*PullRequest, error) {
	type refBody struct {
		ID         string  `json:"id"`
		Repository RepoRef `json:"repository"`
	}
	repoRef := RepoRef{Slug: r.Slug}
	repoRef.Project.Key = r.Project

	reviewers := make([]Participant, 0, len(opts.Reviewers))
	for _, name := range opts.Reviewers {
		reviewers = append(reviewers, Participant{User: User{Name: name}})
	}

	body := map[string]any{
		"title":       opts.Title,
		"description": opts.Description,
		"fromRef":     refBody{ID: "refs/heads/" + opts.SourceBranch, Repository: repoRef},
		"toRef":       refBody{ID: "refs/heads/" + opts.TargetBranch, Repository: repoRef},
		"reviewers":   reviewers,
	}

	var pr PullRequest
	if err := c.do(ctx, http.MethodPost, prPath(r), nil, body, &pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

// SetReviewStatus sets the authenticated user's participant status. The older
// POST .../approve endpoint is deprecated in favor of this one, which also
// expresses UNAPPROVED and NEEDS_WORK.
func (c *Client) SetReviewStatus(ctx context.Context, r Repo, id int, status string) error {
	user, err := c.Whoami(ctx)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/%d/participants/%s", prPath(r), id, user)
	return c.do(ctx, http.MethodPut, path, nil, map[string]string{"status": status}, nil)
}

// Merge merges a pull request. Bitbucket uses the version for optimistic
// concurrency: passing a stale one fails rather than merging changes the caller
// never saw, so it is always read immediately beforehand.
func (c *Client) Merge(ctx context.Context, r Repo, id int, version int) (*PullRequest, error) {
	q := url.Values{"version": []string{strconv.Itoa(version)}}
	path := fmt.Sprintf("%s/%d/merge", prPath(r), id)
	var pr PullRequest
	if err := c.do(ctx, http.MethodPost, path, q, nil, &pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

// MergeStatus is Bitbucket's answer to whether a pull request can merge now,
// with each veto that stands in the way.
type MergeStatus struct {
	CanMerge   bool `json:"canMerge"`
	Conflicted bool `json:"conflicted"`
	Vetoes     []struct {
		SummaryMessage  string `json:"summaryMessage"`
		DetailedMessage string `json:"detailedMessage"`
	} `json:"vetoes"`
}

// CanMerge asks Bitbucket whether the pull request can merge, without merging it.
func (c *Client) CanMerge(ctx context.Context, r Repo, id int) (*MergeStatus, error) {
	var status MergeStatus
	path := fmt.Sprintf("%s/%d/merge", prPath(r), id)
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &status); err != nil {
		return nil, err
	}
	return &status, nil
}
