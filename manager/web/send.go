package web

import (
	"encoding/json"
	"net/http"

	"github.com/sirupsen/logrus"
)

type ErrorResponse struct {
	Success bool   `json:"success"`
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// SendError writes a json error. 5xx details are logged but not sent to the client.
func SendError(w http.ResponseWriter, code int, err error) {
	msg := err.Error()
	if code >= 500 {
		logrus.WithError(err).WithField("code", code).Error("http error")
		msg = http.StatusText(code)
	}
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(&ErrorResponse{Code: code, Message: msg})
}

func SendJSON(w http.ResponseWriter, o any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	if err := json.NewEncoder(w).Encode(o); err != nil {
		logrus.WithError(err).Warn("json encode")
	}
}

// Send writes o, or a 500 if err is set.
func Send(w http.ResponseWriter, o any, err error) {
	if err != nil {
		SendError(w, http.StatusInternalServerError, err)
		return
	}
	SendJSON(w, o)
}

// decodeJSON reads a json body (max 64 KiB), answering 400 itself on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, o any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(o); err != nil {
		SendError(w, http.StatusBadRequest, err)
		return false
	}
	return true
}
