package core

import (
	"context"
	"errors"

	"github.com/luanti-hosting/luanti-hosting/manager/dns"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/sirupsen/logrus"
)

// TriggerDNS asks the background loop to reconcile DNS soon.
func (c *Core) TriggerDNS() {
	select {
	case c.dnsTrigger <- struct{}{}:
	default:
	}
}

// DesiredDNSRecords lists the records that should exist: A/AAAA
// {node}.node{suffix} per node with a known address, and a CNAME
// {dns_name}{suffix} to its node per server that is not being removed.
func (c *Core) DesiredDNSRecords() ([]dns.Record, error) {
	if c.cfg.ServerDomainSuffix == "" {
		return nil, nil
	}
	nodes, err := c.repos.NodeRepo.GetAll()
	if err != nil {
		return nil, err
	}
	servers, err := c.repos.ServerRepo.GetAll()
	if err != nil {
		return nil, err
	}

	records := []dns.Record{}
	nodeName := map[string]string{}
	for _, n := range nodes {
		fqdn := c.NodeFQDN(n)
		if n.IPv4 != "" {
			records = append(records, dns.Record{Name: fqdn, Type: dns.TypeA, Value: n.IPv4})
		}
		if n.IPv6 != "" {
			records = append(records, dns.Record{Name: fqdn, Type: dns.TypeAAAA, Value: n.IPv6})
		}
		if n.IPv4 != "" || n.IPv6 != "" {
			nodeName[n.ID] = fqdn
		}
	}
	for _, s := range servers {
		target := nodeName[s.NodeID]
		if target == "" || s.State == types.ServerStateRemoving || s.State == types.ServerStateRemoved {
			continue
		}
		records = append(records, dns.Record{Name: c.ServerFQDN(s), Type: dns.TypeCNAME, Value: target})
	}
	return records, nil
}

// ReconcileDNS makes the provider's records match DesiredDNSRecords. Records
// the provider holds that are no longer desired (removed servers, also after a
// manager restart) are deleted. It does nothing without SERVER_DOMAIN_SUFFIX.
func (c *Core) ReconcileDNS(ctx context.Context) error {
	if c.cfg.ServerDomainSuffix == "" {
		return nil
	}
	desired, err := c.DesiredDNSRecords()
	if err != nil {
		return err
	}
	actual, err := c.dns.List(ctx)
	if err != nil {
		return err
	}
	ensure, remove := dns.Diff(desired, actual)
	var errs []error
	for _, r := range ensure {
		if err = c.dns.Ensure(ctx, r); err != nil {
			errs = append(errs, err)
			continue
		}
		logrus.WithField("record", r.String()).Info("dns record set")
	}
	for _, r := range remove {
		if err = c.dns.Delete(ctx, r); err != nil {
			errs = append(errs, err)
			continue
		}
		logrus.WithField("record", r.String()).Info("dns record deleted")
	}
	return errors.Join(errs...)
}
