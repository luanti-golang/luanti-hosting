package relay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/luanti-hosting/luanti-hosting/relay/client"
	"github.com/sirupsen/logrus"
)

// maybeDiscoverIPs refreshes the public addresses not set in the config when
// discovery is due: at the first call, then every IPDiscoveryInterval. It
// retries at the next call while the manager answered neither family.
func (r *Relay) maybeDiscoverIPs(ctx context.Context) {
	if !r.cfg.IPDiscovery || (r.cfg.PublicIPv4 != "" && r.cfg.PublicIPv6 != "") {
		return
	}
	if !r.discoveredAt.IsZero() &&
		(r.cfg.IPDiscoveryInterval <= 0 || time.Since(r.discoveredAt) < r.cfg.IPDiscoveryInterval) {
		return
	}
	ipv4, ipv6 := r.ipv4, r.ipv6
	var v4, v6 lookup
	if r.cfg.PublicIPv4 == "" {
		v4 = r.whoami(ctx, "tcp4")
	}
	if r.cfg.PublicIPv6 == "" {
		v6 = r.whoami(ctx, "tcp6")
	}
	if !v4.answered && !v6.answered {
		// the manager is unreachable: keep what is known and try again next time
		return
	}
	first := r.discoveredAt.IsZero()
	r.discoveredAt = time.Now()
	// a family the manager did not see is gone, as it answered the other one
	if r.cfg.PublicIPv4 == "" {
		ipv4 = v4.ip
	}
	if r.cfg.PublicIPv6 == "" {
		ipv6 = v6.ip
	}
	if ipv4 != r.ipv4 || ipv6 != r.ipv6 || first {
		logrus.WithFields(logrus.Fields{"ipv4": ipv4, "ipv6": ipv6}).Info("public addresses discovered")
	}
	r.ipv4, r.ipv6 = ipv4, ipv6
}

type lookup struct {
	ip       string
	answered bool // the manager was reached, with or without an address
}

// whoami asks the manager for the address it sees when the relay connects over
// network. A manager without the endpoint counts as answered, without address.
func (r *Relay) whoami(ctx context.Context, network string) lookup {
	ip, err := r.api.Whoami(ctx, network)
	if err != nil {
		if client.StatusCode(err) == http.StatusNotFound {
			logrus.Debug("the manager does not support address discovery")
			return lookup{answered: true}
		}
		var netErr net.Error
		if errors.As(err, &netErr) || errors.Is(err, context.Canceled) {
			logrus.WithError(err).WithField("network", network).Debug("address discovery failed")
		} else {
			logrus.WithError(err).WithField("network", network).Warn("address discovery failed")
		}
		return lookup{}
	}
	ip, err = checkDiscovered(ip, network)
	if err != nil {
		logrus.WithError(err).Warn("address discovery: ignoring the manager's answer")
		return lookup{answered: true}
	}
	return lookup{ip: ip, answered: true}
}

// checkDiscovered rejects an answer that is no address of the asked family and
// warns about one that is not public, e.g. when the manager sits behind a
// reverse proxy without TRUST_PROXY=true. It returns the address in its
// canonical form.
func checkDiscovered(ip, network string) (string, error) {
	addr := net.ParseIP(ip)
	if addr == nil {
		return "", fmt.Errorf("%q is not an IP address", ip)
	}
	if (addr.To4() != nil) != (network == "tcp4") {
		return "", fmt.Errorf("%s is not an address of %s", ip, network)
	}
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		logrus.WithField("ip", ip).Warn("the manager sees a non-public address: set PUBLIC_IPV4/PUBLIC_IPV6, or TRUST_PROXY=true on a manager behind a reverse proxy")
	}
	return addr.String(), nil
}
