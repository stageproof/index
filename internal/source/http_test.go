package source

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stageproof/index/internal/charts"
)

func TestHelmFetchVerifiesDigestAndCleansUp(t *testing.T) {
	chart := packChart(t, "web", "1.2.3")
	sum := sha256.Sum256(chart)
	digest := hex.EncodeToString(sum[:])
	downloads := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/index.yaml", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  web:\n    - version: 1.2.3\n      created: 2026-01-02T03:04:05Z\n      digest: sha256:" + digest + "\n      urls:\n        - charts/web-1.2.3.tgz\n"))
	})
	mux.HandleFunc("/charts/web-1.2.3.tgz", func(w http.ResponseWriter, r *http.Request) {
		downloads++
		_, _ = w.Write(chart)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := &HTTP{Client: srv.Client(), CacheDir: t.TempDir()}
	item := charts.Chart{ID: "example/web", Repo: srv.URL, RepoName: "example", Chart: "web"}
	versions, err := h.Versions(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Name != "1.2.3" || versions[0].Created.IsZero() {
		t.Fatalf("versions %#v", versions)
	}
	dir, got, cleanup, err := h.Fetch(context.Background(), item, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if got != digest {
		t.Fatalf("digest %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "Chart.yaml")); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(dir)
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s still exists", parent)
	}
	if _, _, cleanup2, err := h.Fetch(context.Background(), item, "1.2.3"); err != nil {
		t.Fatal(err)
	} else if err := cleanup2(); err != nil {
		t.Fatal(err)
	}
	if downloads != 1 {
		t.Fatalf("chart archive was downloaded %d times", downloads)
	}
}

func TestHelmIndexWithoutTheChartIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  other:\n    - version: 1.0.0\n"))
	}))
	defer srv.Close()
	h := &HTTP{Client: srv.Client()}
	_, err := h.Versions(context.Background(), charts.Chart{Repo: srv.URL, Chart: "web"})
	if err == nil || !strings.Contains(err.Error(), "chart web is not in") {
		t.Fatal(err)
	}
}

func TestOCITagsUseTheBearerChallenge(t *testing.T) {
	chart := packChart(t, "web", "1.2.3")
	sum := sha256.Sum256(chart)
	digest := hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"test-token"}`))
	})
	mux.HandleFunc("/v2/example/web/tags/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.Header().Set("Www-Authenticate", `Bearer realm="http://`+r.Host+`/token",service="registry",scope="repository:example/web:pull"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"tags":["1.2.3","1.3.0-rc.1"]}`))
	})
	mux.HandleFunc("/v2/example/web/manifests/1.2.3", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"layers":[{"mediaType":"application/vnd.cncf.helm.chart.provenance.v1.prov","digest":"sha256:prov"},{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:` + digest + `"}]}`))
	})
	mux.HandleFunc("/v2/example/web/blobs/sha256:"+digest, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(chart)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := &HTTP{Client: srv.Client(), Scheme: "http"}
	item := charts.Chart{ID: "example/web", Repo: "oci://" + srv.Listener.Addr().String() + "/example", RepoName: "example", Chart: "web"}
	versions, err := h.Versions(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 {
		t.Fatalf("tags %#v", versions)
	}
	dir, _, cleanup, err := h.Fetch(context.Background(), item, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cleanup(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := os.Stat(filepath.Join(dir, "Chart.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestUntarKeepsTheLastDuplicate(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	write := func(body string) {
		t.Helper()
		hdr := &tar.Header{Name: "web/Chart.yaml", Mode: 0o644, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	write("second")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dir, err := untarChart(buf.Bytes(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second" {
		t.Fatalf("got %q", got)
	}
}

func TestHelmIndexCanPointAtOCI(t *testing.T) {
	chart := packChart(t, "web", "1.2.3")
	sum := sha256.Sum256(chart)
	digest := hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/index.yaml", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  web:\n    - version: 1.2.3\n      digest: sha256:" + digest + "\n      urls:\n        - oci://" + srv.Listener.Addr().String() + "/charts/web:1.2.3\n"))
	})
	mux.HandleFunc("/v2/charts/web/manifests/1.2.3", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"layers":[{"mediaType":"application/vnd.cncf.helm.chart.provenance.v1.prov","digest":"sha256:prov"},{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:` + digest + `"}]}`))
	})
	mux.HandleFunc("/v2/charts/web/blobs/sha256:"+digest, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(chart)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	h := &HTTP{Client: srv.Client(), Scheme: "http"}
	dir, got, cleanup, err := h.Fetch(context.Background(), charts.Chart{Repo: srv.URL, RepoName: "example", Chart: "web"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cleanup() }()
	if got != digest {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "Chart.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestReadCacheRejectsNonHexDigest(t *testing.T) {
	dir := t.TempDir()
	h := &HTTP{CacheDir: dir}
	bad := strings.Repeat("../", 18) + "tmp/evil00"
	if len(bad) != 64 {
		t.Fatalf("test setup length = %d", len(bad))
	}
	if _, ok := h.readCache(bad); ok {
		t.Fatal("non-hex digest hit cache")
	}
}

func TestBearerRejectsPlainHTTPInHTTPSMode(t *testing.T) {
	h := &HTTP{}
	_, err := h.bearer(context.Background(), `Bearer realm="http://169.254.169.254/latest/meta-data",service="x"`)
	if err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("expected https error, got %v", err)
	}
}

func TestResolveChartURLRejectsUnsupportedScheme(t *testing.T) {
	if _, err := resolveChartURL("https://charts.example", "file:///etc/passwd"); err == nil {
		t.Fatal("expected file:// scheme rejection")
	}
}

func TestUntarRejectsParentPaths(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := []byte("nope")
	hdr := &tar.Header{Name: "../evil", Mode: 0o644, Size: int64(len(body))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if _, err := untarChart(buf.Bytes(), dest); err == nil {
		t.Fatal("expected the archive to be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "evil")); !os.IsNotExist(err) {
		t.Fatal("escaped file was written")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDockerHubRequestsDoNotOverlap(t *testing.T) {
	old := dockerHubGap
	dockerHubGap = 0
	t.Cleanup(func() { dockerHubGap = old })

	entered := make(chan struct{}, 2)
	hold := make(chan struct{})
	h := &HTTP{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-hold
		return jsonResponse(r, `{"tags":["1.0.0"]}`), nil
	})}}
	item := charts.Chart{Repo: "oci://registry-1.docker.io/cloudpirates/mariadb", Chart: "mariadb"}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(hold)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.Versions(context.Background(), item); err != nil {
				t.Error(err)
			}
		}()
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first Docker Hub request did not start")
	}
	select {
	case <-entered:
		t.Fatal("second Docker Hub request started while the first was still in flight")
	case <-time.After(80 * time.Millisecond):
	}
}

func TestOtherRegistriesStillRunTogether(t *testing.T) {
	entered := make(chan struct{}, 2)
	hold := make(chan struct{})
	h := &HTTP{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-hold
		return jsonResponse(r, `{"tags":["1.0.0"]}`), nil
	})}}
	item := charts.Chart{Repo: "oci://charts.example/demo", Chart: "demo"}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(hold)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.Versions(context.Background(), item); err != nil {
				t.Error(err)
			}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("registry requests did not overlap")
		}
	}
}

