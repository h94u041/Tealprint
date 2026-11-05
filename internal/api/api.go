// Package api is the core's only entry point: a local HTTP + JSON API (/v1)
// with SSE for incremental updates. Every client has its own identity token;
// the engine marks each change with the caller's actor (spec 3.1). Routes are
// scoped by project (spec 3.5). Other modules add their routes through Handle,
// so the API does not depend on them.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/portable"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// ProjectInfo is what clients see of a project.
type ProjectInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Root     string `json:"root"`
	SelfHost bool   `json:"selfHost,omitempty"`
}

// Runtime is an opened project as the API needs it.
type Runtime struct {
	Engine *engine.Engine
	Types  *types.Registry
}

// Projects is implemented by the core's project manager.
type Projects interface {
	List() []ProjectInfo
	Create(ctx context.Context, name, root string) (ProjectInfo, error)
	Runtime(ctx context.Context, id string) (Runtime, error)
}

// Access says who may call a route.
type Access int

const (
	// AnyClient: any valid token.
	AnyClient Access = iota
	// UserOnly: only the user (the desktop app).
	UserOnly
	// ProjectScoped: the route has {pid}; builder tokens must belong to that project.
	ProjectScoped
	// ProjectUserOnly: project route that only the user may call.
	ProjectUserOnly
	// Public: no token. Only for what any local program may ask, and the
	// request must carry the X-TealPrint header: a web page cannot send it
	// without a CORS preflight, which other origins fail.
	Public
	// Callback: a browser coming back from a sign-in page (no token, no
	// header can be sent). The handler must check a one-time state itself.
	Callback
)

type client struct {
	actor   string
	project string // empty: every project (the user)
}

// Server serves the API.
type Server struct {
	projects Projects
	mux      *http.ServeMux

	mu     sync.RWMutex
	tokens map[string]client

	// What the screens draw when it is not simply what the events say (blocks
	// are worked out from tig, spec 32). Set before serving; nil: the events.
	skeletonOf func(*http.Request, projection.Skeleton) projection.Skeleton
	nodeOf     func(r *http.Request, id string) (projection.NodeDetail, bool)
}

// SetPicture says how the skeleton and a node are worked out.
func (s *Server) SetPicture(skeleton func(*http.Request, projection.Skeleton) projection.Skeleton, node func(r *http.Request, id string) (projection.NodeDetail, bool)) {
	s.skeletonOf, s.nodeOf = skeleton, node
}

// New returns a server where userToken identifies the user (the desktop app).
func New(projects Projects, userToken string) *Server {
	s := &Server{projects: projects, mux: http.NewServeMux(), tokens: map[string]client{userToken: {actor: events.ActorUser}}}
	s.mux.HandleFunc("GET /v1/health", s.health)
	s.Handle("GET /v1/projects", AnyClient, s.listProjects)
	s.Handle("POST /v1/projects", UserOnly, s.createProject)
	s.Handle("GET /v1/projects/{pid}/skeleton", ProjectScoped, s.skeleton)
	s.Handle("GET /v1/projects/{pid}/nodes/{id}", ProjectScoped, s.node)
	s.Handle("GET /v1/projects/{pid}/types", ProjectScoped, s.types)
	s.Handle("POST /v1/projects/{pid}/commands", ProjectScoped, s.commands)
	s.Handle("GET /v1/projects/{pid}/stream", ProjectScoped, s.stream)
	s.Handle("GET /v1/projects/{pid}/verify", ProjectScoped, s.verify)
	s.Handle("GET /v1/projects/{pid}/export", ProjectUserOnly, s.export)
	s.Handle("POST /v1/projects/{pid}/import", ProjectUserOnly, s.importDoc)
	s.Handle("POST /v1/projects/{pid}/clients", ProjectUserOnly, s.newClient)
	return s
}

// NewToken returns a random 256-bit token.
func NewToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// IssueToken creates an identity token for actor, limited to one project.
func (s *Server) IssueToken(actor, projectID string) string {
	tok := NewToken()
	s.mu.Lock()
	s.tokens[tok] = client{actor: actor, project: projectID}
	s.mu.Unlock()
	return tok
}

