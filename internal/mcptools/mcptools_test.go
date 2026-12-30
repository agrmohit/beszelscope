package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agrmohit/beszelscope/internal/hub"
	"github.com/agrmohit/beszelscope/internal/hub/hubtest"
	"github.com/agrmohit/beszelscope/internal/logctx"
)

var captured = hubtest.CapturedAt()

// fakeHub serves fixed records; fail and panicOn make one method misbehave.
type fakeHub struct {
	systems        []hub.System
	services       []hub.Service
	containers     []hub.Container
	smart          []hub.SmartDevice
	pools          []hub.ZfsPool
	monitors       []hub.Monitor
	details        []hub.SystemDetails
	stats          []hub.SystemStats // every type; latest rows plus bravo's history
	containerStats []hub.ContainerStats
	monitorStats   []hub.MonitorStats
	guests         []hub.Guest
	guestStats     []hub.GuestStats
	packages       map[string]hub.PackageUpdates // by system ID; the captured fixture is empty
	fail           map[string]error
	panicOn        string

	mu     sync.Mutex
	calls  []string    // methods called, in any order
	ranges []statsRead // history reads, in any order
}

// statsRead is one history read's method, type and time range.
type statsRead struct {
	method       string
	t            hub.StatType
	since, until time.Time
}

func (f *fakeHub) record(method string, t hub.StatType, since, until time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ranges = append(f.ranges, statsRead{method, t, since, until})
}

func (f *fakeHub) called(method string) bool { return f.count(method) > 0 }

func (f *fakeHub) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == method {
			n++
		}
	}
	return n
}

func (f *fakeHub) check(method string) error {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.mu.Unlock()
	if f.panicOn == method {
		panic("boom in " + method)
	}
	return f.fail[method]
}

// reply returns v, or nothing with the error, as the real client does.
func reply[T any](f *fakeHub, method string, v []T) ([]T, error) {
	if err := f.check(method); err != nil {
		return nil, err
	}
	return v, nil
}

// LastStatsAt returns the newest stats row of systemID, of any type.
func (f *fakeHub) LastStatsAt(_ context.Context, systemID string) (time.Time, error) {
	if err := f.check("LastStatsAt"); err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	for _, r := range f.stats {
		if r.System == systemID && r.Created.After(newest) {
			newest = r.Created.Time
		}
	}
	return newest, nil
}

func (f *fakeHub) PackageUpdates(_ context.Context, systemID string) (hub.PackageUpdates, error) {
	if err := f.check("PackageUpdates"); err != nil {
		return hub.PackageUpdates{}, err
	}
	return f.packages[systemID], nil
}

func (f *fakeHub) Systems(context.Context) ([]hub.System, error) {
	return reply(f, "Systems", f.systems)
}

func (f *fakeHub) Services(context.Context) ([]hub.Service, error) {
	return reply(f, "Services", f.services)
}

func (f *fakeHub) Containers(context.Context) ([]hub.Container, error) {
	return reply(f, "Containers", f.containers)
}

func (f *fakeHub) SmartDevices(context.Context) ([]hub.SmartDevice, error) {
	return reply(f, "SmartDevices", f.smart)
}

func (f *fakeHub) ZfsPools(context.Context) ([]hub.ZfsPool, error) {
	return reply(f, "ZfsPools", f.pools)
}

func (f *fakeHub) Monitors(context.Context) ([]hub.Monitor, error) {
	return reply(f, "Monitors", f.monitors)
}

func (f *fakeHub) SystemDetails(context.Context) ([]hub.SystemDetails, error) {
	return reply(f, "SystemDetails", f.details)
}

// inRange reports created between since and until; a zero until is no end.
func inRange(created, since, until time.Time) bool {
	return !created.Before(since) && (until.IsZero() || !created.After(until))
}

// SystemStats returns the rows of systemID and type t created from since to until.
func (f *fakeHub) SystemStats(_ context.Context, systemID string, t hub.StatType, since, until time.Time) ([]hub.SystemStats, error) {
	f.record("SystemStats", t, since, until)
	var out []hub.SystemStats
	for _, r := range f.stats {
		if r.System == systemID && r.Type == t && inRange(r.Created.Time, since, until) {
			out = append(out, r)
		}
	}
	return reply(f, "SystemStats", out)
}

