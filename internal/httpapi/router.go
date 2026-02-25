package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"gogent/internal/agent"
	"gogent/internal/config"
	"gogent/internal/session"
	"gogent/internal/skills"
	"gogent/internal/tools"
)

const (
	defaultClientLanguage = "zh-CN"
	defaultClientRegion   = "cn-beijing"
)

// Server bundles HTTP handlers.
type Server struct {
	cfg      config.Config
	agentSvc *agent.Service
	sessions *session.Store
	tools    *tools.Registry
	skills   *skills.Registry
}

// NewServer creates an API server.
func NewServer(cfg config.Config, agentSvc *agent.Service, sessions *session.Store, tools *tools.Registry, skills *skills.Registry) *Server {
	return &Server{cfg: cfg, agentSvc: agentSvc, sessions: sessions, tools: tools, skills: skills}
}

// Handler returns a ready-to-serve http.Handler.
func (s *Server) Handler(staticRoot string) http.Handler {
	mux := http.NewServeMux()

	mux.Handle("/", http.FileServer(http.Dir(staticRoot)))

	mux.HandleFunc("POST /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/tools", s.handleTools)
	mux.HandleFunc("POST /api/skills", s.handleSkills)
	mux.HandleFunc("POST /api/sessions/list", s.handleSessionList)
	mux.HandleFunc("POST /api/sessions/create", s.handleSessionCreate)
	mux.HandleFunc("POST /api/sessions/get", s.handleSessionGet)
	mux.HandleFunc("POST /api/sessions/delete", s.handleSessionDelete)
	mux.HandleFunc("POST /api/sessions/chat/stream", s.handleChatStream)

	return withCORS(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "time": time.Now().UTC().Format(time.RFC3339)})
}

func (s *Server) handleTools(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.tools.ListInfos()})
}

func (s *Server) handleSkills(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.skills.List()})
}

func (s *Server) handleSessionList(w http.ResponseWriter, _ *http.Request) {
	items := s.sessions.List()
	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSessionCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	item, err := s.sessions.Create(s.cfg.DefaultModel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create session failed")
		return
	}
	if strings.TrimSpace(req.Model) != "" {
		s.sessions.SetModel(item.ID, strings.TrimSpace(req.Model))
		item, _ = s.sessions.Get(item.ID)
	}

	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleSessionGet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing session id")
		return
	}
	item, ok := s.sessions.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing session id")
		return
	}
	if !s.sessions.Delete(id) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"session_id"`
		Message   string `json:"message"`
		Model     string `json:"model"`
		Language  string `json:"language"`
		Region    string `json:"region"`
		AccountID string `json:"account_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	id := strings.TrimSpace(req.SessionID)
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing session id")
		return
	}
	if !s.sessions.Exists(id) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return
	}

	sse, err := NewSSEWriter(w)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	language := strings.TrimSpace(req.Language)
	if language == "" {
		language = strings.TrimSpace(r.Header.Get("X-Client-Language"))
	}
	if language == "" {
		language = defaultClientLanguage
	}
	region := strings.TrimSpace(req.Region)
	if region == "" {
		region = strings.TrimSpace(r.Header.Get("X-Client-Region"))
	}
	if region == "" {
		region = defaultClientRegion
	}
	accountID := strings.TrimSpace(req.AccountID)
	if accountID == "" {
		accountID = strings.TrimSpace(r.Header.Get("X-Account-ID"))
	}

	_ = sse.Send("ready", map[string]any{
		"session_id": id,
		"language":   language,
		"region":     region,
		"account_id": accountID,
	})

	err = s.agentSvc.StreamChat(r.Context(), agent.ChatRequest{
		SessionID: id,
		Message:   req.Message,
		Model:     strings.TrimSpace(req.Model),
		Language:  language,
		Region:    region,
		AccountID: accountID,
	}, sse)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			_ = sse.Send("error", map[string]any{"message": err.Error()})
		}
		return
	}

	_ = sse.Send("done", map[string]any{"ok": true})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization,X-Client-Language,X-Client-Region,X-Account-ID")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
