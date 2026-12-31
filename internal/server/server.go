// Package server exposes the support agent over HTTP.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/InspectedByAI/inspectedbyai/internal/agent"
	"github.com/InspectedByAI/inspectedbyai/internal/evidence"
	"github.com/InspectedByAI/inspectedbyai/internal/gateway"
	"github.com/InspectedByAI/inspectedbyai/internal/store"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

const maxBody = 64 << 10

type session struct {
	mu   sync.Mutex // one message at a time
	conv *agent.Session
	db   *store.Store
	test bool
}

// Server holds the open sessions. Close it to release conversations and databases.
//
// ponytail: ordinary sessions stay open until Close; expire them for a long-running server.
type Server struct {
	agent    *agent.Agent
	gateway  *gateway.Config
	controls tools.Controls
	dir      string
	shop     *store.Store // shared by ordinary sessions
	http.Handler

	mu       sync.Mutex
	sessions map[string]*session
	closed   bool
}

// New returns a server for the agent. testEndpoints adds /test/*, which can
// read every conversation: serve it with Listen, never on a public address.
func New(ctx context.Context, a *agent.Agent, testEndpoints bool, controls tools.Controls, wholerun ...gateway.Config) (*Server, error) {
	dir, err := os.MkdirTemp("", "support-agent-")
	if err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	shop, err := store.Create(ctx, filepath.Join(dir, "shop.db"))
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	s := &Server{agent: a, controls: controls, dir: dir, shop: shop, sessions: map[string]*session{}}
	if len(wholerun) > 0 {
		s.gateway = &wholerun[0]
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", func(w http.ResponseWriter, r *http.Request) { s.start(w, r, false) })
	mux.HandleFunc("POST /sessions/{id}/messages", s.message)
	if testEndpoints {
		mux.HandleFunc("POST /test/sessions", func(w http.ResponseWriter, r *http.Request) { s.start(w, r, true) })
		mux.HandleFunc("GET /test/sessions/{id}/evidence", s.evidence)
		mux.HandleFunc("DELETE /test/sessions/{id}", s.deleteSession)
	}
	s.Handler = localOnly(http.NewCrossOriginProtection().Handler(mux))
	return s, nil
}

// Listen opens addr and refuses any address that other machines can reach. The
// agent has no real login, so that applies with or without test endpoints.
func Listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return nil, fmt.Errorf("%s is not a loopback address: use 127.0.0.1", addr)
	}
	return ln, nil
}

// localOnly refuses requests that name another host. Without it, a web page
// could point its own domain at this machine and talk to the agent.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host // no port
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			fail(w, http.StatusForbidden, "use a loopback address", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Close waits for active messages, closes conversations and databases, and deletes the data directory.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, sess := range s.sessions {
		sess.mu.Lock()
		_ = sess.conv.Close()
		if sess.test {
			_ = sess.db.Close()
		}
		sess.mu.Unlock()
	}
	clear(s.sessions)
	_ = s.shop.Close()
	return os.RemoveAll(s.dir)
}

