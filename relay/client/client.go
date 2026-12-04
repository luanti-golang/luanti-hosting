// Package client talks to the manager's relay API (agentapi.RelayBasePath).
// It shares the request and error handling with the agent's client.
package client

import (
	"context"
	"net/http"

	agentclient "github.com/luanti-hosting/luanti-hosting/agent/client"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
)

// StatusCode returns the HTTP status of a manager error in err's chain, or 0.
var StatusCode = agentclient.StatusCode

type Client struct {
	*agentclient.Base
}

// New creates a client for the manager at baseURL, e.g. https://hosting.example.
func New(baseURL string) *Client {
	return &Client{agentclient.NewBase(baseURL, agentapi.RelayBasePath, agentapi.RelayProtocolHeader, agentapi.RelayProtocolVersion)}
}

// SetCredentials sets the relay id and secret sent on every authenticated call.
func (c *Client) SetCredentials(relayID, secret string) {
	c.SetAuthorization(agentapi.RelayAuthorizationHeader(relayID, secret))
}

func (c *Client) Register(ctx context.Context, req *agentapi.RelayRegisterRequest) (*agentapi.RelayRegisterResponse, error) {
	resp := &agentapi.RelayRegisterResponse{}
	return resp, c.Call(ctx, http.MethodPost, "/register", false, req, resp)
}

// Whoami returns the address the manager sees this relay at when it connects
// over network, "tcp4" or "tcp6".
func (c *Client) Whoami(ctx context.Context, network string) (string, error) {
	resp := &agentapi.RelayWhoamiResponse{}
	err := c.ForNetwork(network).Call(ctx, http.MethodGet, "/whoami", false, nil, resp)
	return resp.IP, err
}

func (c *Client) Heartbeat(ctx context.Context, req *agentapi.RelayHeartbeatRequest) (*agentapi.RelayHeartbeatResponse, error) {
	resp := &agentapi.RelayHeartbeatResponse{}
	return resp, c.Call(ctx, http.MethodPost, "/heartbeat", true, req, resp)
}

func (c *Client) DesiredState(ctx context.Context) (*agentapi.RelayDesiredState, error) {
	resp := &agentapi.RelayDesiredState{}
	return resp, c.Call(ctx, http.MethodGet, "/desired-state", true, nil, resp)
}

func (c *Client) Status(ctx context.Context, report *agentapi.RelayStatusReport) error {
	return c.Call(ctx, http.MethodPost, "/status", true, report, nil)
}

// Update asks which version of its image the relay should run. It works for
// relays too old for the manager's protocol.
func (c *Client) Update(ctx context.Context) (*agentapi.UpdateInfo, error) {
	resp := &agentapi.UpdateInfo{}
	return resp, c.CallRoot(ctx, http.MethodGet, agentapi.RelayUpdatePath, true, nil, resp)
}
