package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createUser(t *testing.T, repos *db.Repositories, name string) *types.User {
	u := &types.User{Name: name, Type: types.UserTypeLocal, Role: types.UserRoleUser}
	require.NoError(t, repos.UserRepo.Insert(u))
	return u
}

func createRelay(t *testing.T, repos *db.Repositories, name string) *types.Relay {
	r := &types.Relay{Name: name, State: types.RelayStateCreated, TunnelPort: 7400,
		PortRangeStart: 40000, PortRangeEnd: 40009, DesiredRevision: 1}
	require.NoError(t, repos.RelayRepo.Insert(r))
	return r
}

// createNode creates a node behind a new relay named after it.
func createNode(t *testing.T, repos *db.Repositories, name string) *types.Node {
	return createNodeBehind(t, repos, name, createRelay(t, repos, "relay-"+name))
}

func createNodeBehind(t *testing.T, repos *db.Repositories, name string, r *types.Relay) *types.Node {
	n := &types.Node{Name: name, State: types.NodeStateCreated, MaxServers: 10, RelayID: r.ID, DesiredRevision: 1}
	require.NoError(t, repos.NodeRepo.Insert(n))
	return n
}

func createServer(t *testing.T, repos *db.Repositories, u *types.User, n *types.Node, dnsName string, port int) *types.Server {
	s := &types.Server{
		UserID: u.ID, NodeID: n.ID, RelayID: n.RelayID, Name: dnsName, DNSName: dnsName, Port: port,
		EngineVersion: "5.10.0", UIVersion: "latest", JWTKey: "jwt", MtuiModKey: "mod",
		Admin: "admin", State: types.ServerStateCreated,
	}
	require.NoError(t, repos.ServerRepo.Insert(s))
	return s
}

func TestUserRepository(t *testing.T) {
	repos := testutil.SetupRepos(t)

	u := createUser(t, repos, "alice")
	assert.NotEmpty(t, u.ID)
	assert.NotZero(t, u.Created)

	// duplicate name
	assert.Error(t, repos.UserRepo.Insert(&types.User{Name: "alice", Type: types.UserTypeLocal, Role: types.UserRoleUser}))

	// oauth lookup
	gh := &types.User{Name: "bob", Type: types.UserTypeGithub, ExternalID: "1234", Role: types.UserRoleUser}
	require.NoError(t, repos.UserRepo.Insert(gh))
	found, err := repos.UserRepo.GetByTypeAndExternalID(types.UserTypeGithub, "1234")
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, "bob", found.Name)

	// same external id on another provider is allowed, on the same provider not
	assert.NoError(t, repos.UserRepo.Insert(&types.User{Name: "bob2", Type: types.UserTypeDiscord, ExternalID: "1234", Role: types.UserRoleUser}))
	assert.Error(t, repos.UserRepo.Insert(&types.User{Name: "bob3", Type: types.UserTypeGithub, ExternalID: "1234", Role: types.UserRoleUser}))

	// update
	u.Role = types.UserRoleAdmin
	u.LastLogin = time.Now().Unix()
	require.NoError(t, repos.UserRepo.Update(u))
	u2, err := repos.UserRepo.GetByName("alice")
	require.NoError(t, err)
	assert.Equal(t, types.UserRoleAdmin, u2.Role)

	// not found returns nil, nil
	missing, err := repos.UserRepo.GetByName("nobody")
	assert.NoError(t, err)
	assert.Nil(t, missing)

	all, err := repos.UserRepo.GetAll()
	require.NoError(t, err)
	assert.Len(t, all, 3)

	require.NoError(t, repos.UserRepo.Delete(u.ID))
	u2, err = repos.UserRepo.GetByID(u.ID)
	assert.NoError(t, err)
	assert.Nil(t, u2)
}

