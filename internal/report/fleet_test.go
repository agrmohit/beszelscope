package report

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
	"github.com/agrmohit/beszelscope/internal/hub/hubtest"
)

var update = flag.Bool("update", false, "rewrite golden files")

var now = time.Date(2026, 10, 30, 22, 0, 0, 0, time.UTC)

var captured = hubtest.CapturedAt()

func ago(d time.Duration) hub.Time { return hub.Time{Time: now.Add(-d)} }

func upSystem() hub.System {
	return hub.System{
		ID: "aaaaaaaaaaaaaa1", Name: "web", Status: "up", Updated: ago(30 * time.Second),
		Info: hub.SystemInfo{
			CPU: 12.345, MemPct: 70.04, DiskPct: 50, BandwidthBytes: 2048, AgentVersion: "0.21.1",
			LoadAvg: [3]float64{2, 1, 1}, Threads: 8, DashTemp: 48.26, Uptime: 3600,
		},
	}
}

func TestResolve(t *testing.T) {
	systems := []hub.System{
		{ID: "aaaaaaaaaaaaaa1", Name: "web-01"},
		{ID: "aaaaaaaaaaaaaa2", Name: "web-02"},
		{ID: "aaaaaaaaaaaaaa3", Name: "NAS"},
		{ID: "aaaaaaaaaaaaaa4", Name: "db"},
		{ID: "aaaaaaaaaaaaaa5", Name: "db-replica"},
	}
	tests := []struct {
		name    string
		ref     string
		want    string // system ID, or "" for an error
		wantErr string
	}{
		{name: "exact id", ref: "aaaaaaaaaaaaaa3", want: "aaaaaaaaaaaaaa3"},
		{name: "exact name", ref: "web-01", want: "aaaaaaaaaaaaaa1"},
		{name: "name ignores case", ref: "nas", want: "aaaaaaaaaaaaaa3"},
		{name: "unique prefix", ref: "N", want: "aaaaaaaaaaaaaa3"},
		{name: "exact name beats prefix", ref: "db", want: "aaaaaaaaaaaaaa4"},
		{name: "ambiguous prefix lists ids", ref: "web", wantErr: "web-01 (aaaaaaaaaaaaaa1), web-02 (aaaaaaaaaaaaaa2)"},
		{name: "unknown lists names", ref: "mail", wantErr: "known: NAS, db, db-replica, web-01, web-02"},
		{name: "empty", ref: "", wantErr: "empty system name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Resolve(systems, tt.ref)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got.ID != tt.want {
				t.Errorf("got %q (err %v), want %q", got.ID, err, tt.want)
			}
		})
	}
}

