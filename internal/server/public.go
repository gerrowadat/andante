// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gerrowadat/andante/internal/clientip"
	"github.com/gerrowadat/andante/internal/feed"
	"github.com/gerrowadat/andante/internal/reads"
	"github.com/gerrowadat/andante/internal/rootpath"
	"github.com/gerrowadat/andante/internal/schedule"
	"github.com/gerrowadat/andante/internal/store"
	"github.com/gerrowadat/andante/internal/store/db"
	"github.com/gerrowadat/andante/internal/throttle"
	"github.com/gerrowadat/andante/internal/web"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"golang.org/x/time/rate"
)

const (
	minMaxAge = time.Minute
	maxMaxAge = time.Hour

	// csrfWindow is how long a confirmation page stays usable: this window and
	// the one before it.
	csrfWindow = 10 * time.Minute

	maxFormBytes = 4 << 10

	labelNone    = "none"
	labelPage    = "page"
	labelControl = "control"
	labelUnknown = "unknown"
)

// pagePolicy is the Content-Security-Policy of the pages here: the website's
// stylesheets and the icons Pico draws as data: URLs, and nothing else.
const pagePolicy = "default-src 'none'; style-src 'self'; img-src data:; base-uri 'none'; frame-ancestors 'none'"

// feedPagePolicy is pagePolicy plus the website's script, for the feed page's copy
// buttons.
const feedPagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src data:; base-uri 'none'; frame-ancestors 'none'"

// feedPolicy is the Content-Security-Policy of a feed itself, which is never a page.
const feedPolicy = "default-src 'none'; sandbox"

// PublicOptions configure the public listener's feed routes.
type PublicOptions struct {
	Store       *store.Store
	Reads       *reads.Service
	BaseURL     string
	RatePerHour int // Requests a token may make.
	// Misses holds up an address that keeps presenting feed URLs that don't exist, and
	// Clients says what its address is. Nil Misses holds up nobody.
	Misses   *throttle.Misses
	Clients  *clientip.Resolver
	Registry prometheus.Registerer
	Logger   *slog.Logger
	Now      func() time.Time
}

// public serves feeds and the "next one now" control. A request here reads the
// index and never causes a crawl. The feed URL is the only credential, so an
// unknown or revoked token gets a 404, which does not confirm it ever existed.
type public struct {
	opts PublicOptions
	// styles are the website's stylesheets, for the pages a feed URL has.
	styles []string
	// script is the website's own script, which shows the feed page's copy buttons.
	script   string
	requests *prometheus.CounterVec
	render   prometheus.Histogram

	mu       sync.Mutex
	limiters map[int64]*rate.Limiter
}

// NewPublic returns the handler for the public listener.
func NewPublic(opts PublicOptions) http.Handler {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	factory := promauto.With(opts.Registry)
	root, _ := rootpath.FromBaseURL(opts.BaseURL) // Checked with the server's flags.
	styles := make([]string, len(web.Stylesheets))
	for i, s := range web.Stylesheets {
		styles[i] = root + "/" + s
	}
	p := &public{
		opts:     opts,
		styles:   styles,
		script:   root + "/static/site.js",
		limiters: make(map[int64]*rate.Limiter),
		requests: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "andante_feed_requests_total",
			Help: "Feed requests, by format, role and status.",
		}, []string{"format", "role", "status"}),
		render: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "andante_feed_render_duration_seconds",
			Help:    "How long rendering a feed took.",
			Buckets: prometheus.DefBuckets,
		}),
	}
	mux := http.NewServeMux()
	// ServeMux wildcards must be a whole path segment, so the three feed routes
	// are one, and the handler splits the token from the format.
	mux.HandleFunc("GET /f/{file}", p.serveFeed)
	mux.HandleFunc("GET /f/{token}/next", p.confirmNext)
	mux.HandleFunc("POST /f/{token}/next", p.releaseNext)
	return mux
}

func (p *public) count(format, role string, status int) {
	p.requests.WithLabelValues(format, role, strconv.Itoa(status)).Inc()
}

// served counts a request for a token that exists, and logs it with the read, so that
// an admin can see how a feed is being polled. The token's ID, never the token: that's
// the credential.
func (p *public) served(token db.FeedToken, format string, status int) {
	p.count(format, token.Role, status)
	p.opts.Logger.Info("feed request", "read", token.ReadID, "token_id", token.ID, "role", token.Role, "format", format, "status", status)
}

// allow applies a token's rate limit, and says how long to wait if it is used up.
func (p *public) allow(id int64, now time.Time) (bool, time.Duration) {
	p.mu.Lock()
	limiter, ok := p.limiters[id]
	if !ok {
		perHour := max(p.opts.RatePerHour, 1)
		limiter = rate.NewLimiter(rate.Limit(float64(perHour)/time.Hour.Seconds()), perHour)
		p.limiters[id] = limiter
	}
	p.mu.Unlock()

	reservation := limiter.ReserveN(now, 1)
	wait := reservation.DelayFrom(now)
	if wait > 0 {
		reservation.CancelAt(now)
		return false, wait
	}
	return true, 0
}

