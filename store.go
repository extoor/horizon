package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// store keeps the cards over a restart, so that a running outage goes on in its message.
type store interface {
	load(context.Context) ([]*card, error)
	save(context.Context, []*card) error
}

// memory is for a trial: a restart forgets the open cards.
type memory struct{}

func (memory) load(context.Context) ([]*card, error) { return nil, nil }
func (memory) save(context.Context, []*card) error   { return nil }

// stateFile is for a run outside Kubernetes. The file is replaced as a whole, so a crash never leaves half of it.
type stateFile string

func (f stateFile) load(ctx context.Context) ([]*card, error) {
	b, err := os.ReadFile(string(f))
	var cards []*card
	if err == nil {
		err = json.Unmarshal(b, &cards)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return cards, f.save(ctx, cards) // a folder without write access shows now, not at the first outage
}

func (f stateFile) save(_ context.Context, cards []*card) error {
	b, err := json.Marshal(cards)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(string(f)), ".cards-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails after the rename, as it should
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), string(f))
}

const saDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// configMap: in the Kubernetes API the state survives any node and any volume, which this service reports about.
type configMap struct {
	address, tokenFile string
	http               *http.Client
}

func newConfigMap(ns, name string) (*configMap, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" || ns == "" {
		return nil, errors.New("not in a cluster: KUBERNETES_SERVICE_HOST or the namespace is empty")
	}
	ca, err := os.ReadFile(filepath.Join(saDir, "ca.crt"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("no certificate in ca.crt")
	}
	return &configMap{
		address:   "https://" + net.JoinHostPort(host, port) + "/api/v1/namespaces/" + url.PathEscape(ns) + "/configmaps/" + url.PathEscape(name),
		tokenFile: filepath.Join(saDir, "token"),
		http: &http.Client{Timeout: 10 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, nil
}

func (s *configMap) auth() (string, error) {
	b, err := os.ReadFile(s.tokenFile) // each time: the kubelet rotates it
	return "Bearer " + strings.TrimSpace(string(b)), err
}

func (s *configMap) load(ctx context.Context) ([]*card, error) {
	auth, err := s.auth()
	if err != nil {
		return nil, err
	}
	var m struct {
		Data map[string]string `json:"data"`
	}
	if err := call(ctx, s.http, http.MethodGet, s.address, auth, nil, &m); err != nil {
		return nil, err
	}
	var cards []*card
	if m.Data["cards"] == "" {
		return nil, nil
	}
	err = json.Unmarshal([]byte(m.Data["cards"]), &cards)
	return cards, err
}

func (s *configMap) save(ctx context.Context, cards []*card) error {
	auth, err := s.auth()
	if err != nil {
		return err
	}
	b, err := json.Marshal(cards)
	if err != nil {
		return err
	}
	// a patch by its own content type, see patchBody
	return call(ctx, s.http, http.MethodPatch, s.address, auth, patchBody{"data": map[string]string{"cards": string(b)}}, nil)
}

// patchBody is sent as a merge patch: the ConfigMap itself comes with the chart.
type patchBody map[string]any
