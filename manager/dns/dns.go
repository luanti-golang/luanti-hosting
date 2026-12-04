// Package dns manages the DNS records the manager owns: one A/AAAA set per
// relay and one CNAME per server (pointing at its relay). Providers only touch records they created,
// so a zone can hold other records too.
package dns

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

type RecordType string

const (
	TypeA     RecordType = "A"
	TypeAAAA  RecordType = "AAAA"
	TypeCNAME RecordType = "CNAME"
)

// Record is one name with one value. Name and a CNAME's value are fully
// qualified, lower case and without a trailing dot.
type Record struct {
	Name  string     `json:"name"`
	Type  RecordType `json:"type"`
	Value string     `json:"value"`
}

func (r Record) Key() string { return string(r.Type) + " " + r.Name }

func (r Record) String() string { return fmt.Sprintf("%s %s %s", r.Name, r.Type, r.Value) }

type Provider interface {
	// List returns the records this manager owns.
	List(ctx context.Context) ([]Record, error)
	// Ensure creates the record or sets its value.
	Ensure(ctx context.Context, r Record) error
	// Delete removes a record; a missing one is no error.
	Delete(ctx context.Context, r Record) error
}

// New returns the provider the configuration names.
func New(cfg *types.Config) (Provider, error) {
	switch cfg.DNSProvider {
	case types.DNSProviderHetzner:
		return NewHetzner(cfg.HetznerDNSToken, cfg.HetznerZoneName), nil
	case types.DNSProviderNone, "":
		return None{}, nil
	}
	return nil, fmt.Errorf("unknown dns provider %q", cfg.DNSProvider)
}

// Diff returns what to ensure and what to delete to get from actual to desired.
func Diff(desired, actual []Record) (ensure, remove []Record) {
	have := map[string]Record{}
	for _, r := range actual {
		have[r.Key()] = r
	}
	want := map[string]bool{}
	for _, r := range desired {
		want[r.Key()] = true
		if cur, ok := have[r.Key()]; !ok || !strings.EqualFold(cur.Value, r.Value) {
			ensure = append(ensure, r)
		}
	}
	for _, r := range actual {
		if !want[r.Key()] {
			remove = append(remove, r)
		}
	}
	return ensure, remove
}

// None manages nothing: admins point their own (wildcard) records at nodes.
type None struct{}

func (None) List(context.Context) ([]Record, error) { return nil, nil }
func (None) Ensure(context.Context, Record) error   { return nil }
func (None) Delete(context.Context, Record) error   { return nil }

// Memory keeps records in memory, for tests.
type Memory struct {
	mu      sync.Mutex
	records map[string]Record
}

func (m *Memory) List(context.Context) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]Record, 0, len(m.records))
	for _, r := range m.records {
		list = append(list, r)
	}
	slices.SortFunc(list, func(a, b Record) int { return strings.Compare(a.Key(), b.Key()) })
	return list, nil
}

func (m *Memory) Ensure(_ context.Context, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.records == nil {
		m.records = map[string]Record{}
	}
	m.records[r.Key()] = r
	return nil
}

func (m *Memory) Delete(_ context.Context, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, r.Key())
	return nil
}