// ContainerStats returns the rows of systemID and type t created from since to until.
func (f *fakeHub) ContainerStats(_ context.Context, systemID string, t hub.StatType, since, until time.Time) ([]hub.ContainerStats, error) {
	f.record("ContainerStats", t, since, until)
	var out []hub.ContainerStats
	for _, r := range f.containerStats {
		if r.System == systemID && r.Type == t && inRange(r.Created.Time, since, until) {
			out = append(out, r)
		}
	}
	return reply(f, "ContainerStats", out)
}

func (f *fakeHub) Guests(context.Context) ([]hub.Guest, error) { return reply(f, "Guests", f.guests) }

// GuestStats returns the rows of systemID and type t created from since to until.
func (f *fakeHub) GuestStats(_ context.Context, systemID string, t hub.StatType, since, until time.Time) ([]hub.GuestStats, error) {
	f.record("GuestStats", t, since, until)
	var out []hub.GuestStats
	for _, r := range f.guestStats {
		if r.System == systemID && r.Type == t && inRange(r.Created.Time, since, until) {
			out = append(out, r)
		}
	}
	return reply(f, "GuestStats", out)
}

// MonitorStats returns the rows of systemID and type t created from since to until.
func (f *fakeHub) MonitorStats(_ context.Context, systemID string, t hub.StatType, since, until time.Time) ([]hub.MonitorStats, error) {
	f.record("MonitorStats", t, since, until)
	var out []hub.MonitorStats
	for _, r := range f.monitorStats {
		if r.System == systemID && r.Type == t && inRange(time.UnixMilli(r.Created), since, until) {
			out = append(out, r)
		}
	}
	return reply(f, "MonitorStats", out)
}

func fixtureHub(t *testing.T) *fakeHub {
	t.Helper()
	return &fakeHub{
		systems:    hubtest.Load[hub.System](t, "hub/systems.json"),
		services:   hubtest.Load[hub.Service](t, "hub/systemd_services.json"),
		containers: hubtest.Load[hub.Container](t, "hub/containers.json"),
		smart:      hubtest.Load[hub.SmartDevice](t, "hub/smart_devices.json"),
		pools:      hubtest.Load[hub.ZfsPool](t, "handmade/zfs_pools.json"),
		guests:     hubtest.Load[hub.Guest](t, "handmade/pve_guests.json"),
		monitors:   hubtest.Load[hub.Monitor](t, "hub/network_monitors.json"),
		details:    hubtest.Load[hub.SystemDetails](t, "hub/system_details.json"),
		stats: slices.Concat(
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_latest_alpha.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_latest_bravo.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_latest_charlie.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_1m.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_10m.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_20m.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_120m.json"),
			hubtest.Load[hub.SystemStats](t, "hub/system_stats_bravo_480m.json"),
		),
		containerStats: slices.Concat(
			hubtest.Load[hub.ContainerStats](t, "hub/container_stats_bravo_1m.json"),
			hubtest.Load[hub.ContainerStats](t, "hub/container_stats_bravo_20m.json"),
		),
		monitorStats: slices.Concat(
			hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_1m.json"),
			hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_10m.json"),
			hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_20m.json"),
			hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_120m.json"),
			hubtest.Load[hub.MonitorStats](t, "hub/network_monitor_stats_bravo_480m.json"),
		),
		fail: map[string]error{},
	}
}

// lockedBuffer collects log lines written from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.b.Write(p)
	if err != nil {
		return n, fmt.Errorf("log buffer: %w", err)
	}
	return n, nil
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type env struct {
	cs    *mcp.ClientSession
	spans *tracetest.SpanRecorder
	logs  *lockedBuffer
}

func connect(t *testing.T, h Hub, opts *mcp.ClientOptions) env {
	t.Helper()
	return connectOver(t, h, opts, false)
}

// connectOver connects a client in memory, or over Streamable HTTP when
// overHTTP is set, so the session has an id.
func connectOver(t *testing.T, h Hub, opts *mcp.ClientOptions, overHTTP bool) env {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	logs := &lockedBuffer{}
	hubURL, err := url.Parse("https://beszel.example.com")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Deps{
		Hub: h, HubURL: hubURL, HubVersion: "0.21.1", TokenExpiresAt: captured.Add(10 * 365 * 24 * time.Hour),
		Logger: slog.New(logctx.Handler{Handler: slog.NewJSONHandler(logs, nil)}),
		Tracer: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)),
		Now:    func() time.Time { return captured }, Version: "test",
	})
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, opts)
	if overHTTP {
		ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
		t.Cleanup(ts.Close)
		cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return env{cs: cs, spans: rec, logs: logs}
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Close() })
	return env{cs: cs, spans: rec, logs: logs}
}

