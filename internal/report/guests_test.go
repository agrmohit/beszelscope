package report

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
)

func guest(sys hub.System, vmid int, name string, f func(*hub.Guest)) hub.Guest {
	g := hub.Guest{
		System: sys.ID, VMID: vmid, Name: name, Type: "qemu", Status: "running", CPU: 2.5, MaxCPU: 4,
		Mem: 1 << 30, MaxMem: 4 << 30, MaxDisk: 32 << 30, NetSent: 100, NetRecv: 200, DiskRead: 300, DiskWrite: 400,
		Uptime: 3600, Updated: now.Add(-20 * time.Second).UnixMilli(),
	}
	if f != nil {
		f(&g)
	}
	return g
}

func TestDetailGuests(t *testing.T) {
	up := upSystem()
	row := func(name string, vmid string, extra string) string {
		return `{"name":"` + name + `","vmid":` + vmid + `,"type":"qemu","status":"running"` + extra +
			`,"host_cpu_pct":2.5,"vcpus":4,"mem_bytes":1073741824,"mem_max_bytes":4294967296,"disk_max_bytes":34359738368,` +
			`"net_sent_bytes_per_s":100,"net_recv_bytes_per_s":200,"disk_read_bytes_per_s":300,"disk_write_bytes_per_s":400,"uptime_s":3600,"age_s":20}`
	}
	tests := []struct {
		name    string
		sys     hub.System
		guests  []hub.Guest
		readErr error
		opts    DetailOptions
		want    string
	}{
		{
			name: "problem rows first, running before stopped, then cpu; tags split; LXC disk use; other systems and stale rows ignored", sys: up,
			guests: []hub.Guest{
				guest(up, 100, "web", nil),
				guest(up, 101, "dns", func(g *hub.Guest) { g.Type, g.Disk, g.CPU, g.Tags = "lxc", 1<<30, 9, "infra;dns" }),
				guest(up, 102, "old", func(g *hub.Guest) {
					g.Status, g.CPU, g.Mem, g.NetSent, g.NetRecv, g.DiskRead, g.DiskWrite, g.Uptime = "stopped", 0, 0, 0, 0, 0, 0, 0
				}),
				guest(up, 103, "db", func(g *hub.Guest) { g.HAState = "error" }),
				guest(up, 104, "gone", func(g *hub.Guest) { g.Updated = now.Add(-5 * time.Minute).UnixMilli() }),
				guest(hub.System{ID: "otherotherother"}, 105, "far", nil),
			},
			want: `{"hints":null,"section":{"counts":{"total":4,"shown":4,"truncated":false},"running":3,"not_running":1,"rows":[` +
				`{"name":"db","vmid":103,"type":"qemu","status":"running","ha_state":"error","host_cpu_pct":2.5,"vcpus":4,"mem_bytes":1073741824,"mem_max_bytes":4294967296,"disk_max_bytes":34359738368,"net_sent_bytes_per_s":100,"net_recv_bytes_per_s":200,"disk_read_bytes_per_s":300,"disk_write_bytes_per_s":400,"uptime_s":3600,"age_s":20,"problems":["guest_ha_error"]},` +
				`{"name":"dns","vmid":101,"type":"lxc","status":"running","tags":["infra","dns"],"host_cpu_pct":9,"vcpus":4,"mem_bytes":1073741824,"mem_max_bytes":4294967296,"disk_bytes":1073741824,"disk_max_bytes":34359738368,"net_sent_bytes_per_s":100,"net_recv_bytes_per_s":200,"disk_read_bytes_per_s":300,"disk_write_bytes_per_s":400,"uptime_s":3600,"age_s":20},` +
				row("web", "100", "") + `,` +
				`{"name":"old","vmid":102,"type":"qemu","status":"stopped","host_cpu_pct":0,"vcpus":4,"mem_bytes":0,"mem_max_bytes":4294967296,"disk_max_bytes":34359738368,"net_sent_bytes_per_s":0,"net_recv_bytes_per_s":0,"disk_read_bytes_per_s":0,"disk_write_bytes_per_s":0,"age_s":20}]}}`,
		},
		{
			name: "HA wants it started but it is not running", sys: up,
			guests: []hub.Guest{guest(up, 100, "web", func(g *hub.Guest) { g.HAState, g.Status, g.CPU, g.Uptime = "started", "stopped", 0, 0 })},
			want: `{"hints":null,"section":{"counts":{"total":1,"shown":1,"truncated":false},"running":0,"not_running":1,"rows":[` +
				`{"name":"web","vmid":100,"type":"qemu","status":"stopped","ha_state":"started","host_cpu_pct":0,"vcpus":4,"mem_bytes":1073741824,"mem_max_bytes":4294967296,"disk_max_bytes":34359738368,"net_sent_bytes_per_s":100,"net_recv_bytes_per_s":200,"disk_read_bytes_per_s":300,"disk_write_bytes_per_s":400,"age_s":20,"problems":["guest_down"]}]}}`,
		},
		{
			name: "filter on a tag or vmid; problems_only", sys: up,
			guests: []hub.Guest{guest(up, 100, "web", func(g *hub.Guest) { g.Tags = "prod" }), guest(up, 200, "db", nil)},
			opts:   DetailOptions{Filter: "PROD"},
			want:   `{"hints":null,"section":{"counts":{"total":2,"shown":1,"truncated":false},"running":2,"rows":[` + row("web", "100", `,"tags":["prod"]`) + `]}}`,
		},
		{
			name: "sort by name keeps running guests before stopped ones", sys: up, opts: DetailOptions{Sort: SortName},
			guests: []hub.Guest{guest(up, 100, "a-old", func(g *hub.Guest) { g.Status, g.Uptime = "stopped", 0 }), guest(up, 200, "b-web", nil)},
			want: `{"hints":null,"section":{"counts":{"total":2,"shown":2,"truncated":false},"running":1,"not_running":1,"rows":[` + row("b-web", "200", "") + `,` +
				`{"name":"a-old","vmid":100,"type":"qemu","status":"stopped","host_cpu_pct":2.5,"vcpus":4,"mem_bytes":1073741824,"mem_max_bytes":4294967296,"disk_max_bytes":34359738368,"net_sent_bytes_per_s":100,"net_recv_bytes_per_s":200,"disk_read_bytes_per_s":300,"disk_write_bytes_per_s":400,"age_s":20}]}}`,
		},
		{
			name: "filter on a vmid", sys: up,
			guests: []hub.Guest{guest(up, 100, "web", nil), guest(up, 200, "db", nil)},
			opts:   DetailOptions{Filter: "200"},
			want:   `{"hints":null,"section":{"counts":{"total":2,"shown":1,"truncated":false},"running":2,"rows":[` + row("db", "200", "") + `]}}`,
		},
		{
			name: "none: names the agent setting", sys: up,
			want: `{"hints":null,"section":{"counts":{"total":0,"shown":0,"truncated":false},"running":0,"absent":["guests: none reported; Beszel reads Proxmox guests only from agents with PROXMOX_TOKEN (Beszel 0.22.0+)"]}}`,
		},
		{
			name: "a filter that matches no guest says so", sys: up, opts: DetailOptions{Filter: "gitea"},
			guests: []hub.Guest{guest(up, 100, "web", nil)},
			want:   `{"hints":["guests: no guest's name, vmid or tag contains \"gitea\""],"section":{"counts":{"total":1,"shown":0,"truncated":false},"running":1}}`,
		},
		{
			name: "the agent's last Proxmox poll failed", sys: pollFailed(up), guests: []hub.Guest{guest(up, 100, "web", func(g *hub.Guest) { g.Updated = now.Add(-10 * time.Minute).UnixMilli() })},
			want: `{"hints":null,"section":{"unavailable":"the agent has PROXMOX_TOKEN, but its last poll of Proxmox failed, so guests and their problems are unknown"}}`,
		},
		{name: "down system", sys: down(), guests: []hub.Guest{guest(up, 100, "web", nil)}, want: `{"hints":null,"section":{"unavailable":"system is down, last seen 19m ago"}}`},
		{name: "read failed", sys: up, readErr: errors.New("HTTP 503"), want: `{"hints":null,"section":{"unavailable":"could not read Proxmox guests: HTTP 503"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := DetailInput{FleetInput: FleetInput{Now: now, Guests: Read[[]hub.Guest]{Val: tt.guests, Err: tt.readErr}}, System: tt.sys}
			tt.opts.Sections = []Section{SectionGuests}
			r, err := Detail(in, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := listResult(t, r, r.Guests); got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// pollFailed is s with Proxmox set up on its agent but no guest counts: the
// agent's last poll of Proxmox failed.
func pollFailed(s hub.System) hub.System {
	s.Info.ProxmoxConfigured, s.Info.Proxmox = true, nil
	return s
}

func TestGuestProblems(t *testing.T) {
	sys := upSystem()
	updated := func(ago time.Duration) func(*hub.Guest) {
		return func(g *hub.Guest) { g.HAState, g.Updated = "error", now.Add(-ago).UnixMilli() }
	}
	tests := []struct {
		name     string
		sys      hub.System
		guests   []hub.Guest
		want     []string
		warnings []string
	}{
		{
			name: "HA error and fence; HA started but down; plain stopped and other HA states are fine", sys: sys,
			guests: []hub.Guest{
				guest(sys, 100, "a", func(g *hub.Guest) { g.HAState = "error" }),
				guest(sys, 101, "b", func(g *hub.Guest) { g.HAState = "fence" }),
				guest(sys, 102, "c", func(g *hub.Guest) { g.HAState, g.Status = "started", "stopped" }),
				guest(sys, 103, "d", func(g *hub.Guest) { g.Status = "stopped" }),
				guest(sys, 104, "e", func(g *hub.Guest) { g.HAState, g.Status = "stopped", "stopped" }),
				guest(sys, 105, "f", func(g *hub.Guest) { g.HAState = "started" }),
				guest(sys, 106, "g", func(g *hub.Guest) { g.HAState, g.Updated = "error", now.Add(-4*time.Minute).UnixMilli() }),
				guest(hub.System{ID: "other"}, 107, "h", func(g *hub.Guest) { g.HAState = "error" }),
			},
			want: []string{"web: guest_ha_error(2)@guests: a, b", "web: guest_down(1)@guests: c"},
		},
		{
			name: "HA wants a paused or suspended guest started", sys: sys,
			guests: []hub.Guest{
				guest(sys, 100, "a", func(g *hub.Guest) { g.HAState, g.Status = "started", "paused" }),
				guest(sys, 101, "b", func(g *hub.Guest) { g.HAState, g.Status = "started", "suspended" }),
			},
			want: []string{"web: guest_down(2)@guests: a, b"},
		},
		{
			name: "a row is live up to 3 minutes old", sys: sys,
			guests: []hub.Guest{guest(sys, 100, "a", updated(179*time.Second)), guest(sys, 101, "b", updated(180*time.Second)), guest(sys, 102, "c", updated(181*time.Second))},
			want:   []string{"web: guest_ha_error(2)@guests: a, b"},
		},
		{
			name: "a failed Proxmox poll warns", sys: pollFailed(sys), guests: []hub.Guest{guest(sys, 100, "a", updated(10*time.Minute))},
			warnings: []string{"web: the agent's last Proxmox poll failed, so guest problems may be missing"},
		},
		{
			name: "a down server's old poll state does not warn", sys: func() hub.System { s := pollFailed(down()); s.Info.LastSeen = now.Unix(); return s }(),
			want: []string{"web: status_down(0)@summary: down for 0s"},
		},
		{name: "no guests", sys: sys, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Fleet(FleetInput{Now: now, Systems: []hub.System{tt.sys}, Guests: ok(tt.guests)}, FleetOptions{})
			if got := problems(r); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
			if !reflect.DeepEqual(r.Warnings, tt.warnings) {
				t.Errorf("warnings %q, want %q", r.Warnings, tt.warnings)
			}
		})
	}
}

func TestSummaryGuests(t *testing.T) {
	up := upSystem()
	counted := upSystem()
	counted.Info.Proxmox = []uint16{4, 3}
	tests := []struct {
		name     string
		sys      hub.System
		want     string // summary guests
		warnings []string
	}{
		{name: "counts from the agent", sys: counted, want: `{"total":4,"running":3}`},
		{name: "counts from an agent with PROXMOX_TOKEN", sys: func() hub.System { s := counted; s.Info.ProxmoxConfigured = true; return s }(), want: `{"total":4,"running":3}`},
		{name: "an empty node", sys: func() hub.System { s := upSystem(); s.Info.Proxmox = []uint16{0, 0}; return s }(), want: `{"total":0,"running":0}`},
		{name: "no Proxmox on the agent", sys: up, want: "null"},
		{name: "a failed poll warns", sys: pollFailed(up), want: "null", warnings: []string{"the agent's last Proxmox poll failed, so guest problems may be missing"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Detail(DetailInput{FleetInput: FleetInput{Now: now}, System: tt.sys}, DetailOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := asJSON(t, r.Summary.Guests); got != tt.want {
				t.Errorf("guests %s, want %s", got, tt.want)
			}
			if !reflect.DeepEqual(r.Warnings, tt.warnings) {
				t.Errorf("warnings %q, want %q", r.Warnings, tt.warnings)
			}
		})
	}
}
