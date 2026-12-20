// Command feed runs the fake backends of the demo (docs/DEMO.md): shops
// that answer JSON, nodes that answer Prometheus metrics, an inventory as
// CSV, an HTTP service discovery list, a Kubernetes API server with a few
// pods and Deployments, and an OTLP/HTTP receiver that takes everything and
// keeps nothing. Every server listens on 127.0.0.1 only. The demo records the
// exporters' pages while they scrape these backends; the deployed demo has
// none of them.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Ports of the fake backends.
const (
	targetsPort = 8190
	otlpPort    = 4318
	kubePort    = 8443
)

// node is a fake host that answers Prometheus metrics on its port.
type node struct {
	port int
	role string
	zone string
}

// nodes are what the HTTP service discovery lists.
var nodes = []node{
	{8191, "web", "a"}, {8192, "web", "b"}, {8193, "web", "a"}, {8194, "db", "b"},
}

// fileNodes are listed by the file service discovery (demo/conf/sd).
var fileNodes = []int{8195, 8196}

// pod is a pod of the fake cluster, whose metrics port is port. A sliced
// pod is behind a Service, so an EndpointSlice lists it; the others ask to
// be scraped through prometheus.io annotations.
type pod struct {
	port   int
	app    string
	sliced bool
}

var pods = []pod{
	{8197, "catalog", true}, {8198, "cart", true}, {8199, "mailer", false}, {8200, "indexer", false},
}

var start = time.Now()

func main() {
	dir := flag.String("kube-dir", "", "the folder to write the fake cluster's CA certificate (ca.crt), token and namespace to, as a pod has them mounted")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "feed: -kube-dir is required")
		os.Exit(2)
	}
	if err := run(*dir); err != nil {
		fmt.Fprintln(os.Stderr, "feed:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	kubeTLS, token, err := writeServiceAccount(dir)
	if err != nil {
		return err
	}
	servers := []*http.Server{
		server(targetsPort, targets()),
		server(otlpPort, http.HandlerFunc(otlp)),
	}
	kube := server(kubePort, kubeAPI(token))
	kube.TLSConfig = kubeTLS
	for _, n := range nodes {
		servers = append(servers, server(n.port, metrics(n.port)))
	}
	for _, p := range fileNodes {
		servers = append(servers, server(p, metrics(p)))
	}
	for _, p := range pods {
		servers = append(servers, server(p.port, metrics(p.port)))
	}
	errs := make(chan error, len(servers)+1)
	for _, s := range servers {
		go func() { errs <- s.ListenAndServe() }()
	}
	go func() { errs <- kube.ListenAndServeTLS("", "") }()
	slog.Info("the demo feed is up", "targets", fmt.Sprintf("http://127.0.0.1:%d", targetsPort))
	select {
	case <-ctx.Done():
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	for _, s := range append(servers, kube) {
		_ = s.Close()
	}
	return nil
}

func server(port int, h http.Handler) *http.Server {
	return &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: h, ReadHeaderTimeout: 5 * time.Second}
}

// elapsed is the time since the feed started, in seconds.
func elapsed() float64 { return time.Since(start).Seconds() }

// wave is a value that moves between 0 and 1 with the given period, shifted
// by phase, so the demo's charts and numbers change.
func wave(period, phase float64) float64 {
	return 0.5 + 0.5*math.Sin(2*math.Pi*elapsed()/period+phase)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// targets serves the shops, the inventory and the service discovery list.
func targets() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /shop/{region}/stats", shop)
	mux.HandleFunc("GET /inventory.csv", inventory)
	mux.HandleFunc("GET /sd/nodes", func(w http.ResponseWriter, _ *http.Request) {
		groups := make([]map[string]any, 0, len(nodes))
		for _, n := range nodes {
			groups = append(groups, map[string]any{
				"targets": []string{fmt.Sprintf("127.0.0.1:%d", n.port)},
				"labels":  map[string]string{"role": n.role, "zone": n.zone},
			})
		}
		writeJSON(w, http.StatusOK, groups)
	})
	return mux
}

// shop answers a region's statistics. The region broken always fails, and
// slow answers after about a second, so its scrapes are exported as traces.
func shop(w http.ResponseWriter, r *http.Request) {
	region := r.PathValue("region")
	switch region {
	case "broken":
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "fake outage"})
		return
	case "slow":
		time.Sleep(time.Duration(900+int(300*wave(7, 0))) * time.Millisecond)
	}
	k := 1.0
	for _, c := range region {
		k += float64(c % 5)
	}
	phase := k
	stock := make([]map[string]any, 0, 3)
	for i, product := range []string{"lamp", "chair", "desk"} {
		stock = append(stock, map[string]any{"product": product, "count": int(100 * wave(40+float64(i)*13, phase+float64(i)))})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"region":       region,
		"orders":       int(1200*k + elapsed()*k),
		"active_users": int(100*k + 40*wave(60, phase)),
		"stock":        stock,
	})
}

func inventory(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/csv")
	var b strings.Builder
	b.WriteString("warehouse,sku,quantity\n")
	for i, house := range []string{"sofia", "berlin"} {
		for j, sku := range []string{"lamp", "chair", "desk"} {
			fmt.Fprintf(&b, "%s,%s,%d\n", house, sku, int(400*wave(90, float64(i*3+j))))
		}
	}
	_, _ = io.WriteString(w, b.String())
}

