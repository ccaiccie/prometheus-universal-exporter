package allocator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A gcp_projects source lists Google Cloud projects with Resource
// Manager's projects.search: the active projects whose parent is one of
// its parents, or every active project the account may see without any,
// narrowed by its query. Each is a target, projects/<project ID>, for a
// gcpmonitoring collector, so a project made under a folder is read within
// the source's refresh, as a pod made under a Service is. Its token comes
// as gcpmonitoring's does (fetch.GCPTokens), from credentials_file or the
// metadata server, for the cloud-platform.read-only scope; the account
// needs resourcemanager.projects.get on the projects, as the Browser role
// has it.
//
// Each target has these labels: __meta_gcp_project_id, the project's ID;
// __meta_gcp_project_number; __meta_gcp_project_parent, folders/<number>
// or organizations/<number>; __meta_gcp_project_display_name; and
// __meta_gcp_project_label_<name> for each of the project's labels.

// GCPProjectsConfig is a gcp_projects source.
type GCPProjectsConfig struct {
	// Parents are folders/<number> and organizations/<number>, whose
	// direct children are listed; none lists every project the account
	// may see.
	Parents []string `yaml:"parents"`
	// Query is more of projects.search's query, ANDed with the parents
	// and state:ACTIVE, such as labels.env:prod.
	Query           string         `yaml:"query"`
	CredentialsFile string         `yaml:"credentials_file"`
	APIURL          string         `yaml:"api_url"`
	RefreshInterval model.Duration `yaml:"refresh_interval"`
	Timeout         model.Duration `yaml:"timeout"`
}

const (
	// DefaultGCPProjectsRefresh is how often a gcp_projects source lists
	// again: projects are made seldom.
	DefaultGCPProjectsRefresh = 5 * time.Minute
	defaultResourceManagerURL = "https://cloudresourcemanager.googleapis.com"
	gcpReadOnlyScope          = "https://www.googleapis.com/auth/cloud-platform.read-only"
	maxGCPParents             = 100
)

var (
	gcpParent = regexp.MustCompile(`^(folders|organizations)/[0-9]{1,20}$`)
	// gcpQuery holds what a query may: projects.search's terms, without a
	// control character.
	gcpQuery = regexp.MustCompile(`^[^\x00-\x1f\x7f]*$`)
)

func (g *GCPProjectsConfig) check(base string, refresh time.Duration, refreshText string) error {
	if len(g.Parents) > maxGCPParents {
		return fmt.Errorf("gcp_projects.parents has %d entries, more than %d", len(g.Parents), maxGCPParents)
	}
	for i, p := range g.Parents {
		if !gcpParent.MatchString(p) {
			return fmt.Errorf("gcp_projects.parents[%d] %q is no folder or organization; write folders/<number> or organizations/<number>", i, p)
		}
		if slices.Contains(g.Parents[:i], p) {
			return fmt.Errorf("gcp_projects.parents lists %s twice", p)
		}
	}
	if !gcpQuery.MatchString(g.Query) {
		return errors.New("gcp_projects.query has a control character")
	}
	if g.APIURL == "" {
		g.APIURL = defaultResourceManagerURL
	}
	g.APIURL = strings.TrimRight(g.APIURL, "/")
	if u, err := url.Parse(g.APIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("gcp_projects.api_url %q must be an absolute http or https URL without credentials", g.APIURL)
	}
	if fetch.IsSecretReference(g.CredentialsFile) {
		return errors.New("gcp_projects.credentials_file is a reference to a secret store; name the service account's key file")
	}
	g.CredentialsFile = resolvePath(base, g.CredentialsFile)
	return discovery.CheckTimeout("gcp_projects", g.Timeout, refresh, refreshText)
}

// gcpProject is a project of projects.search's answer.
type gcpProject struct {
	Name        string            `json:"name"`
	Parent      string            `json:"parent"`
	ProjectID   string            `json:"projectId"`
	State       string            `json:"state"`
	DisplayName string            `json:"displayName"`
	Labels      map[string]string `json:"labels"`
}

// gcpProjectsQuery is the query of a search: the parents, ORed, the
// active state, and g's own query.
func gcpProjectsQuery(g *GCPProjectsConfig) string {
	var parts []string
	if len(g.Parents) > 0 {
		var parents []string
		for _, p := range g.Parents {
			parents = append(parents, "parent:"+p)
		}
		parts = append(parts, "("+strings.Join(parents, " OR ")+")")
	}
	parts = append(parts, "state:ACTIVE")
	if q := strings.TrimSpace(g.Query); q != "" {
		parts = append(parts, "("+q+")")
	}
	return strings.Join(parts, " AND ")
}

// refreshGCPProjects lists g's projects, every page, within timeout, as
// targets with their labels, the labels mapping applied. More than limit
// is refused.
func refreshGCPProjects(ctx context.Context, g *GCPProjectsConfig, mapping map[string]string, limit int, timeout time.Duration) ([]discovered, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tokens, err := fetch.SharedGCPTokens(g.CredentialsFile, gcpReadOnlyScope)
	if err != nil {
		return nil, err
	}
	client, err := fetch.HTTPClient(fetch.TransportSettings{}, false, timeout)
	if err != nil {
		return nil, err
	}
	var out []discovered
	pageToken := ""
	for retried := false; ; {
		token, kept, err := tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
		query := url.Values{"query": {gcpProjectsQuery(g)}, "pageSize": {"500"}}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.APIURL+"/v3/projects:search?"+query.Encode(), http.NoBody)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req) //nolint:gosec // G704: the API the source names
		if err != nil {
			return nil, redactSDError(err)
		}
		raw, readErr := readBounded(resp.Body, "the answer")
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode == http.StatusUnauthorized && kept && !retried {
			tokens.Forget()
			retried = true
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("projects.search answered %s: %s", resp.Status, googleMessage(raw))
		}
		var page struct {
			Projects      []gcpProject `json:"projects"`
			NextPageToken string       `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("projects.search's answer is not its JSON: %w", err)
		}
		for _, p := range page.Projects {
			if p.ProjectID == "" || p.State != "" && p.State != "ACTIVE" {
				continue
			}
			if len(out) == limit {
				return nil, fmt.Errorf("the answer holds more than the %d projects max_targets allows", limit)
			}
			labels := map[string]string{
				"__meta_gcp_project_id":           p.ProjectID,
				"__meta_gcp_project_number":       strings.TrimPrefix(p.Name, "projects/"),
				"__meta_gcp_project_parent":       p.Parent,
				"__meta_gcp_project_display_name": p.DisplayName,
			}
			for k, v := range p.Labels {
				labels["__meta_gcp_project_label_"+sanitizeLabelName(k)] = v
			}
			out = append(out, discovered{Address: "projects/" + p.ProjectID, Labels: discovery.MapLabels(labels, mapping)})
		}
		if page.NextPageToken == "" {
			slices.SortFunc(out, func(a, b discovered) int { return strings.Compare(a.Address, b.Address) })
			return out, nil
		}
		pageToken, retried = page.NextPageToken, false
	}
}

// googleMessage is what a Google API's error says, on one line.
func googleMessage(raw []byte) string {
	var answer struct {
		Error struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &answer) == nil && answer.Error.Message != "" {
		return fetch.BrokerSaid(strings.TrimSpace(answer.Error.Status + " " + answer.Error.Message))
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return fetch.BrokerSaid(text)
}