func call(t *testing.T, cs *mcp.ClientSession, args map[string]any, meta mcp.Meta) *mcp.CallToolResult {
	t.Helper()
	return callTool(t, cs, "fleet_status", args, meta)
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, meta mcp.Meta) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args, Meta: meta})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// TestFleetStatusMatchesReport: over MCP, the structured result is exactly
// the report package's golden output for the same fixtures.
func TestFleetStatusMatchesReport(t *testing.T) {
	tests := []struct {
		name   string
		args   map[string]any
		golden string
	}{
		{name: "all", args: map[string]any{}, golden: "../report/testdata/fleet_all.json"},
		// Regression: a schema default plus omitted arguments panicked inside the SDK.
		{name: "no arguments at all", args: nil, golden: "../report/testdata/fleet_all.json"},
		{name: "problems only", args: map[string]any{"problems_only": true}, golden: "../report/testdata/fleet_problems.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := call(t, connect(t, fixtureHub(t), nil).cs, tt.args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			want, err := os.ReadFile(tt.golden)
			if err != nil {
				t.Fatal(err)
			}
			var got, exp any
			b, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(want, &exp); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(exp) {
				t.Errorf("structured content differs from %s\ngot %s", tt.golden, b)
			}
		})
	}
}

// TestToolsSelectByTags: both tools that take several servers pick them by
// tag through pickSystems. Fixture tags: alpha home, laptop; bravo Prod, vps;
// charlie none.
func TestToolsSelectByTags(t *testing.T) {
	cpu := []any{"cpu"}
	tests := []struct {
		name string
		tool string
		args map[string]any
		want string // server names in the result, in order
	}{
		{name: "fleet: one tag, ignoring case", tool: "fleet_status", args: map[string]any{"tags": []any{"prod"}}, want: "bravo"},
		{name: "fleet: any tag", tool: "fleet_status", args: map[string]any{"tags": []any{"vps", "home"}}, want: "alpha bravo"},
		{name: "fleet: systems and tags both narrow", tool: "fleet_status", args: map[string]any{"systems": []any{"charlie", "bravo"}, "tags": []any{"vps"}}, want: "bravo"},
		{name: "history: tags instead of systems", tool: "metric_history", args: map[string]any{"tags": []any{"VPS"}, "metrics": cpu}, want: "bravo"},
		{name: "history: systems and tags", tool: "metric_history", args: map[string]any{"systems": []any{"alpha", "bravo"}, "tags": []any{"prod"}, "metrics": cpu}, want: "bravo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := callTool(t, connect(t, fixtureHub(t), nil).cs, tt.tool, tt.args, nil)
			if res.IsError {
				t.Fatalf("tool error: %s", text(res))
			}
			if got := serverNames(t, res); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// serverNames lists, space separated, the servers in a fleet_status or
// metric_history result.
func serverNames(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var out struct {
		Systems []struct { // fleet_status rows
			Name string `json:"name"`
		} `json:"systems"`
		Series []struct { // metric_history: one per server when one metric is asked for
			System string `json:"system"`
		} `json:"series"`
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range out.Systems {
		names = append(names, s.Name)
	}
	for _, s := range out.Series {
		names = append(names, s.System)
	}
	return strings.Join(names, " ")
}

func TestFleetStatusErrors(t *testing.T) {
	tests := []struct {
		name    string
		fail    map[string]error
		args    map[string]any
		wantErr string
	}{
		{name: "token rejected", fail: map[string]error{"Systems": hub.ErrUnauthorized}, wantErr: "beszelscope token set"},
		{name: "hub unreachable", fail: map[string]error{"Systems": hub.ErrUnreachable}, wantErr: "retry later"},
		{name: "other hub error", fail: map[string]error{"Systems": errors.New("HTTP 500")}, wantErr: "hub request failed"},
		{name: "unknown system", args: map[string]any{"systems": []any{"mail"}}, wantErr: `no system "mail"; known: alpha, bravo, charlie`},
		{name: "too many systems", args: map[string]any{"systems": manyNames(21)}, wantErr: "systems"},
		{name: "duplicate systems", args: map[string]any{"systems": []any{"alpha", "alpha"}}, wantErr: "systems"},
		{name: "unknown tag lists the known ones", args: map[string]any{"tags": []any{"db"}}, wantErr: `no system has tag "db"; known tags: home, laptop, Prod, vps`},
		{name: "empty tag lists the known ones", args: map[string]any{"tags": []any{""}}, wantErr: `no system has tag ""; known tags: home, laptop, Prod, vps`},
		{name: "systems and tags match nothing", args: map[string]any{"systems": []any{"charlie"}, "tags": []any{"vps"}}, wantErr: "no server matches both systems and tags; the named servers' tags: charlie: none"},
		{name: "too many tags", args: map[string]any{"tags": manyNames(21)}, wantErr: "tags"},
		{name: "unknown argument", args: map[string]any{"verbose": true}, wantErr: "verbose"},
		{name: "wrong type", args: map[string]any{"problems_only": "yes"}, wantErr: "problems_only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			h.fail = tt.fail
			res := call(t, connect(t, h, nil).cs, tt.args, nil)
			if !res.IsError || !strings.Contains(text(res), tt.wantErr) {
				t.Errorf("IsError=%v text=%q; want an error containing %q", res.IsError, text(res), tt.wantErr)
			}
		})
	}
}

func manyNames(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("s%d", i)
	}
	return out
}

func TestFleetStatusPartialFailure(t *testing.T) {
	tests := []struct {
		method  string
		warning string
		absent  string // must not appear
	}{
		{method: "Services", warning: "could not read systemd services"},
		{method: "Containers", warning: "could not read containers"},
		{method: "SmartDevices", warning: "could not read SMART devices"},
		{method: "ZfsPools", warning: "could not read storage pools"},
		{method: "Monitors", warning: "could not read network monitors"},
		{method: "Guests", warning: "could not read Proxmox guests, so related problems may be missing"},
		// alpha is down, so its container history is never fetched.
		{method: "ContainerStats", warning: "could not read container history of bravo", absent: "container history of alpha"},
		// Up servers only: interface errors come from their latest sample.
		{method: "SystemStats", warning: "could not read the latest sample of bravo, so related problems may be missing", absent: "latest sample of alpha"},
		// Only alpha is down, so only its last data is read.
		{method: "LastStatsAt", warning: "could not read last data of alpha, so its last-seen time is when its status last changed", absent: "last data of bravo"},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			h.fail[tt.method] = errors.New("HTTP 503")
			res := call(t, connect(t, h, nil).cs, map[string]any{}, nil)
			out, _ := json.Marshal(res.StructuredContent)
			if res.IsError || !strings.Contains(string(out), tt.warning) || !strings.Contains(string(out), `"name":"alpha"`) ||
				(tt.absent != "" && strings.Contains(string(out), tt.absent)) {
				t.Errorf("IsError=%v out=%s; want rows plus warning %q and no %q", res.IsError, out, tt.warning, tt.absent)
			}
		})
	}
}

