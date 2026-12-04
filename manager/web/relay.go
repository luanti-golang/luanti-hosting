package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

const relayKey ctxKey = 3

func relayFrom(r *http.Request) *types.Relay {
	rl, _ := r.Context().Value(relayKey).(*types.Relay)
	return rl
}

// RelaySummary is a relay with the counts the list page shows.
type RelaySummary struct {
	*types.Relay
	NodeCount  int `json:"node_count"`
	RouteCount int `json:"route_count"`
}

type RelayDetail struct {
	Relay   *types.Relay    `json:"relay"`
	Nodes   []*types.Node   `json:"nodes"`
	Servers []*types.Server `json:"servers"`
}

// RelayInstall carries a fresh registration token's compose file. It is only
// ever returned once: the plain token is not stored.
type RelayInstall struct {
	Relay   *types.Relay `json:"relay"`
	Compose string       `json:"compose"`
}

func (a *Api) GetRelays(w http.ResponseWriter, _ *http.Request) {
	relays, err := a.repos.RelayRepo.GetAll()
	if sendCoreError(w, err) {
		return
	}
	list := make([]*RelaySummary, 0, len(relays))
	for _, r := range relays {
		nodes, err := a.repos.NodeRepo.GetByRelayID(r.ID)
		if sendCoreError(w, err) {
			return
		}
		count, err := a.repos.ServerRepo.CountByRelayID(r.ID)
		if sendCoreError(w, err) {
			return
		}
		list = append(list, &RelaySummary{Relay: r, NodeCount: len(nodes), RouteCount: int(count)})
	}
	SendJSON(w, list)
}

func (a *Api) GetRelay(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	rl, err := a.repos.RelayRepo.GetByID(id)
	if err == nil && rl == nil {
		err = core.ErrNotFound
	}
	if sendCoreError(w, err) {
		return
	}
	nodes, err := a.repos.NodeRepo.GetByRelayID(id)
	if sendCoreError(w, err) {
		return
	}
	servers, err := a.repos.ServerRepo.GetByRelayID(id)
	Send(w, &RelayDetail{Relay: rl, Nodes: nodes, Servers: servers}, err)
}

// sendRelayInstall answers with the relay and its compose file.
func (a *Api) sendRelayInstall(w http.ResponseWriter, rl *types.Relay, token string, opts core.ComposeOptions, err error) {
	if sendCoreError(w, err) {
		return
	}
	compose, err := a.core.RelayCompose(rl, token, opts)
	if !sendCoreError(w, err) {
		SendJSON(w, &RelayInstall{Relay: rl, Compose: compose})
	}
}

func (a *Api) CreateRelay(w http.ResponseWriter, r *http.Request) {
	s := &core.RelaySettings{}
	if !decodeJSON(w, r, s) {
		return
	}
	rl, token, err := a.core.CreateRelay(s, ClaimsFrom(r).UserID)
	a.sendRelayInstall(w, rl, token, s.ComposeOptions, err)
}

func (a *Api) UpdateRelay(w http.ResponseWriter, r *http.Request) {
	s := &core.RelaySettings{}
	if !decodeJSON(w, r, s) {
		return
	}
	rl, err := a.core.UpdateRelay(mux.Vars(r)["id"], s, ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, rl)
	}
}

// RotateRelayToken takes optional core.ComposeOptions as body for the new compose file.
func (a *Api) RotateRelayToken(w http.ResponseWriter, r *http.Request) {
	opts := core.ComposeOptions{}
	if r.ContentLength != 0 && !decodeJSON(w, r, &opts) {
		return
	}
	rl, token, err := a.core.RotateRelayToken(mux.Vars(r)["id"], opts, ClaimsFrom(r).UserID)
	a.sendRelayInstall(w, rl, token, opts, err)
}

func (a *Api) SetRelayDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rl, err := a.core.SetRelayDisabled(mux.Vars(r)["id"], disabled, ClaimsFrom(r).UserID)
		if !sendCoreError(w, err) {
			SendJSON(w, rl)
		}
	}
}

