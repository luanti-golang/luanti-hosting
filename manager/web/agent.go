package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gorilla/mux"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

const nodeKey ctxKey = 2

func nodeFrom(r *http.Request) *types.Node {
	n, _ := r.Context().Value(nodeKey).(*types.Node)
	return n
}

// agentRoutes mounts the agent API. These routes never look at cookies.
func (a *Api) agentRoutes(r *mux.Router) {
	ar := r.PathPrefix(agentapi.BasePath).Subrouter()
	ar.Use(requireProtocol(agentapi.ProtocolHeader, agentapi.MinProtocolVersion, agentapi.ProtocolVersion))
	ar.HandleFunc("/register", a.AgentRegister).Methods(http.MethodPost)

	authed := ar.NewRoute().Subrouter()
	authed.Use(a.requireAgent)
	authed.HandleFunc("/heartbeat", a.AgentHeartbeat).Methods(http.MethodPost)
	authed.HandleFunc("/desired-state", a.AgentDesiredState).Methods(http.MethodGet)
	authed.HandleFunc("/status", a.AgentStatus).Methods(http.MethodPost)

	ar.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		SendError(w, http.StatusNotFound, errors.New("not found"))
	})

	// outside the versioned API and its protocol check: an outdated agent
	// must still learn which version to update to
	r.Handle(agentapi.UpdatePath, a.requireAgent(http.HandlerFunc(a.AgentUpdate))).Methods(http.MethodGet)
}

// requireProtocol answers 426 to clients speaking a protocol version outside
// [minVersion, maxVersion].
func requireProtocol(header string, minVersion, maxVersion int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			v, err := strconv.Atoi(r.Header.Get(header))
			if err != nil || v < minVersion || v > maxVersion {
				SendError(w, http.StatusUpgradeRequired, fmt.Errorf(
					"protocol %q not supported, manager speaks %d to %d", r.Header.Get(header), minVersion, maxVersion))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requireAgent checks "Authorization: Bearer <agent_id>:<secret>".
func (a *Api) requireAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		id, secret, ok2 := strings.Cut(bearer, ":")
		if !ok || !ok2 {
			SendError(w, http.StatusUnauthorized, core.ErrAgentUnauthorized)
			return
		}
		n, err := a.core.AuthenticateAgent(id, secret)
		if !a.sendAgentError(w, err) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nodeKey, n)))
		}
	})
}

// sendAgentError maps core errors to status codes; it returns true if it sent one.
func (a *Api) sendAgentError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, core.ErrAgentUnauthorized):
		SendError(w, http.StatusUnauthorized, err)
	case errors.Is(err, core.ErrNodeDisabled):
		SendError(w, http.StatusForbidden, err)
	default:
		return sendCoreError(w, err)
	}
	return true
}

func (a *Api) AgentRegister(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.RegisterRequest{}
	if !decodeJSON(w, r, req) {
		return
	}
	secret, err := a.core.RegisterAgent(req, a.remoteIP(r))
	if !a.sendAgentError(w, err) {
		SendJSON(w, &agentapi.RegisterResponse{AgentSecret: secret})
	}
}

func (a *Api) AgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.HeartbeatRequest{}
	if !decodeJSON(w, r, req) {
		return
	}
	resp, err := a.core.AgentHeartbeat(nodeFrom(r), req, a.remoteIP(r))
	if !a.sendAgentError(w, err) {
		SendJSON(w, resp)
	}
}

func (a *Api) AgentDesiredState(w http.ResponseWriter, r *http.Request) {
	ds, err := a.core.DesiredState(nodeFrom(r).ID)
	if !a.sendAgentError(w, err) {
		SendJSON(w, ds)
	}
}

func (a *Api) AgentStatus(w http.ResponseWriter, r *http.Request) {
	req := &agentapi.StatusReport{}
	if !decodeJSON(w, r, req) {
		return
	}
	if !a.sendAgentError(w, a.core.ApplyStatus(nodeFrom(r), req)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *Api) AgentUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := a.core.AgentUpdate(nodeFrom(r))
	if !a.sendAgentError(w, err) {
		SendJSON(w, info)
	}
}
