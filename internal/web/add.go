// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gerrowadat/andante/internal/app"
	"github.com/gerrowadat/andante/internal/replica"
	"github.com/gerrowadat/andante/internal/store"
	"github.com/gerrowadat/andante/pkg/client"
)

const (
	// lookTimeout is how long working out a site can take. It asks a site for one page
	// every --crawl-interval, so it's minutes.
	lookTimeout = 10 * time.Minute
	// jobLife is how long an answer is kept for someone to come back to.
	jobLife = time.Hour
	// jobsEach is how many sites one person can be looking at at once.
	jobsEach = 3
	// keptEach is how many answers one person keeps. Past it, the oldest goes.
	keptEach = 10
	// stagesEach is the most steps a job keeps. A look takes a handful, so this is
	// only a bound on a catalogue that goes on.
	stagesEach = 50
	refreshSec = 3
	sampleShow = 5
)

// job is one look at a site. It lives in memory, because it's only useful for the
// next few minutes, and losing it on a restart only means looking again.
type job struct {
	id, address string
	owner       int64
	started     time.Time
	done        bool
	failed      string
	result      []client.Candidate
	// stages are the steps the look has started on, in words, the latest last.
	stages []string
	// changed is closed when the job changes, for a page waiting on it, and replaced
	// with a new one unless the job is done.
	changed chan struct{}
}

type jobs struct {
	mu   sync.Mutex
	byID map[string]*job
}

func newJobs() *jobs { return &jobs{byID: map[string]*job{}} }