// metrics serves a fake node's Prometheus metrics.
func metrics(port int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		t := elapsed()
		p := float64(port)
		fmt.Fprintf(w, `# HELP fake_node_cpu_ratio CPU in use.
# TYPE fake_node_cpu_ratio gauge
fake_node_cpu_ratio %.3f
# HELP fake_node_requests_total Requests served.
# TYPE fake_node_requests_total counter
fake_node_requests_total{code="200"} %d
fake_node_requests_total{code="500"} %d
# HELP fake_node_memory_bytes Memory in use.
# TYPE fake_node_memory_bytes gauge
fake_node_memory_bytes %d
`, 0.1+0.8*wave(45, p), int(10000+t*float64(port%7+1)), int(40+t/20), int(2e8+4e8*wave(120, p)))
	})
}

// otlp takes any OTLP/HTTP export and answers that all of it was taken.
func otlp(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 16<<20))
	if r.Header.Get("Content-Type") == "application/x-protobuf" {
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// The lists of the fake cluster's API server: the path, the API version and
// the kind of each.
var lists = map[string][3]string{
	"pods":           {"/api/v1/namespaces/shop/pods", "v1", "PodList"},
	"endpointslices": {"/apis/discovery.k8s.io/v1/namespaces/shop/endpointslices", "discovery.k8s.io/v1", "EndpointSliceList"},
	"deployments":    {"/apis/apps/v1/namespaces/shop/deployments", "apps/v1", "DeploymentList"},
}

// kubeAPI answers the three lists the demo asks for, behind the token.
func kubeAPI(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			writeJSON(w, http.StatusUnauthorized, kubeStatus("Unauthorized", "Unauthorized", http.StatusUnauthorized))
			return
		}
		for kind, l := range lists {
			if l[0] == r.URL.Path {
				writeJSON(w, http.StatusOK, kubeList(kind, r.URL.Query().Get("labelSelector")))
				return
			}
		}
		writeJSON(w, http.StatusNotFound, kubeStatus("NotFound", "the fake cluster has no "+r.URL.Path, http.StatusNotFound))
	})
}

func kubeStatus(reason, message string, code int) map[string]any {
	return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": message, "code": code}
}

func kubeList(kind, selector string) map[string]any {
	items := []map[string]any{}
	for _, p := range pods {
		labels := map[string]string{"app": p.app, "tier": "worker"}
		if p.sliced {
			labels["tier"] = "web"
		}
		if !matches(labels, selector) {
			continue
		}
		meta := map[string]any{"name": p.app + "-0", "namespace": "shop", "uid": fmt.Sprintf("00000000-0000-4000-8000-%012d", p.port), "labels": labels}
		switch kind {
		case "deployments":
			deployment := map[string]any{"name": p.app, "namespace": "shop", "labels": labels}
			items = append(items, map[string]any{"metadata": deployment, "spec": map[string]any{"replicas": 2}, "status": map[string]any{"replicas": 2, "availableReplicas": 1 + int(wave(50, float64(p.port))+0.5)}})
		case "pods":
			items = append(items, podItem(p, meta))
		case "endpointslices":
			if p.sliced {
				items = append(items, sliceItem(p, labels))
			}
		}
	}
	return map[string]any{"kind": lists[kind][2], "apiVersion": lists[kind][1], "metadata": map[string]any{"resourceVersion": "1"}, "items": items}
}

// matches reports whether labels has every key=value of a label selector.
func matches(labels map[string]string, selector string) bool {
	for _, want := range strings.Split(selector, ",") {
		if want == "" {
			continue
		}
		k, v, _ := strings.Cut(want, "=")
		if labels[k] != strings.TrimPrefix(v, "=") {
			return false
		}
	}
	return true
}

func podItem(p pod, meta map[string]any) map[string]any {
	notes := map[string]string{}
	if !p.sliced {
		notes = map[string]string{"prometheus.io/scrape": "true", "prometheus.io/collector": "node_metrics", "prometheus.io/port": "metrics"}
	}
	meta["annotations"] = notes
	return map[string]any{
		"metadata": meta,
		"spec": map[string]any{"nodeName": "fake-node-1", "containers": []any{map[string]any{
			"name": p.app, "ports": []any{map[string]any{"name": "metrics", "containerPort": p.port, "protocol": "TCP"}},
		}}},
		"status": map[string]any{"phase": "Running", "podIP": "127.0.0.1", "podIPs": []any{map[string]string{"ip": "127.0.0.1"}},
			"conditions": []any{map[string]string{"type": "Ready", "status": "True"}}},
	}
}

func sliceItem(p pod, labels map[string]string) map[string]any {
	sliceLabels := map[string]string{"kubernetes.io/service-name": p.app}
	for k, v := range labels {
		sliceLabels[k] = v
	}
	return map[string]any{
		"metadata":    map[string]any{"name": p.app + "-fake1", "namespace": "shop", "labels": sliceLabels},
		"addressType": "IPv4",
		"ports":       []any{map[string]any{"name": "metrics", "port": p.port, "protocol": "TCP"}},
		"endpoints": []any{map[string]any{
			"addresses": []string{"127.0.0.1"}, "conditions": map[string]bool{"ready": true}, "nodeName": "fake-node-1",
			"targetRef": map[string]string{"kind": "Pod", "name": p.app + "-0", "namespace": "shop"},
		}},
	}
}

// writeServiceAccount makes the fake cluster's certificate and token, and
// writes the CA certificate, the token and the namespace to dir as a pod
// has them mounted. It returns the API server's TLS configuration.
func writeServiceAccount(dir string) (*tls.Config, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake-kubernetes"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(7 * 24 * time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, "", err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	token := hex.EncodeToString(raw)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	files := map[string][]byte{
		"ca.crt":    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"token":     []byte(token),
		"namespace": []byte("shop"),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return nil, "", err
		}
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, token, nil
}
