package web

import (
	"net/http"

	"github.com/luanti-hosting/luanti-hosting/manager/core"
)

func (a *Api) GetUpdateSettings(w http.ResponseWriter, _ *http.Request) {
	s, err := a.core.GetUpdateSettings()
	if !sendCoreError(w, err) {
		SendJSON(w, s)
	}
}

func (a *Api) SetUpdateSettings(w http.ResponseWriter, r *http.Request) {
	s := &core.UpdateSettings{}
	if !decodeJSON(w, r, s) {
		return
	}
	s, err := a.core.SetUpdateSettings(s, ClaimsFrom(r).UserID)
	if !sendCoreError(w, err) {
		SendJSON(w, s)
	}
}