func TestDockerHubPortSharesTheSlot(t *testing.T) {
	old := dockerHubGap
	dockerHubGap = 0
	t.Cleanup(func() { dockerHubGap = old })
	var lim hostLimit
	release := lim.acquire("registry-1.docker.io")
	got := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rel := lim.acquire("registry-1.docker.io:443")
		close(got)
		rel()
	}()
	select {
	case <-got:
		t.Error("port form ran beside the bare host")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Error("port form did not start after the bare host finished")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("docker hub request did not finish")
	}
}

func TestDockerHubPausesBetweenRequests(t *testing.T) {
	old := dockerHubGap
	dockerHubGap = 60 * time.Millisecond
	t.Cleanup(func() { dockerHubGap = old })
	var lim hostLimit
	start := time.Now()
	lim.acquire("registry-1.docker.io")()
	lim.acquire("Registry-1.Docker.io:443")()
	if time.Since(start) < 100*time.Millisecond {
		t.Fatalf("pause %s, want at least 100ms", time.Since(start))
	}
}

func TestDockerHub429StillFailsTheFetch(t *testing.T) {
	oldRetry := retryWait
	oldGap := dockerHubGap
	retryWait = time.Millisecond
	dockerHubGap = 0
	t.Cleanup(func() {
		retryWait = oldRetry
		dockerHubGap = oldGap
	})
	var calls int
	h := &HTTP{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Body:       io.NopCloser(strings.NewReader("no")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})}}
	_, err := h.Versions(context.Background(), charts.Chart{
		Repo:  "oci://registry-1.docker.io/cloudpirates/mariadb",
		Chart: "mariadb",
	})
	if err == nil || !strings.Contains(err.Error(), "429 Too Many Requests") {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Fatalf("attempts %d, want 4", calls)
	}
}

func TestDockerHubHostMatchesTheRegistry(t *testing.T) {
	if !dockerHubHost("registry-1.docker.io") || !dockerHubHost("registry-1.docker.io:443") || !dockerHubHost("DOCKER.IO") {
		t.Fatal("docker hub host was not recognized")
	}
	if dockerHubHost("ghcr.io") || dockerHubHost("charts.example") {
		t.Fatal("non-docker host was treated as docker hub")
	}
}

func jsonResponse(r *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Body:          io.NopCloser(strings.NewReader(body)),
		Header:        make(http.Header),
		ContentLength: int64(len(body)),
		Request:       r,
	}
}

func packChart(t *testing.T, name, version string) []byte {
	t.Helper()
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	write := func(path, body string) {
		t.Helper()
		hdr := &tar.Header{Name: path, Mode: 0o644, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write(name+"/Chart.yaml", "apiVersion: v2\nname: "+name+"\nversion: "+version+"\n")
	write(name+"/templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web\n")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}