// ambiguousHub has two systems that the prefix "web" matches.
func ambiguousHub() *fakeHub {
	return &fakeHub{fail: map[string]error{}, systems: []hub.System{
		{ID: "aaaaaaaaaaaaaa1", Name: "web-01", Status: "up", Updated: hub.Time{Time: captured}},
		{ID: "aaaaaaaaaaaaaa2", Name: "web-02", Status: "up", Updated: hub.Time{Time: captured}},
	}}
}

func TestAmbiguousNameElicitation(t *testing.T) {
	formOnly := &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}}}
	tests := []struct {
		name     string
		opts     func(asked *atomic.Int32) *mcp.ClientOptions
		wantRows string // names of returned rows, or "" for a tool error
		wantAsks int32
	}{
		{
			name: "user picks web-02", wantRows: "web-02", wantAsks: 1,
			opts: func(asked *atomic.Int32) *mcp.ClientOptions {
				return &mcp.ClientOptions{Capabilities: formOnly, ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked.Add(1)
					return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"system": "web-02 (aaaaaaaaaaaaaa2)"}}, nil
				}}
			},
		},
		{
			name: "user declines", wantAsks: 1,
			opts: func(asked *atomic.Int32) *mcp.ClientOptions {
				return &mcp.ClientOptions{Capabilities: formOnly, ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked.Add(1)
					return &mcp.ElicitResult{Action: "decline"}, nil
				}}
			},
		},
		{
			name: "client cannot elicit", wantAsks: 0,
			opts: func(*atomic.Int32) *mcp.ClientOptions { return nil },
		},
		{
			name: "url-only client is not asked a form", wantAsks: 0,
			opts: func(asked *atomic.Int32) *mcp.ClientOptions {
				return &mcp.ClientOptions{
					Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
					ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
						asked.Add(1)
						return &mcp.ElicitResult{Action: "cancel"}, nil
					},
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			res := call(t, connect(t, ambiguousHub(), tt.opts(&asked)).cs, map[string]any{"systems": []any{"web"}}, nil)
			got := ""
			if !res.IsError {
				var out struct {
					Systems []struct {
						Name string `json:"name"`
					} `json:"systems"`
				}
				b, _ := json.Marshal(res.StructuredContent)
				_ = json.Unmarshal(b, &out)
				var names []string
				for _, s := range out.Systems {
					names = append(names, s.Name)
				}
				got = strings.Join(names, ",")
			} else if !strings.Contains(text(res), "web-01 (aaaaaaaaaaaaaa1), web-02 (aaaaaaaaaaaaaa2)") {
				t.Errorf("error %q does not list the candidates", text(res))
			}
			if got != tt.wantRows || asked.Load() != tt.wantAsks {
				t.Errorf("rows %q after %d asks; want %q after %d", got, asked.Load(), tt.wantRows, tt.wantAsks)
			}
		})
	}
}

