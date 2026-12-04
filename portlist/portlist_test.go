package portlist_test

import (
	"testing"

	"github.com/luanti-hosting/luanti-hosting/portlist"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	ports, err := portlist.Parse(" 30005, 30000-30002 ,30001,,30003", 0)
	require.NoError(t, err)
	assert.Equal(t, []int{30000, 30001, 30002, 30003, 30005}, ports)
	assert.Equal(t, "30000-30003,30005", portlist.Format(ports))
	assert.Equal(t, []portlist.Range{{30000, 30003}, {30005, 30005}}, portlist.Ranges(ports))

	ports, err = portlist.Parse("", 0)
	require.NoError(t, err)
	assert.Empty(t, ports)
	assert.Equal(t, "", portlist.Format(ports))

	_, err = portlist.Parse("1-200", 200)
	require.NoError(t, err)
	_, err = portlist.Parse("1-200,300", 200)
	assert.Error(t, err)
	// a huge range is rejected before it is expanded
	_, err = portlist.Parse("1-65535", 10)
	assert.Error(t, err)

	for _, bad := range []string{"0", "65536", "a", "10-5", "1-", "-5", "1-2-3", "30000:30001"} {
		_, err := portlist.Parse(bad, 0)
		assert.Error(t, err, bad)
	}
}
