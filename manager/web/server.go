package web

import (
	"net/http"

	"github.com/gorilla/mux"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

// ServerView is a server with what the UI shows next to it.
type ServerView struct {
	Server   *types.Server       `json:"server"`
	Address  *core.ServerAddress `json:"address"`
	NodeName string              `json:"node_name"`
	// set for servers on a relayed node, so the UI can say "relay offline"
	RelayName  string           `json:"relay_name,omitempty"`
	RelayState types.RelayState `json:"relay_state,omitempty"`
}

// views adds addresses and node names, loading each node once.
func (a *Api) views(servers []*types.Server) ([]*ServerView, error) {
	nodes := map[string]*types.Node{}
	relays := map[string]*types.Relay{}
	list := make([]*ServerView, 0, len(servers))
	for _, s := range servers {
		n, ok := nodes[s.NodeID]
		if !ok {
			var err error
			if n, err = a.repos.NodeRepo.GetByID(s.NodeID); err != nil {
				return nil, err
			}
			nodes[s.NodeID] = n
		}
		var relay *types.Relay
		if s.RelayID != nil {
			var ok bool
			if relay, ok = relays[*s.RelayID]; !ok {
				var err error
				if relay, err = a.repos.RelayRepo.GetByID(*s.RelayID); err != nil {
					return nil, err
				}
				relays[*s.RelayID] = relay
			}
		}
		v := &ServerView{Server: s, Address: a.core.ServerAddress(s, n, relay)}
		if n != nil {
			v.NodeName = n.Name
		}
		if relay != nil {
			v.RelayName, v.RelayState = relay.Name, relay.State
		}
		list = append(list, v)
	}
	return list, nil
}

func (a *Api) view(s *types.Server) (*ServerView, error) {
	list, err := a.views([]*types.Server{s})
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

func (a *Api) sendView(w http.ResponseWriter, s *types.Server, err error) {
	if sendCoreError(w, err) {
		return
	}
	v, err := a.view(s)
	Send(w, v, err)
}

func (a *Api) GetNodeChoices(w http.ResponseWriter, _ *http.Request) {
	list, err := a.core.NodeChoices()
	Send(w, list, err)
}

func (a *Api) GetServers(w http.ResponseWriter, r *http.Request) {
	servers, err := a.repos.ServerRepo.GetByUserID(ClaimsFrom(r).UserID)
	if sendCoreError(w, err) {
		return
	}
	list, err := a.views(servers)
	Send(w, list, err)
}

func (a *Api) GetAllServers(w http.ResponseWriter, _ *http.Request) {
	servers, err := a.repos.ServerRepo.GetAll()
	if sendCoreError(w, err) {
		return
	}
	list, err := a.views(servers)
	Send(w, list, err)
}

func (a *Api) CreateServer(w http.ResponseWriter, r *http.Request) {
	req := &core.ServerCreate{}
	if !decodeJSON(w, r, req) {
		return
	}
	c := ClaimsFrom(r)
	s, err := a.core.CreateServer(c.UserID, c.Name, req)
	a.sendView(w, s, err)
}

func (a *Api) GetServer(w http.ResponseWriter, r *http.Request) {
	s, err := a.core.GetServerFor(mux.Vars(r)["id"], ClaimsFrom(r))
	a.sendView(w, s, err)
}

func (a *Api) UpdateServer(w http.ResponseWriter, r *http.Request) {
	req := &core.ServerUpdate{}
	if !decodeJSON(w, r, req) {
		return
	}
	s, err := a.core.GetServerFor(mux.Vars(r)["id"], ClaimsFrom(r))
	if err == nil {
		s, err = a.core.UpdateServer(s, req, ClaimsFrom(r).UserID)
	}
	a.sendView(w, s, err)
}

// DeleteServer starts the removal; ?purge=true deletes the world too.
func (a *Api) DeleteServer(w http.ResponseWriter, r *http.Request) {
	s, err := a.core.GetServerFor(mux.Vars(r)["id"], ClaimsFrom(r))
	if err == nil {
		s, err = a.core.DeleteServer(s, r.URL.Query().Get("purge") == "true", ClaimsFrom(r).UserID)
	}
	a.sendView(w, s, err)
}

// ForgetServer deletes the row without waiting for the agent (admins only).
func (a *Api) ForgetServer(w http.ResponseWriter, r *http.Request) {
	s, err := a.repos.ServerRepo.GetByID(mux.Vars(r)["id"])
	if err == nil && s == nil {
		err = core.ErrNotFound
	}
	if err == nil {
		err = a.core.ForgetServer(s, ClaimsFrom(r).UserID)
	}
	if !sendCoreError(w, err) {
		w.WriteHeader(http.StatusNoContent)
	}
}
