package hissa

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Register adds Hissa's routes. The reads come from the service's state
// and hearth.db; only the changes reach hearth-netd. The API's session key,
// Host and Origin checks and rate limit apply as to every route.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/hissa/status", s.handleStatus)
	mux.HandleFunc("GET /api/v1/hissa/apps", s.handleApps)
	mux.HandleFunc("GET /api/v1/hissa/networks", s.handleNetworks)
	mux.HandleFunc("GET /api/v1/hissa/networks/{id}", s.handleNetwork)
	mux.HandleFunc("PUT /api/v1/hissa/networks/{id}", s.handlePutNetwork)
	mux.HandleFunc("GET /api/v1/hissa/profiles", s.handleProfiles)
	mux.HandleFunc("POST /api/v1/hissa/profiles", s.handleSaveProfile)
	mux.HandleFunc("PUT /api/v1/hissa/profiles/{id}", s.handleSaveProfile)
	mux.HandleFunc("DELETE /api/v1/hissa/profiles/{id}", s.handleDeleteProfile)
	mux.HandleFunc("PUT /api/v1/hissa/profiles/{id}/rules", s.handlePutRule)
	mux.HandleFunc("POST /api/v1/hissa/once", s.handleOnce)
	mux.HandleFunc("GET /api/v1/hissa/events", s.handleEvents)
	mux.HandleFunc("GET /api/v1/hissa/networks/{id}/history", s.handleHistory)
	mux.HandleFunc("GET /api/v1/hissa/deferred", s.handleDeferred)
	mux.HandleFunc("PUT /api/v1/hissa/deferred", s.handlePutDeferred)
	mux.HandleFunc("POST /api/v1/hissa/deferred/{id}/run", s.handleRunDeferred)
	mux.HandleFunc("DELETE /api/v1/hissa/deferred/{id}", s.handleCancelDeferred)
	mux.HandleFunc("POST /api/v1/hissa/pause", s.handlePause("PauseHissa"))
	mux.HandleFunc("POST /api/v1/hissa/resume", s.handlePause("ResumeHissa"))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Service) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Status(r.Context()))
}

func (s *Service) handleApps(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"apps": s.Apps(r.Context())})
}

func (s *Service) handleNetworks(w http.ResponseWriter, r *http.Request) {
	ns, err := s.Store.Networks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "networks could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"networks": ns})
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

func (s *Service) handleNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.Store.Network(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such network")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "the network could not be read")
		return
	}
	writeJSON(w, http.StatusOK, n)
}

// NetworkUpdate is PUT /api/v1/hissa/networks/{id}'s body, with at least one
// field. ProfileID 0 takes the profile away, CycleCapMB 0 the data plan.
type NetworkUpdate struct {
	MeteredPolicy *string `json:"metered_policy,omitempty"`
	ProfileID     *int64  `json:"profile_id,omitempty"`
	CycleCapMB    *int64  `json:"cycle_cap_mb,omitempty"`
	CycleStartDay *int64  `json:"cycle_start_day,omitempty"`
	// Tether answers whether it is a phone's hotspot. Yes meters it always,
	// unless metered_policy says otherwise.
	Tether *bool `json:"hotspot,omitempty"`
}

func (s *Service) handlePutNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var u NetworkUpdate
	if !decode(w, r, &u, `{"metered_policy": "auto" | "always" | "never" | "watch", "profile_id": id or 0, "cycle_cap_mb": MB or 0, "cycle_start_day": 1 to 31, "hotspot": true or false}`) {
		return
	}
	if u == (NetworkUpdate{}) {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	if u.Tether != nil && *u.Tether && u.MeteredPolicy == nil {
		always := proto.PolicyAlways
		u.MeteredPolicy = &always
	}
	if u.MeteredPolicy != nil {
		switch *u.MeteredPolicy {
		case proto.PolicyAuto, proto.PolicyAlways, proto.PolicyNever, proto.PolicyWatch:
		default:
			writeError(w, http.StatusBadRequest, "metered_policy must be auto, always, never or watch")
			return
		}
	}
	if v := u.CycleCapMB; v != nil && (*v < 0 || *v > proto.MaxCapMB) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("cycle_cap_mb must be 0 to %d", proto.MaxCapMB))
		return
	}
	if v := u.CycleStartDay; v != nil && (*v < 1 || *v > 31) {
		writeError(w, http.StatusBadRequest, "cycle_start_day must be 1 to 31")
		return
	}
	n, err := s.Store.Network(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such network")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "the network could not be read")
		return
	}
	out := map[string]any{}
	// The profile first: a network that becomes metered in the same call
	// starts with its rules.
	if u.ProfileID != nil {
		if err := s.Store.SetNetworkProfile(r.Context(), id, *u.ProfileID); err != nil {
			storeError(w, err)
			return
		}
		n.ProfileID = *u.ProfileID
	}
	if u.CycleCapMB != nil || u.CycleStartDay != nil {
		if u.CycleCapMB != nil {
			n.CycleCapMB = *u.CycleCapMB
		}
		if u.CycleStartDay != nil {
			n.CycleStartDay = *u.CycleStartDay
		}
		if err := s.Store.SetPlan(r.Context(), id, n.CycleCapMB, n.CycleStartDay); err != nil {
			writeError(w, http.StatusInternalServerError, "the data plan could not be saved")
			return
		}
	}
	if u.ProfileID != nil || u.CycleCapMB != nil || u.CycleStartDay != nil {
		out["applied"] = s.push(r.Context(), n.NMUUID)
	}
	if u.MeteredPolicy != nil {
		var res proto.SetNetworkPolicyResult
		if err := s.Netd.Call(r.Context(), "SetNetworkPolicy",
			proto.SetNetworkPolicyArgs{NMUUID: n.NMUUID, Policy: *u.MeteredPolicy}, &res); err != nil {
			netdError(w, err)
			return
		}
		if err := s.Store.SetPolicy(r.Context(), id, *u.MeteredPolicy); err != nil {
			writeError(w, http.StatusInternalServerError, "the policy was applied but not saved")
			return
		}
		// A mode's profile does not reach a watched network: send the right one.
		if (n.MeteredPolicy == proto.PolicyWatch) != (*u.MeteredPolicy == proto.PolicyWatch) {
			out["applied"] = s.push(r.Context(), n.NMUUID)
		}
		n.MeteredPolicy = *u.MeteredPolicy
		if res.Current.Connected {
			if _, err := s.Store.SaveNetwork(r.Context(), res.Current, s.now()); err != nil {
				s.log().Warn("hissa: save network", "err", err.Error())
			}
		}
		out["nm_updated"] = res.NMUpdated
	}
	// Last: when metering could not be set, the question stays.
	if u.Tether != nil {
		n.Tether = TetherNo
		if *u.Tether {
			n.Tether = TetherYes
		}
		if err := s.Store.SetTether(r.Context(), id, n.Tether); err != nil {
			writeError(w, http.StatusInternalServerError, "the answer could not be saved")
			return
		}
	}
	s.publish(false)
	out["network"] = n
	writeJSON(w, http.StatusOK, out)
}
