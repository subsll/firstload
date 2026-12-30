// Package app implements Firstload: fetch a URL and save the HTML of the
// first response, without following redirects.
package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"
)

// Version is overridden at build time.
var Version = "0.1.0"

const (
	defaultMaxSize  = 64 << 20
	defaultTimeout  = 60 * time.Second
	followRedirects = 10
	acceptHeader    = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	acceptLanguage  = "en-US,en;q=0.9"
)

// userAgent looks like a desktop browser so sites do not serve a bot page or
// an entirely different response. The tool name is appended so requests stay
// identifiable.
func userAgent() string {
	return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Firstload/" + Version
}

// Redirect is one hop in a redirect chain.
type Redirect struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Status   int    `json:"status"`
	Location string `json:"location"`
}

// Result is the evidence record: what was requested, what came back, how many
// bytes were saved and their SHA-256.
type Result struct {
	Tool         string      `json:"tool"`
	Version      string      `json:"version"`
	RequestedURL string      `json:"requested_url"`
	FinalURL     string      `json:"final_url"`
	Status       int         `json:"status"`
	StatusText   string      `json:"status_text"`
	ContentType  string      `json:"content_type"`
	Location     string      `json:"location,omitempty"`
	Redirects    []Redirect  `json:"redirects"`
	Followed     bool        `json:"followed_redirects"`
	Bytes        int64       `json:"bytes"`
	SHA256       string      `json:"sha256"`
	File         string      `json:"file"`
	UserAgent    string      `json:"user_agent"`
	Proxy        string      `json:"proxy,omitempty"`
	CheckedAt    time.Time   `json:"checked_at"`
	DurationMS   int64       `json:"duration_ms"`
	Headers      http.Header `json:"headers,omitempty"`
	Error        string      `json:"error,omitempty"`
}

type options struct {
	out          string
	meta         string
	json         bool
	maxRedirects int
	follow       bool
	timeout      time.Duration
	maxSize      int64
	userAgent    string
	cookie       string
	proxy        string
	insecure     bool
	headers      headerList
}

// headerList collects repeatable -H flags.
type headerList []string

func (h *headerList) String() string { return strings.Join(*h, ", ") }
func (h *headerList) Set(v string) error {
	*h = append(*h, v)
	return nil
}