func TestByTags(t *testing.T) {
	systems := []hub.System{
		{ID: "1", Name: "web-01", Tags: []string{"Prod", "web"}},
		{ID: "2", Name: "web-02", Tags: []string{"staging", "web"}},
		{ID: "3", Name: "nas", Tags: []string{"home"}},
		{ID: "4", Name: "laptop"},
	}
	untagged := []hub.System{{ID: "4", Name: "laptop"}}
	tests := []struct {
		name    string
		systems []hub.System
		tags    []string
		want    string // IDs in order, or "error: " and the message
	}{
		{name: "no tags keeps every system", systems: systems, want: "1234"},
		{name: "one tag", systems: systems, tags: []string{"web"}, want: "12"},
		{name: "tag ignores case", systems: systems, tags: []string{"prod"}, want: "1"},
		{name: "any tag matches, input order kept", systems: systems, tags: []string{"home", "prod"}, want: "13"},
		{name: "a repeated tag counts once", systems: systems, tags: []string{"web", "WEB"}, want: "12"},
		{name: "a system with two of the tags appears once", systems: systems, tags: []string{"prod", "web"}, want: "12"},
		{name: "unknown tag lists the known ones", systems: systems, tags: []string{"web", "db"}, want: `error: no system has tag "db"; known tags: home, Prod, staging, web`},
		{name: "empty tag", systems: systems, tags: []string{""}, want: `error: no system has tag ""; known tags: home, Prod, staging, web`},
		{name: "no system has tags", systems: untagged, tags: []string{"web"}, want: `error: no system has tag "web"; no system has tags`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			picked, err := ByTags(tt.systems, tt.tags)
			got := "error: " + fmt.Sprint(err)
			if err == nil {
				ids := make([]string, len(picked))
				for i, s := range picked {
					ids[i] = s.ID
				}
				got = strings.Join(ids, "")
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// problems flattens a result to "system: code(count): detail" lines.
func problems(r FleetResult) []string {
	var out []string
	for _, row := range r.Systems {
		for _, p := range row.Problems {
			out = append(out, row.Name+": "+string(p.Code)+"("+itoa(p.Count)+")@"+string(p.Section)+": "+p.Detail)
		}
	}
	return out
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestFleetProblems(t *testing.T) {
	sys := upSystem()
	tests := []struct {
		name string
		in   FleetInput
		want []string
	}{
		{name: "healthy", in: FleetInput{Systems: []hub.System{sys}}, want: nil},
		{
			name: "down for 7m", in: FleetInput{Systems: []hub.System{{Name: "web", Status: "down", Updated: ago(7 * time.Minute)}}},
			want: []string{"web: status_down(0)@summary: down for 7m"},
		},
		{
			name: "undefined status", in: FleetInput{Systems: []hub.System{{Name: "web", Status: "rebooting", Updated: ago(time.Hour)}}},
			want: []string{`web: status_down(0)@summary: unknown status "rebooting"`},
		},
		{
			name: "paused", in: FleetInput{Systems: []hub.System{{Name: "web", Status: "paused", Updated: ago(time.Hour)}}},
			want: []string{"web: status_paused(0)@summary: monitoring paused"},
		},
		{
			name: "pending", in: FleetInput{Systems: []hub.System{{Name: "web", Status: "pending", Updated: ago(time.Hour)}}},
			want: []string{"web: status_pending(0)@summary: agent has not connected"},
		},
		{
			name: "stale just over 180s", in: FleetInput{Systems: []hub.System{func() hub.System { s := sys; s.Updated = ago(181 * time.Second); return s }()}},
			want: []string{"web: stale(0)@summary: last poll 3m ago"},
		},
		{
			name: "not stale at exactly 180s", in: FleetInput{Systems: []hub.System{func() hub.System { s := sys; s.Updated = ago(180 * time.Second); return s }()}},
			want: nil,
		},
		{
			name: "failed units grouped and sorted",
			in: FleetInput{Systems: []hub.System{sys}, Services: ok([]hub.Service{
				{System: sys.ID, Name: "zeta.service", State: 2},
				{System: sys.ID, Name: "alpha.service", State: 2},
				{System: sys.ID, Name: "ok.service", State: 0},
				{System: "other", Name: "x.service", State: 2},
			})},
			want: []string{"web: service_failed(2)@services: alpha.service, zeta.service"},
		},
		{
			name: "more than 5 names are capped",
			in: FleetInput{Systems: []hub.System{sys}, Services: ok([]hub.Service{
				{System: sys.ID, Name: "a", State: 2},
				{System: sys.ID, Name: "b", State: 2},
				{System: sys.ID, Name: "c", State: 2},
				{System: sys.ID, Name: "d", State: 2},
				{System: sys.ID, Name: "e", State: 2},
				{System: sys.ID, Name: "f", State: 2},
				{System: sys.ID, Name: "g", State: 2},
			})},
			want: []string{"web: service_failed(7)@services: a, b, c, d, e +2 more"},
		},
		{
			name: "unhealthy container",
			in: FleetInput{Systems: []hub.System{sys}, Containers: ok([]hub.Container{
				{System: sys.ID, Name: "app", Health: 3, Updated: now.Add(-time.Minute).UnixMilli()},
				{System: sys.ID, Name: "ok", Health: 2, Updated: now.Add(-time.Minute).UnixMilli()},
			})},
			want: []string{"web: container_unhealthy(1)@containers: app"},
		},
		{
			name: "stopped container: stale row",
			in: FleetInput{Systems: []hub.System{sys}, Containers: ok([]hub.Container{
				{System: sys.ID, Name: "app", Health: 3, Updated: now.Add(-4 * time.Minute).UnixMilli()},
				{System: sys.ID, Name: "fresh", Updated: now.Add(-3 * time.Minute).UnixMilli()},
			})},
			want: []string{"web: container_gone(1)@containers: app"},
		},
		{
			// Recreating a container gives it a new ID, so Beszel keeps the
			// old row for 10 minutes beside the live one.
			name: "recreated container: stale old row beside a live one is not gone",
			in: FleetInput{Systems: []hub.System{sys}, Containers: ok([]hub.Container{
				{System: sys.ID, Name: "app", Updated: now.Add(-5 * time.Minute).UnixMilli()},
				{System: sys.ID, Name: "app", Updated: now.Add(-10 * time.Second).UnixMilli()},
			})},
			want: nil,
		},
		{
			name: "container ran in the last hour, gone now",
			in: FleetInput{
				Systems:    []hub.System{sys},
				Containers: ok([]hub.Container{{System: sys.ID, Name: "still", Updated: now.UnixMilli()}}),
				RecentContainers: map[string]Read[[]hub.ContainerStats]{
					sys.ID: ok([]hub.ContainerStats{
						{System: sys.ID, Stats: []hub.ContainerStat{{Name: "still"}, {Name: "crashed"}}},
						{System: sys.ID, Stats: []hub.ContainerStat{{Name: "crashed"}}},
					}),
					"other": ok([]hub.ContainerStats{{System: "other", Stats: []hub.ContainerStat{{Name: "elsewhere"}}}}),
				},
			},
			want: []string{"web: container_gone(1)@containers: crashed"},
		},
		{
			// DOCKER_STOPPED_CONTAINERS=true keeps stopped containers, with
			// fresh rows and whatever health they last had.
			name: "kept stopped containers: crashed is a problem, cleanly stopped is not, stopped health ignored",
			in: FleetInput{
				Systems: []hub.System{sys},
				Containers: ok([]hub.Container{
					{System: sys.ID, Name: "web", Status: "Up 1 hour", Health: 3, Updated: now.UnixMilli()},
					{System: sys.ID, Name: "oom", Status: "Exited (137) 5 minutes ago", Updated: now.UnixMilli()},
					{System: sys.ID, Name: "job", Status: "Restarting (1) 5 seconds ago", Health: 3, Updated: now.UnixMilli()},
					{System: sys.ID, Name: "db", Status: "Exited (0) 3 hours ago", Health: 3, Updated: now.UnixMilli()},
					{System: sys.ID, Name: "idle", Status: "Up 2 days (Paused)", Health: 3, Updated: now.UnixMilli()},
					{System: sys.ID, Name: "stop", Status: "Exited (143) 1 hour ago", Updated: now.UnixMilli()},
					{System: "other", Name: "far", Status: "Dead", Updated: now.UnixMilli()},
				}),
				RecentContainers: map[string]Read[[]hub.ContainerStats]{
					sys.ID: ok([]hub.ContainerStats{{System: sys.ID, Stats: []hub.ContainerStat{{Name: "db"}, {Name: "oom"}, {Name: "removed"}}}}),
				},
			},
			want: []string{
				"web: container_unhealthy(1)@containers: web",
				"web: container_crashed(2)@containers: job, oom",
				"web: container_gone(1)@containers: removed",
			},
		},
		{
			name: "interface errors in the latest sample; discards alone are no problem",
			in: FleetInput{
				Systems: []hub.System{sys},
				LatestStats: map[string]Read[*hub.SystemStats]{sys.ID: ok(&hub.SystemStats{Stats: hub.Stats{
					NICErrors: map[string][4]uint64{"wg0": {0, 0, 9, 9}, "eth1": {0, 1, 0, 0}, "eth0": {2, 1, 0, 5}},
				}})},
				Monitors: ok([]hub.Monitor{{System: sys.ID, Target: "a.com", Enabled: true, Loss1h: 5}}),
			},
			want: []string{"web: nic_errors(2)@network: eth0 3 errors in the last sample, eth1 1 errors in the last sample", "web: monitor_failing(1)@network: a.com 5% loss in 1h"},
		},
		{
			name: "no latest sample, or a failed read: no interface problem",
			in: FleetInput{Systems: []hub.System{sys}, LatestStats: map[string]Read[*hub.SystemStats]{
				sys.ID: {Err: errors.New("HTTP 503")}, "other": ok(&hub.SystemStats{Stats: hub.Stats{NICErrors: map[string][4]uint64{"eth0": {1, 1, 0, 0}}}}),
			}},
			want: nil,
		},
		{
			// With DOCKER_STOPPED_CONTAINERS=true, a stale row that last said
			// stopped or crashed is a container removed after it stopped.
			name: "a removed container that had already stopped or crashed is neither gone nor crashed",
			in: FleetInput{Systems: []hub.System{sys}, Containers: ok([]hub.Container{
				{System: sys.ID, Name: "oom", Status: "Exited (137) 5 minutes ago", Updated: now.Add(-4 * time.Minute).UnixMilli()},
				{System: sys.ID, Name: "old-job", Status: "Exited (0) 3 weeks ago", Updated: now.Add(-30 * time.Minute).UnixMilli()},
				{System: sys.ID, Name: "app", Status: "Up 2 hours", Updated: now.Add(-4 * time.Minute).UnixMilli()},
			})},
			want: []string{"web: container_gone(1)@containers: app"},
		},
		{
			name: "smart failed and warning; model preferred",
			in: FleetInput{Systems: []hub.System{sys}, Smart: ok([]hub.SmartDevice{
				{System: sys.ID, Name: "/dev/sda", Model: "WDC A", State: "FAILED"},
				{System: sys.ID, Name: "/dev/sdb", State: "WARNING"},
				{System: sys.ID, Name: "/dev/sdc", State: "UNKNOWN"},
				{System: sys.ID, Name: "/dev/sdd", State: "PASSED"},
				{System: "other", Name: "/dev/sde", State: "FAILED"},
			})},
			want: []string{"web: smart_failed(1)@disk: WDC A", "web: smart_warning(1)@disk: /dev/sdb"},
		},
		{
			name: "degraded pool",
			in: FleetInput{Systems: []hub.System{sys}, Pools: ok([]hub.ZfsPool{
				{System: sys.ID, Name: "tank", Health: "ONLINE"},
				{System: sys.ID, Name: "backup", Health: "DEGRADED"},
				{System: sys.ID, Name: "new", Health: ""},
			})},
			want: []string{"web: pool_degraded(1)@disk: backup DEGRADED"},
		},
		{
			name: "monitor loss and certs; disabled ignored",
			in: FleetInput{Systems: []hub.System{sys}, Monitors: ok([]hub.Monitor{
				{System: sys.ID, Target: "a.com", Enabled: true, Loss1h: 12.4},
				{System: sys.ID, Target: "b.com", Enabled: true, CertInfo: &hub.CertInfo{Expires: now.Add(-3 * 24 * time.Hour).UnixMilli()}},
				{System: sys.ID, Target: "c.com", Enabled: true, CertInfo: &hub.CertInfo{Expires: now.Add(9 * 24 * time.Hour).UnixMilli()}},
				{System: sys.ID, Target: "d.com", Enabled: true, CertInfo: &hub.CertInfo{Expires: now.Add(14 * 24 * time.Hour).UnixMilli()}},
				{System: sys.ID, Target: "e.com", Enabled: false, Loss1h: 100},
				{System: sys.ID, Target: "f.com", Enabled: true, CertInfo: &hub.CertInfo{}},
			})},
			want: []string{
				"web: monitor_failing(1)@network: a.com 12% loss in 1h",
				"web: cert_expired(1)@network: b.com 3d ago",
				"web: cert_expiring(1)@network: c.com in 9d",
			},
		},
		{
			name: "monitors named by name, else by target and IP version",
			in: FleetInput{Systems: []hub.System{sys}, Monitors: ok([]hub.Monitor{
				{System: sys.ID, Target: "x.com", IPVersion: 4, Enabled: true, Loss1h: 5},
				{System: sys.ID, Target: "x.com", IPVersion: 6, Name: "x over v6", Enabled: true, Loss1h: 100},
				{System: sys.ID, Target: "db", Port: 5432, Enabled: true, Loss1h: 50},
			})},
			want: []string{"web: monitor_failing(3)@network: db port 5432 50% loss in 1h, x over v6 100% loss in 1h, x.com (IPv4) 5% loss in 1h"},
		},
		{
			name: "monitors a label cannot tell apart carry their ID",
			in: FleetInput{Systems: []hub.System{sys}, Monitors: ok([]hub.Monitor{
				{ID: "p1", System: sys.ID, Target: "y.com", Protocol: "icmp", Enabled: true, Loss1h: 5},
				{ID: "p2", System: sys.ID, Target: "y.com", Protocol: "http", Enabled: true, Loss1h: 9},
				{ID: "p3", System: "other", Target: "y.com", Protocol: "http", Enabled: true},
			})},
			want: []string{"web: monitor_failing(2)@network: y.com [p1] 5% loss in 1h, y.com [p2] 9% loss in 1h"},
		},
		{
			// A 0.22.0 hub stops sending a monitor with an IP version or status codes to an older agent.
			name: "a monitor row the agent no longer updates raises nothing",
			in: FleetInput{Systems: []hub.System{sys}, Monitors: ok([]hub.Monitor{
				{
					System: sys.ID, Target: "frozen.com", Enabled: true, Loss1h: 100, Interval: 60, Updated: hub.Time{Time: now.Add(-20 * 24 * time.Hour)},
					CertInfo: &hub.CertInfo{Expires: now.Add(-24 * time.Hour).UnixMilli()},
				},
				{System: sys.ID, Target: "slow.com", Enabled: true, Loss1h: 20, Interval: 600, Updated: hub.Time{Time: now.Add(-25 * time.Minute)}},
				{System: sys.ID, Target: "late.com", Enabled: true, Loss1h: 30, Interval: 60, Updated: hub.Time{Time: now.Add(-181 * time.Second)}},
				{System: sys.ID, Target: "quick.com", Enabled: true, Loss1h: 40, Interval: 10, Updated: hub.Time{Time: now.Add(-time.Minute)}},
			})},
			want: []string{"web: monitor_failing(2)@network: quick.com 40% loss in 1h, slow.com 20% loss in 1h"},
		},
		{
			name: "security updates",
			in: FleetInput{Systems: []hub.System{func() hub.System {
				s := sys
				s.Info.PackageUpdates = []uint16{12, 3}
				return s
			}()}},
			want: []string{"web: security_updates(3)@updates: 3 security updates pending"},
		},
		{
			name: "known zero security updates is no problem",
			in: FleetInput{Systems: []hub.System{func() hub.System {
				s := sys
				s.Info.PackageUpdates = []uint16{12, 0}
				return s
			}()}},
			want: nil,
		},
		{
			name: "exactly 5 names, no overflow note",
			in: FleetInput{Systems: []hub.System{sys}, Services: ok([]hub.Service{
				{System: sys.ID, Name: "a", State: 2},
				{System: sys.ID, Name: "b", State: 2},
				{System: sys.ID, Name: "c", State: 2},
				{System: sys.ID, Name: "d", State: 2},
				{System: sys.ID, Name: "e", State: 2},
			})},
			want: []string{"web: service_failed(5)@services: a, b, c, d, e"},
		},
		{
			name: "updates without security is no problem",
			in: FleetInput{Systems: []hub.System{func() hub.System {
				s := sys
				s.Info.PackageUpdates = []uint16{12}
				return s
			}()}},
			want: nil,
		},
		{
			name: "down system hides its stale structural data",
			in: FleetInput{
				Systems:  []hub.System{{ID: sys.ID, Name: "web", Status: "down", Updated: ago(time.Hour)}},
				Services: ok([]hub.Service{{System: sys.ID, Name: "x", State: 2}}),
			},
			want: []string{"web: status_down(0)@summary: down for 1h"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.in.Now = now
			r := Fleet(tt.in, FleetOptions{})
			if got := problems(r); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestFleetRow(t *testing.T) {
	sys := upSystem()
	tests := []struct {
		name string
		sys  hub.System
		want string // the row as JSON
	}{
		{
			name: "up: rounded metrics",
			sys:  sys,
			want: `{"name":"web","status":"up","age_s":30,"cpu_pct":12.3,"mem_pct":70,"disk_pct":50,"temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1"}`,
		},
		{
			name: "extra fs fuller than root is named",
			sys: func() hub.System {
				s := sys
				s.Info.ExtraFsPct = map[string]float64{"/mnt/media": 91.26, "/mnt/b": 10}
				return s
			}(),
			want: `{"name":"web","status":"up","age_s":30,"cpu_pct":12.3,"mem_pct":70,"disk_pct":91.3,"disk_worst":"/mnt/media","temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1"}`,
		},
		{
			name: "no sensors, no threads, zero cpu kept",
			sys: func() hub.System {
				s := sys
				s.Info.DashTemp, s.Info.Threads, s.Info.CPU = 0, 0, 0
				return s
			}(),
			want: `{"name":"web","status":"up","age_s":30,"cpu_pct":0,"mem_pct":70,"disk_pct":50,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1"}`,
		},
		{
			name: "updates with phased apt updates, counted apart",
			sys: func() hub.System {
				s := sys
				s.Info.PackageUpdates = []uint16{4, 0, 2}
				return s
			}(),
			want: `{"name":"web","status":"up","age_s":30,"cpu_pct":12.3,"mem_pct":70,"disk_pct":50,"temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1","updates":{"total":4,"security":0,"phased":2}}`,
		},
		{
			name: "updates with unknown security",
			sys: func() hub.System {
				s := sys
				s.Info.PackageUpdates = []uint16{4}
				return s
			}(),
			want: `{"name":"web","status":"up","age_s":30,"cpu_pct":12.3,"mem_pct":70,"disk_pct":50,"temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1","updates":{"total":4,"security":null}}`,
		},
		{
			name: "NaN cpu is omitted, not an encode error",
			sys: func() hub.System {
				s := sys
				s.Info.CPU = math.NaN()
				return s
			}(),
			want: `{"name":"web","status":"up","age_s":30,"mem_pct":70,"disk_pct":50,"temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1"}`,
		},
		{
			name: "tags follow the status",
			sys: func() hub.System {
				s := sys
				s.Tags = []string{"prod", "web"}
				return s
			}(),
			want: `{"name":"web","status":"up","tags":["prod","web"],"age_s":30,"cpu_pct":12.3,"mem_pct":70,"disk_pct":50,"temp_hottest_c":48.3,"load_per_thread":0.25,"net_bytes_per_s":2048,"uptime_s":3600,"agent":"0.21.1"}`,
		},
		{
			name: "down: tags kept, no live metrics",
			sys:  hub.System{Name: "web", Status: "down", Tags: []string{"home"}, Updated: ago(2 * time.Minute), Info: sys.Info},
			want: `{"name":"web","status":"down","tags":["home"],"last_seen_ago_s":120,"problems":[{"code":"status_down","detail":"down for 2m","section":"summary"}]}`,
		},
		{
			name: "down: no live metrics",
			sys:  hub.System{Name: "web", Status: "down", Updated: ago(2 * time.Minute), Info: sys.Info},
			want: `{"name":"web","status":"down","last_seen_ago_s":120,"problems":[{"code":"status_down","detail":"down for 2m","section":"summary"}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := Fleet(FleetInput{Now: now, Systems: []hub.System{tt.sys}}, FleetOptions{})
			got, err := json.Marshal(r.Systems[0])
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestFleetWarnings(t *testing.T) {
	sys := upSystem()
	old := sys
	old.Info.AgentVersion = "0.20.0"
	tests := []struct {
		name    string
		expires time.Time
		hub     string
		systems []hub.System
		latest  map[string]Read[*hub.SystemStats]
		want    []string
	}{
		{name: "far expiry", expires: now.Add(3650 * 24 * time.Hour), hub: "0.21.1", systems: []hub.System{sys}},
		{name: "unknown expiry", hub: "0.21.1", systems: []hub.System{sys}},
		{
			name: "expires in 21d", expires: now.Add(21 * 24 * time.Hour), systems: []hub.System{sys},
			want: []string{"hub token expires in 21d; renew it (see README)"},
		},
		{name: "exactly 30d is fine", expires: now.Add(30 * 24 * time.Hour), systems: []hub.System{sys}},
		{
			name: "expired", expires: now.Add(-49 * time.Hour), systems: []hub.System{sys},
			want: []string{"hub token expired 2d 1h ago; a human must renew it (see README)"},
		},
		{
			name: "agent version skew", hub: "0.21.1", systems: []hub.System{sys, old},
			want: []string{"web runs agent 0.20.0; hub is 0.21.1"},
		},
		{name: "unknown hub version: no skew claim", systems: []hub.System{old}},
		{
			name: "latest sample read failed", systems: []hub.System{sys}, latest: map[string]Read[*hub.SystemStats]{sys.ID: {Err: errors.New("HTTP 503")}},
			want: []string{"could not read the latest sample of web, so related problems may be missing: HTTP 503"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := FleetInput{Now: now, HubVersion: tt.hub, TokenExpiresAt: tt.expires, Systems: tt.systems, LatestStats: tt.latest}
			r := Fleet(in, FleetOptions{})
			if !reflect.DeepEqual(r.Warnings, tt.want) {
				t.Errorf("got %q, want %q", r.Warnings, tt.want)
			}
		})
	}
}

func TestFleetSelection(t *testing.T) {
	healthy := upSystem()
	broken := hub.System{ID: "aaaaaaaaaaaaaa2", Name: "db", Status: "down", Updated: ago(time.Minute)}
	paused := hub.System{ID: "aaaaaaaaaaaaaa3", Name: "old", Status: "paused", Updated: ago(time.Hour)}
	all := []hub.System{healthy, broken, paused}
	tests := []struct {
		name       string
		systems    []hub.System // all when nil
		opts       FleetOptions
		wantRows   []string
		wantCounts Counts
	}{
		{
			name: "all", wantRows: []string{"web", "db", "old"},
			wantCounts: Counts{Total: 3, Up: 1, Down: 1, Paused: 1, WithProblems: 2},
		},
		{
			name: "problems only keeps full counts", opts: FleetOptions{ProblemsOnly: true}, wantRows: []string{"db", "old"},
			wantCounts: Counts{Total: 3, Up: 1, Down: 1, Paused: 1, WithProblems: 2},
		},
		{
			// Picking systems by name is resolveAll's job (mcptools TestResolveAll).
			name: "a subset is counted alone", systems: []hub.System{healthy, broken}, wantRows: []string{"web", "db"},
			wantCounts: Counts{Total: 2, Up: 1, Down: 1, WithProblems: 1},
		},
		{
			name: "problems only, none", systems: []hub.System{healthy}, opts: FleetOptions{ProblemsOnly: true},
			wantRows: []string{}, wantCounts: Counts{Total: 1, Up: 1},
		},
		{
			name: "pending and an undefined status are counted",
			systems: []hub.System{
				healthy,
				{ID: "aaaaaaaaaaaaaa4", Name: "new", Status: hub.StatusPending, Updated: ago(time.Hour)},
				{ID: "aaaaaaaaaaaaaa5", Name: "odd", Status: "rebooting", Updated: ago(time.Hour)},
			},
			wantRows: []string{"web", "new", "odd"}, wantCounts: Counts{Total: 3, Up: 1, Pending: 1, Unknown: 1, WithProblems: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			systems := all
			if tt.systems != nil {
				systems = tt.systems
			}
			r := Fleet(FleetInput{Now: now, Systems: systems}, tt.opts)
			rows := []string{}
			for _, row := range r.Systems {
				rows = append(rows, row.Name)
			}
			if !reflect.DeepEqual(rows, tt.wantRows) || r.Counts != tt.wantCounts {
				t.Errorf("rows %q counts %+v; want %q %+v", rows, r.Counts, tt.wantRows, tt.wantCounts)
			}
		})
	}
}

// fixtureLastSeen is the newest captured stats row of each system that is
// not up, as the hub's LastStatsAt returns it; zero when there is none.
func fixtureLastSeen(t *testing.T, systems []hub.System) map[string]Read[time.Time] {
	t.Helper()
	out := map[string]Read[time.Time]{}
	for _, s := range systems {
		if s.Status == "up" {
			continue
		}
		var newest time.Time
		for _, r := range hubtest.Load[hub.SystemStats](t, "hub/system_stats_latest_"+s.Name+".json") {
			if r.Created.After(newest) {
				newest = r.Created.Time
			}
		}
		out[s.ID] = ok(newest)
	}
	return out
}

// ok is a read that succeeded with v.
func ok[T any](v T) Read[T] { return Read[T]{Val: v} }

// TestFleetGolden runs the real (sanitised) fixtures through Fleet and
// compares the exact JSON the model would get. Run with -update to rewrite.
func TestFleetGolden(t *testing.T) {
	in := FleetInput{
		Now:            captured,
		HubVersion:     "0.21.1",
		TokenExpiresAt: captured.Add(10 * 365 * 24 * time.Hour),
		Systems:        hubtest.Load[hub.System](t, "hub/systems.json"),
		Services:       ok(hubtest.Load[hub.Service](t, "hub/systemd_services.json")),
		Containers:     ok(hubtest.Load[hub.Container](t, "hub/containers.json")),
		Smart:          ok(hubtest.Load[hub.SmartDevice](t, "hub/smart_devices.json")),
		Pools:          ok(hubtest.Load[hub.ZfsPool](t, "handmade/zfs_pools.json")),
		Monitors:       ok(hubtest.Load[hub.Monitor](t, "hub/network_monitors.json")),
		Guests:         ok(hubtest.Load[hub.Guest](t, "handmade/pve_guests.json")),
	}
	in.LastSeen = fixtureLastSeen(t, in.Systems)
	tests := []struct {
		name string
		opts FleetOptions
		file string
	}{
		{name: "all systems", file: "testdata/fleet_all.json"},
		{name: "problems only", opts: FleetOptions{ProblemsOnly: true}, file: "testdata/fleet_problems.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.MarshalIndent(Fleet(in, tt.opts), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			if *update {
				if err := os.WriteFile(tt.file, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(tt.file)
			if err != nil {
				t.Fatalf("%v (run go test -update to create it)", err)
			}
			if string(got) != string(want) {
				t.Errorf("output differs from %s; rerun with -update and review the diff\ngot:\n%s", tt.file, got)
			}
		})
	}
}

// TestLastSeen: a system that is not up is dated by its newest stats row,
// because Beszel bumps systems.updated when it rewrites the record.
func TestLastSeen(t *testing.T) {
	sys := upSystem()
	sys.Status, sys.Updated = "down", ago(2*time.Hour) // record rewritten 2h ago
	paused := sys
	paused.Status = "paused"
	tests := []struct {
		name     string
		sys      hub.System
		lastSeen map[string]Read[time.Time]
		want     string // fleet row, then the detail core section
	}{
		{
			// Beszel 0.22.0 stores when it last saved the system's data.
			name: "the hub's last-seen time wins over a stats read and updated",
			sys: func() hub.System {
				s := sys
				s.Info.LastSeen = now.Add(-3 * time.Hour).Unix()
				return s
			}(),
			lastSeen: map[string]Read[time.Time]{sys.ID: {}}, // a read would say no data in 30 days
			want:     `{"name":"web","status":"down","last_seen_ago_s":10800,"problems":[{"code":"status_down","detail":"down for 3h","section":"summary"}]} {"unavailable":"system is down, last seen 3h ago"}`,
		},
		{
			name: "newest stats row wins over updated", sys: sys, lastSeen: map[string]Read[time.Time]{sys.ID: ok(now.Add(-58*time.Hour - 20*time.Minute))},
			want: `{"name":"web","status":"down","last_seen_ago_s":210000,"problems":[{"code":"status_down","detail":"down for 2d 10h","section":"summary"}]} {"unavailable":"system is down, last seen 2d 10h ago"}`,
		},
		{
			name: "no stats row in 30 days", sys: sys, lastSeen: map[string]Read[time.Time]{sys.ID: {}},
			want: `{"name":"web","status":"down","problems":[{"code":"status_down","detail":"down, no data in the last 30 days","section":"summary"}]} {"unavailable":"system is down, no data in the last 30 days"}`,
		},
		{
			name: "unknown: updated stands in", sys: sys,
			want: `{"name":"web","status":"down","last_seen_ago_s":7200,"problems":[{"code":"status_down","detail":"down for 2h","section":"summary"}]} {"unavailable":"system is down, last seen 2h ago"}`,
		},
		{
			name: "paused uses the stats row too", sys: paused, lastSeen: map[string]Read[time.Time]{sys.ID: ok(now.Add(-25 * time.Hour))},
			want: `{"name":"web","status":"paused","last_seen_ago_s":90000,"problems":[{"code":"status_paused","detail":"monitoring paused","section":"summary"}]} {"unavailable":"system is paused, last seen 1d 1h ago"}`,
		},
		{
			name: "another system's entry is ignored", sys: sys, lastSeen: map[string]Read[time.Time]{"otherotherother": {}},
			want: `{"name":"web","status":"down","last_seen_ago_s":7200,"problems":[{"code":"status_down","detail":"down for 2h","section":"summary"}]} {"unavailable":"system is down, last seen 2h ago"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := FleetInput{Now: now, Systems: []hub.System{tt.sys}, LastSeen: tt.lastSeen}
			f := Fleet(in, FleetOptions{})
			d, err := Detail(DetailInput{FleetInput: in, System: tt.sys}, DetailOptions{Sections: []Section{SectionCore}})
			if err != nil {
				t.Fatal(err)
			}
			if got := asJSON(t, f.Systems[0]) + " " + asJSON(t, d.Core); got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestShort(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{59 * time.Second, "59s"},
		{time.Minute, "1m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{time.Hour, "1h"},
		{time.Hour + 55*time.Minute, "1h 55m"},
		{23*time.Hour + 59*time.Minute, "23h 59m"},
		{24 * time.Hour, "1d"},
		{25*time.Hour + 30*time.Minute, "1d 1h"},
		{58*time.Hour + 20*time.Minute, "2d 10h"},
		{30 * 24 * time.Hour, "30d"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := short(tt.d); got != tt.want {
				t.Fatalf("short(%v) = %q, want %q", tt.d, got, tt.want)
			}
		})
	}
}
