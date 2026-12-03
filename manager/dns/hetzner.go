package dns

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"
)

const (
	ownerLabel = "managed-by"
	ownerValue = "luanti-hosting"
	ttl        = 300
)

// Hetzner manages records in a zone of Hetzner's DNS (the Cloud API's zones).
// Records it creates carry the label managed-by=luanti-hosting; List returns
// only those, so records an admin made by hand are never deleted.
type Hetzner struct {
	hc       *hcloud.Client
	zoneName string

	mu   sync.Mutex
	zone *hcloud.Zone
}

func NewHetzner(token, zoneName string) *Hetzner {
	return &Hetzner{
		hc:       hcloud.NewClient(hcloud.WithToken(token), hcloud.WithApplication("luanti-hosting", "")),
		zoneName: strings.Trim(strings.ToLower(zoneName), "."),
	}
}

func (h *Hetzner) getZone(ctx context.Context) (*hcloud.Zone, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.zone != nil {
		return h.zone, nil
	}
	z, _, err := h.hc.Zone.GetByName(ctx, h.zoneName)
	if err != nil {
		return nil, fmt.Errorf("get zone %q: %w", h.zoneName, err)
	}
	if z == nil {
		return nil, fmt.Errorf("zone %q not found", h.zoneName)
	}
	h.zone = z
	return z, nil
}

// relName turns "srv.luanti.example.org" into "srv.luanti" for zone example.org.
func (h *Hetzner) relName(fqdn string) (string, error) {
	if fqdn == h.zoneName {
		return "@", nil
	}
	rel, ok := strings.CutSuffix(fqdn, "."+h.zoneName)
	if !ok {
		return "", fmt.Errorf("%q is outside the zone %q", fqdn, h.zoneName)
	}
	return rel, nil
}

func (h *Hetzner) fqdn(rel string) string {
	if rel == "@" {
		return h.zoneName
	}
	return rel + "." + h.zoneName
}

// value converts to the zone-file form: CNAME targets are absolute (trailing dot).
func value(r Record) string {
	if r.Type == TypeCNAME {
		return r.Value + "."
	}
	return r.Value
}

func (h *Hetzner) List(ctx context.Context) ([]Record, error) {
	z, err := h.getZone(ctx)
	if err != nil {
		return nil, err
	}
	sets, err := h.hc.Zone.AllRRSetsWithOpts(ctx, z, hcloud.ZoneRRSetListOpts{
		ListOpts: hcloud.ListOpts{LabelSelector: ownerLabel + "=" + ownerValue},
		Type:     []hcloud.ZoneRRSetType{hcloud.ZoneRRSetTypeA, hcloud.ZoneRRSetTypeAAAA, hcloud.ZoneRRSetTypeCNAME},
	})
	if err != nil {
		return nil, fmt.Errorf("list records: %w", err)
	}
	list := make([]Record, 0, len(sets))
	for _, s := range sets {
		r := Record{Name: h.fqdn(s.Name), Type: RecordType(s.Type)}
		if len(s.Records) > 0 {
			r.Value = strings.TrimSuffix(strings.ToLower(s.Records[0].Value), ".")
		}
		if len(s.Records) > 1 {
			r.Value += " (+more)" // never equal to a desired value: Ensure rewrites the set
		}
		list = append(list, r)
	}
	return list, nil
}

func (h *Hetzner) Ensure(ctx context.Context, r Record) error {
	z, err := h.getZone(ctx)
	if err != nil {
		return err
	}
	name, err := h.relName(r.Name)
	if err != nil {
		return err
	}
	records := []hcloud.ZoneRRSetRecord{{Value: value(r)}}

	cur, _, err := h.hc.Zone.GetRRSetByNameAndType(ctx, z, name, hcloud.ZoneRRSetType(r.Type))
	if err != nil {
		return fmt.Errorf("get %s: %w", r.Key(), err)
	}
	if cur != nil {
		cur.Zone = z
	}
	if cur == nil {
		_, _, err = h.hc.Zone.CreateRRSet(ctx, z, hcloud.ZoneRRSetCreateOpts{
			Name:    name,
			Type:    hcloud.ZoneRRSetType(r.Type),
			TTL:     hcloud.Ptr(ttl),
			Labels:  map[string]string{ownerLabel: ownerValue},
			Records: records,
		})
		if err != nil {
			return fmt.Errorf("create %s: %w", r, err)
		}
		return nil
	}

	if cur.Labels[ownerLabel] != ownerValue {
		labels := map[string]string{}
		for k, v := range cur.Labels {
			labels[k] = v
		}
		labels[ownerLabel] = ownerValue
		if _, _, err = h.hc.Zone.UpdateRRSet(ctx, cur, hcloud.ZoneRRSetUpdateOpts{Labels: labels}); err != nil {
			return fmt.Errorf("label %s: %w", r.Key(), err)
		}
	}
	if !slices.EqualFunc(cur.Records, records, func(a, b hcloud.ZoneRRSetRecord) bool { return strings.EqualFold(a.Value, b.Value) }) {
		if _, _, err = h.hc.Zone.SetRRSetRecords(ctx, cur, hcloud.ZoneRRSetSetRecordsOpts{Records: records}); err != nil {
			return fmt.Errorf("update %s: %w", r, err)
		}
	}
	return nil
}

func (h *Hetzner) Delete(ctx context.Context, r Record) error {
	z, err := h.getZone(ctx)
	if err != nil {
		return err
	}
	name, err := h.relName(r.Name)
	if err != nil {
		return err
	}
	_, _, err = h.hc.Zone.DeleteRRSet(ctx, &hcloud.ZoneRRSet{Zone: z, Name: name, Type: hcloud.ZoneRRSetType(r.Type)})
	if err != nil && !hcloud.IsError(err, hcloud.ErrorCodeNotFound) {
		return fmt.Errorf("delete %s: %w", r.Key(), err)
	}
	return nil
}
