package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/kubeapi"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// InClusterListing lists one kind of object from the API server of the
// cluster the process runs in, the allocator or an exporter, with the pod's
// service account: a kubernetes source lists EndpointSlices with it, and a
// kubernetes observer the objects of its role.
type InClusterListing struct {
	// ServiceAccountDir holds the pod's token, the cluster's CA and its
	// namespace.
	ServiceAccountDir string
	// Group is the API path of the objects' group and version, such as
	// /api/v1, Resource their name in it, such as pods, and What their name
	// in messages, such as "pods". Namespaced says they are listed by
	// namespace.
	Group, Resource, What string
	Namespaced            bool
	// Namespaces are listed, or every namespace with AllNamespaces; with
	// neither, the pod's own.
	Namespaces    []string
	AllNamespaces bool
	LabelSelector string
	// Timeout bounds the whole listing, every page of every namespace.
	Timeout time.Duration
	// PageSize is how many objects a page asks for at first, MaxPageBytes
	// how large a page may be, and Smaller is told, once a path is listed,
	// that a page of it was too large and the page size the listing fell
	// to: once a path, however many times the page was halved, so that a
	// listing of large objects is logged once at each refresh.
	PageSize     int
	MaxPageBytes int64
	Smaller      func(path string, size int)
}

// List hands each page of each path to page, with the page's URL for
// messages; page returns the page's continue token, or "" after the last.
func (l InClusterListing) List(ctx context.Context, page func(where string, raw []byte) (next string, err error)) error {
	// The client's own timeout bounds one request alone; a listing of many
	// pages could take many times it.
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	server, err := kubeapi.InClusterServer()
	if err != nil {
		return fmt.Errorf("%w: this process does not run in a Kubernetes pod, so it cannot reach the API server", err)
	}
	token, err := kubeapi.ReadToken(filepath.Join(l.ServiceAccountDir, kubeapi.TokenFile))
	if err != nil {
		return fmt.Errorf("the service account token: %w", err)
	}
	paths := []string{l.Group + "/" + l.Resource}
	if l.Namespaced && !l.AllNamespaces {
		namespaces := l.Namespaces
		if len(namespaces) == 0 {
			own, err := kubeapi.OwnNamespace(l.ServiceAccountDir)
			if err != nil {
				return fmt.Errorf("the pod's own namespace cannot be read from %s; list kubernetes.namespaces", filepath.Join(l.ServiceAccountDir, kubeapi.NamespaceFile))
			}
			namespaces = []string{own}
		}
		paths = paths[:0]
		for _, ns := range namespaces {
			paths = append(paths, l.Group+"/namespaces/"+url.PathEscape(ns)+"/"+l.Resource)
		}
	}
	client, err := fetch.HTTPClient(fetch.TransportSettings{TLS: model.TLSConfig{CAFile: filepath.Join(l.ServiceAccountDir, kubeapi.CAFile)}}, false, l.Timeout)
	if err != nil {
		return fmt.Errorf("the cluster's CA: %w", err)
	}
	for _, path := range paths {
		smaller := 0
		listing := kubeapi.Listing{
			Client: client, Server: server, Path: path, Token: token, What: l.What, LabelSelector: l.LabelSelector,
			PageSize: l.PageSize, MaxPageBytes: l.MaxPageBytes,
			Smaller: func(size int) { smaller = size },
		}
		err := listing.List(ctx, func(raw []byte) (string, error) { return page(server+path, raw) })
		if smaller > 0 && l.Smaller != nil {
			l.Smaller(path, smaller)
		}
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("listing the %s took longer than the timeout, %s: %w", l.What, l.Timeout, err)
			}
			return err
		}
	}
	return nil
}