func TestTokenRenewalOffer(t *testing.T) {
	both := &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{
		Form: &mcp.FormElicitationCapabilities{}, URL: &mcp.URLElicitationCapabilities{},
	}}
	tests := []struct {
		name     string
		caps     *mcp.ClientCapabilities
		hubErr   error
		wantAsks int32
	}{
		{name: "url-capable client asked once across calls", caps: both, hubErr: hub.ErrUnauthorized, wantAsks: 1},
		{name: "form-only client never asked", caps: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}}}, hubErr: hub.ErrUnauthorized, wantAsks: 0},
		{name: "outage is not a token problem", caps: both, hubErr: hub.ErrUnreachable, wantAsks: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			var gotURL atomic.Value
			opts := &mcp.ClientOptions{Capabilities: tt.caps, ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked.Add(1)
				gotURL.Store(r.Params.URL)
				return &mcp.ElicitResult{Action: "accept"}, nil
			}}
			h := fixtureHub(t)
			h.fail["Systems"] = tt.hubErr
			e := connect(t, h, opts)
			for range 2 {
				if res := call(t, e.cs, map[string]any{}, nil); !res.IsError {
					t.Fatal("want a tool error")
				}
			}
			if asked.Load() != tt.wantAsks {
				t.Errorf("asked %d times, want %d", asked.Load(), tt.wantAsks)
			}
			if tt.wantAsks > 0 && gotURL.Load() != "https://beszel.example.com/_/#/collections?collection=users" {
				t.Errorf("url = %v", gotURL.Load())
			}
		})
	}
}

