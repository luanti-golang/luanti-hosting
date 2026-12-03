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

func createNode(t *testing.T, repos *db.Repositories, name string) *types.Node {
	n := &types.Node{
		Name: name, State: types.NodeStateCreated, MaxServers: 10,
		PortRangeStart: 30000, PortRangeEnd: 30999, DesiredRevision: 1,
	}
	require.NoError(t, repos.NodeRepo.Insert(n))
	return n
}

func createServer(t *testing.T, repos *db.Repositories, u *types.User, n *types.Node, dnsName string, port int) *types.Server {
	s := &types.Server{
		UserID: u.ID, NodeID: n.ID, Name: dnsName, DNSName: dnsName, Port: port,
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
	assert.Error(t, repos.NodeRepo.Insert(&types.Node{Name: "node1", PortRangeStart: 1, PortRangeEnd: 2}), "duplicate name")
	assert.Error(t, repos.NodeRepo.Insert(&types.Node{Name: "bad", PortRangeStart: 31000, PortRangeEnd: 30000}), "invalid range")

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

	s1 := createServer(t, repos, u, n, "first", 30001)
	createServer(t, repos, u, n, "second", 30000)

	// unique dns name and (node, port)
	assert.Error(t, repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: n.ID, Name: "x", DNSName: "first", Port: 30005,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))
	assert.Error(t, repos.ServerRepo.Insert(&types.Server{UserID: u.ID, NodeID: n.ID, Name: "x", DNSName: "third", Port: 30001,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))

	ports, err := repos.ServerRepo.UsedPorts(n.ID)
	require.NoError(t, err)
	assert.Equal(t, []int{30000, 30001}, ports)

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
		createServer(t, tx, u, n, "rolledback", 30000)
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
		createServer(t, tx, u, n, "committed", 30000)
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
