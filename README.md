# Firstload

**Save the first response of a web page as HTML, without following redirects.**

A profile page can load, and then bounce you to a sign-in page. Ordinary
downloaders follow the bounce and save the login page instead. Firstload makes
one request, stops at the first response, and writes that HTML to a file.

```sh
firstload https://ok.ru/sp1ritfyre
# saved ok.ru_sp1ritfyre.html (320475 bytes, HTTP 200 OK)
# sha256 36f2e78e...
# no redirect: saved the first response
```

## Contributions

Pull requests are welcome. Direct pushes to `main` are disabled; fork the repository or
open a pull request from a branch.

## Install

```sh
go install github.com/subsll/firstload/cmd/firstload@latest
```

Or build from source:

```sh
git clone https://github.com/subsll/firstload.git
cd firstload
go test ./...
make build
./dist/firstload --version
```

## Usage

```sh
# Save the first response. File name comes from the URL.
firstload https://ok.ru/sp1ritfyre
# -> ok.ru_sp1ritfyre.html

# Choose the output file.
firstload -o profile.html https://ok.ru/sp1ritfyre

# Follow redirects and save where they land.
firstload --follow http://github.com

# Follow at most two hops.
firstload --max-redirects 2 https://example.com/old

# Page and metadata in one run, metadata as JSON on stdout.
firstload --json --meta page.json -o page.html https://example.com/

# Extra headers and a cookie.
firstload -H 'Accept-Language: nl' --cookie 'session=abc' https://example.com/
```

## Flags

```text
-o, --out <path>       write the response body to this file (default: a name from the URL)
    --meta <path>      write the result metadata as JSON
    --json             print the result metadata as JSON instead of a summary
    --max-redirects N  follow up to N redirects (default 0: save the first response)
    --follow           follow redirects (up to 10) and save the final page
    --timeout <dur>    timeout for the whole request (default 1m)
    --max-size <n>     maximum response size in bytes (default 64 MiB)
    --user-agent <ua>  User-Agent header (default: a desktop browser string)
    --cookie <value>   Cookie header value
    --proxy <url>      proxy URL, e.g. socks5://127.0.0.1:9050 (default: environment)
    --insecure         do not verify the TLS certificate
-H, --header <h>       extra request header 'Name: value' (repeatable)
    --version          print the version
```

## What it does and does not do

- It sends **one GET per hop** with a browser-like `User-Agent` and `Accept`
  headers. It does not execute JavaScript.
- With the default `--max-redirects 0`, a 3xx response is saved **as it came
  back**. Usually that body is empty or a tiny link page; the metadata records
  the `Location` and the target so you can decide whether to follow.
- A page that loads and then redirects **from JavaScript** returns 200, so the
  content is saved in full. This is the case the tool was built for.
- It saves the response body only. Images, scripts, CSS and frames are not
  fetched; open the saved file or use a browser capture for a rendered page.
- Redirects are followed manually so the chain can be recorded and stopped at a
  fixed number of hops.

## Result metadata

With `--json` or `--meta`, the result is a JSON object:

```json
{
  "tool": "firstload",
  "version": "0.1.0",
  "requested_url": "https://ok.ru/sp1ritfyre",
  "final_url": "https://ok.ru/sp1ritfyre",
  "status": 200,
  "status_text": "OK",
  "content_type": "text/html; charset=utf-8",
  "redirects": [],
  "followed_redirects": false,
  "bytes": 320475,
  "sha256": "36f2e78e...",
  "file": "ok.ru_sp1ritfyre.html",
  "checked_at": "2026-12-31T12:00:00Z",
  "duration_ms": 812,
  "headers": {"content-type": ["text/html; charset=utf-8"]}
}
```

`redirects` records every hop that was followed. When a redirect is present but
not followed, `location` holds the next target and `status` is the 3xx code.

## Notes

- **Tor and proxies:** `--proxy socks5://host:port` is honoured, and so are the
  usual `HTTP_PROXY`/`HTTPS_PROXY` environment variables. In the Lumen VM the
  wrapper passes the Tor port automatically.
- **Large pages:** raise `--max-size` if a page is bigger than 64 MiB. The
  request fails rather than saving a truncated file.
- **TLS errors:** `--insecure` skips verification for hosts with broken
  certificates. Keep the downloaded file and the connection details together if
  the certificate matters.
- **Evidence:** the saved file and the metadata (status, headers, redirect chain,
  SHA-256) are what an investigator needs to show what was collected and when.

## License

MIT — see [LICENSE](LICENSE).
