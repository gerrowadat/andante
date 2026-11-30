// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gerrowadat/andante/api"
	"github.com/gerrowadat/andante/internal/api/gen"
	"github.com/gerrowadat/andante/internal/app"
	"github.com/gerrowadat/andante/internal/bootstrap"
	"github.com/gerrowadat/andante/internal/buildinfo"
	"github.com/gerrowadat/andante/internal/clientip"
	"github.com/gerrowadat/andante/internal/httpapi"
	"github.com/gerrowadat/andante/internal/logring"
	"github.com/gerrowadat/andante/internal/reads"
	"github.com/gerrowadat/andante/internal/replica"
	"github.com/gerrowadat/andante/internal/store"
	"github.com/gerrowadat/andante/internal/store/db"
	"github.com/gerrowadat/andante/internal/theme"
	"github.com/gerrowadat/andante/internal/throttle"
	"github.com/gerrowadat/andante/pkg/client"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	middleware "github.com/oapi-codegen/nethttp-middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"sigs.k8s.io/yaml"
)

// BasePath is where the API is mounted.
const BasePath = "/api/v1"

func init() {
	openapi3filter.RegisterBodyDecoder("text/x-opml", openapi3filter.PlainBodyDecoder)
}

// Options are what the API needs from the rest of the server.
type Options struct {
	Store     *store.Store
	Catalogue *replica.Client
	Sync      *replica.Syncer
	Reads     *reads.Service
	Clients   *clientip.Resolver
	// Looks limits how many sites one person can be looking at at once. It's shared
	// with the website. Nil makes one of its own.
	Looks *throttle.Running
	// AppMetrics counts refusals to add sources. It's shared with the website. Nil
	// registers its own.
	AppMetrics *app.Metrics
	// Misses holds up an address that keeps presenting API tokens that don't exist. Nil
	// makes one of its own.
	Misses   *throttle.Misses
	BaseURL  string
	Registry prometheus.Registerer
	Logger   *slog.Logger
	// ProbeTimeout bounds POST /probes. It outlasts --write-timeout on purpose.
	ProbeTimeout time.Duration
	// Bootstrap makes the first admin. Nil makes POST /bootstrap a 404.
	Bootstrap *bootstrap.Service
	// Logs is what GET /logs reads of the server's own log. Nil keeps nothing.
	Logs *logring.Ring
}

type handler struct {
	app       *app.App
	store     *store.Store
	catalogue *replica.Client
	sync      *replica.Syncer
	reads     *reads.Service
	clients   *clientip.Resolver
	misses    *throttle.Misses
	baseURL   string
	logger    *slog.Logger
	specJSON  []byte
	kit       *httpapi.Kit
	bootstrap *bootstrap.Service
}

// New returns the API. Mount it at BasePath.
func New(opts Options) (http.Handler, error) {
	specJSON, err := yaml.YAMLToJSON(api.OpenAPI)
	if err != nil {
		return nil, fmt.Errorf("convert API description to JSON: %w", err)
	}
	loader := openapi3.NewLoader()
	spec, err := loader.LoadFromData(api.OpenAPI)
	if err != nil {
		return nil, fmt.Errorf("load API description: %w", err)
	}
	if err := spec.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("validate API description: %w", err)
	}

	router, err := gorillamux.NewRouter(spec)
	if err != nil {
		return nil, fmt.Errorf("route API description: %w", err)
	}

	h := &handler{
		app:   &app.App{Store: opts.Store, Reads: opts.Reads, Catalogue: opts.Catalogue, Sync: opts.Sync, Logger: opts.Logger, LogRing: opts.Logs, Looks: opts.Looks, Metrics: opts.AppMetrics},
		store: opts.Store, catalogue: opts.Catalogue, sync: opts.Sync, reads: opts.Reads, clients: opts.Clients, misses: opts.Misses, baseURL: opts.BaseURL, logger: opts.Logger,
		specJSON: specJSON, bootstrap: opts.Bootstrap,
	}
	kit := &httpapi.Kit{
		Logger: opts.Logger, Router: router, Valid: h.authenticate,
		SlowRoutes: []string{"POST " + BasePath + "/probes", "POST " + BasePath + "/discoveries"}, ProbeTimeout: opts.ProbeTimeout,
	}
	h.kit = kit
	if h.misses == nil {
		h.misses = throttle.NewMisses(defaultMisses)
	}
	if h.app.Looks == nil {
		h.app.Looks = throttle.NewRunning(app.LooksEach)
	}
	if h.app.Metrics == nil {
		h.app.Metrics = app.NewMetrics(opts.Registry)
	}

	strict := gen.NewStrictHandlerWithOptions(h, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			httpapi.WriteProblem(w, httpapi.RequestProblem(err))
		},
		ResponseErrorHandlerFunc: kit.WriteError,
	})
	routes := gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseURL:     BasePath,
		BaseRouter:  http.NewServeMux(),
		Middlewares: []gen.MiddlewareFunc{kit.ExtendProbeDeadline, httpapi.RecordRoute},
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			httpapi.WriteProblem(w, httpapi.RequestProblem(err))
		},
	})

	validate := middleware.OapiRequestValidatorWithOptions(spec, &middleware.Options{
		Options:               openapi3filter.Options{AuthenticationFunc: kit.Authenticate},
		ErrorHandlerWithOpts:  kit.ValidationError,
		SilenceServersWarning: true,
	})

	requests := promauto.With(opts.Registry).NewCounterVec(prometheus.CounterOpts{
		Name: "andante_api_requests_total",
		Help: "Admin API requests, by route pattern and status.",
	}, []string{"route", "status"})

	return httpapi.WithRequestID(httpapi.CountRequests(requests, httpapi.LimitBody(kit.RecoverPanics(h.withActor(h.holdUpMisses(validate(routes))))))), nil
}