// start makes a job, or refuses if this person has enough running already.
func (j *jobs) start(owner int64, address string, now time.Time) (*job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	running, kept := 0, 0
	var oldest *job
	for id, each := range j.byID {
		if now.Sub(each.started) > jobLife {
			delete(j.byID, id)
			continue
		}
		if each.owner != owner {
			continue
		}
		kept++
		if !each.done {
			running++
		} else if oldest == nil || each.started.Before(oldest.started) {
			oldest = each
		}
	}
	if running >= jobsEach {
		return nil, false
	}
	// Answers come back fast for a site that isn't there, so without this, one person
	// could fill the server's memory in the hour they're kept.
	if kept >= keptEach && oldest != nil {
		delete(j.byID, oldest.id)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	created := &job{id: hex.EncodeToString(b), address: address, owner: owner, started: now, changed: make(chan struct{})}
	j.byID[created.id] = created
	return created, true
}

// get returns a copy of someone's own job. Someone else's is as good as missing.
func (j *jobs) get(id string, owner int64) (job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	found, ok := j.byID[id]
	if !ok || found.owner != owner {
		return job{}, false
	}
	return *found, true
}

// stage records a step the look has started on.
func (j *jobs) stage(id, message string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	found, ok := j.byID[id]
	if !ok || found.done || len(found.stages) == stagesEach {
		return
	}
	// A new slice, so a copy someone already has keeps the stages it had.
	found.stages = append(found.stages[:len(found.stages):len(found.stages)], message)
	close(found.changed)
	found.changed = make(chan struct{})
}

func (j *jobs) finish(id string, result []client.Candidate, failed string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if found, ok := j.byID[id]; ok && !found.done {
		found.done, found.result, found.failed = true, result, failed
		close(found.changed)
	}
}

func (s *site) showAdd(w http.ResponseWriter, _ *http.Request, v visitor) {
	if !v.session.CanAddSources {
		s.show(w, v, http.StatusForbidden, addView, pageData{Title: "Add a site", Error: "Only an admin can add sites here."})
		return
	}
	s.show(w, v, http.StatusOK, addView, pageData{Title: "Add a site"})
}

func addressOf(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return raw, true
}

// startAdd looks at a site in the background, and sends the browser to a page that
// checks on it. With first set, the address is a first page to crawl from.
func (s *site) startAdd(w http.ResponseWriter, r *http.Request, v visitor) {
	address, ok := addressOf(r.PostForm.Get("url"))
	if !ok {
		s.show(w, v, http.StatusUnprocessableEntity, addView, pageData{Title: "Add a site", Error: "That isn't a web address."})
		return
	}
	end, err := s.opts.App.StartLook(r.Context(), v.actor)
	switch {
	case errors.Is(err, app.ErrCantAddSources):
		s.show(w, v, http.StatusForbidden, addView, pageData{Title: "Add a site", Error: "Only an admin can add sites here."})
		return
	case err != nil && !errors.Is(err, app.ErrLookingEnough):
		s.fail(w, err)
		return
	case err != nil:
		s.show(w, v, http.StatusTooManyRequests, addView, pageData{Title: "Add a site", Error: "You're looking at enough sites already. Wait for one to finish."})
		return
	}
	created, ok := s.jobs.start(v.actor.UserID, address, s.opts.Now())
	if !ok {
		end()
		s.show(w, v, http.StatusTooManyRequests, addView, pageData{Title: "Add a site", Error: "You're looking at enough sites already. Wait for one to finish."})
		return
	}
	first := r.PostForm.Get("first") == "1"
	go func() {
		defer end()
		s.look(created.id, address, first)
	}()
	http.Redirect(w, r, "/add/"+created.id, http.StatusSeeOther)
}

func (s *site) look(id, address string, first bool) {
	ctx, cancel := context.WithTimeout(context.Background(), lookTimeout)
	defer cancel()
	if !first {
		found, err := s.opts.App.Catalogue.DiscoverStages(ctx, client.DiscoveryRequest{URL: address}, func(st replica.Stage) {
			s.jobs.stage(id, st.Message)
		})
		if err != nil {
			s.jobs.finish(id, nil, didntWork(err))
			return
		}
		s.jobs.finish(id, found.Candidates, "")
		return
	}
	var config client.SourceConfig
	if err := config.FromCrawlConfig(client.CrawlConfig{Strategy: client.Crawl, StartURL: address}); err != nil {
		s.jobs.finish(id, nil, err.Error())
		return
	}
	limit := int32(sampleShow)
	s.jobs.stage(id, "Following the next links from "+address)
	probe, err := s.opts.App.Catalogue.Probe(ctx, client.ProbeRequest{Config: config, Limit: &limit})
	if err != nil {
		s.jobs.finish(id, nil, didntWork(err))
		return
	}
	title := address
	if u, err := url.Parse(address); err == nil {
		title = u.Host
	}
	s.jobs.finish(id, []client.Candidate{{
		Title: title, HomeURL: address, DefaultKind: client.Page, Config: config,
		Sample: probe.Entries, Warnings: probe.Warnings, DatedShare: probe.DatedShare,
	}}, "")
}

type candidateRow struct {
	Title, How, Kind string
	Existing         int64
	Similar          []int64
	Sample, Warnings []string
}

func how(c client.Candidate) string {
	strategy, err := c.Config.Discriminator()
	if err != nil {
		return "unknown"
	}
	return map[string]string{
		"feed": "from its feed", "feed-paged": "from its feed, page by page",
		"crawl": "page by page, by each page's next link", "numeric": "by numbered pages",
	}[strategy]
}

type foundData struct {
	ID, Address, Failed string
	Done                bool
	Candidates          []candidateRow
	// Stages are the steps so far, and Current the one under way.
	Stages  []string
	Current string
}

func foundOf(j job) foundData {
	data := foundData{ID: j.id, Address: j.address, Failed: j.failed, Done: j.done, Stages: j.stages}
	if n := len(j.stages); n > 0 && !j.done {
		data.Stages, data.Current = j.stages[:n-1], j.stages[n-1]
	}
	for _, c := range j.result {
		row := candidateRow{Title: c.Title, How: how(c), Kind: string(c.DefaultKind), Similar: c.SimilarSourceIds, Warnings: c.Warnings}
		if existing, err := c.ExistingSourceID.Get(); err == nil {
			row.Existing = existing
		}
		for i, e := range c.Sample {
			if i == sampleShow {
				break
			}
			title, _ := e.Title.Get()
			if title == "" {
				title = "Entry " + strconv.Itoa(entryNumber(int32(e.Seq)))
			}
			row.Sample = append(row.Sample, title)
		}
		data.Candidates = append(data.Candidates, row)
	}
	return data
}

func (s *site) found(w http.ResponseWriter, r *http.Request, v visitor) {
	j, ok := s.jobs.get(r.PathValue("job"), v.actor.UserID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p := pageData{Title: "Add " + j.address, Data: foundOf(j)}
	if !j.done {
		// For a browser without JavaScript, which doesn't follow the stream.
		p.Refresh = refreshSec
	}
	s.show(w, v, http.StatusOK, foundView, p)
}

// foundEvents streams what a look at a site finds, as it finds it: the same part of
// the page found shows, each time it changes, and then the signal to stop.
func (s *site) foundEvents(w http.ResponseWriter, r *http.Request, v visitor) {
	j, ok := s.jobs.get(r.PathValue("job"), v.actor.UserID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	stream, ok := s.openStream(w, r, v, "discovery", "done")
	if !ok {
		return
	}
	defer s.closeStream(stream, v)
	for {
		var b bytes.Buffer
		p := pageData{CSRF: csrfFor(v.raw), Data: foundOf(j)}
		if err := s.views[foundView].ExecuteTemplate(&b, "look", p); err != nil {
			s.opts.Logger.Warn("could not write a page", "error", err)
			return
		}
		if stream.send("", b.Bytes()) != nil {
			return
		}
		if j.done {
			_ = stream.send("done", nil)
			return
		}
		if !s.await(r, stream, j.changed, nil) {
			return
		}
		if j, ok = s.jobs.get(j.id, v.actor.UserID); !ok {
			return
		}
	}
}

// await waits for changed or wake, keeping the stream alive meanwhile. It's false when
// the stream should end: the browser left, the server is stopping, the session ended or a
// write failed.
func (s *site) await(r *http.Request, stream *eventStream, changed <-chan struct{}, wake <-chan time.Time) bool {
	for {
		select {
		case <-r.Context().Done():
			return false
		case <-s.opts.Stopping:
			return false
		case <-stream.beat.C:
			if stream.ping() != nil {
				return false
			}
		case <-changed:
			return true
		case <-wake:
			return true
		}
	}
}

func (s *site) addCandidate(w http.ResponseWriter, r *http.Request, v visitor) {
	j, ok := s.jobs.get(r.PathValue("job"), v.actor.UserID)
	n, err := strconv.Atoi(r.PathValue("n"))
	if !ok || !j.done || err != nil || n < 0 || n >= len(j.result) {
		http.NotFound(w, r)
		return
	}
	c := j.result[n]
	if existing, err := c.ExistingSourceID.Get(); err == nil {
		http.Redirect(w, r, "/sources/"+strconv.FormatInt(existing, 10), http.StatusSeeOther)
		return
	}
	created, err := s.opts.App.CreateSourceNamed(r.Context(), v.actor, replica.SourceCreate{SourceCreate: client.SourceCreate{
		Title: c.Title, HomeURL: c.HomeURL, DefaultKind: c.DefaultKind, Config: c.Config,
	}})
	var duplicate *app.ErrDuplicate
	if errors.As(err, &duplicate) {
		http.Redirect(w, r, "/sources/"+strconv.FormatInt(duplicate.SourceID, 10), http.StatusSeeOther)
		return
	}
	switch {
	case errors.Is(err, app.ErrCantAddSources):
		s.show(w, v, http.StatusForbidden, addView, pageData{Title: "Add a site", Error: "Only an admin can add sites here."})
		return
	case errors.Is(err, store.ErrSourceLimit):
		s.show(w, v, http.StatusTooManyRequests, addView, pageData{Title: "Add a site", Error: "You've added as many sites as you can today. Try again tomorrow."})
		return
	case err != nil:
		s.show(w, v, http.StatusUnprocessableEntity, addView, pageData{Title: "Add a site", Error: didntWork(err)})
		return
	}
	s.audit(r.Context(), v.session.Name, "source.added", created.Slug, s.client(r))
	http.Redirect(w, r, "/sources/"+strconv.FormatInt(created.ID, 10)+"/track", http.StatusSeeOther)
}
