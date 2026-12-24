package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Each --json read is published as a JSON Schema file under schemas/, which
// other programs read instead of guessing the shape. The reference payload goes
// through the real client and command, so a field the code drops, adds or
// renames fails here before a reader meets it.
func TestEachJSONReadMatchesItsPublishedSchema(t *testing.T) {
	for _, read := range []struct {
		schema string
		line   []string
		reset  func()
	}{
		{"pr-list.schema.json", []string{"pr", "list", "--json", "-R", referenceRepo}, func() { listJSON = false }},
		{"pr-view.schema.json", []string{"pr", "view", "101", "--json", "-R", referenceRepo}, func() { viewJSON = false }},
		{
			"pr-view.schema.json",
			[]string{
				"pr", "create", "--json", "-R", referenceRepo,
				"--source", "feature-ABC-123", "--target", "master", "--title", "Talking Nerdy",
			},
			func() { createJSON, createSource, createTarget, createTitle = false, "", "", "" },
		},
		{
			"pr-comment-list.schema.json",
			[]string{"pr", "comment", "list", "101", "--json", "-R", referenceRepo},
			func() { commentListJSON = false },
		},
		{
			"pr-comment.schema.json",
			[]string{"pr", "comment", "create", "101", "--body", "A measured reply.", "--json", "-R", referenceRepo},
			func() { createCommentJSON, createCommentBody = false, "" },
		},
		{
			"pr-comment.schema.json",
			[]string{"pr", "comment", "reply", "101", "--to", "1", "--body", "A measured reply.", "--json", "-R", referenceRepo},
			func() { replyCommentJSON, replyCommentBody, replyCommentTo = false, "", 0 },
		},
		{"config-show.schema.json", []string{"config", "show", "--json"}, func() { configJSON = false }},
	} {
		t.Run(strings.Join(read.line[:3], " "), func(t *testing.T) {
			serveReferencePullRequest(t)
			t.Cleanup(read.reset)

			stdout, err := runLineCapturingStdout(t, read.line...)
			if err != nil {
				t.Fatalf("bbkt %s: %v", strings.Join(read.line, " "), err)
			}
			// [] matches any array schema, and the server holds a row for every read.
			if strings.TrimSpace(stdout) == "[]" {
				t.Fatalf("bbkt %s printed no rows, so it proves nothing about their shape", strings.Join(read.line, " "))
			}
			printed, err := jsonschema.UnmarshalJSON(strings.NewReader(stdout))
			if err != nil {
				t.Fatalf("bbkt %s printed no JSON: %v\n%s", strings.Join(read.line, " "), err, stdout)
			}
			if err := publishedSchema(t, read.schema).Validate(printed); err != nil {
				t.Errorf("bbkt %s breaks %s: %v\n%s", strings.Join(read.line, " "), read.schema, err, stdout)
			}
		})
	}
}

func publishedSchema(t *testing.T, file string) *jsonschema.Schema {
	t.Helper()
	path := filepath.Join("..", "schemas", file)
	raw, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	document, err := jsonschema.UnmarshalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(path, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(path)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}
