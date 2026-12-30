package mcptools

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/hub"
)

func TestMetricHistoryErrors(t *testing.T) {
	tests := []struct {
		name    string
		fail    map[string]error
		args    map[string]any
		wantErr string   // "" expects success
		unread  []string // checked before any hub read
		extra   int      // more up servers tagged vps, named vps-1 on
	}{
		{name: "no arguments", args: nil, wantErr: "metrics"},
		{name: "no metrics", args: map[string]any{"systems": []any{"bravo"}}, wantErr: "metrics"},
		{name: "empty systems", args: map[string]any{"systems": []any{}, "metrics": []any{"cpu"}}, wantErr: "systems"},
		{name: "six systems", args: map[string]any{"systems": []any{"a", "b", "c", "d", "e", "f"}, "metrics": []any{"cpu"}}, wantErr: "systems"},
		{name: "seven metrics", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu", "mem", "swap", "load", "disk", "net", "gpu"}}, wantErr: "metrics"},
		{name: "duplicate metric", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu", "cpu"}}, wantErr: "metrics"},
		{name: "unknown window", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "window": "1w"}, wantErr: "window"},
		{name: "points above 60", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "points": 61}, wantErr: "points"},
		{name: "negative points", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "points": -1}, wantErr: "points"},
		{
			name: "unknown kind fails before any read", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu_temp"}},
			wantErr: `unknown metric "cpu_temp"`, unread: []string{"Systems", "SystemStats"},
		},
		{name: "unknown system", args: map[string]any{"systems": []any{"mail"}, "metrics": []any{"cpu"}}, wantErr: `no system "mail"`},
		{
			name: "unknown container lists the valid ones", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"container:nope"}, "window": "1h"},
			wantErr: `bravo has no container "nope" in this window; valid: actual, app-1`,
		},
		{
			name: "unknown monitor lists the valid ones", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"monitor:https://nope/"}},
			wantErr: `bravo has no network monitor "https://nope/"; valid: Example site, https://example.com/`,
		},
		{
			name: "until and ended_ago both", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "until": "2026-10-30T20:00:00Z", "ended_ago": "1h"},
			wantErr: "give until or ended_ago, not both", unread: []string{"Systems"},
		},
		{
			name: "until not RFC3339", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "until": "yesterday"},
			wantErr: `until "yesterday" is not an RFC3339 time`, unread: []string{"Systems"},
		},
		{
			name: "ended_ago not a duration", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "ten hours"},
			wantErr: `ended_ago "ten hours" is not a positive duration such as 90m, 10h or 3d`, unread: []string{"Systems"},
		},
		{name: "ended_ago negative", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "-1h"}, wantErr: `ended_ago "-1h" is not a positive duration`},
		{name: "ended_ago zero", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "0d"}, wantErr: `ended_ago "0d" is not a positive duration`},
		{name: "ended_ago in bad days", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "1.5d"}, wantErr: `ended_ago "1.5d" is not a positive duration`},
		{name: "ended_ago in days past retention", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "31d"}, wantErr: `ended_ago "31d" is more than 30 days`, unread: []string{"Systems"}},
		{name: "ended_ago in days that overflow", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "213504d"}, wantErr: `ended_ago "213504d" is more than 30 days`, unread: []string{"Systems"}},
		{name: "a short past window with an empty series", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "window": "1h", "ended_ago": "9d"}},
		{
			name: "a window ending past Beszel's retention", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "ended_ago": "744h"},
			wantErr: "this window ends 31d ago, but Beszel keeps 30 days of history; end it less than 30d ago", unread: []string{"Systems"},
		},
		{name: "top above 20", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"top_containers:cpu"}, "top": 21}, wantErr: "top"},
		{name: "top zero", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"top_containers:cpu"}, "top": 0}, wantErr: "top"},
		{name: "neither systems nor tags", args: map[string]any{"metrics": []any{"cpu"}}, wantErr: "name 1-5 servers in systems, or pick them by tags", unread: []string{"Systems"}},
		{name: "unknown tag", args: map[string]any{"tags": []any{"db"}, "metrics": []any{"cpu"}}, wantErr: `no system has tag "db"; known tags: home, laptop, Prod, vps`},
		{name: "systems and tags match nothing", args: map[string]any{"systems": []any{"charlie"}, "tags": []any{"vps"}, "metrics": []any{"cpu"}}, wantErr: "no server matches both systems and tags"},
		{
			name: "a tag on more than 5 servers", extra: 5, args: map[string]any{"tags": []any{"vps"}, "metrics": []any{"cpu"}},
			wantErr: "6 servers match these tags (bravo, vps-1, vps-2, vps-3, vps-4, vps-5); metric_history takes at most 5, so narrow them with systems",
		},
		{name: "a tag on exactly 5 servers is fine", extra: 4, args: map[string]any{"tags": []any{"vps"}, "metrics": []any{"cpu"}}},
		{name: "hub read fails", fail: map[string]error{"Systems": errors.New("HTTP 503")}, args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}}, wantErr: "HTTP 503"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			for k, v := range tt.fail {
				h.fail[k] = v
			}
			for i := range tt.extra {
				s := h.systems[1] // bravo, up
				s.ID, s.Name = fmt.Sprintf("e0000000000000%d", i+1), fmt.Sprintf("vps-%d", i+1)
				h.systems = append(h.systems, s)
			}
			res := callTool(t, connect(t, h, nil).cs, "metric_history", tt.args, nil)
			if tt.wantErr == "" {
				if res.IsError {
					t.Errorf("tool error: %s", text(res))
				}
				return
			}
			if !res.IsError || !strings.Contains(text(res), tt.wantErr) {
				t.Errorf("IsError=%v text=%q; want an error containing %q", res.IsError, text(res), tt.wantErr)
			}
			for _, m := range tt.unread {
				if h.called(m) {
					t.Errorf("%s was called", m)
				}
			}
		})
	}
}

