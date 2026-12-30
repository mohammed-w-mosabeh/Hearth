package mcp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// Register adds the page's routes, all for a session only.
func (s *Server) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/mcp", s.reply(func(r *http.Request) (any, error) { return s.view(), nil }))
	mux.HandleFunc("PUT /api/v1/mcp", s.reply(func(r *http.Request) (any, error) {
		var v struct {
			On     *bool `json:"on"`
			Paused *bool `json:"paused"`
		}
		if err := body(r, &v); err != nil || v.On == nil || v.Paused == nil {
			return nil, errBad
		}
		word := "off"
		if *v.On {
			if word = "on"; *v.Paused {
				word = "paused"
			}
		}
		if err := s.cfg.Audit(r.Context(), "mcp.switch", "mcp", "ok: "+word); err != nil {
			return nil, err
		}
		if err := s.store.Switch(*v.On, *v.Paused); err != nil {
			return nil, err
		}
		s.apply()
		return s.view(), nil
	}))
	mux.HandleFunc("POST /api/v1/mcp/clients", s.reply(func(r *http.Request) (any, error) { return s.put(r, "", "mcp.client.add") }))
	mux.HandleFunc("PUT /api/v1/mcp/clients/{id}", s.reply(func(r *http.Request) (any, error) { return s.put(r, r.PathValue("id"), "mcp.client.change") }))
	mux.HandleFunc("DELETE /api/v1/mcp/clients/{id}", s.reply(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !idRe.MatchString(id) {
			return nil, errNoClient
		}
		if err := s.cfg.Audit(r.Context(), "mcp.client.revoke", id, "ok"); err != nil {
			return nil, err
		}
		if err := s.store.Revoke(id); err != nil {
			return nil, err
		}
		return s.view(), nil
	}))
	// The token itself, for a program that has to be given it. A POST, so it
	// needs the session and the page's own origin, and it is audited.
	mux.HandleFunc("POST /api/v1/mcp/clients/{id}/token", s.reply(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !idRe.MatchString(id) {
			return nil, errNoClient
		}
		if err := s.cfg.Audit(r.Context(), "mcp.token.show", id, "ok"); err != nil {
			return nil, err
		}
		tok, err := s.store.Token(id)
		return map[string]string{"token": tok}, err
	}))
	mux.HandleFunc("POST /api/v1/mcp/clients/{id}/test", s.reply(func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !idRe.MatchString(id) {
			return nil, errNoClient
		}
		n, err := s.test(r.Context(), id)
		if errors.Is(err, errNoClient) {
			return nil, err
		}
		_, cerr := os.Stat(s.cfg.Command)
		out := map[string]any{"ok": err == nil, "tools": n, "command": cerr == nil}
		if err != nil {
			out["error"] = err.Error()
		}
		return out, nil
	}))
	mux.HandleFunc("GET /api/v1/mcp/calls", s.reply(func(r *http.Request) (any, error) {
		var before int64
		if v := r.URL.Query().Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				return nil, errBad
			}
			before = n
		}
		const limit = 50
		l, err := s.cfg.Calls(r.Context(), before, limit+1)
		if err != nil {
			return nil, err
		}
		more := len(l) > limit
		l = l[:min(len(l), limit)]
		for i := range l {
			l[i].Sent = s.sent.has(l[i].ID)
		}
		return map[string]any{"calls": l, "more": more}, nil
	}))
	mux.HandleFunc("GET /api/v1/mcp/calls/{id}", s.reply(func(r *http.Request) (any, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			return nil, errBad
		}
		b, ok := s.sent.open(id)
		if !ok {
			return nil, errGone
		}
		return map[string]string{"sent": string(b)}, nil
	}))
}

var errGone = errors.New("what was sent is kept for one hour")

type clientView struct {
	Client
	Goes    string `json:"goes"` // stays, leaves or depends
	Company string `json:"company,omitempty"`
	Expired bool   `json:"expired"`
	File    string `json:"file"` // where its token is
	Broken  bool   `json:"broken"`
}

func (s *Server) view() any {
	on, paused := s.store.State()
	l := []clientView{}
	for _, c := range s.store.List() {
		v := clientView{Client: c, Goes: Depends, Expired: s.cfg.Now().UnixMilli() >= c.Expires, File: s.store.tokenPath(c.ID)}
		if k := kind(c.Kind); k != nil {
			v.Goes, v.Company = k.Goes, k.Company
		}
		if c.Local {
			v.Goes = StaysHere
		}
		_, err := readToken(v.File)
		v.Broken = err != nil
		l = append(l, v)
	}
	ts := []map[string]string{}
	for _, t := range tools {
		ts = append(ts, map[string]string{"name": t.name, "title": t.title, "group": t.group})
	}
	return map[string]any{"on": on, "paused": paused, "port": s.cfg.Port(), "command": s.cfg.Command, "clients": l, "kinds": Kinds, "groups": Groups, "tools": ts, "max_days": maxDays}
}

type wish struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Groups []string `json:"groups"`
	Local  bool     `json:"local"`
	Real   bool     `json:"real"`
	Days   int      `json:"days"` // from now
}

func (s *Server) put(r *http.Request, id, action string) (any, error) {
	var v wish
	if err := body(r, &v); err != nil || v.Days < 1 || v.Days > maxDays || id != "" && v.ID != "" && v.ID != id {
		return nil, errBad
	}
	isNew := id == ""
	if isNew {
		id = v.ID
	}
	now := s.cfg.Now()
	c := Client{ID: id, Name: v.Name, Kind: v.Kind, Groups: v.Groups, Local: v.Local, Real: v.Real, Made: now.UnixMilli(), Expires: now.Add(time.Duration(v.Days) * 24 * time.Hour).UnixMilli()}
	if !isNew { // its kind stays, and the year counts from when it was made
		for _, old := range s.store.List() {
			if old.ID == id {
				c.Kind, c.Made = old.Kind, old.Made
				c.Expires = min(c.Expires, old.Made+maxDays*24*time.Hour.Milliseconds())
			}
		}
	}
	if err := c.check(); err != nil {
		return nil, err
	}
	privacy := "placeholders"
	if c.Real {
		privacy = "real names"
	}
	if err := s.cfg.Audit(r.Context(), action, id, "ok: "+privacy); err != nil {
		return nil, err
	}
	if err := s.store.Put(c, isNew); err != nil {
		return nil, err
	}
	return s.view(), nil
}

func body(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBad
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errBad
	}
	return nil
}

func (s *Server) reply(do func(r *http.Request) (any, error)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			code := "failed"
			switch {
			case errors.Is(err, errBad):
				status, code = http.StatusBadRequest, "bad"
			case errors.Is(err, errRemote):
				status, code = http.StatusBadRequest, "remote"
			case errors.Is(err, errNoClient):
				status, code = http.StatusNotFound, "no_client"
			case errors.Is(err, errGone):
				status, code = http.StatusNotFound, "gone"
			case errors.Is(err, errExists):
				status, code = http.StatusConflict, "exists"
			case errors.Is(err, errLimit):
				status, code = http.StatusConflict, "limit"
			default:
				s.cfg.Log.Warn("mcp: request failed", "err", err)
				status, err = http.StatusInternalServerError, errors.New("this could not be done; see hearthd's log")
			}
			v = map[string]string{"error": err.Error(), "code": code}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}
