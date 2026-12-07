package web

import (
	"errors"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

type NodeDetail struct {
	Node    *types.Node     `json:"node"`
	Relay   *types.Relay    `json:"relay"`
	Servers []*types.Server `json:"servers"`
}

// NodeInstall carries a fresh registration token's install command. It is
// only ever returned once: the plain token is not stored.
type NodeInstall struct {
	Node           *types.Node `json:"node"`
	InstallCommand string      `json:"install_command"`
}

// sendCoreError maps core errors to status codes; it returns true if it sent one.
func sendCoreError(w http.ResponseWriter, err error) bool {
	var ve *core.ValidationError
	switch {
	case err == nil:
		return false
	case errors.As(err, &ve):
		SendError(w, http.StatusBadRequest, err)
	case errors.Is(err, core.ErrNotFound):
		SendError(w, http.StatusNotFound, err)
	case errors.Is(err, core.ErrForbidden):
		SendError(w, http.StatusForbidden, err)
	case errors.Is(err, core.ErrNodeHasServers), errors.Is(err, core.ErrRelayHasNodes), errors.Is(err, core.ErrNoCapacity), errors.Is(err, core.ErrServerRemoving), errors.Is(err, core.ErrNoMtuiURL):
		SendError(w, http.StatusConflict, err)
	default:
		SendError(w, http.StatusInternalServerError, err)
	}
	return true
}

func (a *Api) GetNodes(w http.ResponseWriter, _ *http.Request) {
	list, err := a.repos.NodeRepo.GetAll()
	Send(w, list, err)
}

func (a *Api) GetNode(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	n, err := a.repos.NodeRepo.GetByID(id)
	if err == nil && n == nil {
		err = core.ErrNotFound
	}
	if sendCoreError(w, err) {
		return
	}
	relay, err := a.repos.RelayRepo.GetByID(n.RelayID)
	if sendCoreError(w, err) {
		return
	}
	servers, err := a.repos.ServerRepo.GetByNodeID(id)
	Send(w, &NodeDetail{Node: n, Relay: relay, Servers: servers}, err)
}

func (a *Api) CreateNode(w http.ResponseWriter, r *http.Request) {
	s := &core.NodeSettings{}
	if !decodeJSON(w, r, s) {
		return
	}
	n, token, err := a.core.CreateNode(s, ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, &NodeInstall{Node: n, InstallCommand: a.core.InstallCommand(n, token)})
	}
}

func (a *Api) UpdateNode(w http.ResponseWriter, r *http.Request) {
	s := &core.NodeSettings{}
	if !decodeJSON(w, r, s) {
		return
	}
	n, err := a.core.UpdateNode(mux.Vars(r)["id"], s, ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, n)
	}
}

func (a *Api) RotateNodeToken(w http.ResponseWriter, r *http.Request) {
	n, token, err := a.core.RotateNodeToken(mux.Vars(r)["id"], ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, &NodeInstall{Node: n, InstallCommand: a.core.InstallCommand(n, token)})
	}
}

func (a *Api) SetNodeDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := a.core.SetNodeDisabled(mux.Vars(r)["id"], disabled, ClaimsFrom(r).UserID)
		if !sendCoreError(w, err) {
			SendJSON(w, n)
		}
	}
}

func (a *Api) DeleteNode(w http.ResponseWriter, r *http.Request) {
	if !sendCoreError(w, a.core.DeleteNode(mux.Vars(r)["id"], ClaimsFrom(r).UserID)) {
		w.WriteHeader(http.StatusNoContent)
	}
}