func TestNodeRepository(t *testing.T) {
	repos := testutil.SetupRepos(t)

	n := createNode(t, repos, "node1")
	assert.Error(t, repos.NodeRepo.Insert(&types.Node{Name: "node1", RelayID: n.RelayID}), "duplicate name")
	assert.Error(t, repos.NodeRepo.Insert(&types.Node{Name: "norelay"}), "a node needs a relay")

	rev, err := repos.NodeRepo.IncrementRevision(n.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), rev)

	// offline detection
	n.State = types.NodeStateOnline
	n.LastSeen = time.Now().Add(-2 * time.Minute).Unix()
	require.NoError(t, repos.NodeRepo.Update(n))
	fresh := createNode(t, repos, "node2")
	fresh.State = types.NodeStateOnline
	fresh.LastSeen = time.Now().Unix()
	require.NoError(t, repos.NodeRepo.Update(fresh))

	offline, err := repos.NodeRepo.MarkOffline(time.Now().Add(-time.Minute).Unix())
	require.NoError(t, err)
	require.Len(t, offline, 1)
	assert.Equal(t, n.ID, offline[0].ID)
	assert.Equal(t, types.NodeStateOffline, offline[0].State)

	online, err := repos.NodeRepo.GetByState(types.NodeStateOnline)
	require.NoError(t, err)
	require.Len(t, online, 1)
	assert.Equal(t, "node2", online[0].Name)

	// the Update above carried the stale revision 1 and must not have rolled it back
	byName, err := repos.NodeRepo.GetByName("node1")
	require.NoError(t, err)
	assert.Equal(t, int64(2), byName.DesiredRevision)
}

func TestServerRepository(t *testing.T) {
	repos := testutil.SetupRepos(t)
	u := createUser(t, repos, "alice")
	n := createNode(t, repos, "node1")

	s1 := createServer(t, repos, u, n, "first", 40001)
	createServer(t, repos, u, n, "second", 40000)

	// unique dns name and (relay, port)
	assert.Error(t, repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: n.ID, RelayID: n.RelayID, Name: "x", DNSName: "first", Port: 40005,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))
	assert.Error(t, repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: n.ID, RelayID: n.RelayID, Name: "x", DNSName: "third", Port: 40001,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))
	assert.Error(t, repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: n.ID, Name: "x", DNSName: "fourth", Port: 40002,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}), "a server needs a relay")

	ports, err := repos.ServerRepo.UsedPorts(n.RelayID)
	require.NoError(t, err)
	assert.Equal(t, []int{40000, 40001}, ports)

	count, err := repos.ServerRepo.CountByNodeID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	list, err := repos.ServerRepo.GetByUserID(u.ID)
	require.NoError(t, err)
	assert.Len(t, list, 2)

	s1.State = types.ServerStateSetup
	s1.StatusMessage = "install a game in mtui"
	require.NoError(t, repos.ServerRepo.Update(s1))
	got, err := repos.ServerRepo.GetByDNSName("first")
	require.NoError(t, err)
	assert.Equal(t, types.ServerStateSetup, got.State)

	// a node with servers cannot be deleted
	assert.Error(t, repos.NodeRepo.Delete(n.ID))

	// deleting the user removes their servers
	require.NoError(t, repos.UserRepo.Delete(u.ID))
	list, err = repos.ServerRepo.GetByNodeID(n.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.NoError(t, repos.NodeRepo.Delete(n.ID))
}

func TestTransaction(t *testing.T) {
	repos := testutil.SetupRepos(t)
	u := createUser(t, repos, "alice")
	n := createNode(t, repos, "node1")

	// rollback: server insert and revision bump are both undone
	errBoom := errors.New("boom")
	err := repos.Transaction(func(tx *db.Repositories) error {
		createServer(t, tx, u, n, "rolledback", 40000)
		if _, err := tx.NodeRepo.IncrementRevision(n.ID); err != nil {
			return err
		}
		return errBoom
	})
	assert.ErrorIs(t, err, errBoom)

	got, err := repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), got.DesiredRevision)
	s, err := repos.ServerRepo.GetByDNSName("rolledback")
	require.NoError(t, err)
	assert.Nil(t, s)

	// commit
	require.NoError(t, repos.Transaction(func(tx *db.Repositories) error {
		createServer(t, tx, u, n, "committed", 40000)
		_, err := tx.NodeRepo.IncrementRevision(n.ID)
		return err
	}))
	got, err = repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), got.DesiredRevision)
}