func (p *public) address(r *http.Request) string {
	if p.opts.Clients != nil {
		return p.opts.Clients.IP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// lookup finds a feed token. An address that keeps presenting tokens that don't exist
// is held up before the lookup, which is the database's work it saves. It answers the
// request itself unless it returns ok.
func (p *public) lookup(w http.ResponseWriter, r *http.Request, raw, label string) (db.FeedToken, bool) {
	if p.opts.Misses != nil {
		if wait := p.opts.Misses.Wait(p.address(r), p.opts.Now()); wait > 0 {
			p.count(label, labelNone, http.StatusTooManyRequests)
			tooMany(w, wait)
			return db.FeedToken{}, false
		}
	}
	token, err := p.opts.Store.LookupFeedToken(r.Context(), raw)
	if errors.Is(err, store.ErrNotFound) {
		if p.opts.Misses != nil {
			p.opts.Misses.Missed(p.address(r), p.opts.Now())
		}
		p.count(label, labelNone, http.StatusNotFound)
		http.NotFound(w, r)
		return db.FeedToken{}, false
	}
	if err != nil {
		p.fail(w, err)
		return db.FeedToken{}, false
	}
	return token, true
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
}

func (p *public) fail(w http.ResponseWriter, err error) {
	// Never the path or the token: both are the credential.
	p.opts.Logger.Error("serving a feed failed", "error", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

func (p *public) serveFeed(w http.ResponseWriter, r *http.Request) {
	raw, extension, found := cutLast(r.PathValue("file"), ".")
	format, known := feed.FormatFor(extension)
	label := labelUnknown
	if known {
		label = format.Name
	}
	if !found {
		p.feedPage(w, r, r.PathValue("file"))
		return
	}
	if !known {
		p.count(label, labelNone, http.StatusNotFound)
		http.NotFound(w, r)
		return
	}

	ctx := r.Context()
	token, ok := p.lookup(w, r, raw, label)
	if !ok {
		return
	}
	now := p.opts.Now()
	if ok, wait := p.allow(token.ID, now); !ok {
		p.served(token, label, http.StatusTooManyRequests)
		tooMany(w, wait)
		return
	}
	if err := p.opts.Store.TouchFeedToken(ctx, token.ID); err != nil {
		p.opts.Logger.Warn("could not record a token's use", "error", err)
	}

	read, err := p.opts.Store.GetRead(ctx, store.Holder, token.ReadID)
	if err != nil {
		p.fail(w, err)
		return
	}
	view, entries, err := p.opts.Reads.Released(ctx, read, feed.Window(read))
	if err != nil {
		p.fail(w, err)
		return
	}
	segment, err := p.opts.Store.LatestSegmentID(ctx, read.ID)
	if err != nil {
		p.fail(w, err)
		return
	}

	etag := feedETag(read.ID, view.Position, segment, token.Role, format.Name)
	w.Header().Set("ETag", etag)
	// A feed carries other people's HTML. Readers ignore these, and a browser that
	// opens the feed gets nothing it can run.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", feedPolicy)
	w.Header().Set("Cache-Control", cacheControl(view.NextRelease, now))
	if matches(r.Header.Get("If-None-Match"), etag) {
		p.served(token, label, http.StatusNotModified)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	source, err := p.opts.Store.GetSource(ctx, read.SourceID)
	if err != nil {
		p.fail(w, err)
		return
	}
	start := time.Now()
	built, err := feed.Build(feed.Input{
		Read: read, Source: source, Entries: entries, Role: token.Role, Token: raw, BaseURL: p.opts.BaseURL,
		Pace: schedule.Describe(view.Pacing),
	})
	if err != nil {
		p.fail(w, err)
		return
	}
	body, err := format.Render(built, feed.URL(p.opts.BaseURL, raw, format.Name))
	if err != nil {
		p.fail(w, err)
		return
	}
	p.render.Observe(time.Since(start).Seconds())
	p.served(token, label, http.StatusOK)
	w.Header().Set("Content-Type", format.ContentType)
	_, _ = w.Write(body)
}

func cutLast(s, separator string) (before, after string, found bool) {
	i := strings.LastIndex(s, separator)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(separator):], true
}

func feedETag(readID int64, position int, segment int64, role, format string) string {
	hash := sha256.Sum256(fmt.Appendf(nil, "%d|%d|%d|%s|%s", readID, position, segment, role, format))
	return `"` + hex.EncodeToString(hash[:16]) + `"`
}

func matches(header, etag string) bool {
	for candidate := range strings.SplitSeq(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == etag || candidate == "*" {
			return true
		}
	}
	return false
}

// cacheControl lets clients hold a feed until its next release, within limits.
func cacheControl(next *time.Time, now time.Time) string {
	age := maxMaxAge
	if next != nil {
		age = min(max(next.Sub(now), minMaxAge), maxMaxAge)
	}
	return "public, max-age=" + strconv.Itoa(int(age.Seconds()))
}

// csrfToken derives a form token from the feed token. A feed reader that prefetches
// the confirmation page learns nothing it did not already have, and the form
// cannot be posted from anywhere that does not know the feed URL.
func csrfToken(raw string, at time.Time) string {
	mac := hmac.New(sha256.New, []byte(raw))
	mac.Write(strconv.AppendInt([]byte("next:"), at.Unix()/int64(csrfWindow.Seconds()), 10))
	return hex.EncodeToString(mac.Sum(nil))
}

func validCSRF(raw, got string, now time.Time) bool {
	for _, at := range []time.Time{now, now.Add(-csrfWindow)} {
		if hmac.Equal([]byte(csrfToken(raw, at)), []byte(got)) {
			return true
		}
	}
	return false
}

var confirmPage = template.Must(template.New("next").Parse(`<!doctype html>
<html>
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Next one now?</title>
{{range .Styles}}<link rel="stylesheet" href="{{.}}">
{{end}}</head>
<body>
<main class="container narrow">
  <h1>{{.Title}}</h1>
  <p>Release the next entry now?</p>
  <form method="post"><input type="hidden" name="csrf" value="{{.CSRF}}"><button>Next one now</button></form>
</main>
</body>
</html>
`))

// ownerControls looks up the token behind a control. Only an owner has controls, so
// anyone else gets the same 404 as an unknown token.
func (p *public) ownerControls(w http.ResponseWriter, r *http.Request) (string, db.FeedToken, bool) {
	raw := r.PathValue("token")
	token, ok := p.lookup(w, r, raw, labelControl)
	if !ok {
		return "", db.FeedToken{}, false
	}
	if token.Role != feed.RoleOwner {
		http.NotFound(w, r)
		return "", db.FeedToken{}, false
	}
	if ok, wait := p.allow(token.ID, p.opts.Now()); !ok {
		tooMany(w, wait)
		return "", db.FeedToken{}, false
	}
	// This URL holds the token, and the page after it is someone else's site. That's
	// also why the policy has no form-action: browsers apply it to the redirect.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", pagePolicy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	return raw, token, true
}

func (p *public) confirmNext(w http.ResponseWriter, r *http.Request) {
	raw, token, ok := p.ownerControls(w, r)
	if !ok {
		return
	}
	read, err := p.opts.Store.GetRead(r.Context(), store.Holder, token.ReadID)
	if err != nil {
		p.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := confirmPage.Execute(w, map[string]any{"Title": read.Name, "CSRF": csrfToken(raw, p.opts.Now()), "Styles": p.styles}); err != nil {
		p.opts.Logger.Warn("could not write the confirmation page", "error", err)
	}
}

var feedPage = template.Must(template.New("feed").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}}</title>
<link rel="alternate" type="application/atom+xml" title="Atom" href="{{.Atom}}">
<link rel="alternate" type="application/rss+xml" title="RSS" href="{{.RSS}}">
<link rel="alternate" type="application/feed+json" title="JSON Feed" href="{{.JSON}}">
{{range .Styles}}<link rel="stylesheet" href="{{.}}">
{{end}}<script defer src="{{.Script}}"></script>
</head>
<body>
<main class="container narrow">
  <h1>{{.Title}}</h1>
  <div id="status" aria-live="polite"></div>
  <p>A paced replay of {{if .Home}}<a href="{{.Home}}" rel="noreferrer">{{.Source}}</a>{{else}}{{.Source}}{{end}}, read as {{.Read}}. This isn't the publisher's own feed.</p>
  <dl>
    <dt>Pace</dt><dd>{{.Pace}}</dd>
    <dt>So far</dt><dd>{{.Released}} of {{.Indexed}} released{{if .Paused}}, paused{{end}}</dd>
    {{with .Next}}<dt>Next</dt><dd><time datetime="{{.Machine}}">{{.Human}}</time></dd>{{end}}
  </dl>
  <h2>Subscribe</h2>
  <p>Paste one of these into a feed reader or podcast app. Treat them like a password: anyone with one can read this.</p>
  <ul>
    <li><a href="{{.Atom}}">Atom</a> <button type="button" class="copy secondary outline" data-copy="{{.Atom}}" hidden>Copy</button></li>
    <li><a href="{{.RSS}}">RSS</a>, for podcast apps <button type="button" class="copy secondary outline" data-copy="{{.RSS}}" hidden>Copy</button></li>
    <li><a href="{{.JSON}}">JSON Feed</a> <button type="button" class="copy secondary outline" data-copy="{{.JSON}}" hidden>Copy</button></li>
  </ul>
  {{with .NextNow}}<p><a href="{{.}}">Release the next one now</a></p>{{end}}
</main>
</body>
</html>
`))

type when struct{ Machine, Human string }

// feedPage is what someone with a feed URL sees in a browser. It shows only what the
// feed itself would tell them: the source, the pace and how far along the read is.
func (p *public) feedPage(w http.ResponseWriter, r *http.Request, raw string) {
	ctx := r.Context()
	token, ok := p.lookup(w, r, raw, labelPage)
	if !ok {
		return
	}
	if ok, wait := p.allow(token.ID, p.opts.Now()); !ok {
		p.served(token, labelPage, http.StatusTooManyRequests)
		tooMany(w, wait)
		return
	}
	read, err := p.opts.Store.GetRead(ctx, store.Holder, token.ReadID)
	if err != nil {
		p.fail(w, err)
		return
	}
	view, _, err := p.opts.Reads.Released(ctx, read, 0)
	if err != nil {
		p.fail(w, err)
		return
	}
	source, err := p.opts.Store.GetSource(ctx, read.SourceID)
	if err != nil {
		p.fail(w, err)
		return
	}
	start := int(read.StartSeq)
	data := map[string]any{
		"Title": source.Title + " — " + read.Name, "Source": source.Title, "Read": read.Name,
		"Pace": schedule.Describe(view.Pacing), "Paused": view.State == "paused",
		"Released": max(view.Position-start+1, 0), "Indexed": 0,
		"Atom": feed.URL(p.opts.BaseURL, raw, "atom"), "RSS": feed.URL(p.opts.BaseURL, raw, "rss"),
		"JSON": feed.URL(p.opts.BaseURL, raw, "json"), "Styles": p.styles, "Script": p.script,
	}
	if view.IndexEnd != nil {
		data["Indexed"] = max(*view.IndexEnd-start+1, 0)
	}
	if webURL(source.HomeUrl) {
		data["Home"] = source.HomeUrl
	}
	if view.NextRelease != nil {
		at := view.NextRelease.UTC()
		data["Next"] = when{Machine: at.Format(time.RFC3339), Human: at.Format("Monday 2 January 2006, 15:04 UTC")}
	}
	if token.Role == feed.RoleOwner {
		data["NextNow"] = strings.TrimRight(p.opts.BaseURL, "/") + "/f/" + raw + "/next"
	}

	// The URL is the credential, and the links on the page lead to other people's sites.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", feedPagePolicy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	p.served(token, labelPage, http.StatusOK)
	if err := feedPage.Execute(w, data); err != nil {
		p.opts.Logger.Warn("could not write the feed page", "error", err)
	}
}

// releaseNext is a POST, after a page that asks, because feed readers and link
// previewers fetch GET links on their own.
func (p *public) releaseNext(w http.ResponseWriter, r *http.Request) {
	raw, token, ok := p.ownerControls(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil || !validCSRF(raw, r.PostForm.Get("csrf"), p.opts.Now()) {
		http.Error(w, "this page has expired; go back and try again", http.StatusForbidden)
		return
	}

	ctx := r.Context()
	p.opts.Logger.Info("feed control", "read", token.ReadID, "token_id", token.ID, "control", "next")
	_, err := p.opts.Reads.Adjust(ctx, store.Holder, token.ReadID, schedule.Skip{Count: 1})
	if errors.Is(err, schedule.ErrNothingToSkip) {
		http.Error(w, "there is no next entry yet", http.StatusConflict)
		return
	}
	if err != nil {
		p.fail(w, err)
		return
	}
	target, err := p.released(ctx, token.ReadID)
	if err != nil {
		p.fail(w, err)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// released returns where to send someone after a release: the entry's original
// page, or the source's home page if it has none.
func (p *public) released(ctx context.Context, readID int64) (string, error) {
	read, err := p.opts.Store.GetRead(ctx, store.Holder, readID)
	if err != nil {
		return "", err
	}
	source, err := p.opts.Store.GetSource(ctx, read.SourceID)
	if err != nil {
		return "", err
	}
	_, entries, err := p.opts.Reads.Released(ctx, read, 1)
	if err != nil {
		return "", err
	}
	if len(entries) > 0 && entries[0].Entry.Url != nil && webURL(*entries[0].Entry.Url) {
		return *entries[0].Entry.Url, nil
	}
	return source.HomeUrl, nil
}

// webURL keeps a redirect to the web. Entry URLs come from other people's pages.
func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}
