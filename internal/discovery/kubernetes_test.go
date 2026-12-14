package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/kubetest"
)

// A listing whose pages are halved more than once tells Smaller once a path,
// after the path is listed, with the page size it fell to: pages of 4 and 2
// pods are over the bound and pages of 1 are not, so each of two namespaces
// is told of 1 alone.
func TestAListingTellsSmallerOnceAPathWithTheSizeItFellTo(t *testing.T) {
	s := kubetest.New(t)
	s.InCluster(t)
	pod := func(ns string, i int) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": fmt.Sprintf("pod-%d", i), "namespace": ns, "annotations": map[string]any{"pad": strings.Repeat("x", 1000)}}}
	}
	for _, ns := range []string{"a", "b"} {
		s.Serve("/api/v1/namespaces/"+ns+"/pods", kubetest.List{Kind: "PodList", APIVersion: "v1", Items: []map[string]any{pod(ns, 0), pod(ns, 1), pod(ns, 2), pod(ns, 3)}})
	}
	var told []string
	listing := InClusterListing{
		ServiceAccountDir: s.Dir, Group: "/api/v1", Resource: "pods", What: "pods", Namespaced: true,
		Namespaces: []string{"a", "b"}, Timeout: 10 * time.Second, PageSize: 4, MaxPageBytes: 1800,
		Smaller: func(path string, size int) { told = append(told, fmt.Sprintf("%s=%d", path, size)) },
	}
	pods := 0
	err := listing.List(context.Background(), func(where string, raw []byte) (string, error) {
		var page struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return "", err
		}
		pods += len(page.Items)
		return page.Metadata.Continue, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pods != 8 {
		t.Errorf("listed %d pods, want 8", pods)
	}
	if want := []string{"/api/v1/namespaces/a/pods=1", "/api/v1/namespaces/b/pods=1"}; !slices.Equal(told, want) {
		t.Errorf("Smaller was told %v, want %v", told, want)
	}
}

// A listing that cannot start says what is wrong without naming the
// allocator: an exporter lists with it too, and shows the error on its
// status page.
func TestAListingThatCannotStartNamesNoAllocator(t *testing.T) {
	s := kubetest.New(t)
	listing := InClusterListing{ServiceAccountDir: s.Dir, Group: "/api/v1", Resource: "pods", What: "pods", Namespaced: true, Timeout: time.Second}
	none := func(string, []byte) (string, error) { return "", nil }
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	err := listing.List(context.Background(), none)
	if err == nil || !strings.Contains(err.Error(), "does not run in a Kubernetes pod") || strings.Contains(err.Error(), "allocator") {
		t.Errorf("outside a pod: %v", err)
	}
	s.InCluster(t)
	s.Write(t, "namespace", "")
	err = listing.List(context.Background(), none)
	if err == nil || !strings.Contains(err.Error(), "own namespace cannot be read") || strings.Contains(err.Error(), "allocator") {
		t.Errorf("without a namespace: %v", err)
	}
}
