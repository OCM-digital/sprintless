package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/devbox"
)

// What the website in a preview is told it is asked at: its own machine, on
// the port it was told to listen on. It runs as it does while it is
// developed, and many a local server only answers to its own address.
const previewLocal = "localhost:3000"

// The path, under a preview's own name, that starts a preview again that
// failed.
const previewAgain = "/-/sprintless/start-again"

// How the server asks the previews, which run on this machine.
var previewTransport = &http.Transport{
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	DisableCompression:    true,
	MaxIdleConnsPerHost:   16,
	IdleConnTimeout:       30 * time.Second,
	ResponseHeaderTimeout: 5 * time.Minute,
}

// showChange answers a request that came in under the name of a change's
// preview with what the change's website answers. While the website is not
// there, a page says why and what happens next.
func (c *coderServer) showChange(w http.ResponseWriter, r *http.Request, project, item string) {
	previews := c.opts.Previews
	if r.Method == "POST" && r.URL.Path == previewAgain {
		previews.Restart(project, item)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	title, ok := item, false
	for _, want := range c.store.Previews() {
		if want.Project == project && want.Item == item {
			title, ok = want.Title, true
		}
	}
	var status devbox.PreviewStatus
	if ok {
		// Someone is looking: it stays awake, and is woken when it sleeps.
		previews.Touch(project, item)
		status = previews.Status(project, item)
	}
	starting := func(w http.ResponseWriter, r *http.Request, doing string) {
		if doing == "" {
			doing = "Its website does not answer yet."
		}
		previewPage(w, r, fmt.Sprintf("“%s” is being started", title), doing, "", true, false)
	}
	switch {
	case !ok:
		previewPage(w, r, "There is nothing to show here any more", "The change is merged or taken back, and its preview with it.", "", false, false)
		return
	case status.State == devbox.PreviewFailed:
		previewPage(w, r, fmt.Sprintf("“%s” could not be started", title), status.Problem, status.Log, false, true)
		return
	case status.Address == "":
		starting(w, r, status.Doing)
		return
	}
	origin := scheme(r) + "://" + r.Host
	proxy := &httputil.ReverseProxy{
		Transport:     previewTransport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", status.Address
			// The website sees a request to itself, from itself.
			pr.Out.Host = previewLocal
			for _, name := range []string{"Origin", "Referer"} {
				if v := pr.In.Header.Get(name); v != "" {
					pr.Out.Header.Set(name, strings.Replace(v, origin, "http://"+previewLocal, 1))
				}
			}
		},
		ModifyResponse: func(res *http.Response) error {
			// Where it points at itself, it is put back to where it is seen.
			if to := res.Header.Get("Location"); to != "" {
				res.Header.Set("Location", strings.Replace(to, "http://"+previewLocal, origin, 1))
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // the browser went away
			}
			now := previews.Status(project, item)
			if now.State == devbox.PreviewRunning {
				previewPage(w, r, fmt.Sprintf("“%s” does not answer right now", title), "Its website answered a moment ago.", "", true, false)
				return
			}
			starting(w, r, now.Doing)
		},
	}
	proxy.ServeHTTP(w, r)
}

// previewPage is shown in place of a preview's website while there is none
// to show. With again it asks again by itself, so the website comes when it
// is there; with restart it offers to start the preview again.
func previewPage(w http.ResponseWriter, r *http.Request, heading, text, log string, again, restart bool) {
	if r.Method != "GET" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, heading+". "+text, http.StatusBadGateway)
		return
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`)
	if again {
		b.WriteString(`<meta http-equiv="refresh" content="3">`)
	}
	b.WriteString(`<title>Sprintless preview</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f4f2ed;color:#1a1b1d;font:15px/1.5 system-ui,sans-serif}
div{max-width:44rem;padding:1.5rem;text-align:center}b{display:block;font-size:1.05rem;margin-bottom:.4rem}span{color:#6b6f75}
pre{text-align:left;background:#1a1b1d;color:#e8e6e1;padding:1rem;border-radius:8px;overflow:auto;max-height:50vh;font:12px/1.5 ui-monospace,monospace;white-space:pre-wrap}
button{margin-top:1rem;font:inherit;padding:.5rem 1rem;border-radius:8px;border:1px solid #1a1b1d;background:#1a1b1d;color:#fff;cursor:pointer}</style>
<div><b>`)
	b.WriteString(htmlEscape(heading) + `</b><span>` + htmlEscape(text))
	if again {
		b.WriteString(`<br>This page tries again by itself.`)
	}
	b.WriteString(`</span>`)
	if log != "" {
		b.WriteString(`<pre>` + htmlEscape(log) + `</pre>`)
	}
	if restart {
		b.WriteString(`<span><br>A new commit on the change starts it again by itself.</span><form method="post" action="` + previewAgain + `"><button>Start it again</button></form>`)
	}
	b.WriteString(`</div>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadGateway)
	w.Write([]byte(b.String()))
}
