package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// referenceRepo is the repository the reference payload's pull request lives in.
const referenceRepo = "PRJ/my-repo"

// referenceServer is a Bitbucket that holds one open pull request, #101 of
// PRJ/my-repo, with the payloads the Data Center 7.21 reference prints. Its
// source branch is at babecafe…, and merging records the version the merge
// sent. Creating a pull request answers with #101, and posting a comment
// answers with comment 1.
type referenceServer struct {
	merged        bool
	mergedVersion string
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func serveReferencePullRequest(t *testing.T) *referenceServer {
	t.Helper()
	pr := readTestdata(t, "pull-request.json")
	activities := readTestdata(t, "activities.json")
	comment := readTestdata(t, "comment.json")
	page, err := json.Marshal(map[string]any{
		"size": 1, "limit": 25, "start": 0, "isLastPage": true,
		"values": []json.RawMessage{pr},
	})
	if err != nil {
		t.Fatal(err)
	}

	state := &referenceServer{}
	const pullRequests = "/rest/api/1.0/projects/PRJ/repos/my-repo/pull-requests"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == pullRequests && r.Method == http.MethodPost:
			_, _ = w.Write(pr)
		case r.URL.Path == pullRequests:
			_, _ = w.Write(page)
		case r.URL.Path == pullRequests+"/101":
			_, _ = w.Write(pr)
		case r.URL.Path == pullRequests+"/101/activities":
			_, _ = w.Write(activities)
		case r.URL.Path == pullRequests+"/101/comments", r.URL.Path == pullRequests+"/101/comments/1":
			_, _ = w.Write(comment)
		case r.URL.Path == pullRequests+"/101/merge" && r.Method == http.MethodPost:
			state.merged = true
			state.mergedVersion = r.URL.Query().Get("version")
			_, _ = w.Write(pr)
		case r.URL.Path == pullRequests+"/101/merge":
			_, _ = w.Write([]byte(`{"canMerge": true, "conflicted": false, "vetoes": []}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("BBKT_URL", server.URL)
	t.Setenv("BBKT_TOKEN", "unused")
	t.Cleanup(func() { repoSpec = "" })
	return state
}