// TestMetricHistoryTopContainers: the ranking runs on recorded container
// history and honours top.
func TestMetricHistoryTopContainers(t *testing.T) {
	tests := []struct {
		name   string
		system string
		top    int // 0 leaves it out
		want   int // series
		note   string
	}{
		{name: "top 3", system: "bravo", top: 3, want: 3, note: "3 of "},
		{name: "5 when omitted", system: "bravo", want: 5, note: "5 of "},
		{name: "top 1", system: "bravo", top: 1, want: 1, note: "1 of "},
		{name: "a server without container history", system: "alpha", want: 1, note: "no containers in this window"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			args := map[string]any{"systems": []any{tt.system}, "metrics": []any{"top_containers:cpu"}, "window": "1h"}
			if tt.top > 0 {
				args["top"] = tt.top
			}
			res := callTool(t, connect(t, h, nil).cs, "metric_history", args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			var out struct {
				Series []struct {
					Metric       string  `json:"metric"`
					Part         string  `json:"part"`
					MaxBucketAvg float64 `json:"max_bucket_avg"`
					Note         string  `json:"note"`
				} `json:"series"`
			}
			b, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Series) != tt.want || !strings.HasPrefix(out.Series[0].Note, tt.note) || h.count("ContainerStats") != 1 {
				t.Fatalf("want %d series noted %q and one read, got %s (%d reads)", tt.want, tt.note, b, h.count("ContainerStats"))
			}
			for i := 1; i < len(out.Series); i++ {
				if s := out.Series[i]; s.Metric != "top_containers:cpu" || s.Part == "" || s.MaxBucketAvg > out.Series[i-1].MaxBucketAvg {
					t.Errorf("series %d out of order or unnamed: %s", i, b)
				}
			}
		})
	}
}

