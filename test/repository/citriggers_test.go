package repository

import (
	"slices"
	"testing"
)

// CI runs on a push to main and on a pull request, and on no other push: a
// push to a pull request's branch would run the same commit a second time
// beside the pull request's run, and a tag's push the commit main's push
// already ran, whose run the release workflows wait for
// (tools/ci-passed.py).
func TestCIRunsOnMainAndPullRequestsAlone(t *testing.T) {
	document := workflowDocument(t, ".github/workflows/ci.yml")
	triggers, ok := document["on"].(map[string]any)
	if !ok {
		t.Fatalf("ci.yml's trigger is %T, want a mapping", document["on"])
	}
	if _, ok := triggers["pull_request"]; !ok {
		t.Error("ci.yml does not run on a pull request")
	}
	push, ok := triggers["push"].(map[string]any)
	if !ok {
		t.Fatalf("ci.yml's push trigger is %T, want a mapping naming its branch", triggers["push"])
	}
	var branches []string
	if list, ok := push["branches"].([]any); ok {
		for _, branch := range list {
			if text, ok := branch.(string); ok {
				branches = append(branches, text)
			}
		}
	}
	if !slices.Equal(branches, []string{"main"}) {
		t.Errorf("ci.yml runs on a push to the branches %q, want main alone", branches)
	}
	for key := range push {
		if key != "branches" {
			t.Errorf("ci.yml's push trigger has %s, where a push to main alone runs it", key)
		}
	}
}
