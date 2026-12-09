package allocator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
	"github.com/eenchev/prometheus-universal-exporter/internal/kubeapi"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// serviceAccountDir is where Kubernetes mounts a pod's service account:
// its token, the cluster's CA and the pod's namespace. Tests point it at a
// directory of their own.
var serviceAccountDir = hook.New(kubeapi.ServiceAccountDir)

// kubernetesPageSize is how many EndpointSlices one listing request asks for
// at first. The rest follow with the answer's continue token. A page should
// fit in maxDiscoveryAnswerBytes, 16 MiB. A page that does not is asked for
// again with half as many slices (internal/kubeapi), which costs a refused
// request of up to 16 MiB at every refresh.
//
// The API server sends whole slices. The EndpointSlice controller puts up to
// 100 endpoints in one (its --max-endpoints-per-slice default). An endpoint
// with names of their longest (a 253-byte pod and node name, a 63-byte
// namespace and hostname), an IPv6 address, its uid, zone, hints and
// conditions is about 1 KiB of JSON. So a full slice with its metadata,
// copied Service labels and managed fields is about 100 KiB. 100 of them are
// about 10 MiB, which fits with room to spare; 500 were about 50 MiB, which
// a large cluster's listing reached. TestAKubernetesPageOfTheWorstCaseFits
// builds such a page. A cluster that raises --max-endpoints-per-slice makes
// larger slices, whose listing falls to smaller pages. Only a single slice
// over 16 MiB, some 16000 endpoints, cannot be listed.
const kubernetesPageSize = kubeapi.PageSize

// endpointSliceList is the part of a discovery.k8s.io/v1 EndpointSliceList
// the allocator reads.
type endpointSliceList struct {
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
	Items []endpointSlice `json:"items"`
}

type endpointSlice struct {
	Metadata struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	} `json:"metadata"`
	AddressType string `json:"addressType"`
	Endpoints   []struct {
		Addresses  []string `json:"addresses"`
		Conditions struct {
			Ready *bool `json:"ready"`
		} `json:"conditions"`
		Hostname  string `json:"hostname"`
		NodeName  string `json:"nodeName"`
		TargetRef *struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"targetRef"`
	} `json:"endpoints"`
	Ports []struct {
		Name string `json:"name"`
		Port *int   `json:"port"`
	} `json:"ports"`
}

// serviceNameLabel is the label an EndpointSlice names its Service by.
const serviceNameLabel = "kubernetes.io/service-name"

// refreshKubernetes lists the EndpointSlices k selects from the API server
// of the cluster the allocator runs in, with the pod's service account. It
// uses the account's token, read again at every listing so a rotated one is
// used, and the cluster's CA, which must have signed the API server's
// certificate. The whole listing, every page of every namespace, takes at
// most timeout. A listing that falls to smaller pages is logged once at
// debug level, with the page size it fell to.
func refreshKubernetes(ctx context.Context, k *KubernetesConfig, mapping map[string]string, limit int, timeout time.Duration, logger *slog.Logger) ([]discovered, error) {
	portName, portNumber, _ := k.port()
	var out []discovered
	seen := map[string]bool{}
	listing := discovery.InClusterListing{
		ServiceAccountDir: serviceAccountDir.Get(),
		Group:             "/apis/discovery.k8s.io/v1", Resource: "endpointslices", What: "EndpointSlices", Namespaced: true,
		Namespaces: k.Namespaces, AllNamespaces: k.AllNamespaces, LabelSelector: k.LabelSelector,
		Timeout: timeout, PageSize: kubernetesPageSize, MaxPageBytes: maxDiscoveryAnswerBytes,
		// Told once a path is listed, with the size it fell to.
		Smaller: func(path string, size int) {
			logger.Debug("a page of EndpointSlices was larger than a discovery answer may be; the listing asked for smaller pages", "path", path, "bytes", maxDiscoveryAnswerBytes, "page_size", size)
		},
	}
	err := listing.List(ctx, func(where string, raw []byte) (string, error) {
		var list endpointSliceList
		if err := json.Unmarshal(raw, &list); err != nil {
			return "", fmt.Errorf("listing EndpointSlices at %s: not an EndpointSliceList: %w", where, err)
		}
		for i := range list.Items {
			if !k.takes(list.Items[i].AddressType) {
				continue
			}
			for _, d := range sliceTargets(&list.Items[i], portName, portNumber, k.IncludeNotReady) {
				if seen[d.Address] {
					continue
				}
				seen[d.Address] = true
				d.Labels = discovery.MapLabels(d.Labels, mapping)
				out = append(out, d)
				if len(out) > limit {
					return "", fmt.Errorf("the EndpointSlices hold more than the %d targets max_targets allows", limit)
				}
			}
		}
		return list.Metadata.Continue, nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

// sliceTargets are the targets of one EndpointSlice: each address of each
// endpoint, ready unless includeNotReady, at the port named portName or
// numbered portNumber, with the meta labels of the endpoint and the slice.
// A slice without that port has none.
func sliceTargets(s *endpointSlice, portName string, portNumber int, includeNotReady bool) []discovered {
	port := 0
	for _, p := range s.Ports {
		if p.Port != nil && ((portName != "" && p.Name == portName) || (portNumber != 0 && *p.Port == portNumber)) {
			port, portName = *p.Port, p.Name
			break
		}
	}
	if port == 0 {
		return nil
	}
	base := map[string]string{
		"__meta_kubernetes_namespace":          s.Metadata.Namespace,
		"__meta_kubernetes_endpointslice_name": s.Metadata.Name,
		"__meta_kubernetes_endpoint_port_name": portName,
	}
	if s.AddressType != "" {
		base["__meta_kubernetes_endpointslice_address_type"] = s.AddressType
	}
	if service := s.Metadata.Labels[serviceNameLabel]; service != "" {
		base["__meta_kubernetes_service_name"] = service
	}
	// In the labels' order, so of two whose names one sanitized name stands
	// for, the same one wins at every refresh.
	for _, name := range model.SortedKeys(s.Metadata.Labels) {
		base["__meta_kubernetes_endpointslice_label_"+sanitizeLabelName(name)] = s.Metadata.Labels[name]
	}
	var out []discovered
	for _, ep := range s.Endpoints {
		// The API leaves ready out when it is unknown, which is to be read
		// as ready.
		ready := ep.Conditions.Ready == nil || *ep.Conditions.Ready
		if !ready && !includeNotReady {
			continue
		}
		labels := make(map[string]string, len(base)+4)
		for name, value := range base {
			labels[name] = value
		}
		labels["__meta_kubernetes_endpoint_ready"] = strconv.FormatBool(ready)
		if ep.Hostname != "" {
			labels["__meta_kubernetes_endpoint_hostname"] = ep.Hostname
		}
		if ep.NodeName != "" {
			labels["__meta_kubernetes_node_name"] = ep.NodeName
		}
		if ep.TargetRef != nil && ep.TargetRef.Kind == "Pod" {
			labels["__meta_kubernetes_pod_name"] = ep.TargetRef.Name
		}
		for _, address := range ep.Addresses {
			out = append(out, discovered{Address: net.JoinHostPort(address, strconv.Itoa(port)), Labels: labels})
		}
	}
	return out
}

// sanitizeLabelName writes every character a label name cannot hold as _,
// as Prometheus writes a Kubernetes label into a meta label's name.
func sanitizeLabelName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, name)
}