func TestCallSpan(t *testing.T) {
	const parentTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	tests := []struct {
		name      string
		fail      map[string]error
		meta      mcp.Meta
		wantError bool
		wantTrace string // "" means a new trace
	}{
		{name: "ok call", fail: map[string]error{}},
		{name: "failed call marks the span", fail: map[string]error{"Systems": hub.ErrUnreachable}, wantError: true},
		{
			name: "client trace is continued", fail: map[string]error{},
			meta:      mcp.Meta{"traceparent": "00-" + parentTrace + "-00f067aa0ba902b7-01"},
			wantTrace: parentTrace,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			h.fail = tt.fail
			e := connect(t, h, nil)
			call(t, e.cs, map[string]any{"problems_only": true}, tt.meta)
			spans := e.spans.Ended()
			if len(spans) != 1 {
				t.Fatalf("got %d spans, want exactly 1", len(spans))
			}
			s := spans[0]
			attrs := map[string]string{}
			for _, a := range s.Attributes() {
				attrs[string(a.Key)] = a.Value.String()
			}
			isErr := s.Status().Code.String() == "Error"
			// OTel's GenAI semantic conventions for an MCP server span. The
			// in-memory transport has no session id, so mcp.session.id is absent.
			if attrs["mcp.protocol.version"] == "" {
				t.Errorf("no mcp.protocol.version in %v", attrs)
			}
			delete(attrs, "mcp.protocol.version")
			want := map[string]string{
				"mcp.method.name": "tools/call", "gen_ai.tool.name": "fleet_status", "gen_ai.operation.name": "execute_tool",
				"network.transport": "pipe", "gen_ai.tool.call.arguments": `{"problems_only":true}`,
			}
			if tt.wantError {
				want["error.type"] = "tool_error"
			}
			if s.Name() != "tools/call fleet_status" || s.SpanKind() != trace.SpanKindServer || !maps.Equal(attrs, want) || isErr != tt.wantError {
				t.Errorf("span %q kind %v error %v\nattrs %v\nwant  %v", s.Name(), s.SpanKind(), isErr, attrs, want)
			}
			if tt.wantTrace != "" && s.SpanContext().TraceID().String() != tt.wantTrace {
				t.Errorf("trace %s, want the client's %s", s.SpanContext().TraceID(), tt.wantTrace)
			}
			if tt.wantTrace == "" && s.Parent().IsValid() {
				t.Errorf("span has a parent %v; want a root span", s.Parent())
			}
		})
	}
}

func TestCallSpanTransport(t *testing.T) {
	tests := []struct {
		name          string
		overHTTP      bool
		wantTransport string
		wantSession   bool
	}{
		{name: "stdio-like session has no id", wantTransport: "pipe"},
		{name: "streamable http session", overHTTP: true, wantTransport: "tcp", wantSession: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := connectOver(t, fixtureHub(t), nil, tt.overHTTP)
			call(t, e.cs, map[string]any{}, nil)
			spans := e.spans.Ended()
			if len(spans) != 1 {
				t.Fatalf("got %d spans, want exactly 1", len(spans))
			}
			attrs := map[string]string{}
			for _, a := range spans[0].Attributes() {
				attrs[string(a.Key)] = a.Value.String()
			}
			if got := attrs["network.transport"]; got != tt.wantTransport {
				t.Errorf("network.transport = %q, want %q", got, tt.wantTransport)
			}
			if got := attrs["mcp.session.id"]; (got != "") != tt.wantSession || (tt.wantSession && got != e.cs.ID()) {
				t.Errorf("mcp.session.id = %q, want the client's session id %q: %v", got, e.cs.ID(), tt.wantSession)
			}
		})
	}
}

func TestCompletionLogAndPanics(t *testing.T) {
	tests := []struct {
		name      string
		panicOn   string
		fail      map[string]error
		wantLog   []string
		wantError string
	}{
		{name: "ok", fail: map[string]error{}, wantLog: []string{`"msg":"tool.call.completed"`, `"tool":{"outcome":"ok","cancelled":false}`, `"duration_ms":0`}},
		{name: "error", fail: map[string]error{"Systems": hub.ErrUnreachable}, wantLog: []string{`"tool":{"outcome":"error","cancelled":false}`}, wantError: "retry later"},
		{
			name: "panic is recovered", panicOn: "Systems", fail: map[string]error{},
			wantLog:   []string{`"msg":"tool.call.panic"`, `"panic":"boom in Systems"`, `"tool":{"outcome":"error","cancelled":false}`},
			wantError: "internal error in fleet_status",
		},
		{
			name: "panic in a parallel fetch is recovered", panicOn: "Monitors", fail: map[string]error{},
			wantLog:   []string{`"msg":"tool.call.panic"`},
			wantError: "internal error in fleet_status",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := fixtureHub(t)
			h.fail, h.panicOn = tt.fail, tt.panicOn
			e := connect(t, h, nil)
			res := call(t, e.cs, map[string]any{}, nil)
			if (tt.wantError != "") != res.IsError || !strings.Contains(text(res), tt.wantError) {
				t.Errorf("IsError=%v text=%q, want error %q", res.IsError, text(res), tt.wantError)
			}
			for _, w := range tt.wantLog {
				if !strings.Contains(e.logs.String(), w) {
					t.Errorf("log lacks %s:\n%s", w, e.logs)
				}
			}
			// The server must still answer once the fault is gone.
			h.panicOn, h.fail = "", map[string]error{}
			if res := call(t, e.cs, map[string]any{}, nil); res.IsError {
				t.Errorf("second call failed: %s", text(res))
			}
		})
	}
}

