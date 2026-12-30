package report

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
	"github.com/agrmohit/beszelscope/internal/hub/hubtest"
)

func TestParseMetrics(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		sources []Source
		wantErr string
	}{
		{name: "plain kinds read stats", in: []string{"cpu", "mem", "load"}, sources: []Source{SourceStats}},
		{name: "targets", in: []string{"disk:/mnt", "net:eth0", "temp:PMU tdie1", "gpu:0"}, sources: []Source{SourceStats}},
		{name: "every source", in: []string{"cpu", "container:db", "monitor:https://a/"}, sources: []Source{SourceStats, SourceContainers, SourceMonitors}},
		{name: "containers alone", in: []string{"container:db"}, sources: []Source{SourceContainers}},
		{name: "target with a colon", in: []string{"monitor:https://a.example.com:8443/"}, sources: []Source{SourceMonitors}},
		{name: "six is the cap", in: []string{"cpu", "mem", "swap", "load", "disk", "net"}, sources: []Source{SourceStats}},
		{name: "Beszel 0.22.0 kinds read stats", in: []string{"inodes", "inodes:/mnt", "tcp", "swap_io", "net_errors", "net_errors:eth0"}, sources: []Source{SourceStats}},
		{name: "tcp takes no target", in: []string{"tcp:eth0"}, wantErr: `metric "tcp:eth0" takes no target`},
		{name: "container ranking reads container history", in: []string{"top_containers:cpu", "top_containers:disk_io"}, sources: []Source{SourceContainers}},
		{name: "guests read guest history", in: []string{"guest:web", "top_guests:mem"}, sources: []Source{SourceGuests}},
		{name: "guest needs a target", in: []string{"guest"}, wantErr: `metric "guest" needs a target, e.g. guest:<name>`},
		{name: "guest ranking needs a measure", in: []string{"top_guests:x"}, wantErr: `metric "top_guests:x" needs a measure: top_guests:cpu, mem, net or disk_io`},
		{name: "container ranking needs a measure", in: []string{"top_containers"}, wantErr: `metric "top_containers" needs a measure: top_containers:cpu, mem, net or disk_io`},
		{name: "container ranking by an unknown measure", in: []string{"top_containers:load"}, wantErr: `metric "top_containers:load" needs a measure: top_containers:cpu, mem, net or disk_io`},
		{name: "swap_io takes no target", in: []string{"swap_io:x"}, wantErr: `metric "swap_io:x" takes no target`},
		{name: "none", in: nil, wantErr: "want 1-6 metrics, got 0"},
		{name: "seven", in: []string{"cpu", "mem", "swap", "load", "disk", "net", "gpu"}, wantErr: "want 1-6 metrics, got 7"},
		{name: "unknown kind", in: []string{"cpu_temp"}, wantErr: `unknown metric "cpu_temp"; kinds are cpu, cpu_iowait, mem, swap, swap_io, disk, inodes, disk_io, net, net_errors, tcp, load, temp, gpu, container, top_containers, guest, top_guests, monitor`},
		{name: "container needs a target", in: []string{"container"}, wantErr: `metric "container" needs a target, e.g. container:<name>`},
		{name: "monitor needs a target", in: []string{"monitor:"}, wantErr: `metric "monitor:" needs a target, e.g. monitor:<name>`},
		{name: "cpu takes no target", in: []string{"cpu:0"}, wantErr: `metric "cpu:0" takes no target`},
		{name: "duplicate", in: []string{"cpu", "cpu"}, wantErr: `metric "cpu" given twice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, sources, err := ParseMetrics(tt.in)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || asJSON(t, sources) != asJSON(t, tt.sources) {
				t.Fatalf("sources = %v, err = %v; want %v", sources, err, tt.sources)
			}
		})
	}
}

// TestPastWindow: Beszel keeps each stats type as long as the window that
// reads it (1m for 1h ... 480m for 30d), so a past window moves to the
// finest type that still holds its start.
func TestPastWindow(t *testing.T) {
	tests := []struct {
		window string
		endAgo time.Duration // 0 is no end: the window ends now
		want   string        // type, span, end age, note; or the error
	}{
		{window: "1h", want: "1m 1h0m0s 0s "},
		{window: "1h", endAgo: -time.Hour, want: "1m 1h0m0s 0s until is in the future, so this window ends now"},
		{window: "1h", endAgo: 30 * time.Minute, want: "10m 1h0m0s 30m0s Beszel keeps 1m data for 1h, so this past window uses 10m buckets"},
		{window: "1h", endAgo: 11 * time.Hour, want: "10m 1h0m0s 11h0m0s Beszel keeps 1m data for 1h, so this past window uses 10m buckets"},
		{window: "1h", endAgo: 11*time.Hour + time.Second, want: "20m 1h0m0s 11h0m1s Beszel keeps 1m data for 1h, so this past window uses 20m buckets"},
		{window: "12h", endAgo: 30 * time.Minute, want: "20m 12h0m0s 30m0s Beszel keeps 10m data for 12h, so this past window uses 20m buckets"},
		{window: "24h", endAgo: time.Hour, want: "120m 24h0m0s 1h0m0s Beszel keeps 20m data for 24h, so this past window uses 120m buckets"},
		{window: "7d", endAgo: 24 * time.Hour, want: "480m 168h0m0s 24h0m0s Beszel keeps 120m data for 7d, so this past window uses 480m buckets"},
		// A bucket longer than the window widens it to one bucket, so it holds one row.
		{window: "1h", endAgo: 23 * time.Hour, want: "20m 1h0m0s 23h0m0s Beszel keeps 1m data for 1h, so this past window uses 20m buckets"},
		{window: "1h", endAgo: 23*time.Hour + time.Second, want: "120m 2h0m0s 23h0m1s Beszel keeps 1m data for 1h, so this past window uses 120m buckets and covers the 2h before its end"},
		{window: "1h", endAgo: 8 * 24 * time.Hour, want: "480m 8h0m0s 192h0m0s Beszel keeps 1m data for 1h, so this past window uses 480m buckets and covers the 8h before its end"},
		{window: "30d", endAgo: 24 * time.Hour, want: "480m 696h0m0s 24h0m0s Beszel keeps 30 days of history, so this window starts 30d ago"},
		{window: "7d", endAgo: 25 * 24 * time.Hour, want: "480m 120h0m0s 600h0m0s Beszel keeps 30 days of history, so this window starts 30d ago"},
		{window: "7d", endAgo: 30*24*time.Hour - 8*time.Hour, want: "480m 8h0m0s 712h0m0s Beszel keeps 30 days of history, so this window starts 30d ago"},
		{window: "12h", endAgo: 30*24*time.Hour - time.Hour, want: "480m 8h0m0s 719h0m0s Beszel keeps 30 days of history, so this window covers the 8h before its end"},
		{window: "1h", endAgo: 30 * 24 * time.Hour, want: "error: this window ends 30d ago, but Beszel keeps 30 days of history; end it less than 30d ago"},
		{window: "24h", endAgo: 40 * 24 * time.Hour, want: "error: this window ends 40d ago, but Beszel keeps 30 days of history; end it less than 30d ago"},
	}
	for _, tt := range tests {
		t.Run(tt.window+" ending "+tt.endAgo.String()+" ago", func(t *testing.T) {
			var end time.Time
			if tt.endAgo != 0 {
				end = now.Add(-tt.endAgo)
			}
			w, err := PastWindow(mustWindow(tt.window), end, now)
			got := "error: " + fmt.Sprint(err)
			if err == nil {
				endAgo := time.Duration(0)
				if !w.End.IsZero() {
					endAgo = now.Sub(w.End)
				}
				got = fmt.Sprintf("%s %s %s %s", w.Type, w.Span, endAgo, w.Note)
			}
			if got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestFindWindow(t *testing.T) {
	tests := []struct {
		in, want string
		wantErr  bool
	}{
		{"", "24h", false},
		{"1h", "1h", false},
		{"12h", "12h", false},
		{"24h", "24h", false},
		{"7d", "7d", false},
		{"30d", "30d", false},
		{"1w", "", true},
		{"24H", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			w, err := FindWindow(tt.in)
			if (err != nil) != tt.wantErr || w.Name != tt.want {
				t.Fatalf("FindWindow(%q) = %q, %v", tt.in, w.Name, err)
			}
		})
	}
}

func mustWindow(name string) Window {
	w, err := FindWindow(name)
	if err != nil {
		panic(err)
	}
	return w
}

func metrics(t *testing.T, raw ...string) []Metric {
	t.Helper()
	m, _, err := ParseMetrics(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// series drops the shared system field and joins the series as JSON lines.
func series(t *testing.T, r HistoryResult) string {
	t.Helper()
	var out []string
	for _, s := range r.Series {
		s.System = ""
		out = append(out, strings.Replace(asJSON(t, s), `"system":"",`, "", 1))
	}
	return strings.Join(out, "\n")
}

// statRows are three 7d buckets: two rollups with maxima, then one without.
// newKindRows has Beszel 0.22.0's stats in two rows and an older agent's
// row last.
func newKindRows() []hub.SystemStats {
	return []hub.SystemStats{
		{Created: ago(5 * time.Hour), Stats: hub.Stats{
			InodesTotal: 1000, InodesUsed: 100, ExtraFs: map[string]hub.FsStats{"/mnt": {InodesTotal: 50, InodesUsed: 25}},
			TCP: [3]uint32{10, 20, 40}, SwapIO: &[2]uint64{100, 200},
			NICErrors: map[string][4]uint64{"eth0": {6, 6, 120, 0}, "wg0": {}},
		}},
		{Created: ago(3 * time.Hour), Stats: hub.Stats{
			InodesTotal: 1000, InodesUsed: 300, ExtraFs: map[string]hub.FsStats{"/mnt": {}},
			TCP:       [3]uint32{30, 40, 80},
			NICErrors: map[string][4]uint64{"eth0": {}, "wg0": {0, 24, 0, 0}},
		}},
		{Created: ago(time.Hour), Stats: hub.Stats{CPU: 5}},
	}
}

func statRows() []hub.SystemStats {
	rows := []hub.SystemStats{
		{Created: ago(5 * time.Hour), Stats: hub.Stats{
			CPU: 10, MaxCPU: 50, MemPct: 40, Mem: [4]uint64{100, 40}, MaxMemUsed: 70, Swap: [2]uint64{200, 50}, DiskPct: 30,
			DiskIO: [2]uint64{100, 200}, MaxDiskIO: [2]uint64{1000, 2000}, Bandwidth: [2]uint64{10, 20}, MaxBandwidth: [2]uint64{100, 200},
			Interfaces: map[string][4]uint64{"eth0": {1, 2}}, LoadAvg: [3]float64{1}, Temps: map[string]float64{"a": 40, "b": 60},
			ExtraFs: map[string]hub.FsStats{"/mnt": {TotalGB: 200, UsedGB: 50}}, CPUBreakdown: []float64{0, 0, 5, 0, 95},
			GPU: map[string]hub.GPU{"0": {Usage: 10}, "1": {Usage: 30}},
		}},
		{Created: ago(3 * time.Hour), Stats: hub.Stats{
			CPU: 30, MaxCPU: 90, MemPct: 60, Mem: [4]uint64{100, 60}, MaxMemUsed: 95, Swap: [2]uint64{200, 100}, DiskPct: 32,
			DiskIO: [2]uint64{300, 400}, MaxDiskIO: [2]uint64{3000, 1000}, Bandwidth: [2]uint64{30, 40}, MaxBandwidth: [2]uint64{500, 100},
			Interfaces: map[string][4]uint64{"eth0": {3, 4}}, LoadAvg: [3]float64{3}, Temps: map[string]float64{"a": 70, "b": 50},
			ExtraFs: map[string]hub.FsStats{"/mnt": {TotalGB: 200, UsedGB: 60}, "/empty": {}}, CPUBreakdown: []float64{0, 0, 15, 0, 85},
			GPU: map[string]hub.GPU{"0": {Usage: 50}, "1": {Usage: 20}},
		}},
		{Created: ago(time.Hour), Stats: hub.Stats{
			CPU: 20, MemPct: 50, Mem: [4]uint64{100, 50}, Swap: [2]uint64{200, 0}, DiskPct: 31,
			DiskIO: [2]uint64{200, 300}, Bandwidth: [2]uint64{20, 30}, LoadAvg: [3]float64{2}, Temps: map[string]float64{"a": 45},
			CPUBreakdown: []float64{1, 2},
		}},
	}
	for i := range rows {
		rows[i].Type = hub.Stat120m
	}
	return rows
}

func TestHistoryStats(t *testing.T) {
	up := upSystem()
	const partial = `"note":"only %d of %d buckets carry this metric; agents send it from 0.22.0, so the gap may be from before an upgrade"}`
	gap := func(n, of int) string { return fmt.Sprintf(partial, n, of) }
	tests := []struct {
		name    string
		agent   string // the agent version, when not up's
		metrics []string
		rows    []hub.SystemStats
		readErr error
		want    string
		wantErr string
	}{
		{
			name: "true peaks from maxima, and a row without maxima is its own peak", metrics: []string{"cpu", "mem"}, rows: statRows(),
			want: `{"metric":"cpu","unit":"pct","avg":20,"min_bucket_avg":10,"peak":90,"high_ago_s":10800,"last":20,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"mem","unit":"pct","avg":50,"min_bucket_avg":40,"peak":95,"high_ago_s":10800,"last":50,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}`,
		},
		{
			name: "directions split, each with its own peak", metrics: []string{"disk_io", "net"}, rows: statRows(),
			want: `{"metric":"disk_io","part":"read","unit":"bytes_per_s","avg":200,"min_bucket_avg":100,"peak":3000,"high_ago_s":10800,"last":200,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"disk_io","part":"write","unit":"bytes_per_s","avg":300,"min_bucket_avg":200,"peak":2000,"high_ago_s":18000,"last":300,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"net","part":"sent","unit":"bytes_per_s","avg":20,"min_bucket_avg":10,"peak":500,"high_ago_s":10800,"last":20,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"net","part":"recv","unit":"bytes_per_s","avg":30,"min_bucket_avg":20,"peak":200,"high_ago_s":18000,"last":30,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}`,
		},
		{
			name: "averages only: interface, swap, load, disks", metrics: []string{"net:eth0", "swap", "load", "disk", "disk:/mnt"}, rows: statRows(),
			want: `{"metric":"net:eth0","part":"sent","unit":"bytes_per_s","avg":2,"min_bucket_avg":1,"max_bucket_avg":3,"high_ago_s":10800,"last":3,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"net:eth0","part":"recv","unit":"bytes_per_s","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":10800,"last":4,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"swap","unit":"pct","avg":25,"min_bucket_avg":0,"max_bucket_avg":50,"high_ago_s":10800,"last":0,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"load","unit":"load","avg":2,"min_bucket_avg":1,"max_bucket_avg":3,"high_ago_s":10800,"last":2,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"disk","unit":"pct","avg":31,"min_bucket_avg":30,"max_bucket_avg":32,"high_ago_s":10800,"last":31,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"disk:/mnt","unit":"pct","avg":27.5,"min_bucket_avg":25,"max_bucket_avg":30,"high_ago_s":10800,"last":30,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "hottest sensor and busiest GPU per bucket; named ones; short breakdown skipped", metrics: []string{"temp", "temp:a", "gpu", "gpu:1", "cpu_iowait"}, rows: statRows(),
			want: `{"metric":"temp","unit":"celsius","avg":58.33,"min_bucket_avg":45,"max_bucket_avg":70,"high_ago_s":10800,"last":45,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"temp:a","unit":"celsius","avg":51.67,"min_bucket_avg":40,"max_bucket_avg":70,"high_ago_s":10800,"last":45,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"gpu","unit":"pct","avg":40,"min_bucket_avg":30,"max_bucket_avg":50,"high_ago_s":10800,"last":50,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"gpu:1","unit":"pct","avg":25,"min_bucket_avg":20,"max_bucket_avg":30,"high_ago_s":18000,"last":20,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"cpu_iowait","unit":"pct","avg":10,"min_bucket_avg":5,"max_bucket_avg":15,"high_ago_s":10800,"last":15,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			// 7d buckets are 120 minutes, so a bucket's error count / 120 is per minute.
			name:    "Beszel 0.22.0 kinds: inodes, tcp, swap I/O, interface errors per minute with the window's count",
			metrics: []string{"inodes", "inodes:/mnt", "tcp", "swap_io", "net_errors", "net_errors:eth0"}, rows: newKindRows(),
			want: `{"metric":"inodes","unit":"pct","avg":20,"min_bucket_avg":10,"max_bucket_avg":30,"high_ago_s":10800,"last":30,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"inodes:/mnt","unit":"pct","avg":50,"min_bucket_avg":50,"max_bucket_avg":50,"high_ago_s":18000,"last":50,"last_ago_s":18000,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"tcp","part":"established","unit":"sockets","avg":20,"min_bucket_avg":10,"max_bucket_avg":30,"high_ago_s":10800,"last":30,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"tcp","part":"time_wait","unit":"sockets","avg":30,"min_bucket_avg":20,"max_bucket_avg":40,"high_ago_s":10800,"last":40,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"tcp","part":"total","unit":"sockets","avg":60,"min_bucket_avg":40,"max_bucket_avg":80,"high_ago_s":10800,"last":80,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"swap_io","part":"in","unit":"bytes_per_s","avg":100,"min_bucket_avg":100,"max_bucket_avg":100,"high_ago_s":18000,"last":100,"last_ago_s":18000,"buckets":1,"expected_buckets":84,"coverage_pct":1,` + gap(1, 3) + "\n" +
				`{"metric":"swap_io","part":"out","unit":"bytes_per_s","avg":200,"min_bucket_avg":200,"max_bucket_avg":200,"high_ago_s":18000,"last":200,"last_ago_s":18000,"buckets":1,"expected_buckets":84,"coverage_pct":1,` + gap(1, 3) + "\n" +
				`{"metric":"net_errors","part":"errors","unit":"per_min","avg":0.15,"min_bucket_avg":0.1,"max_bucket_avg":0.2,"high_ago_s":10800,"last":0.2,"last_ago_s":10800,"count":36,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"net_errors","part":"discards","unit":"per_min","avg":0.5,"min_bucket_avg":0,"max_bucket_avg":1,"high_ago_s":18000,"last":0,"last_ago_s":10800,"count":120,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + gap(2, 3) + "\n" +
				`{"metric":"net_errors:eth0","part":"errors","unit":"per_min","avg":0.05,"min_bucket_avg":0,"max_bucket_avg":0.1,"high_ago_s":18000,"last":0,"last_ago_s":10800,"count":12,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"net_errors:eth0","part":"discards","unit":"per_min","avg":0.5,"min_bucket_avg":0,"max_bucket_avg":1,"high_ago_s":18000,"last":0,"last_ago_s":10800,"count":120,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "the root filesystem as /", metrics: []string{"inodes:/"}, rows: newKindRows()[:2],
			want: `{"metric":"inodes:/","unit":"pct","avg":20,"min_bucket_avg":10,"max_bucket_avg":30,"high_ago_s":10800,"last":30,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "an interface missing from a row is a gap, not 0", metrics: []string{"net_errors:tun0"},
			rows: []hub.SystemStats{
				{Created: ago(3 * time.Hour), Stats: hub.Stats{NICErrors: map[string][4]uint64{"eth0": {}, "tun0": {240, 0, 0, 0}}}},
				{Created: ago(time.Hour), Stats: hub.Stats{NICErrors: map[string][4]uint64{"eth0": {}}}},
			},
			want: `{"metric":"net_errors:tun0","part":"errors","unit":"per_min","avg":2,"min_bucket_avg":2,"max_bucket_avg":2,"high_ago_s":10800,"last":2,"last_ago_s":10800,"count":240,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"net_errors:tun0","part":"discards","unit":"per_min","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":10800,"last":0,"last_ago_s":10800,"count":0,"buckets":1,"expected_buckets":84,"coverage_pct":1}`,
		},
		{
			name: "a 0.22.0 agent without inode or interface error counts: the host reports none", agent: "0.22.0", metrics: []string{"inodes", "net_errors"},
			rows: newKindRows()[2:],
			want: `{"metric":"inodes","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no inode counts in this window; this filesystem reports none, as ZFS does"}` + "\n" +
				`{"metric":"net_errors","part":"errors","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no interface error counts in this window; this host reports none"}` + "\n" +
				`{"metric":"net_errors","part":"discards","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no interface error counts in this window; this host reports none"}`,
		},
		{
			name: "an agent version that does not parse counts as older", agent: "dev", metrics: []string{"inodes"}, rows: newKindRows()[2:],
			want: `{"metric":"inodes","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no inode counts in this window; agents before 0.22.0 send none"}`,
		},
		{
			name: "Beszel 0.22.0 kinds on an older agent: a note says why each is empty", metrics: []string{"inodes", "tcp", "swap_io", "net_errors"},
			rows: newKindRows()[2:],
			want: `{"metric":"inodes","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no inode counts in this window; agents before 0.22.0 send none"}` + "\n" +
				`{"metric":"tcp","part":"established","unit":"sockets","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no TCP counts in this window; only Linux agents 0.22.0+ count sockets"}` + "\n" +
				`{"metric":"tcp","part":"time_wait","unit":"sockets","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no TCP counts in this window; only Linux agents 0.22.0+ count sockets"}` + "\n" +
				`{"metric":"tcp","part":"total","unit":"sockets","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no TCP counts in this window; only Linux agents 0.22.0+ count sockets"}` + "\n" +
				`{"metric":"swap_io","part":"in","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no swap I/O in this window; only Linux agents 0.22.0+ report it"}` + "\n" +
				`{"metric":"swap_io","part":"out","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no swap I/O in this window; only Linux agents 0.22.0+ report it"}` + "\n" +
				`{"metric":"net_errors","part":"errors","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no interface error counts in this window; agents before 0.22.0 send none"}` + "\n" +
				`{"metric":"net_errors","part":"discards","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no interface error counts in this window; agents before 0.22.0 send none"}`,
		},
		{name: "unknown interface for errors lists the valid ones", metrics: []string{"net_errors:eth9"}, rows: newKindRows(), wantErr: `web has no interface "eth9" in this window; valid: eth0, wg0`},
		{
			name: "hottest sensor below zero is the warmest one, not 0", metrics: []string{"temp"},
			rows: []hub.SystemStats{
				{Created: ago(3 * time.Hour), Type: hub.Stat120m, Stats: hub.Stats{Temps: map[string]float64{"out": -5, "cold": -12}}},
				{Created: ago(time.Hour), Type: hub.Stat120m, Stats: hub.Stats{Temps: map[string]float64{"out": -3}}},
			},
			want: `{"metric":"temp","unit":"celsius","avg":-4,"min_bucket_avg":-5,"max_bucket_avg":-3,"high_ago_s":3600,"last":-3,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "old agent: memory peak falls back to the percentage", metrics: []string{"mem"},
			rows: []hub.SystemStats{{Created: ago(time.Hour), Stats: hub.Stats{MemPct: 33, MaxMemUsed: 99}}},
			want: `{"metric":"mem","unit":"pct","avg":33,"min_bucket_avg":33,"peak":33,"high_ago_s":3600,"last":33,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}`,
		},
		{
			name: "ties keep the earlier bucket", metrics: []string{"load"},
			rows: []hub.SystemStats{{Created: ago(5 * time.Hour), Stats: hub.Stats{LoadAvg: [3]float64{4}}}, {Created: ago(time.Hour), Stats: hub.Stats{LoadAvg: [3]float64{4}}}},
			want: `{"metric":"load","unit":"load","avg":4,"min_bucket_avg":4,"max_bucket_avg":4,"high_ago_s":18000,"last":4,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "no sensors, GPUs or swap reported", metrics: []string{"temp", "temp:cpu", "gpu", "swap"},
			rows: []hub.SystemStats{{Created: ago(time.Hour), Stats: hub.Stats{CPU: 1}}},
			want: `{"metric":"temp","unit":"celsius","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no temperature sensors reported in this window"}` + "\n" +
				`{"metric":"temp:cpu","unit":"celsius","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no temperature sensor reported in this window"}` + "\n" +
				`{"metric":"gpu","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no GPUs reported in this window"}` + "\n" +
				`{"metric":"swap","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no swap on this server"}`,
		},
		{
			name: "no rows: empty series, a target is not checked, no error count", metrics: []string{"cpu", "temp:cpu", "net_errors"},
			want: `{"metric":"cpu","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no samples in this window"}` + "\n" +
				`{"metric":"temp:cpu","unit":"celsius","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no samples in this window, so temperature sensor \"cpu\" could not be checked"}` + "\n" +
				`{"metric":"net_errors","part":"errors","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no samples in this window"}` + "\n" +
				`{"metric":"net_errors","part":"discards","unit":"per_min","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no samples in this window"}`,
		},
		{
			name: "the root filesystem as / for disk", metrics: []string{"disk:/"}, rows: statRows(),
			want: `{"metric":"disk:/","unit":"pct","avg":31,"min_bucket_avg":30,"max_bucket_avg":32,"high_ago_s":10800,"last":31,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}`,
		},
		{
			name: "read failed: every line says so", metrics: []string{"net"}, readErr: errors.New("HTTP 503"),
			want: `{"metric":"net","part":"sent","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 503"}` + "\n" +
				`{"metric":"net","part":"recv","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 503"}`,
		},
		{
			name: "a zero-size filesystem has no usage", metrics: []string{"disk:/empty"}, rows: statRows(),
			want: `{"metric":"disk:/empty","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no samples in this window"}`,
		},
		{name: "unknown filesystem lists the valid ones", metrics: []string{"disk:/nope"}, rows: statRows(), wantErr: `web has no filesystem "/nope" in this window; valid: /empty, /mnt`},
		{name: "unknown sensor", metrics: []string{"temp:cpu"}, rows: statRows(), wantErr: `web has no temperature sensor "cpu" in this window; valid: a, b`},
		{name: "unknown GPU", metrics: []string{"gpu:9"}, rows: statRows(), wantErr: `web has no GPU "9" in this window; valid: 0, 1`},
		{name: "unknown interface", metrics: []string{"net:wlan0"}, rows: statRows(), wantErr: `web has no interface "wlan0" in this window; valid: eth0`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sys := up
			sys.Info.AgentVersion = cmp.Or(tt.agent, sys.Info.AgentVersion)
			in := HistoryInput{
				Now: now, Window: mustWindow("7d"),
				Systems: []SystemHistory{{System: sys, Stats: Read[[]hub.SystemStats]{Val: tt.rows, Err: tt.readErr}}},
			}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metrics...)})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := series(t, r); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestHistoryTargetAcrossServers: with several servers, one lacking the
// target gets a note; alone, it is an error listing the valid targets.
func TestHistoryTargetAcrossServers(t *testing.T) {
	web, nas := upSystem(), upSystem()
	nas.ID, nas.Name = "aaaaaaaaaaaaaa2", "nas"
	nasRows := []hub.SystemStats{{Created: ago(time.Hour), Stats: hub.Stats{Interfaces: map[string][4]uint64{"en0": {5, 6}}}}}
	tests := []struct {
		name    string
		systems []SystemHistory
		want    string
		wantErr string
	}{
		{
			name:    "two servers, one without it",
			systems: []SystemHistory{{System: web, Stats: ok(statRows())}, {System: nas, Stats: ok(nasRows)}},
			want: `{"system":"web","metric":"net:eth0","part":"sent","unit":"bytes_per_s","avg":2,"min_bucket_avg":1,"max_bucket_avg":3,"high_ago_s":10800,"last":3,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"system":"web","metric":"net:eth0","part":"recv","unit":"bytes_per_s","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":10800,"last":4,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"system":"nas","metric":"net:eth0","part":"sent","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"nas has no interface \"eth0\" in this window; valid: en0"}` + "\n" +
				`{"system":"nas","metric":"net:eth0","part":"recv","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"nas has no interface \"eth0\" in this window; valid: en0"}`,
		},
		{name: "one server without it", systems: []SystemHistory{{System: nas, Stats: ok(nasRows)}}, wantErr: `nas has no interface "eth0" in this window; valid: en0`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := History(HistoryInput{Now: now, Window: mustWindow("7d"), Systems: tt.systems}, HistoryOptions{Metrics: metrics(t, "net:eth0")})
			got := "error: " + fmt.Sprint(err)
			if err == nil {
				var lines []string
				for _, s := range r.Series {
					lines = append(lines, asJSON(t, s))
				}
				got = strings.Join(lines, "\n")
			}
			if want := cmp.Or(tt.want, "error: "+tt.wantErr); got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestHistoryTopContainers(t *testing.T) {
	up := upSystem()
	rows := []hub.ContainerStats{
		{Created: ago(5 * time.Hour), Stats: []hub.ContainerStat{
			{Name: "web", CPU: 1, MemMiB: 10, Bandwidth: [2]uint64{100, 0}},
			{Name: "db", CPU: 4, MemMiB: 100, DiskIO: &[2]uint64{10, 20}},
			{Name: "cache", CPU: 0.5, MemMiB: 5},
		}},
		{Created: ago(3 * time.Hour), Stats: []hub.ContainerStat{
			{Name: "web", CPU: 3, MemMiB: 30, Bandwidth: [2]uint64{300, 100}},
			{Name: "cache", CPU: 9, MemMiB: 5},
		}},
		{Created: ago(time.Hour), Stats: []hub.ContainerStat{
			{Name: "web", CPU: 2, MemMiB: 20, SentMB: 0.5}, // an agent before 0.18.3 sent MB/s
			{Name: "db", CPU: 2, MemMiB: 50, DiskIO: &[2]uint64{30, 0}},
		}},
	}
	tests := []struct {
		name    string
		metric  string
		top     int
		rows    []hub.ContainerStats
		want    string
		wantErr string
	}{
		{
			name: "cpu, top 2: highest bucket first, the count noted on the first", metric: "top_containers:cpu", top: 2, rows: rows,
			want: `{"metric":"top_containers:cpu","part":"cache","unit":"pct","avg":4.75,"min_bucket_avg":0.5,"max_bucket_avg":9,"high_ago_s":10800,"last":9,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"2 of 3 containers, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_containers:cpu","part":"db","unit":"pct","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":18000,"last":2,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "mem, default top: every container, in bytes", metric: "top_containers:mem", rows: rows,
			want: `{"metric":"top_containers:mem","part":"db","unit":"bytes","avg":78643200,"min_bucket_avg":52428800,"max_bucket_avg":104857600,"high_ago_s":18000,"last":52428800,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"3 of 3 containers, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_containers:mem","part":"web","unit":"bytes","avg":20971520,"min_bucket_avg":10485760,"max_bucket_avg":31457280,"high_ago_s":10800,"last":20971520,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"top_containers:mem","part":"cache","unit":"bytes","avg":5242880,"min_bucket_avg":5242880,"max_bucket_avg":5242880,"high_ago_s":18000,"last":5242880,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "net is sent plus received; old MB/s converted", metric: "top_containers:net", top: 1, rows: rows,
			want: `{"metric":"top_containers:net","part":"web","unit":"bytes_per_s","avg":174929.33,"min_bucket_avg":100,"max_bucket_avg":524288,"high_ago_s":3600,"last":524288,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4,"note":"1 of 3 containers, ranked by highest bucket"}`,
		},
		{
			name: "disk_io is read plus write; containers without readings are left out", metric: "top_containers:disk_io", rows: rows,
			want: `{"metric":"top_containers:disk_io","part":"db","unit":"bytes_per_s","avg":30,"min_bucket_avg":30,"max_bucket_avg":30,"high_ago_s":18000,"last":30,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"1 of 1 containers, ranked by highest bucket"}`,
		},
		{
			name: "no container reported disk I/O", metric: "top_containers:disk_io", rows: rows[1:2],
			want: `{"metric":"top_containers:disk_io","unit":"bytes_per_s","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no container reported disk I/O in this window; agents before 0.22.0 send none"}`,
		},
		{
			name: "rows without containers", metric: "top_containers:cpu", rows: []hub.ContainerStats{{Created: ago(time.Hour)}},
			want: `{"metric":"top_containers:cpu","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no containers in this window"}`,
		},
		{
			name: "default top is 5", metric: "top_containers:cpu",
			rows: []hub.ContainerStats{{Created: ago(time.Hour), Stats: []hub.ContainerStat{
				{Name: "a", CPU: 6}, {Name: "b", CPU: 5}, {Name: "c", CPU: 4}, {Name: "d", CPU: 3}, {Name: "e", CPU: 2}, {Name: "f", CPU: 1},
			}}},
			want: `{"metric":"top_containers:cpu","part":"a","unit":"pct","avg":6,"min_bucket_avg":6,"max_bucket_avg":6,"high_ago_s":3600,"last":6,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1,"note":"5 of 6 containers, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_containers:cpu","part":"b","unit":"pct","avg":5,"min_bucket_avg":5,"max_bucket_avg":5,"high_ago_s":3600,"last":5,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"top_containers:cpu","part":"c","unit":"pct","avg":4,"min_bucket_avg":4,"max_bucket_avg":4,"high_ago_s":3600,"last":4,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"top_containers:cpu","part":"d","unit":"pct","avg":3,"min_bucket_avg":3,"max_bucket_avg":3,"high_ago_s":3600,"last":3,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"top_containers:cpu","part":"e","unit":"pct","avg":2,"min_bucket_avg":2,"max_bucket_avg":2,"high_ago_s":3600,"last":2,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}`,
		},
		{
			name: "ties on the highest bucket order by name", metric: "top_containers:cpu",
			rows: []hub.ContainerStats{{Created: ago(time.Hour), Stats: []hub.ContainerStat{{Name: "b", CPU: 1}, {Name: "a", CPU: 1}}}},
			want: `{"metric":"top_containers:cpu","part":"a","unit":"pct","avg":1,"min_bucket_avg":1,"max_bucket_avg":1,"high_ago_s":3600,"last":1,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1,"note":"2 of 2 containers, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_containers:cpu","part":"b","unit":"pct","avg":1,"min_bucket_avg":1,"max_bucket_avg":1,"high_ago_s":3600,"last":1,"last_ago_s":3600,"buckets":1,"expected_buckets":84,"coverage_pct":1}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := HistoryInput{Now: now, Window: mustWindow("7d"), Systems: []SystemHistory{{System: up, Containers: ok(tt.rows)}}}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metric), Top: tt.top})
			if err != nil {
				t.Fatal(err)
			}
			if got := series(t, r); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestHistoryGuests(t *testing.T) {
	up := upSystem()
	rows := []hub.GuestStats{
		{Created: ago(5 * time.Hour), Stats: []hub.GuestStat{
			{VMID: 100, Name: "web", CPU: 2, MemMB: 1024, Net: [2]uint64{100, 200}, DiskIO: [2]uint64{10, 20}},
			{VMID: 101, Name: "dns", CPU: 8, MemMB: 256},
		}},
		{Created: ago(3 * time.Hour), Stats: []hub.GuestStat{{VMID: 100, Name: "web", CPU: 4, MemMB: 2048, Net: [2]uint64{300, 100}}}},
		{Created: ago(time.Hour), Stats: []hub.GuestStat{{VMID: 101, Name: "dns", CPU: 1, MemMB: 512}}},
	}
	// Proxmox keys guests by vmid only: two may share a name, and a name may be another's vmid.
	clones := []hub.GuestStats{
		{Created: ago(2 * time.Hour), Stats: []hub.GuestStat{{VMID: 100, Name: "web", CPU: 90}, {VMID: 105, Name: "web", CPU: 2}, {VMID: 200, Name: "db", CPU: 5}, {VMID: 300, Name: "200", CPU: 70}}},
		{Created: ago(time.Hour), Stats: []hub.GuestStat{{VMID: 100, Name: "web", CPU: 80}, {VMID: 105, Name: "web", CPU: 4}, {VMID: 200, Name: "db", CPU: 6}, {VMID: 300, Name: "200", CPU: 60}}},
	}
	const missing = `"note":"the guest was missing from some buckets; Beszel counts its missing minutes as 0, so buckets around a start or stop read low"}`
	tests := []struct {
		name    string
		metric  string
		rows    []hub.GuestStats
		want    string
		wantErr string
	}{
		{
			name: "one guest by name: cpu, mem in bytes, net and disk I/O as sums", metric: "guest:web", rows: rows,
			want: `{"metric":"guest:web","part":"cpu","unit":"pct","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":10800,"last":4,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:web","part":"mem","unit":"bytes","avg":1610612736,"min_bucket_avg":1073741824,"max_bucket_avg":2147483648,"high_ago_s":10800,"last":2147483648,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:web","part":"net","unit":"bytes_per_s","avg":350,"min_bucket_avg":300,"max_bucket_avg":400,"high_ago_s":10800,"last":400,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:web","part":"disk_io","unit":"bytes_per_s","avg":15,"min_bucket_avg":0,"max_bucket_avg":30,"high_ago_s":18000,"last":0,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing,
		},
		{
			name: "one guest by vmid", metric: "guest:101", rows: rows,
			want: `{"metric":"guest:101","part":"cpu","unit":"pct","avg":4.5,"min_bucket_avg":1,"max_bucket_avg":8,"high_ago_s":18000,"last":1,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:101","part":"mem","unit":"bytes","avg":402653184,"min_bucket_avg":268435456,"max_bucket_avg":536870912,"high_ago_s":3600,"last":536870912,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:101","part":"net","unit":"bytes_per_s","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":18000,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing + "\n" +
				`{"metric":"guest:101","part":"disk_io","unit":"bytes_per_s","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":18000,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,` + missing,
		},
		{name: "unknown guest lists the valid ones", metric: "guest:mail", rows: rows, wantErr: `web has no guest "mail" in this window; valid: 100, 101, dns, web`},
		{name: "a name two guests share", metric: "guest:web", rows: clones, wantErr: `web has 2 guests named "web" (vmid 100, 105); use guest:<vmid>`},
		{
			name: "a vmid beats a guest named like it", metric: "guest:200", rows: clones,
			want: `{"metric":"guest:200","part":"cpu","unit":"pct","avg":5.5,"min_bucket_avg":5,"max_bucket_avg":6,"high_ago_s":3600,"last":6,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"guest:200","part":"mem","unit":"bytes","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":7200,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"guest:200","part":"net","unit":"bytes_per_s","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":7200,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"guest:200","part":"disk_io","unit":"bytes_per_s","avg":0,"min_bucket_avg":0,"max_bucket_avg":0,"high_ago_s":7200,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "top guests by cpu", metric: "top_guests:cpu", rows: rows,
			want: `{"metric":"top_guests:cpu","part":"dns (101)","unit":"pct","avg":4.5,"min_bucket_avg":1,"max_bucket_avg":8,"high_ago_s":18000,"last":1,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"2 of 2 guests, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_guests:cpu","part":"web (100)","unit":"pct","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":10800,"last":4,"last_ago_s":10800,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "top guests keeps guests that share a name apart", metric: "top_guests:cpu", rows: clones,
			want: `{"metric":"top_guests:cpu","part":"web (100)","unit":"pct","avg":85,"min_bucket_avg":80,"max_bucket_avg":90,"high_ago_s":7200,"last":80,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"4 of 4 guests, ranked by highest bucket"}` + "\n" +
				`{"metric":"top_guests:cpu","part":"200 (300)","unit":"pct","avg":65,"min_bucket_avg":60,"max_bucket_avg":70,"high_ago_s":7200,"last":60,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"top_guests:cpu","part":"db (200)","unit":"pct","avg":5.5,"min_bucket_avg":5,"max_bucket_avg":6,"high_ago_s":3600,"last":6,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"top_guests:cpu","part":"web (105)","unit":"pct","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":3600,"last":4,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{
			name: "no running guest in the window", metric: "top_guests:mem", rows: []hub.GuestStats{},
			want: `{"metric":"top_guests:mem","unit":"bytes","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no running Proxmox guests in this window; Beszel keeps history only for running guests, from agents with PROXMOX_TOKEN (Beszel 0.22.0+)"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := HistoryInput{Now: now, Window: mustWindow("7d"), Systems: []SystemHistory{{System: up, Guests: ok(tt.rows)}}}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metric)})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := series(t, r); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestHistoryTopBounds(t *testing.T) {
	for _, tt := range []struct {
		top     int
		wantErr string
	}{{top: -1, wantErr: "top -1 out of range 1-20"}, {top: 21, wantErr: "top 21 out of range 1-20"}, {top: 20}, {top: 1}, {top: 0}} {
		t.Run(strconv.Itoa(tt.top), func(t *testing.T) {
			_, err := History(HistoryInput{Now: now, Window: mustWindow("1h")}, HistoryOptions{Metrics: metrics(t, "top_containers:cpu"), Top: tt.top})
			if got := fmt.Sprint(err); (tt.wantErr == "" && err != nil) || (tt.wantErr != "" && got != tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestHistoryContainers(t *testing.T) {
	up := upSystem()
	rows := []hub.ContainerStats{
		{Created: ago(5 * time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 1, MemMiB: 10}, {Name: "db", CPU: 4, MemMiB: 100}}},
		{Created: ago(3 * time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 3, MemMiB: 30}}},
		{Created: ago(time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 2, MemMiB: 20}, {Name: "db", CPU: 2, MemMiB: 50}}},
	}
	tests := []struct {
		name    string
		metric  string
		rows    []hub.ContainerStats
		readErr error
		want    string
		wantErr string
	}{
		{
			name: "CPU and memory in bytes", metric: "container:web", rows: rows,
			want: `{"metric":"container:web","part":"cpu","unit":"pct","avg":2,"min_bucket_avg":1,"max_bucket_avg":3,"high_ago_s":10800,"last":2,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"container:web","part":"mem","unit":"bytes","avg":20971520,"min_bucket_avg":10485760,"max_bucket_avg":31457280,"high_ago_s":10800,"last":20971520,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}`,
		},
		{
			name: "missing from a bucket: note on both lines", metric: "container:db", rows: rows,
			want: `{"metric":"container:db","part":"cpu","unit":"pct","avg":3,"min_bucket_avg":2,"max_bucket_avg":4,"high_ago_s":18000,"last":2,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"the container was missing from some buckets; Beszel counts its missing minutes as 0, so buckets around a start or stop read low"}` + "\n" +
				`{"metric":"container:db","part":"mem","unit":"bytes","avg":78643200,"min_bucket_avg":52428800,"max_bucket_avg":104857600,"high_ago_s":18000,"last":52428800,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2,"note":"the container was missing from some buckets; Beszel counts its missing minutes as 0, so buckets around a start or stop read low"}`,
		},
		{
			name: "disk I/O read and write after cpu and mem when the agent reports it", metric: "container:web",
			rows: []hub.ContainerStats{
				{Created: ago(5 * time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 1, MemMiB: 10, DiskIO: &[2]uint64{100, 200}}}},
				{Created: ago(3 * time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 3, MemMiB: 30}}}, // an older agent: no reading, not zero
				{Created: ago(time.Hour), Stats: []hub.ContainerStat{{Name: "web", CPU: 2, MemMiB: 20, DiskIO: &[2]uint64{300, 0}}}},
			},
			want: `{"metric":"container:web","part":"cpu","unit":"pct","avg":2,"min_bucket_avg":1,"max_bucket_avg":3,"high_ago_s":10800,"last":2,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"container:web","part":"mem","unit":"bytes","avg":20971520,"min_bucket_avg":10485760,"max_bucket_avg":31457280,"high_ago_s":10800,"last":20971520,"last_ago_s":3600,"buckets":3,"expected_buckets":84,"coverage_pct":4}` + "\n" +
				`{"metric":"container:web","part":"read","unit":"bytes_per_s","avg":200,"min_bucket_avg":100,"max_bucket_avg":300,"high_ago_s":3600,"last":300,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}` + "\n" +
				`{"metric":"container:web","part":"write","unit":"bytes_per_s","avg":100,"min_bucket_avg":0,"max_bucket_avg":200,"high_ago_s":18000,"last":0,"last_ago_s":3600,"buckets":2,"expected_buckets":84,"coverage_pct":2}`,
		},
		{name: "unknown container lists the valid ones", metric: "container:redis", rows: rows, wantErr: `web has no container "redis" in this window; valid: db, web`},
		{
			name: "rows without containers", metric: "container:redis", rows: []hub.ContainerStats{{Created: ago(time.Hour)}},
			want: `{"metric":"container:redis","part":"cpu","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no container reported in this window"}` + "\n" +
				`{"metric":"container:redis","part":"mem","unit":"bytes","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no container reported in this window"}`,
		},
		{
			name: "read failed", metric: "container:web", readErr: errors.New("HTTP 503"),
			want: `{"metric":"container:web","part":"cpu","unit":"pct","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 503"}` + "\n" +
				`{"metric":"container:web","part":"mem","unit":"bytes","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 503"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := HistoryInput{
				Now: now, Window: mustWindow("7d"),
				Systems: []SystemHistory{{System: up, Containers: Read[[]hub.ContainerStats]{Val: tt.rows, Err: tt.readErr}}},
			}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metric)})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := series(t, r); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestHistoryMonitors(t *testing.T) {
	up := upSystem()
	monitors := []hub.Monitor{
		{ID: "m1", System: up.ID, Target: "https://a/", Interval: 60},
		{ID: "m2", System: "otherotherother", Target: "https://a/", Interval: 60},
		{ID: "m3", System: up.ID, Target: "db:5432", Interval: 600},
	}
	at := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	rows := []hub.MonitorStats{
		{Monitor: "m1", Created: at(5 * time.Hour), Total: 10, Success: 10, ResSum: 1_000_000, ResMax: 200_000},
		{Monitor: "m1", Created: at(3 * time.Hour), Total: 10, Success: 5, ResSum: 1_000_000, ResMax: 400_000},
		{Monitor: "m1", Created: at(time.Hour), Total: 10},
		{Monitor: "m1", Created: at(30 * time.Minute)}, // no probes: ignored
		{Monitor: "m2", Created: at(time.Hour), Total: 10, Success: 10, ResSum: 9e9, ResMax: 9e9},
	}
	// Beszel 0.22.0 lets one target carry an IPv4 and an IPv6 monitor.
	dual := []hub.Monitor{
		{ID: "m4", System: up.ID, Target: "example.com", IPVersion: 4, Interval: 60},
		{ID: "m5", System: up.ID, Target: "example.com", IPVersion: 6, Name: "Status v6", Interval: 60},
	}
	dualRows := []hub.MonitorStats{
		{Monitor: "m4", Created: at(time.Hour), Total: 10, Success: 10, ResSum: 100_000, ResMax: 10_000},
		{Monitor: "m5", Created: at(time.Hour), Total: 10},
	}
	const v6Failed = `"unit":"ms","loss_pct":100,"buckets":1,"expected_buckets":84,"coverage_pct":1,"note":"every probe in this window failed"}`
	tests := []struct {
		name       string
		metric     string
		window     string
		monitors   []hub.Monitor
		rows       []hub.MonitorStats
		monitorErr error
		statsErr   error
		want       string
		wantErr    string
	}{
		{
			name: "latency weighted by successes, true peak, loss over all probes", metric: "monitor:https://a/", window: "7d", monitors: monitors, rows: rows,
			want: `{"metric":"monitor:https://a/","unit":"ms","avg":133.33,"min_bucket_avg":100,"peak":400,"high_ago_s":10800,"last":200,"last_ago_s":10800,"loss_pct":50,"buckets":3,"expected_buckets":84,"coverage_pct":4}`,
		},
		{
			name: "every probe failed", metric: "monitor:https://a/", window: "7d", monitors: monitors, rows: rows[2:3],
			want: `{"metric":"monitor:https://a/","unit":"ms","loss_pct":100,"buckets":1,"expected_buckets":84,"coverage_pct":1,"note":"every probe in this window failed"}`,
		},
		{
			name: "probing less often than the bucket lowers the expected count", metric: "monitor:db:5432", window: "1h", monitors: monitors,
			rows: []hub.MonitorStats{{Monitor: "m3", Created: at(10 * time.Minute), Total: 1, Success: 1, ResSum: 5000, ResMax: 5000}},
			want: `{"metric":"monitor:db:5432","unit":"ms","avg":5,"min_bucket_avg":5,"peak":5,"high_ago_s":600,"last":5,"last_ago_s":600,"loss_pct":0,"buckets":1,"expected_buckets":6,"coverage_pct":17}`,
		},
		{
			name: "probing as often as the bucket keeps the window's count", metric: "monitor:https://a/", window: "1h", monitors: monitors,
			want: `{"metric":"monitor:https://a/","unit":"ms","buckets":0,"expected_buckets":60,"coverage_pct":0,"note":"no samples in this window"}`,
		},
		{
			name: "more rows than expected: coverage stops at 100", metric: "monitor:db:5432", window: "1h", monitors: monitors,
			rows: func() []hub.MonitorStats {
				var out []hub.MonitorStats
				for i := range 7 {
					out = append(out, hub.MonitorStats{Monitor: "m3", Created: at(time.Duration(7-i) * 8 * time.Minute), Total: 1, Success: 1, ResSum: 5000, ResMax: 5000})
				}
				return out
			}(),
			want: `{"metric":"monitor:db:5432","unit":"ms","avg":5,"min_bucket_avg":5,"peak":5,"high_ago_s":3360,"last":5,"last_ago_s":480,"loss_pct":0,"buckets":7,"expected_buckets":6,"coverage_pct":100}`,
		},
		{name: "unknown target lists this server's", metric: "monitor:https://b/", window: "7d", monitors: monitors, wantErr: `web has no network monitor "https://b/"; valid: db:5432, https://a/`},
		{
			name: "a target with two monitors: one series each, labelled", metric: "monitor:example.com", window: "7d", monitors: dual, rows: dualRows,
			want: `{"metric":"monitor:example.com","part":"Status v6",` + v6Failed + "\n" +
				`{"metric":"monitor:example.com","part":"example.com (IPv4)","unit":"ms","avg":10,"min_bucket_avg":10,"peak":10,"high_ago_s":3600,"last":10,"last_ago_s":3600,"loss_pct":0,"buckets":1,"expected_buckets":84,"coverage_pct":1}`,
		},
		{name: "a monitor by its name", metric: "monitor:Status v6", window: "7d", monitors: dual, rows: dualRows, want: `{"metric":"monitor:Status v6",` + v6Failed},
		{name: "unknown target lists names and targets", metric: "monitor:x", window: "7d", monitors: dual, wantErr: `web has no network monitor "x"; valid: Status v6, example.com, example.com (IPv4)`},
		{
			name: "two monitors sharing a name: labelled by ID", metric: "monitor:Status", window: "7d", rows: dualRows,
			monitors: []hub.Monitor{
				{ID: "m4", System: up.ID, Target: "example.com", IPVersion: 4, Name: "Status", Interval: 60},
				{ID: "m5", System: up.ID, Target: "example.com", IPVersion: 6, Name: "Status", Interval: 60},
			},
			want: `{"metric":"monitor:Status","part":"Status [m4]","unit":"ms","avg":10,"min_bucket_avg":10,"peak":10,"high_ago_s":3600,"last":10,"last_ago_s":3600,"loss_pct":0,"buckets":1,"expected_buckets":84,"coverage_pct":1}` + "\n" +
				`{"metric":"monitor:Status","part":"Status [m5]",` + v6Failed,
		},
		{
			name: "one of two same-named monitors by its label", metric: "monitor:Status [m5]", window: "7d", rows: dualRows,
			monitors: []hub.Monitor{
				{ID: "m4", System: up.ID, Target: "example.com", Name: "Status", Interval: 60},
				{ID: "m5", System: up.ID, Target: "example.com", Name: "Status", Interval: 60},
			},
			want: `{"metric":"monitor:Status [m5]",` + v6Failed,
		},
		{
			name: "no monitors on this server", metric: "monitor:https://a/", window: "7d", monitors: monitors[1:2],
			want: `{"metric":"monitor:https://a/","unit":"ms","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"no network monitors configured for this server"}`,
		},
		{
			name: "monitor list failed", metric: "monitor:https://a/", window: "7d", monitorErr: errors.New("HTTP 503"),
			want: `{"metric":"monitor:https://a/","unit":"ms","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 503"}`,
		},
		{
			name: "monitor stats failed", metric: "monitor:https://a/", window: "7d", monitors: monitors, statsErr: errors.New("HTTP 500"),
			want: `{"metric":"monitor:https://a/","unit":"ms","buckets":0,"expected_buckets":84,"coverage_pct":0,"note":"could not read history: HTTP 500"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := HistoryInput{
				Now: now, Window: mustWindow(tt.window), Monitors: Read[[]hub.Monitor]{Val: tt.monitors, Err: tt.monitorErr},
				Systems: []SystemHistory{{System: up, MonitorStats: Read[[]hub.MonitorStats]{Val: tt.rows, Err: tt.statsErr}}},
			}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metric)})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := series(t, r); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestHistoryPoints(t *testing.T) {
	up := upSystem()
	tests := []struct {
		name    string
		metrics []string
		points  int
		want    string // hints, then the first series' points
		wantErr string
	}{
		{name: "none by default", metrics: []string{"cpu"}, want: `null null`},
		{name: "more points than buckets: every bucket", metrics: []string{"cpu"}, points: 5, want: `null [[18000,10],[10800,30],[3600,20]]`},
		{name: "equal: every bucket", metrics: []string{"cpu"}, points: 3, want: `null [[18000,10],[10800,30],[3600,20]]`},
		{name: "fewer: consecutive buckets averaged, aged by their last", metrics: []string{"cpu"}, points: 2, want: `null [[18000,10],[3600,25]]`},
		{name: "one", metrics: []string{"cpu"}, points: 1, want: `null [[3600,20]]`},
		{name: "six series of 60 fit the budget exactly", metrics: []string{"cpu", "mem", "load", "swap", "disk", "temp"}, points: 60, want: `null [[18000,10],[10800,30],[3600,20]]`},
		{
			name: "seven series of 60 shrink to 51", metrics: []string{"cpu", "mem", "load", "swap", "disk", "net"}, points: 60,
			want: `["points lowered from 60 to 51 so 7 series stay within 360 values; ask for fewer series to get more points"] [[18000,10],[10800,30],[3600,20]]`,
		},
		{name: "above 60", metrics: []string{"cpu"}, points: 61, wantErr: "points 61 out of range 0-60"},
		{name: "negative", metrics: []string{"cpu"}, points: -1, wantErr: "points -1 out of range 0-60"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := HistoryInput{Now: now, Window: mustWindow("7d"), Systems: []SystemHistory{{System: up, Stats: ok(statRows())}}}
			r, err := History(in, HistoryOptions{Metrics: metrics(t, tt.metrics...), Points: tt.points})
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := asJSON(t, r.Hints) + " " + asJSON(t, r.Series[0].Points); got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestHistoryEnvelope(t *testing.T) {
	up := upSystem()
	other := upSystem()
	other.ID, other.Name = "otherotherother", "db"
	in := HistoryInput{
		Now: now, Window: mustWindow("1h"), TokenExpiresAt: now.Add(24 * time.Hour),
		Systems: []SystemHistory{
			{System: other},
			{System: up, Stats: ok([]hub.SystemStats{{Created: ago(time.Minute), Stats: hub.Stats{CPU: 9}}})},
		},
	}
	r, err := History(in, HistoryOptions{Metrics: metrics(t, "cpu")})
	if err != nil {
		t.Fatal(err)
	}
	r.AsOf = time.Time{}
	want := `{"as_of":"0001-01-01T00:00:00Z","window":{"span_s":3600,"resolution_s":60},"warnings":["hub token expires in 1d; renew it (see README)"],"series":[` +
		`{"system":"db","metric":"cpu","unit":"pct","buckets":0,"expected_buckets":60,"coverage_pct":0,"note":"no samples in this window"},` +
		`{"system":"web","metric":"cpu","unit":"pct","avg":9,"min_bucket_avg":9,"peak":9,"high_ago_s":60,"last":9,"last_ago_s":60,"buckets":1,"expected_buckets":60,"coverage_pct":2}]}`
	if got := asJSON(t, r); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestHistoryPastWindowRef(t *testing.T) {
	tests := []struct {
		name   string
		window string
		endAgo time.Duration // 0 is no end
		want   string
	}{
		{name: "now: no end age or note", window: "1h", want: `{"span_s":3600,"resolution_s":60}`},
		{
			name: "3h ago: coarser buckets", window: "1h", endAgo: 3 * time.Hour,
			want: `{"span_s":3600,"resolution_s":600,"end_ago_s":10800,"note":"Beszel keeps 1m data for 1h, so this past window uses 10m buckets"}`,
		},
		{name: "a past window as fine as its own", window: "30d", endAgo: time.Hour, want: `{"span_s":2588400,"resolution_s":28800,"end_ago_s":3600,"note":"Beszel keeps 30 days of history, so this window starts 30d ago"}`},
		{name: "a future end: a note, no end age", window: "24h", endAgo: -time.Hour, want: `{"span_s":86400,"resolution_s":1200,"note":"until is in the future, so this window ends now"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var end time.Time
			if tt.endAgo != 0 {
				end = now.Add(-tt.endAgo)
			}
			w, err := PastWindow(mustWindow(tt.window), end, now)
			if err != nil {
				t.Fatal(err)
			}
			r, err := History(HistoryInput{Now: now, Window: w}, HistoryOptions{Metrics: metrics(t, "cpu")})
			if err != nil {
				t.Fatal(err)
			}
			if got := asJSON(t, r.Window); got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// TestHistoryGolden runs metric_history over the captured bravo history.
func TestHistoryGolden(t *testing.T) {
	systems := hubtest.Load[hub.System](t, "hub/systems.json")
	monitors := hubtest.Load[hub.Monitor](t, "hub/network_monitors.json")
	var bravo hub.System
	for _, s := range systems {
		if s.Name == "bravo" {
			bravo = s
		}
	}
	calls := []struct {
		window  string
		metrics []string
		points  int
	}{
		{"1h", []string{"cpu", "mem", "monitor:https://example.com/"}, 0},
		{"12h", []string{"net:eth0", "cpu_iowait"}, 0},
		{"24h", []string{"container:gitea", "swap"}, 6},
		{"7d", []string{"cpu", "net", "disk_io", "load"}, 0},
		{"30d", []string{"cpu", "mem"}, 10},
	}
	out := map[string]HistoryResult{}
	for _, c := range calls {
		w := mustWindow(c.window)
		since := captured.Add(-w.Span)
		sh := SystemHistory{System: bravo}
		for _, r := range hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_"+string(w.Type)+".json") {
			if !r.Created.Before(since) {
				sh.Stats.Val = append(sh.Stats.Val, r)
			}
		}
		if w.Type == hub.Stat1m || w.Type == hub.Stat20m {
			for _, r := range hubtest.Load[hub.ContainerStats](t, "hub/container_stats_bravo_"+string(w.Type)+".json") {
				if !r.Created.Before(since) {
					sh.Containers.Val = append(sh.Containers.Val, r)
				}
			}
		}
		for _, r := range hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_"+string(w.Type)+".json") {
			if r.Created >= since.UnixMilli() {
				sh.MonitorStats.Val = append(sh.MonitorStats.Val, r)
			}
		}
		in := HistoryInput{Now: captured, Window: w, Monitors: ok(monitors), Systems: []SystemHistory{sh}}
		r, err := History(in, HistoryOptions{Metrics: metrics(t, c.metrics...), Points: c.points})
		if err != nil {
			t.Fatal(err)
		}
		out[c.window] = r
	}
	golden(t, out, "history_bravo.json")
}