func TestAuditLogRepository(t *testing.T) {
	repos := testutil.SetupRepos(t)
	u := createUser(t, repos, "alice")
	now := time.Now().Unix()

	require.NoError(t, repos.AuditLogRepo.Insert(&types.AuditLog{Type: types.AuditLogUserCreated, UserID: &u.ID, Timestamp: now - 10}))
	require.NoError(t, repos.AuditLogRepo.Insert(&types.AuditLog{Type: types.AuditLogNodeCreated, Message: "node1", Timestamp: now}))

	all, err := repos.AuditLogRepo.Search(&types.AuditLogSearch{FromTimestamp: now - 60, ToTimestamp: now + 60})
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, types.AuditLogNodeCreated, all[0].Type, "newest first")

	byUser, err := repos.AuditLogRepo.Search(&types.AuditLogSearch{FromTimestamp: now - 60, ToTimestamp: now + 60, UserID: &u.ID})
	require.NoError(t, err)
	assert.Len(t, byUser, 1)
}

func TestRelayRepository(t *testing.T) {
	repos := testutil.SetupRepos(t)
	u := createUser(t, repos, "alice")

	r := createRelay(t, repos, "relay1")
	assert.NotEmpty(t, r.ID)
	assert.Error(t, repos.RelayRepo.Insert(&types.Relay{Name: "relay1", TunnelPort: 7400, PortRangeStart: 40000, PortRangeEnd: 40009}), "unique name")
	assert.Error(t, repos.RelayRepo.Insert(&types.Relay{Name: "bad", TunnelPort: 0, PortRangeStart: 40000, PortRangeEnd: 40009}), "tunnel port")
	assert.Error(t, repos.RelayRepo.Insert(&types.Relay{Name: "bad", TunnelPort: 7400, PortRangeStart: 40010, PortRangeEnd: 40000}), "port range")

	rev, err := repos.RelayRepo.IncrementRevision(r.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), rev)

	// servers: a port is unique per relay, also across its nodes
	n := createNodeBehind(t, repos, "node1", r)
	other := createNodeBehind(t, repos, "node2", r)
	r2 := createRelay(t, repos, "relay2")
	third := createNodeBehind(t, repos, "node3", r2)
	srv := func(dnsName string, node *types.Node, port int) error {
		return repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: node.ID, RelayID: node.RelayID, Name: dnsName, DNSName: dnsName, Port: port,
			EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"})
	}
	require.NoError(t, srv("a", n, 40000))
	require.NoError(t, srv("b", n, 40001))
	assert.Error(t, srv("c", other, 40000), "port taken on the relay")
	require.NoError(t, srv("f", third, 40000), "the same port on another relay")

	ports, err := repos.ServerRepo.UsedPorts(r.ID)
	require.NoError(t, err)
	assert.Equal(t, []int{40000, 40001}, ports)
	count, err := repos.ServerRepo.CountByRelayID(r.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	// nodes behind a relay
	nodes, err := repos.NodeRepo.GetByRelayID(r.ID)
	require.NoError(t, err)
	require.Len(t, nodes, 2)
	require.NoError(t, repos.NodeRepo.IncrementRevisionByRelay(r.ID))
	got, err := repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), got.DesiredRevision)
	assert.Equal(t, r.ID, got.RelayID)

	// a relay in use cannot be deleted
	assert.Error(t, repos.RelayRepo.Delete(r.ID))

	// offline detection
	require.NoError(t, repos.RelayRepo.UpdateColumns(r2.ID, map[string]any{"state": types.RelayStateOnline, "last_seen": 100}))
	offline, err := repos.RelayRepo.MarkOffline(200)
	require.NoError(t, err)
	require.Len(t, offline, 1)
	assert.Equal(t, r2.ID, offline[0].ID)
}