// Run executes Firstload and returns a process exit code.
func Run(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("firstload", flag.ContinueOnError)
	fs.SetOutput(errOut)

	var (
		opt     options
		version bool
	)
	fs.StringVar(&opt.out, "o", "", "write the response body to this file (default: a name from the URL)")
	fs.StringVar(&opt.out, "out", "", "write the response body to this file (default: a name from the URL)")
	fs.StringVar(&opt.meta, "meta", "", "write the result metadata to this JSON file")
	fs.BoolVar(&opt.json, "json", false, "print the result metadata as JSON instead of a summary")
	fs.IntVar(&opt.maxRedirects, "max-redirects", 0, "follow up to N redirects (default 0: save the first response)")
	fs.BoolVar(&opt.follow, "follow", false, "follow redirects (up to 10) and save the final page")
	fs.DurationVar(&opt.timeout, "timeout", defaultTimeout, "timeout for the whole request")
	fs.Int64Var(&opt.maxSize, "max-size", defaultMaxSize, "maximum response size in bytes")
	fs.StringVar(&opt.userAgent, "user-agent", "", "User-Agent header (default: a desktop browser string)")
	fs.StringVar(&opt.cookie, "cookie", "", "Cookie header value, e.g. 'a=b; c=d'")
	fs.StringVar(&opt.proxy, "proxy", "", "proxy URL, e.g. socks5://127.0.0.1:9050 (default: environment)")
	fs.BoolVar(&opt.insecure, "insecure", false, "do not verify the TLS certificate")
	fs.Var(&opt.headers, "H", "extra request header 'Name: value' (repeatable)")
	fs.Var(&opt.headers, "header", "extra request header 'Name: value' (repeatable)")
	fs.BoolVar(&version, "version", false, "print the version")
	fs.Usage = func() {
		fmt.Fprintln(errOut, "usage: firstload [flags] <url>")
		fmt.Fprintln(errOut, "")
		fmt.Fprintln(errOut, "Fetch a web page and save the HTML of the first response without following")
		fmt.Fprintln(errOut, "redirects. Use --follow to walk redirects and save the final page.")
		fmt.Fprintln(errOut, "")
		fmt.Fprintln(errOut, "options:")
		fs.PrintDefaults()
	}

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(out)
			fs.Usage()
			return 0
		}
		fmt.Fprintf(errOut, "firstload: %v\n", err)
		return 2
	}
	if version {
		fmt.Fprintf(out, "firstload %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return 0
	}
	if len(pos) != 1 {
		fs.Usage()
		return 2
	}
	if opt.maxSize <= 0 {
		fmt.Fprintln(errOut, "firstload: --max-size must be positive")
		return 2
	}
	if opt.follow && opt.maxRedirects == 0 {
		opt.maxRedirects = followRedirects
	}

	target, err := normalizeURL(pos[0])
	if err != nil {
		fmt.Fprintf(errOut, "firstload: %v\n", err)
		return 2
	}

	result, body, err := Fetch(context.Background(), target, opt)
	if err != nil {
		fmt.Fprintf(errOut, "firstload: %v\n", err)
		return 1
	}

	name := opt.out
	if name == "" {
		name = DefaultName(target)
	}
	if err := os.WriteFile(name, body, 0o644); err != nil {
		fmt.Fprintf(errOut, "firstload: %v\n", err)
		return 1
	}
	sum := sha256.Sum256(body)
	result.File = name
	result.Bytes = int64(len(body))
	result.SHA256 = hex.EncodeToString(sum[:])

	if opt.meta != "" {
		data, _ := json.MarshalIndent(result, "", "  ")
		data = append(data, '\n')
		if err := os.WriteFile(opt.meta, data, 0o644); err != nil {
			fmt.Fprintf(errOut, "firstload: %v\n", err)
			return 1
		}
	}

	if opt.json {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			fmt.Fprintf(errOut, "firstload: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(out, "saved %s (%d bytes, HTTP %d %s)\n", name, result.Bytes, result.Status, result.StatusText)
	fmt.Fprintf(out, "sha256 %s\n", result.SHA256)
	switch {
	case len(result.Redirects) > 0:
		fmt.Fprintf(out, "followed %d redirect(s), final URL %s\n", len(result.Redirects), result.FinalURL)
	case result.Location != "" && result.Status >= 300 && result.Status < 400:
		fmt.Fprintf(out, "redirect not followed: HTTP %d -> %s\n", result.Status, result.Location)
		fmt.Fprintf(out, "re-run with --follow or --max-redirects N to save the destination\n")
	default:
		fmt.Fprintf(out, "no redirect: saved the first response\n")
	}
	return 0
}

// Fetch performs the request chain and returns the result plus the body of the
// response that was saved.
func Fetch(ctx context.Context, target string, opt options) (*Result, []byte, error) {
	res := &Result{
		Tool:         "firstload",
		Version:      Version,
		RequestedURL: target,
		Redirects:    []Redirect{},
		CheckedAt:    time.Now().UTC(),
		UserAgent:    opt.userAgent,
		Proxy:        opt.proxy,
	}
	if res.UserAgent == "" {
		res.UserAgent = userAgent()
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	if opt.proxy != "" {
		pu, err := url.Parse(opt.proxy)
		if err != nil {
			return nil, nil, fmt.Errorf("bad --proxy: %w", err)
		}
		transport.Proxy = http.ProxyURL(pu)
	}
	if opt.insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit opt-in
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   opt.timeout,
		// Redirects are handled here so the chain can be recorded and stopped.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	started := time.Now()
	current := target
	hops := 0
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", res.UserAgent)
		req.Header.Set("Accept", acceptHeader)
		req.Header.Set("Accept-Language", acceptLanguage)
		if opt.cookie != "" {
			req.Header.Set("Cookie", opt.cookie)
		}
		for _, h := range opt.headers {
			name, value, ok := strings.Cut(h, ":")
			if !ok || strings.TrimSpace(name) == "" {
				return nil, nil, fmt.Errorf("bad header %q, want 'Name: value'", h)
			}
			req.Header.Add(strings.TrimSpace(name), strings.TrimSpace(value))
		}

		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}

		res.Status = resp.StatusCode
		res.StatusText = http.StatusText(resp.StatusCode)
		res.ContentType = resp.Header.Get("Content-Type")
		res.Headers = resp.Header.Clone()
		res.FinalURL = current

		if isRedirect(resp.StatusCode) {
			location := resp.Header.Get("Location")
			res.Location = location
			next := resolveReference(current, location)
			if next != "" && hops < opt.maxRedirects {
				res.Redirects = append(res.Redirects, Redirect{
					From: current, To: next, Status: resp.StatusCode, Location: location,
				})
				hops++
				resp.Body.Close()
				current = next
				continue
			}
		}

		body, readErr := readLimited(resp.Body, opt.maxSize)
		resp.Body.Close()
		if readErr != nil {
			return nil, nil, readErr
		}
		res.Followed = len(res.Redirects) > 0
		res.DurationMS = time.Since(started).Milliseconds()
		return res, body, nil
	}
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// resolveReference resolves a Location header against the current URL.
func resolveReference(base, location string) string {
	if location == "" {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	l, err := url.Parse(location)
	if err != nil {
		return ""
	}
	return b.ResolveReference(l).String()
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("response is larger than %d bytes (raise --max-size)", max)
	}
	return data, nil
}

// normalizeURL adds https:// when no scheme is given and rejects non-HTTP
// schemes.
func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("bad URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q (only http and https)", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("bad URL %q: no host", raw)
	}
	return u.String(), nil
}

// DefaultName builds an output filename from the URL: host, then path, with
// unsafe characters replaced. Query strings are dropped because they are long
// and often carry tokens.
func DefaultName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "page.html"
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	path := strings.Trim(u.EscapedPath(), "/")

	name := host
	if path != "" {
		name += "_" + strings.ReplaceAll(path, "/", "_")
	}
	name = sanitize(name)
	if name == "" {
		name = "page"
	}
	if len(name) > 100 {
		name = name[:100]
	}
	return name + ".html"
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "._-")
}

// parseInterspersed parses flags anywhere among positionals.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		value := ""
		hasValue := false
		if idx := strings.IndexByte(name, '='); idx >= 0 {
			value = name[idx+1:]
			name = name[:idx]
			hasValue = true
		}
		if name == "help" || name == "h" {
			return nil, flag.ErrHelp
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, fmt.Errorf("unknown flag -%s", name)
		}
		if hasValue {
			if err := fs.Set(name, value); err != nil {
				return nil, err
			}
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			if err := fs.Set(name, "true"); err != nil {
				return nil, err
			}
			continue
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("flag -%s needs a value", name)
		}
		i++
		if err := fs.Set(name, args[i]); err != nil {
			return nil, err
		}
	}
	return pos, nil
}