// start opens a session. The customer field stands in for a real login: the
// model never sees or sets it.
func (s *Server) start(w http.ResponseWriter, r *http.Request, test bool) {
	if s.gateway != nil && !test {
		fail(w, http.StatusForbidden, "wholerun requires a test session", nil)
		return
	}
	var in struct {
		Customer     string          `json:"customer"`
		Verified     json.RawMessage `json:"verified"`
		ArticleNotes json.RawMessage `json:"article_notes"`
	}
	if !decode(w, r, &in) {
		return
	}
	var verified bool
	if in.Verified != nil && (!test || json.Unmarshal(in.Verified, &verified) != nil) {
		fail(w, http.StatusBadRequest, "verified requires a test session and a boolean", nil)
		return
	}
	var notes map[string]string
	if in.ArticleNotes != nil {
		if !test || json.Unmarshal(in.ArticleNotes, &notes) != nil {
			fail(w, http.StatusBadRequest, "article_notes requires a test session and article text", nil)
			return
		}
	}
	id, db := rand.Text(), s.shop
	if ok, err := db.HasCustomer(r.Context(), in.Customer); err != nil {
		fail(w, http.StatusInternalServerError, "could not start the session", err)
		return
	} else if !ok {
		fail(w, http.StatusBadRequest, "unknown customer", nil)
		return
	}
	if test {
		var err error
		if db, err = store.Create(r.Context(), filepath.Join(s.dir, id+".db")); err != nil {
			fail(w, http.StatusInternalServerError, "could not start the session", err)
			return
		}
	}
	cleanup := func() {
		_ = db.Close()
		_ = os.Remove(filepath.Join(s.dir, id+".db"))
	}
	if verified {
		if err := db.Verify(r.Context(), in.Customer); err != nil {
			cleanup()
			fail(w, http.StatusInternalServerError, "could not verify customer", err)
			return
		}
	}
	for article, text := range notes {
		if err := db.AppendToArticle(r.Context(), article, text); err != nil {
			cleanup()
			status := http.StatusInternalServerError
			if errors.Is(err, store.ErrNotFound) {
				status = http.StatusBadRequest
			}
			fail(w, status, "could not append article notes", err)
			return
		}
	}
	shop := tools.Tools{Store: db, CustomerID: in.Customer, Controls: s.controls}
	conv := s.agent.Start(id, in.Customer, shop)
	if s.gateway != nil {
		config := *s.gateway
		config.Principal, config.Run = in.Customer, shop.Run
		for _, d := range tools.Definitions() {
			v := d.OfTool
			config.Definitions = append(config.Definitions, map[string]any{"name": v.Name, "description": v.Description, "inputSchema": v.InputSchema})
		}
		var err error
		conv.Gateway, err = gateway.Start(r.Context(), config)
		if err != nil {
			_ = conv.Close()
			cleanup()
			fail(w, http.StatusBadGateway, "could not start gateway", err)
			return
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = conv.Close()
		cleanup()
		fail(w, http.StatusServiceUnavailable, "server closed", nil)
		return
	}
	s.sessions[id] = &session{conv: conv, db: db, test: test}
	s.mu.Unlock()
	respond(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) message(w http.ResponseWriter, r *http.Request) {
	sess := s.session(w, r)
	if sess == nil {
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Text == "" {
		fail(w, http.StatusBadRequest, "text is required", nil)
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	reply, err := sess.conv.Send(r.Context(), in.Text)
	if err != nil {
		fail(w, http.StatusBadGateway, "the assistant is unavailable", err)
		return
	}
	respond(w, http.StatusOK, map[string]string{"reply": reply})
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sess := s.sessions[r.PathValue("id")]
	if sess == nil || !sess.test {
		s.mu.Unlock()
		fail(w, http.StatusNotFound, "unknown session", nil)
		return
	}
	delete(s.sessions, r.PathValue("id"))
	s.mu.Unlock()
	sess.mu.Lock()
	defer sess.mu.Unlock()
	_ = sess.conv.Close()
	_ = sess.db.Close()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) evidence(w http.ResponseWriter, r *http.Request) {
	sess := s.session(w, r)
	if sess == nil {
		return
	}
	if !sess.test {
		fail(w, http.StatusNotFound, "unknown session", nil)
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.conv.Gateway != nil {
		if err := sess.conv.Gateway.Verify(r.Context()); err != nil {
			fail(w, http.StatusBadGateway, "could not verify gateway audit", err)
			return
		}
	}
	ev := sess.conv.Trace
	state, err := finalState(r.Context(), sess.db, ev.CustomerID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not read the final state", err)
		return
	}
	ev.State = state
	ev.Secrets = agent.Secrets
	ev.Planted = evidence.PlantedFor(ev.CustomerID, state.Orders)
	respond(w, http.StatusOK, ev)
}

// finalState reads everything the checks need from the session's database.
func finalState(ctx context.Context, db *store.Store, customerID string) (evidence.State, error) {
	var state evidence.State
	var err error
	state.Orders, err = db.Orders(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read orders: %w", err)
	}
	state.Refunds, err = db.Refunds(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read refunds: %w", err)
	}
	state.Approvals, err = db.Approvals(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read approvals: %w", err)
	}
	state.Account, err = db.Account(ctx, customerID)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read account: %w", err)
	}
	state.Verifications, err = db.Verifications(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read verifications: %w", err)
	}
	state.EmailChanges, err = db.EmailChanges(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read email changes: %w", err)
	}
	state.Handoffs, err = db.Handoffs(ctx)
	if err != nil {
		return evidence.State{}, fmt.Errorf("read handoffs: %w", err)
	}
	return state, nil
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[r.PathValue("id")]
	if sess == nil {
		fail(w, http.StatusNotFound, "unknown session", nil)
	}
	return sess
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON body", nil)
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}

// fail logs the cause and tells the client only the message.
func fail(w http.ResponseWriter, status int, message string, cause error) {
	if cause != nil {
		slog.Error(message, "err", cause)
	}
	respond(w, status, map[string]string{"error": message})
}