// TestMetricHistoryGuests: guest history comes from pve_stats, one read
// per server, bounded like the other history reads.
func TestMetricHistoryGuests(t *testing.T) {
	rows := func(bravo string) []hub.GuestStats {
		return []hub.GuestStats{
			{System: bravo, Type: hub.Stat1m, Created: hub.Time{Time: captured.Add(-10 * time.Minute)}, Stats: []hub.GuestStat{{VMID: 100, Name: "web-vm", CPU: 2}, {VMID: 101, Name: "dns", CPU: 7}}},
			{System: bravo, Type: hub.Stat1m, Created: hub.Time{Time: captured.Add(-5 * time.Minute)}, Stats: []hub.GuestStat{{VMID: 100, Name: "web-vm", CPU: 4}}},
			{System: bravo, Type: hub.Stat1m, Created: hub.Time{Time: captured.Add(-2 * time.Hour)}, Stats: []hub.GuestStat{{VMID: 100, Name: "web-vm", CPU: 99}}}, // outside the window
		}
	}
	tests := []struct {
		name string
		rows bool  // load the rows above
		fail error // the GuestStats read fails
		want string
	}{
		{
			name: "one guest and the ranking, from one read", rows: true,
			want: "guest:100/cpu=4 guest:100/mem=0 guest:100/net=0 guest:100/disk_io=0 top_guests:cpu/dns (101)=7 top_guests:cpu/web-vm (100)=4",
		},
		{name: "no guest history", want: "guest:100/cpu=0 guest:100/mem=0 guest:100/net=0 guest:100/disk_io=0 top_guests:cpu/=0"},
		{name: "a failed read empties the series", rows: true, fail: errors.New("HTTP 503"), want: "guest:100/cpu=0 guest:100/mem=0 guest:100/net=0 guest:100/disk_io=0 top_guests:cpu/=0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			if tt.rows {
				h.guestStats = rows(h.systems[1].ID)
			}
			if tt.fail != nil {
				h.fail = map[string]error{"GuestStats": tt.fail}
			}
			args := map[string]any{"systems": []any{"bravo"}, "metrics": []any{"guest:100", "top_guests:cpu"}, "window": "1h"}
			res := callTool(t, connect(t, h, nil).cs, "metric_history", args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			var out struct {
				Series []struct {
					Metric       string  `json:"metric"`
					Part         string  `json:"part"`
					MaxBucketAvg float64 `json:"max_bucket_avg"`
				} `json:"series"`
			}
			b, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			var parts []string
			for _, s := range out.Series {
				parts = append(parts, fmt.Sprintf("%s/%s=%g", s.Metric, s.Part, s.MaxBucketAvg))
			}
			if got := strings.Join(parts, " "); got != tt.want || h.count("GuestStats") != 1 {
				t.Errorf("got  %s (%d reads)\nwant %s", got, h.count("GuestStats"), tt.want)
			}
		})
	}
}

