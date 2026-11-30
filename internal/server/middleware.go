// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package server

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/gerrowadat/andante/internal/clientip"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// forwardWarningGap is how often the warning about an untrusted proxy is logged. Every
// request would say the same thing.
const forwardWarningGap = time.Hour

// watchForwarding counts and logs requests that a proxy forwarded without being
// named in --trusted-proxies. They mean every login looks like it comes from the
// proxy, so one person's wrong guesses throttle everyone.
func watchForwarding(clients *clientip.Resolver, reg prometheus.Registerer, logger *slog.Logger, next http.Handler) http.Handler {
	untrusted := promauto.With(reg).NewCounter(prometheus.CounterOpts{
		Name: "andante_untrusted_forwarded_requests_total",
		Help: "Requests with X-Forwarded-For or Forwarded from a peer not in --trusted-proxies.",
	})
	var (
		mu   sync.Mutex
		last time.Time
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if peer, ok := clients.UntrustedForward(r); ok {
			untrusted.Inc()
			mu.Lock()
			due := time.Since(last) >= forwardWarningGap
			if due {
				last = time.Now()
			}
			mu.Unlock()
			if due {
				logger.Warn("a request was forwarded by a proxy that isn't trusted, so its X-Forwarded-For is ignored and "+
					"every request through it looks like it comes from the proxy; if it's yours, add it to --trusted-proxies",
					"peer", peer)
			}
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the connection, which is how a slow
// handler extends its write deadline.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// logRequests logs each request by its route pattern, never its path: public
// paths contain feed tokens, which must not reach the logs.
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("request",
			"method", r.Method,
			"route", r.Pattern,
			"status", rec.status,
			"duration", time.Since(start),
		)
	})
}

func recoverPanics(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler { //nolint:errorlint // recover returns the value itself.
				panic(v)
			}
			logger.Error("panic serving request", "route", r.Pattern, "panic", v, "stack", string(debug.Stack()))
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
