package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

// A redirecting page: the tool must keep the first response by default.
func redirectingHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("LOGIN PAGE"))
	})
	mux.HandleFunc("/profile", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body><h1>Profile</h1>" +
			"<script>window.location='https://example.test/login'</script></body></html>"))
	})
	return mux
}

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestFirstResponseIsKeptByDefault(t *testing.T) {
	ts := newTestServer(t, redirectingHandler())
	dir := t.TempDir()
	outFile := filepath.Join(dir, "page.html")

	code, stdout, stderr := runCLI(t, "-o", outFile, ts.URL+"/start")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	body, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	// http.Redirect writes a small HTML body with the target link.
	if !strings.Contains(string(body), "/login") {
		t.Errorf("saved body = %q, want the redirect response body", body)
	}
	if !strings.Contains(stdout, "redirect not followed") {
		t.Errorf("stdout should say the redirect was not followed: %q", stdout)
	}
	if !strings.Contains(stdout, "/login") {
		t.Errorf("stdout should name the redirect target: %q", stdout)
	}
}

func TestFollowRedirectsSavesFinalPage(t *testing.T) {
	ts := newTestServer(t, redirectingHandler())
	dir := t.TempDir()
	outFile := filepath.Join(dir, "page.html")

	code, stdout, stderr := runCLI(t, "--follow", "-o", outFile, ts.URL+"/start")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	body, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "LOGIN PAGE" {
		t.Errorf("saved body = %q, want the destination page", body)
	}
	if !strings.Contains(stdout, "followed 1 redirect") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestMaxRedirectsStopsMidChain(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/b", http.StatusFound)
	})
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/c", http.StatusFound)
	})
	mux.HandleFunc("/c", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("C"))
	})
	ts := newTestServer(t, mux)
	dir := t.TempDir()
	outFile := filepath.Join(dir, "page.html")

	code, _, stderr := runCLI(t, "--max-redirects", "1", "-o", outFile, ts.URL+"/a")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}

	res, _, err := Fetch(t.Context(), ts.URL+"/a", options{maxRedirects: 1, timeout: defaultTimeout, maxSize: defaultMaxSize})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Redirects) != 1 {
		t.Errorf("redirects = %d, want 1", len(res.Redirects))
	}
	if res.Status != http.StatusFound || res.Location != "/c" {
		t.Errorf("stopped at status %d location %q, want 302 /c", res.Status, res.Location)
	}
	if !strings.HasSuffix(res.FinalURL, "/b") {
		t.Errorf("final URL = %s, want .../b", res.FinalURL)
	}
}

// Pages that load and then bounce to a sign-in from JavaScript return 200 with
// the real content, as ok.ru does. Nothing is followed, so the profile stays.
func TestPageThatRedirectsInJavaScriptIsSaved(t *testing.T) {
	ts := newTestServer(t, redirectingHandler())
	dir := t.TempDir()
	outFile := filepath.Join(dir, "profile.html")

	code, stdout, stderr := runCLI(t, "-o", outFile, ts.URL+"/profile")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	body, _ := os.ReadFile(outFile)
	if !strings.Contains(string(body), "<h1>Profile</h1>") {
		t.Errorf("saved body = %q, want the profile HTML", body)
	}
	if !strings.Contains(stdout, "no redirect") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestDefaultFilenameFromURL(t *testing.T) {
	cases := map[string]string{
		"https://ok.ru/sp1ritfyre":             "ok.ru_sp1ritfyre.html",
		"https://www.example.com/":             "example.com.html",
		"https://example.com/a/b/c?x=1":        "example.com_a_b_c.html",
		"https://example.com/user/Some%20Name": "example.com_user_Some_20Name.html",
		"https://EXAMPLE.com:8443/page":        "example.com_page.html",
		"http://example.com":                   "example.com.html",
	}
	for in, want := range cases {
		if got := DefaultName(in); got != want {
			t.Errorf("DefaultName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDefaultFileWrittenInWorkingDirectory(t *testing.T) {
	ts := newTestServer(t, redirectingHandler())
	dir := t.TempDir()
	t.Chdir(dir)

	code, stdout, stderr := runCLI(t, ts.URL+"/profile")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "127.0.0.1_profile.html")); err != nil {
		t.Fatalf("default file not written: %v (stdout=%s)", err, stdout)
	}
}

func TestMaxSizeExceeded(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), 100))
	})
	ts := newTestServer(t, mux)

	code, _, stderr := runCLI(t, "--max-size", "10", "-o", filepath.Join(t.TempDir(), "x.html"), ts.URL+"/big")
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "larger than 10 bytes") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestCustomHeadersAndCookie(t *testing.T) {
	var gotHeader, gotCookie, gotUA string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Test")
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("ok"))
	})
	ts := newTestServer(t, mux)

	code, _, stderr := runCLI(t,
		"-H", "X-Test: hello",
		"--cookie", "session=abc",
		"-o", filepath.Join(t.TempDir(), "x.html"),
		ts.URL+"/")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if gotHeader != "hello" {
		t.Errorf("X-Test = %q", gotHeader)
	}
	if gotCookie != "session=abc" {
		t.Errorf("Cookie = %q", gotCookie)
	}
	if !strings.Contains(gotUA, "Mozilla/5.0") {
		t.Errorf("User-Agent = %q, want a browser-like default", gotUA)
	}
}

func TestJSONOutputAndMetaFile(t *testing.T) {
	ts := newTestServer(t, redirectingHandler())
	dir := t.TempDir()
	meta := filepath.Join(dir, "page.json")

	code, stdout, stderr := runCLI(t, "--json", "--meta", meta,
		"-o", filepath.Join(dir, "page.html"), ts.URL+"/start")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}

	var res Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if res.Status != http.StatusFound || res.Location != "/login" {
		t.Errorf("result = %+v", res)
	}
	if res.Bytes == 0 || res.SHA256 == "" {
		t.Errorf("missing digest: %+v", res)
	}
	if res.Followed {
		t.Errorf("Followed = true, want false")
	}
	if res.Tool != "firstload" || res.Version != Version {
		t.Errorf("tool/version = %s/%s", res.Tool, res.Version)
	}

	metaData, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(metaData), bytes.TrimSpace([]byte(stdout))) {
		t.Errorf("meta file differs from stdout JSON")
	}
}

func TestBadURL(t *testing.T) {
	for _, arg := range []string{"ftp://example.com/x", "not a url", ""} {
		code, _, _ := runCLI(t, "-o", filepath.Join(t.TempDir(), "x.html"), arg)
		if code != 2 {
			t.Errorf("runCLI(%q) = %d, want 2", arg, code)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"example.com/path":         "https://example.com/path",
		"https://example.com":      "https://example.com",
		"http://example.com/a?b=1": "http://example.com/a?b=1",
	}
	for in, want := range cases {
		got, err := normalizeURL(in)
		if err != nil {
			t.Errorf("normalizeURL(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("normalizeURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSocksProxyIsUsed(t *testing.T) {
	// A dead proxy must be contacted instead of the target; this proves the
	// --proxy flag is wired into the transport, and is how Tor mode works.
	ts := newTestServer(t, redirectingHandler())
	var out, errOut bytes.Buffer
	code := Run([]string{"--proxy", "socks5://127.0.0.1:1", "-o", filepath.Join(t.TempDir(), "x.html"), ts.URL + "/profile"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("request through a dead proxy unexpectedly succeeded")
	}
}