// RevokeToken removes a token.
func (s *Server) RevokeToken(tok string) {
	s.mu.Lock()
	delete(s.tokens, tok)
	s.mu.Unlock()
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler { return s.mux }

type ctxKey int

const (
	actorKey ctxKey = iota
	runtimeKey
)

// TokenOf returns the token a request was made with (after the token check).
func TokenOf(r *http.Request) string {
	const prefix = "Bearer "
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, prefix) {
		return h[len(prefix):]
	}
	return ""
}

// ActorOf returns the authenticated actor of a request.
func ActorOf(r *http.Request) string { v, _ := r.Context().Value(actorKey).(string); return v }

// RuntimeOf returns the project of a project-scoped request.
func RuntimeOf(r *http.Request) Runtime { v, _ := r.Context().Value(runtimeKey).(Runtime); return v }

// Handle registers a route with an access rule. Project-scoped routes get the
// opened project in the request context (RuntimeOf).
func (s *Server) Handle(pattern string, access Access, h http.HandlerFunc) {
	s.mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if access == Callback {
			h(w, r)
			return
		}
		if access == Public {
			if r.Header.Get("X-TealPrint") == "" {
				WriteError(w, http.StatusForbidden, errors.New("missing X-TealPrint header"))
				return
			}
			h(w, r)
			return
		}
		c, ok := s.lookup(r)
		if !ok {
			WriteError(w, http.StatusUnauthorized, errors.New("missing or unknown token"))
			return
		}
		if (access == UserOnly || access == ProjectUserOnly) && c.actor != events.ActorUser {
			WriteError(w, http.StatusForbidden, errors.New("only the user may do this"))
			return
		}
		ctx := context.WithValue(r.Context(), actorKey, c.actor)
		if access == ProjectScoped || access == ProjectUserOnly {
			pid := r.PathValue("pid")
			if c.project != "" && c.project != pid {
				WriteError(w, http.StatusForbidden, errors.New("this token belongs to another project"))
				return
			}
			rt, err := s.projects.Runtime(ctx, pid)
			if err != nil {
				WriteError(w, http.StatusNotFound, err)
				return
			}
			ctx = context.WithValue(ctx, runtimeKey, rt)
		}
		ctx = context.WithValue(ctx, clientKey{}, c)
		if !utf8Body(w, r) {
			return
		}
		h(w, r.WithContext(ctx))
	}))
}

// MaxBody is the largest request body any route accepts (an import).
const MaxBody = 512 << 20

