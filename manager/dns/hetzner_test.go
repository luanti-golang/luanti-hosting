package dns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"
	"github.com/hetznercloud/hcloud-go/v2/hcloud/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeZoneAPI implements the few hcloud zone endpoints the provider uses.
type fakeZoneAPI struct {
	mu   sync.Mutex
	sets map[string]*schema.ZoneRRSet // "name/type"
}

func (f *fakeZoneAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	send := func(code int, o any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(o)
	}
	notFound := func() {
		send(404, map[string]any{"error": map[string]string{"code": "not_found", "message": "not found"}})
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "zones" && r.Method == "GET":
		if parts[1] != "example.org" {
			notFound()
			return
		}
		send(200, schema.ZoneGetResponse{Zone: schema.Zone{ID: 1, Name: "example.org"}})

	case len(parts) == 3 && parts[2] == "rrsets" && r.Method == "GET":
		resp := schema.ZoneRRSetListResponse{RRSets: []schema.ZoneRRSet{}}
		for _, s := range f.sets {
			if r.URL.Query().Get("label_selector") == "managed-by=luanti-hosting" && s.Labels["managed-by"] != "luanti-hosting" {
				continue
			}
			resp.RRSets = append(resp.RRSets, *s)
		}
		send(200, resp)

	case len(parts) == 3 && parts[2] == "rrsets" && r.Method == "POST":
		req := schema.ZoneRRSetCreateRequest{}
		json.NewDecoder(r.Body).Decode(&req)
		s := &schema.ZoneRRSet{ID: req.Name + "/" + req.Type, Name: req.Name, Type: req.Type, TTL: req.TTL, Records: req.Records, Zone: 1}
		if req.Labels != nil {
			s.Labels = *req.Labels
		}
		f.sets[s.ID] = s
		send(201, schema.ZoneRRSetCreateResponse{RRSet: *s, Action: schema.Action{ID: 1, Status: "success"}})

	case len(parts) >= 5 && parts[2] == "rrsets":
		s := f.sets[parts[3]+"/"+parts[4]]
		if s == nil {
			notFound()
			return
		}
		switch {
		case len(parts) == 5 && r.Method == "GET":
			send(200, schema.ZoneRRSetGetResponse{RRSet: *s})
		case len(parts) == 5 && r.Method == "PUT":
			req := schema.ZoneRRSetUpdateRequest{}
			json.NewDecoder(r.Body).Decode(&req)
			s.Labels = *req.Labels
			send(200, schema.ZoneRRSetUpdateResponse{RRSet: *s})
		case len(parts) == 5 && r.Method == "DELETE":
			delete(f.sets, s.ID)
			send(201, map[string]any{"action": schema.Action{ID: 2, Status: "success"}})
		case len(parts) == 7 && parts[6] == "set_records":
			req := schema.ZoneRRSetSetRecordsRequest{}
			json.NewDecoder(r.Body).Decode(&req)
			s.Records = req.Records
			send(201, map[string]any{"action": schema.Action{ID: 3, Status: "success"}})
		default:
			notFound()
		}
	default:
		notFound()
	}
}

func TestHetzner(t *testing.T) {
	api := &fakeZoneAPI{sets: map[string]*schema.ZoneRRSet{
		// made by hand: never listed, never deleted
		"www/A": {ID: "www/A", Name: "www", Type: "A", Records: []schema.ZoneRRSetRecord{{Value: "198.51.100.1"}}},
		// taken over when it is desired
		"n1.node.luanti/A": {ID: "n1.node.luanti/A", Name: "n1.node.luanti", Type: "A", Records: []schema.ZoneRRSetRecord{{Value: "198.51.100.2"}}},
	}}
	srv := httptest.NewServer(api)
	defer srv.Close()

	h := NewHetzner("token", "Example.org.")
	h.hc = hcloud.NewClient(hcloud.WithToken("token"), hcloud.WithEndpoint(srv.URL), hcloud.WithPollOpts(hcloud.PollOpts{}))
	ctx := context.Background()

	list, err := h.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, list)

	node := Record{Name: "n1.node.luanti.example.org", Type: TypeA, Value: "203.0.113.5"}
	server := Record{Name: "srv.luanti.example.org", Type: TypeCNAME, Value: "n1.node.luanti.example.org"}
	require.NoError(t, h.Ensure(ctx, node))
	require.NoError(t, h.Ensure(ctx, server))
	require.NoError(t, h.Ensure(ctx, server), "idempotent")
	assert.Equal(t, "n1.node.luanti.example.org.", api.sets["srv.luanti/CNAME"].Records[0].Value, "absolute target")
	assert.Equal(t, "203.0.113.5", api.sets["n1.node.luanti/A"].Records[0].Value)

	list, err = h.List(ctx)
	require.NoError(t, err)
	ensure, remove := Diff([]Record{node, server}, list)
	assert.Empty(t, ensure, "values read back equal the desired ones")
	assert.Empty(t, remove)

	require.NoError(t, h.Delete(ctx, server))
	require.NoError(t, h.Delete(ctx, server), "missing is fine")
	assert.Contains(t, api.sets, "www/A")

	assert.ErrorContains(t, h.Ensure(ctx, Record{Name: "srv.other.org", Type: TypeA, Value: "1.2.3.4"}), "outside the zone")
}

func TestDiff(t *testing.T) {
	a := Record{Name: "a.x", Type: TypeA, Value: "1.1.1.1"}
	b := Record{Name: "b.x", Type: TypeCNAME, Value: "a.x"}
	stale := Record{Name: "c.x", Type: TypeA, Value: "2.2.2.2"}
	changed := Record{Name: "a.x", Type: TypeA, Value: "9.9.9.9"}

	ensure, remove := Diff([]Record{a, b}, []Record{changed, stale})
	assert.ElementsMatch(t, []Record{a, b}, ensure)
	assert.Equal(t, []Record{stale}, remove)
}