type (
	actorKey   struct{}
	addressKey struct{}
)

// withActor makes room in the context for who the request is for. The validator
// authenticates, and it can't change the request it passes on, so it fills this in.
func (h *handler) withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), actorKey{}, &store.Actor{})
		address := r.RemoteAddr
		if h.clients != nil {
			address = h.clients.IP(r)
		} else if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			address = host
		}
		ctx = context.WithValue(ctx, addressKey{}, address)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// defaultMisses is how many API tokens that don't exist an address may present an
// hour, when the server doesn't say.
const defaultMisses = 600

// holdUpMisses refuses a token from an address that keeps presenting ones that don't
// exist, before the lookup, which is the database's work it saves.
func (h *handler) holdUpMisses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			if wait := h.misses.Wait(addressOf(r.Context()), time.Now()); wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
				httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusTooManyRequests, httpapi.TypeBlank,
					"too many API tokens that don't exist from this address; wait and try again").Problem)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func addressOf(ctx context.Context) string {
	address, _ := ctx.Value(addressKey{}).(string)
	return address
}

func (h *handler) authenticate(ctx context.Context, token string) (bool, error) {
	actor, ok, err := h.store.AuthenticateAPIToken(ctx, token)
	if errors.Is(err, store.ErrNeedsTwoFactor) {
		return false, newProblem(http.StatusForbidden, httpapi.TypeForbidden,
			"two-factor is required here, and you haven't set it up; log in to the website to do that, and this token will work again")
	}
	if err == nil && !ok {
		h.misses.Missed(addressOf(ctx), time.Now())
	}
	if err != nil || !ok {
		return false, err
	}
	if slot, found := ctx.Value(actorKey{}).(*store.Actor); found {
		*slot = actor
	}
	return true, nil
}

// actorOf returns who the request is for. An operation without a token has a zero
// Actor, which can't reach anything.
func actorOf(ctx context.Context) store.Actor {
	if slot, found := ctx.Value(actorKey{}).(*store.Actor); found {
		return *slot
	}
	return store.Actor{}
}

// VisitGetSpecResponse sends the document as it is, with no round trip through
// a map to lose its key order.
type specResponse []byte

func (s specResponse) VisitGetSpecResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	_, err := w.Write(s)
	return err
}

func (h *handler) GetSpec(context.Context, gen.GetSpecRequestObject) (gen.GetSpecResponseObject, error) {
	return specResponse(h.specJSON), nil
}

func (h *handler) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	user, err := h.store.GetUser(ctx, actorOf(ctx).UserID)
	if err != nil {
		return nil, err
	}
	return gen.GetMe200JSONResponse(meToAPI(user)), nil
}

// meToAPI is a user as /me shows them, which is without how they came to have an account.
func meToAPI(user db.User) client.User {
	return client.User{ID: user.ID, Name: user.Name, Role: client.UserRole(user.Role), CreatedAt: user.CreatedAt, Theme: user.Theme}
}

func (h *handler) UpdateMe(ctx context.Context, r gen.UpdateMeRequestObject) (gen.UpdateMeResponseObject, error) {
	actor := actorOf(ctx)
	if r.Body.Theme == nil {
		user, err := h.store.GetUser(ctx, actor.UserID)
		if err != nil {
			return nil, err
		}
		return gen.UpdateMe200JSONResponse(meToAPI(user)), nil
	}
	name := *r.Body.Theme
	if name != "" {
		themes := theme.MustBuiltin()
		if _, ok := themes.Lookup(name); !ok {
			return nil, invalidRequest(fmt.Sprintf("there's no theme called %q; there's %s", name, strings.Join(themes.Names(), ", ")))
		}
	}
	user, err := h.store.SetUserTheme(ctx, actor, name)
	if err != nil {
		return nil, err
	}
	return gen.UpdateMe200JSONResponse(meToAPI(user)), nil
}

func (h *handler) GetVersion(context.Context, gen.GetVersionRequestObject) (gen.GetVersionResponseObject, error) {
	return gen.GetVersion200JSONResponse{
		Version: buildinfo.Version(), Commit: buildinfo.Commit(), Date: buildinfo.Date(),
	}, nil
}
