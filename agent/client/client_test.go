package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agent/client"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, strconv.Itoa(agentapi.ProtocolVersion), r.Header.Get(agentapi.ProtocolHeader))
		switch r.URL.Path {
		case agentapi.BasePath + "/register":
			assert.Empty(t, r.Header.Get("Authorization"))
			req := &agentapi.RegisterRequest{}
			require.NoError(t, json.NewDecoder(r.Body).Decode(req))
			assert.Equal(t, "tok", req.RegistrationToken)
			json.NewEncoder(w).Encode(&agentapi.RegisterResponse{AgentSecret: "s3cret"})
		case agentapi.BasePath + "/heartbeat":
			if r.Header.Get("Authorization") != agentapi.AuthorizationHeader("id", "s3cret") {
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(&agentapi.ErrorResponse{Code: 401, Message: "invalid agent credentials"})
				return
			}
			json.NewEncoder(w).Encode(&agentapi.HeartbeatResponse{DesiredRevision: 7})
		default:
			w.WriteHeader(http.StatusBadGateway) // no json body
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	c := client.New(srv.URL + "/")
	_, err := c.Heartbeat(ctx, &agentapi.HeartbeatRequest{})
	assert.ErrorContains(t, err, "no agent credentials")

	reg, err := c.Register(ctx, &agentapi.RegisterRequest{AgentID: "id", RegistrationToken: "tok"})
	require.NoError(t, err)
	assert.Equal(t, "s3cret", reg.AgentSecret)

	c.SetCredentials("id", "wrong")
	_, err = c.Heartbeat(ctx, &agentapi.HeartbeatRequest{})
	assert.Equal(t, 401, client.StatusCode(err))
	assert.ErrorContains(t, err, "invalid agent credentials")

	c.SetCredentials("id", "s3cret")
	hb, err := c.Heartbeat(ctx, &agentapi.HeartbeatRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(7), hb.DesiredRevision)

	// a server that is not the manager
	_, err = client.New(srv.URL+"/elsewhere").Register(ctx, &agentapi.RegisterRequest{})
	assert.Equal(t, 502, client.StatusCode(err))
	assert.ErrorContains(t, err, "Bad Gateway")
}
