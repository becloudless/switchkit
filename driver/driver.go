// Registry, in-process transport and capability gate of the drivers.

package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"

	"github.com/becloudless/switchkit/client"
)

// Config says how to reach one switch. It is the only place where an address
// and credentials exist, the common API itself carries none.
type Config struct {
	// Address is the base URL of the switch web UI, e.g. http://192.168.88.1.
	Address  string
	Username string
	Password string
	// Board is the board id (the directory name under boards/). Empty = detect.
	Board string
	// HTTPClient, when set, is used for the requests to the switch.
	HTTPClient *http.Client
}

// Driver is the server side of the common API for one switch.
type Driver interface {
	client.StrictServerInterface
}

// Board registers a board with the driver registry.
type Board struct {
	// ID is the board id, the directory name under boards/.
	ID string
	// Detect reports whether the switch behind cfg is this board. It is only
	// used when Config.Board is empty and must not change anything.
	Detect func(ctx context.Context, cfg Config) (bool, error)
	// Open connects to the switch.
	Open func(ctx context.Context, cfg Config) (Driver, error)
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Board{}
)

// Register adds a board. Board packages call it from init.
func Register(b Board) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if b.ID == "" || b.Open == nil {
		panic("driver: Register needs an ID and an Open func")
	}
	if _, dup := registry[b.ID]; dup {
		panic("driver: board registered twice: " + b.ID)
	}
	registry[b.ID] = b
}

// Boards lists the registered board ids.
func Boards() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return ids()
}

// ids lists the board ids, sorted; the caller holds registryMu.
func ids() []string {
	out := make([]string, 0, len(registry))
	for id := range registry {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Open connects to the switch described by cfg, detecting its board when
// cfg.Board is empty.
func Open(ctx context.Context, cfg Config) (Driver, error) {
	registryMu.RLock()
	defer registryMu.RUnlock()

	if cfg.Board != "" {
		b, ok := registry[cfg.Board]
		if !ok {
			return nil, fmt.Errorf("driver: unknown board %q (known: %v)", cfg.Board, ids())
		}
		return b.Open(ctx, cfg)
	}

	var errs []error
	for _, id := range ids() {
		b := registry[id]
		if b.Detect == nil {
			continue
		}
		ok, err := b.Detect(ctx, cfg)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		if ok {
			return b.Open(ctx, cfg)
		}
	}
	return nil, fmt.Errorf("driver: no known board detected at %s: %w", cfg.Address, errors.Join(errs...))
}

// Handler serves the common API of d: JSON errors, and `501` for every
// operation whose feature d does not list in its capabilities.
func Handler(d Driver) http.Handler {
	g := &gate{d: d}
	strict := client.NewStrictHandlerWithOptions(d, []client.StrictMiddlewareFunc{g.middleware}, client.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, Invalid("", "%s", err.Error()))
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, asError(err))
		},
	})
	return client.HandlerWithOptions(strict, client.StdHTTPServerOptions{
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, Invalid("", "%s", err.Error()))
		},
	})
}

func writeError(w http.ResponseWriter, e *Error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(e.Problem())
}

// gate refuses the operations of features the driver does not have.
type gate struct {
	d    Driver
	once sync.Once
	have map[client.Feature]bool
	err  error
}

func (g *gate) features(ctx context.Context) (map[client.Feature]bool, error) {
	g.once.Do(func() {
		resp, err := g.d.GetCapabilities(ctx, client.GetCapabilitiesRequestObject{})
		if err != nil {
			g.err = err
			return
		}
		caps, ok := resp.(client.GetCapabilities200JSONResponse)
		if !ok {
			g.err = Device("the driver did not return its capabilities")
			return
		}
		g.have = map[client.Feature]bool{}
		for _, f := range caps.Features {
			g.have[f] = true
		}
	})
	return g.have, g.err
}

func (g *gate) middleware(next client.StrictHandlerFunc, operationID string) client.StrictHandlerFunc {
	feature, gated := client.OperationFeature[operationID]
	if !gated {
		return next
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		have, err := g.features(ctx)
		if err != nil {
			return nil, err
		}
		if !have[feature] {
			return nil, Unsupported("feature " + string(feature))
		}
		return next(ctx, w, r, request)
	}
}

// inProcess serves requests straight from a handler, without a network.
type inProcess struct{ h http.Handler }

func (t inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

// NewClient returns a common-API client that drives d in-process: the calls
// go through the generated client, the HTTP handler and the driver, with no
// socket in between.
func NewClient(d Driver) (*client.ClientWithResponses, error) {
	return client.NewClientWithResponses("http://switchkit.invalid", client.WithHTTPClient(&http.Client{Transport: inProcess{h: Handler(d)}}))
}

// Dial opens the switch described by cfg and returns an in-process client.
func Dial(ctx context.Context, cfg Config) (*client.ClientWithResponses, error) {
	d, err := Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return NewClient(d)
}