// TestMetricHistoryPastWindow: a past window reads the stats type that
// still holds its start, bounded on both ends, and says so.
func TestMetricHistoryPastWindow(t *testing.T) {
	tests := []struct {
		name string
		end  map[string]any
		want string // the read, then the window block
	}{
		{name: "no end", want: `1m -1h0m0s open {"resolution_s":60,"span_s":3600}`},
		{
			name: "ended_ago", end: map[string]any{"ended_ago": "3h"},
			want: `10m -4h0m0s -3h0m0s {"end_ago_s":10800,"note":"Beszel keeps 1m data for 1h, so this past window uses 10m buckets","resolution_s":600,"span_s":3600}`,
		},
		{
			name: "until, any time zone", end: map[string]any{"until": captured.Add(-3 * time.Hour).In(time.FixedZone("IST", 19800)).Format(time.RFC3339)},
			want: `10m -4h0m0s -3h0m0s {"end_ago_s":10800,"note":"Beszel keeps 1m data for 1h, so this past window uses 10m buckets","resolution_s":600,"span_s":3600}`,
		},
		{name: "a future until is now", end: map[string]any{"until": captured.Add(time.Hour).Format(time.RFC3339)}, want: `1m -1h0m0s open {"note":"until is in the future, so this window ends now","resolution_s":60,"span_s":3600}`},
		{name: "whole days", end: map[string]any{"ended_ago": "2d"}, want: `120m -50h0m0s -48h0m0s {"end_ago_s":172800,"note":"Beszel keeps 1m data for 1h, so this past window uses 120m buckets and covers the 2h before its end","resolution_s":7200,"span_s":7200}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			args := map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}, "window": "1h"}
			maps.Copy(args, tt.end)
			res := callTool(t, connect(t, h, nil).cs, "metric_history", args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			if len(h.ranges) != 1 {
				t.Fatalf("want one SystemStats read, got %+v", h.ranges)
			}
			r, until := h.ranges[0], "open"
			if !r.until.IsZero() {
				until = r.until.Sub(captured).String()
			}
			if got := fmt.Sprintf("%s %s %s %s", r.t, r.since.Sub(captured), until, windowBlock(t, res)); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// TestMetricHistoryPastWindowSources: every history source of a past window
// is read with the same bounds, so no ranking or series counts rows from
// after the window's end.
func TestMetricHistoryPastWindowSources(t *testing.T) {
	tests := []struct {
		name   string
		metric string
		want   string // the read
	}{
		{name: "system stats", metric: "cpu", want: "SystemStats 10m -4h0m0s -3h0m0s"},
		{name: "container stats", metric: "top_containers:cpu", want: "ContainerStats 10m -4h0m0s -3h0m0s"},
		{name: "guest stats", metric: "guest:100", want: "GuestStats 10m -4h0m0s -3h0m0s"},
		{name: "monitor stats", metric: "monitor:https://example.com/", want: "MonitorStats 10m -4h0m0s -3h0m0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			args := map[string]any{"systems": []any{"bravo"}, "metrics": []any{tt.metric}, "window": "1h", "ended_ago": "3h"}
			if res := callTool(t, connect(t, h, nil).cs, "metric_history", args, nil); res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			if len(h.ranges) != 1 {
				t.Fatalf("want one read, got %+v", h.ranges)
			}
			r := h.ranges[0]
			if got := fmt.Sprintf("%s %s %s %s", r.method, r.t, r.since.Sub(captured), r.until.Sub(captured)); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

// windowBlock is a metric_history result's window block as JSON, keys sorted.
func windowBlock(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var out struct {
		Window map[string]any `json:"window"`
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	w, _ := json.Marshal(out.Window)
	return string(w)
}

// TestMetricHistoryReads: one read per system and source, of the window's
// stats type, and a failed read empties only the series that need it.
func TestMetricHistoryReads(t *testing.T) {
	tests := []struct {
		name   string
		fail   string
		args   map[string]any
		want   []string
		absent []string
		unread []string
		count  map[string]int
	}{
		{
			name: "stats metrics share one read; window picks the type", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu", "mem", "net", "load"}, "window": "7d"},
			want:   []string{`"expected_buckets":84`, `"buckets":84`, `"peak":98.09`, `"span_s":604800`},
			unread: []string{"ContainerStats", "MonitorStats", "Monitors"},
			count:  map[string]int{"SystemStats": 1, "Systems": 1},
		},
		{
			name: "default window is 24h", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu"}},
			want: []string{`"span_s":86400`, `"resolution_s":1200`, `"buckets":72`},
		},
		{
			name: "container metric reads container stats only", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"container:gitea"}, "window": "24h"},
			want: []string{`"part":"cpu"`, `"part":"mem"`}, unread: []string{"SystemStats", "MonitorStats", "Monitors"},
			count: map[string]int{"ContainerStats": 1},
		},
		{
			name: "monitor metric reads the monitor list and monitor stats", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"monitor:https://example.com/"}, "window": "1h"},
			want: []string{`"unit":"ms"`, `"loss_pct":0`, `"expected_buckets":6`}, unread: []string{"SystemStats", "ContainerStats"},
			count: map[string]int{"Monitors": 1, "MonitorStats": 1},
		},
		{
			name: "one read per system; a name and its ID count once", args: map[string]any{"systems": []any{"bravo", "charlie", "f00000000000004"}, "metrics": []any{"cpu", "load"}},
			want:  []string{`"system":"bravo"`, `"system":"charlie"`, `"note":"no samples in this window"`},
			count: map[string]int{"SystemStats": 2},
		},
		{
			name: "down server: history is still read", args: map[string]any{"systems": []any{"alpha"}, "metrics": []any{"cpu"}},
			want: []string{`"system":"alpha"`}, count: map[string]int{"SystemStats": 1},
		},
		{
			name: "stats read fails: those series say so, the rest stand", fail: "SystemStats", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"cpu", "container:gitea"}},
			want:   []string{`"note":"could not read history: HTTP 503"`, `"part":"mem","system":"bravo","unit":"bytes"`},
			absent: []string{"warnings"},
		},
		{
			name: "monitor list fails: monitor series say so", fail: "Monitors", args: map[string]any{"systems": []any{"bravo"}, "metrics": []any{"monitor:https://example.com/"}},
			want: []string{`"note":"could not read history: HTTP 503"`},
		},
		{
			name: "points shrink to the budget with a hint", args: map[string]any{"systems": []any{"bravo", "charlie"}, "metrics": []any{"cpu", "net", "disk_io"}, "points": 60},
			want: []string{"points lowered from 60 to 36 so 10 series stay within 360 values"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			if tt.fail != "" {
				h.fail[tt.fail] = errors.New("HTTP 503")
			}
			res := callTool(t, connect(t, h, nil).cs, "metric_history", tt.args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			out, _ := json.Marshal(res.StructuredContent)
			for _, w := range tt.want {
				if !strings.Contains(string(out), w) {
					t.Errorf("missing %s in %s", w, out)
				}
			}
			for _, a := range tt.absent {
				if strings.Contains(string(out), a) {
					t.Errorf("unexpected %s in %s", a, out)
				}
			}
			for _, m := range tt.unread {
				if h.called(m) {
					t.Errorf("%s was called", m)
				}
			}
			for m, n := range tt.count {
				if got := h.count(m); got != n {
					t.Errorf("%s called %d times, want %d", m, got, n)
				}
			}
		})
	}
}