func TestListing(t *testing.T) {
	e := connect(t, fixtureHub(t), nil)
	tool := func(name string) func(t *testing.T) string {
		return func(t *testing.T) string {
			res, err := e.cs.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, tl := range res.Tools {
				if tl.Name == name {
					b, _ := json.Marshal(tl)
					return string(b)
				}
			}
			t.Fatalf("no tool %s", name)
			return ""
		}
	}
	tests := []struct {
		name string
		got  func(t *testing.T) string
		want []string
	}{
		{name: "server instructions", want: []string{"Use fleet_status for the whole fleet", "call system_detail for it directly", "use metric_history"}, got: func(*testing.T) string {
			return e.cs.InitializeResult().Instructions
		}},
		{name: "fleet_status definition", got: tool("fleet_status"), want: []string{
			`"readOnlyHint":true`, `"openWorldHint":false`, `"maxItems":20`,
			`"uniqueItems":true`, `"additionalProperties":false`, "for one named server, call system_detail directly",
			`"items":{"type":"string"},"maxItems":20,"type":"array"`, "unique prefix works",
			"Keep servers with any of these Beszel tags, ignoring case; with systems, a server must match both",
		}},
		{name: "system_detail definition", got: tool("system_detail"), want: []string{
			`"readOnlyHint":true`, `"openWorldHint":false`, `"required":["system"]`, `"enum":["summary","core","network","disk","gpu","containers","services","updates","guests"]`,
			`"maxItems":9,"type":"array"`, `"enum":["cpu","mem","name"]`, `"maximum":200,"minimum":1`, `"uniqueItems":true`, `"additionalProperties":false`, "one server",
			"without sections you get summary", "every temperature and fan sensor", "PMU tdie sensors are the CPU dies", "unique prefix works",
			"listed in gone", "shape the containers, services and guests lists only", "25 when omitted",
			"security updates first", "natively on Linux", "for trends use metric_history",
		}},
		{name: "metric_history definition", got: tool("metric_history"), want: []string{
			`"readOnlyHint":true`, `"required":["metrics"]`, `"enum":["1h","12h","24h","7d","30d"]`,
			`"maxItems":5,"type":"array","uniqueItems":true`, `"maxItems":20,"type":"array","uniqueItems":true`,
			`"maxItems":6,"minItems":1,"type":"array","uniqueItems":true`, "instead of or as well as systems",
			`"maximum":60,"minimum":0`, `"additionalProperties":false`, "true per-minute maximum", "max_bucket_avg is the highest bucket average",
			"two series per direction", "error listing the valid ones", "24h when omitted",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.got(t)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %s in %s", w, got)
				}
			}
		})
	}
}

// TestCompletionCancelled: the completion line says whether the client gave
// up on the call before it finished.
func TestCompletionCancelled(t *testing.T) {
	tests := []struct {
		name   string
		cancel bool
		want   string
	}{
		{name: "finished", want: `"tool":{"outcome":"ok","cancelled":false}`},
		{name: "client cancelled", cancel: true, want: `"tool":{"outcome":"error","cancelled":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &lockedBuffer{}
			tl := &tools{
				d:      Deps{Logger: slog.New(slog.NewJSONHandler(logs, nil)), Now: time.Now},
				tracer: sdktrace.NewTracerProvider().Tracer("test"),
			}
			h := instrument(tl, "fleet_status", func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, struct{}, error) {
				return nil, struct{}{}, ctx.Err()
			})
			ctx, cancel := context.WithCancel(t.Context())
			if tt.cancel {
				cancel()
			}
			defer cancel()
			_, _, _ = h(ctx, nil, struct{}{})
			if !strings.Contains(logs.String(), tt.want) {
				t.Errorf("log lacks %s:\n%s", tt.want, logs)
			}
		})
	}
}