// utf8Body rejects a body that is not valid UTF-8. encoding/json would quietly
// turn such bytes into U+FFFD, and garbled text written to the append-only log
// could never be fixed. A Windows command line in a legacy code page is the
// usual source.
func utf8Body(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		code := http.StatusBadRequest
		if errors.As(err, new(*http.MaxBytesError)) {
			code = http.StatusRequestEntityTooLarge
		}
		WriteError(w, code, err)
		return false
	}
	if !utf8.Valid(body) {
		WriteError(w, http.StatusBadRequest, errors.New("the request body is not valid UTF-8"))
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

type clientKey struct{}

func clientOf(r *http.Request) client { v, _ := r.Context().Value(clientKey{}).(client); return v }

func (s *Server) lookup(r *http.Request) (client, bool) {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(prefix) || h[:len(prefix)] != prefix {
		return client{}, false
	}
	given := []byte(h[len(prefix):])
	s.mu.RLock()
	defer s.mu.RUnlock()
	for tok, c := range s.tokens {
		if subtle.ConstantTimeCompare(given, []byte(tok)) == 1 {
			return c, true
		}
	}
	return client{}, false
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	c := clientOf(r)
	out := []ProjectInfo{}
	for _, p := range s.projects.List() {
		if c.project == "" || c.project == p.ID {
			out = append(out, p)
		}
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Root string `json:"root"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.projects.Create(r.Context(), req.Name, req.Root)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) skeleton(w http.ResponseWriter, r *http.Request) {
	sk := RuntimeOf(r).Engine.Projection().Skeleton()
	if s.skeletonOf != nil {
		sk = s.skeletonOf(r, sk)
	}
	WriteJSON(w, http.StatusOK, sk)
}

func (s *Server) node(w http.ResponseWriter, r *http.Request) {
	if s.nodeOf != nil {
		if d, ok := s.nodeOf(r, r.PathValue("id")); ok {
			WriteJSON(w, http.StatusOK, d)
			return
		}
	}
	d, ok := RuntimeOf(r).Engine.Projection().Detail(r.PathValue("id"))
	if !ok {
		WriteError(w, http.StatusNotFound, errors.New("node not found"))
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

func (s *Server) types(w http.ResponseWriter, r *http.Request) {
	nodes, edges := RuntimeOf(r).Types.List()
	WriteJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "edges": edges})
}

func (s *Server) commands(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Commands []engine.Command `json:"commands"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	evs, err := RuntimeOf(r).Engine.Execute(r.Context(), ActorOf(r), req.Commands)
	switch {
	case errors.Is(err, engine.ErrConflict):
		WriteError(w, http.StatusConflict, err)
		return
	case errors.Is(err, engine.ErrForbidden):
		WriteError(w, http.StatusForbidden, err)
		return
	case err != nil && evs == nil:
		WriteError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		WriteError(w, http.StatusInternalServerError, err)
		return
	}
	type ack struct {
		Seq  int64  `json:"seq"`
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	acks := make([]ack, len(evs))
	for i, e := range evs {
		acks[i] = ack{e.Seq, e.ID, e.Type}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"seq": evs[len(evs)-1].Seq, "events": acks})
}

// stream sends every event after ?after= (or Last-Event-ID) and then keeps the
// connection open, pushing new events as they are applied.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	en := RuntimeOf(r).Engine
	last := int64(0)
	for _, v := range []string{r.URL.Query().Get("after"), r.Header.Get("Last-Event-ID")} {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > last {
			last = n
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx := r.Context()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		// Take the wake channel before reading so no event slips between the two.
		changed := en.Changed()
		err := en.Log().Read(ctx, last, func(e events.Event) error {
			data, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Type, data); err != nil {
				return err
			}
			last = e.Seq
			return nil
		})
		if err != nil {
			return
		}
		flusher.Flush()
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	n, err := events.Verify(r.Context(), RuntimeOf(r).Engine.Log())
	if err != nil {
		WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "verified": n, "error": err.Error()})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "verified": n})
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	doc, err := portable.Export(r.Context(), RuntimeOf(r).Engine.Log())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="tealprint-export.json"`)
	WriteJSON(w, http.StatusOK, doc)
}

// importDoc only works on an empty project; the core must be restarted afterwards
// so the projection is rebuilt from the imported log.
func (s *Server) importDoc(w http.ResponseWriter, r *http.Request) {
	var doc portable.Document
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<20)).Decode(&doc); err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	en := RuntimeOf(r).Engine
	if en.Projection().Seq() != 0 {
		WriteError(w, http.StatusConflict, errors.New("import needs an empty project"))
		return
	}
	n, err := portable.Import(r.Context(), en.Log(), doc)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"imported": n, "restartRequired": true})
}

// newClient issues an identity token for another actor, limited to this project.
func (s *Server) newClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, err)
		return
	}
	switch req.Actor {
	case events.ActorClaudeCode, events.ActorAgent, events.ActorTealPrint:
	default:
		WriteError(w, http.StatusBadRequest, fmt.Errorf("cannot issue a token for actor %q", req.Actor))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"actor": req.Actor, "token": s.IssueToken(req.Actor, r.PathValue("pid"))})
}

// DefaultOrigins are the browser origins allowed to call the API: the Wails
// desktop webview and its Vite dev server.
var DefaultOrigins = []string{"http://wails.localhost", "https://wails.localhost", "wails://wails.localhost", "http://127.0.0.1:9245", "http://localhost:9245"}

// WithCORS lets the listed browser origins call h. Requests from other origins
// get no CORS headers, so browsers block them; tokens are still required.
func WithCORS(h http.Handler, origins []string) http.Handler {
	allowed := map[string]bool{}
	for _, o := range origins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); allowed[o] {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Last-Event-ID")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// WriteJSON writes v as JSON.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// WriteError writes {"error": ...}.
func WriteError(w http.ResponseWriter, status int, err error) {
	WriteJSON(w, status, map[string]string{"error": err.Error()})
}