func (a *Api) DeleteRelay(w http.ResponseWriter, r *http.Request) {
	if !sendCoreError(w, a.core.DeleteRelay(mux.Vars(r)["id"], ClaimsFrom(r).UserID)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// AssignNodeRelay is the body of POST /api/admin/nodes/{id}/relay.
type assignRelayRequest struct {
	RelayID string `json:"relay_id"`
}

func (a *Api) AssignNodeRelay(w http.ResponseWriter, r *http.Request) {
	req := &assignRelayRequest{}
	if !decodeJSON(w, r, req) {
		return
	}
	n, err := a.core.AssignNodeRelay(mux.Vars(r)["id"], req.RelayID, ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, n)
	}
}

// relayRoutes mounts the relay API. Like the agent's, it never looks at
// cookies, and a relay secret is checked against relays only, so it is not
// accepted on agent routes or the other way round.
func (a *Api) relayRoutes(r *mux.Router) {
	rr := r.PathPrefix(agentapi.RelayBasePath).Subrouter()
	rr.Use(requireProtocol(agentapi.RelayProtocolHeader, agentapi.MinRelayProtocolVersion, agentapi.RelayProtocolVersion))
	rr.HandleFunc("/register", a.RelayRegister).Methods(http.MethodPost)
	rr.HandleFunc("/whoami", a.RelayWhoami).Methods(http.MethodGet)

	authed := rr.NewRoute().Subrouter()
	authed.Use(a.requireRelay)
	authed.HandleFunc("/heartbeat", a.RelayHeartbeat).Methods(http.MethodPost)
	authed.HandleFunc("/desired-state", a.RelayDesiredState).Methods(http.MethodGet)
	authed.HandleFunc("/status", a.RelayStatus).Methods(http.MethodPost)

	rr.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		SendError(w, http.StatusNotFound, errors.New("not found"))
	})

	// like the agent's: outside the versioned API, so outdated relays update
	r.Handle(agentapi.RelayUpdatePath, a.requireRelay(http.HandlerFunc(a.RelayUpdate))).Methods(http.MethodGet)
}

func (a *Api) RelayUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := a.core.RelayUpdate(relayFrom(r))
	if !a.sendRelayError(w, err) {
		SendJSON(w, info)
	}
}

// requireRelay checks "Authorization: Bearer <relay_id>:<secret>".
func (a *Api) requireRelay(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		id, secret, ok2 := strings.Cut(bearer, ":")
		if !ok || !ok2 {
			SendError(w, http.StatusUnauthorized, core.ErrRelayUnauthorized)
			return
		}
		rl, err := a.core.AuthenticateRelay(id, secret)
		if !a.sendRelayError(w, err) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), relayKey, rl)))
		}
	})
}

// sendRelayError maps core errors to status codes; it returns true if it sent one.
func (a *Api) sendRelayError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, core.ErrRelayUnauthorized):
		SendError(w, http.StatusUnauthorized, err)
	case errors.Is(err, core.ErrRelayDisabled):
		SendError(w, http.StatusForbidden, err)
	default:
		return sendCoreError(w, err)
	}
	return true
}

func (a *Api) RelayRegister(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.RelayRegisterRequest{}
	if !decodeJSON(w, r, req) {
		return
	}
	secret, err := a.core.RegisterRelay(req, a.remoteIP(r))
	if !a.sendRelayError(w, err) {
		SendJSON(w, &agentapi.RelayRegisterResponse{RelaySecret: secret})
	}
}

// RelayWhoami tells the caller the address its request came from, as the
// manager would record it, so a relay can discover its public addresses.
func (a *Api) RelayWhoami(w http.ResponseWriter, r *http.Request) {
	SendJSON(w, &agentapi.RelayWhoamiResponse{IP: a.remoteIP(r)})
}

func (a *Api) RelayHeartbeat(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.RelayHeartbeatRequest{}
	if !decodeJSON(w, r, req) {
		return
	}
	resp, err := a.core.RelayHeartbeat(relayFrom(r), req, a.remoteIP(r))
	if !a.sendRelayError(w, err) {
		SendJSON(w, resp)
	}
}

func (a *Api) RelayDesiredState(w http.ResponseWriter, r *http.Request) {
	ds, err := a.core.RelayDesiredState(relayFrom(r).ID)
	if !a.sendRelayError(w, err) {
		SendJSON(w, ds)
	}
}

func (a *Api) RelayStatus(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.RelayStatusReport{}
	if !decodeJSON(w, r, req) {
		return
	}
	if !a.sendRelayError(w, a.core.ApplyRelayStatus(relayFrom(r), req)) {
		w.WriteHeader(http.StatusNoContent)
	}
}
