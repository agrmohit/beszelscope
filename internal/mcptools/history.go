package mcptools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/hub"
	"github.com/agrmohit/beszelscope/internal/report"
)

// Sent to the model as the tool description; rewording changes behaviour.
const historyDescription = "Trends for 1-5 servers monitored by the Beszel hub over the last 1h, 12h, 24h, 7d or 30d, " +
	"or over such a window ending in the past (until or ended_ago, up to 30 days back; window.note says when it uses coarser buckets). " +
	"Each value is a bucket's average of the resolution_s before it, and every *_ago_s is a bucket's end counted back from as_of, " +
	"so a past window's first bucket can hold data from before the window. " +
	"For each server and metric: the average, the lowest and highest bucket, the latest value, " +
	"and coverage (the share of the window with data; a gap means no data: the server or agent was down, " +
	"or the agent did not send that metric yet, and a note says which when it can tell). " +
	"peak is a true per-minute maximum (cpu, mem, net, disk_io, monitor latency); " +
	"max_bucket_avg is the highest bucket average, so a short spike can be averaged away; use a shorter window to see it. " +
	"net and disk_io come as two series per direction, container:<name> as CPU and memory plus disk read and write where reported, " +
	"swap_io as in and out, tcp as established, time_wait and total sockets, " +
	"net_errors as errors and discards per minute with count, the events in the whole window. " +
	"top_containers:<cpu|mem|net|disk_io> ranks a server's containers by their highest bucket, one series each with the container in part, " +
	`to answer "which container caused that spike"; pair it with until or ended_ago for a past spike. ` +
	"guest:<vmid or name> is a Proxmox VM or LXC as cpu (a share of the whole host), mem, net and disk_io; " +
	`top_guests ranks them like top_containers, with "name (vmid)" in part. ` +
	"A metric target that does not exist returns an error listing the valid ones; " +
	"with several servers, it is a note on that server's series instead. " +
	"points adds a series to plot."

type historyIn struct {
	Systems []string `json:"systems,omitempty" jsonschema:"Servers by name or ID, 1-5. Names are case-insensitive and a unique prefix works."`
	Tags    []string `json:"tags,omitempty" jsonschema:"Servers with any of these Beszel tags, ignoring case, instead of or as well as systems (a server must then match both); at most 5 servers in all."`
	Metrics []string `json:"metrics" jsonschema:"1-6 metrics as kind or kind:target: cpu, cpu_iowait, mem, swap, swap_io, disk[:name] and inodes[:name] (the root filesystem when no target or /, other names as system_detail disk shows them), disk_io, net[:interface], net_errors[:interface], tcp, load, temp[:sensor] (hottest sensor when no target), gpu[:id] (busiest GPU when no target), container:<name>, top_containers:<cpu|mem|net|disk_io>, guest:<vmid or name>, top_guests:<cpu|mem|net|disk_io>, monitor:<target or name> (the target exactly as system_detail network shows it; a target with several monitors gives one series each). swap_io, inodes, net_errors and tcp need Beszel 0.22.0 agents; swap_io and tcp are Linux only."`
	Window  string   `json:"window,omitempty" jsonschema:"1h, 12h, 24h, 7d or 30d; 24h when omitted."`
	Until   string   `json:"until,omitempty" jsonschema:"End the window at this RFC3339 time, e.g. 2026-12-30T04:00:00+05:30, to look at the past; now when omitted. A past window may use coarser buckets than its name: window.note says so."`
	// EndedAgo is the same end as a duration before now.
	EndedAgo string `json:"ended_ago,omitempty" jsonschema:"End the window this long before now, e.g. 90m, 10h or 3d; instead of until, not with it."`
	Points   int    `json:"points,omitempty" jsonschema:"Points per series to plot, as [age_s, value]; none when omitted."`
	Top      int    `json:"top,omitempty" jsonschema:"Series each top_containers or top_guests metric returns, 1-20; 5 when omitted."`
}

// windowEnd is when the caller wants the window to end: until (RFC3339),
// or ended_ago (a Go duration, or whole days as "3d") before now. Zero
// means now; report.PastWindow caps a future end to now.
func windowEnd(until, endedAgo string, now time.Time) (time.Time, error) {
	switch {
	case until != "" && endedAgo != "":
		return time.Time{}, errors.New("give until or ended_ago, not both")
	case until != "":
		t, err := time.Parse(time.RFC3339, until)
		if err != nil {
			return time.Time{}, fmt.Errorf("until %q is not an RFC3339 time such as 2026-12-30T04:00:00+05:30", until)
		}
		return t, nil
	case endedAgo != "":
		var d time.Duration
		var err error
		if days, ok := strings.CutSuffix(endedAgo, "d"); ok {
			var n int
			n, err = strconv.Atoi(days)
			if n > 30 { // also keeps n*24h from overflowing
				return time.Time{}, fmt.Errorf("ended_ago %q is more than 30 days, and Beszel keeps 30 days of history", endedAgo)
			}
			d = time.Duration(n) * 24 * time.Hour
		} else {
			d, err = time.ParseDuration(endedAgo)
		}
		if err != nil || d <= 0 {
			return time.Time{}, fmt.Errorf("ended_ago %q is not a positive duration such as 90m, 10h or 3d", endedAgo)
		}
		return now.Add(-d), nil
	}
	return time.Time{}, nil
}

func addHistory(s *mcp.Server, t *tools) {
	in := inputSchema[historyIn]("metric_history")
	array(in.Properties["systems"], 0, report.MaxHistorySystems)
	array(in.Properties["tags"], 0, maxTags)
	array(in.Properties["metrics"], 1, report.MaxMetrics)
	window := in.Properties["window"]
	for _, w := range report.Windows {
		window.Enum = append(window.Enum, w.Name)
	}
	points := in.Properties["points"]
	points.Minimum, points.Maximum = new(0.0), new(float64(report.MaxPoints))
	top := in.Properties["top"]
	top.Minimum, top.Maximum = new(1.0), new(float64(report.MaxTop))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "metric_history",
		Description: historyDescription,
		InputSchema: in,
		Annotations: readOnly,
	}, instrument(t, "metric_history", t.history))
}

func (t *tools) history(ctx context.Context, req *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, report.HistoryResult, error) {
	now := t.d.Now()
	metrics, sources, err := report.ParseMetrics(in.Metrics)
	if err != nil {
		return nil, report.HistoryResult{}, err
	}
	w, err := report.FindWindow(in.Window)
	if err != nil {
		return nil, report.HistoryResult{}, err
	}
	end, err := windowEnd(in.Until, in.EndedAgo, now)
	if err != nil {
		return nil, report.HistoryResult{}, err
	}
	if w, err = report.PastWindow(w, end, now); err != nil {
		return nil, report.HistoryResult{}, err
	}
	if len(in.Systems) == 0 && len(in.Tags) == 0 {
		return nil, report.HistoryResult{}, errors.New("name 1-5 servers in systems, or pick them by tags")
	}
	systems, ask, err := t.systems(ctx, req)
	if ask != nil || err != nil {
		return ask, report.HistoryResult{}, err
	}
	picked, ask, err := pickSystems(req, systems, in.Systems, in.Tags)
	if ask != nil || err != nil {
		return ask, report.HistoryResult{}, err
	}
	switch n := len(picked); {
	case n > report.MaxHistorySystems:
		names := make([]string, n)
		for i, s := range picked {
			names[i] = s.Name
		}
		return nil, report.HistoryResult{}, fmt.Errorf("%d servers match these tags (%s); metric_history takes at most %d, so narrow them with systems",
			n, strings.Join(names, ", "), report.MaxHistorySystems)
	}

	input := report.HistoryInput{Now: now, TokenExpiresAt: t.d.TokenExpiresAt, Window: w, Systems: make([]report.SystemHistory, len(picked))}
	// One read per system and source, whatever the number of metrics. A
	// failed read empties only the series that need it, with a note. Each
	// read writes its own field, so they share no lock.
	until, end := w.End, now // a zero until is no end bound: the window ends now
	if !until.IsZero() {
		end = until
	}
	since := end.Add(-w.Span)
	var fe fetcher
	if slices.Contains(sources, report.SourceMonitors) {
		read(ctx, &fe, &input.Monitors, t.d.Hub.Monitors)
	}
	for i, s := range picked {
		sh := &input.Systems[i]
		sh.System = s
		for _, src := range sources {
			switch src {
			case report.SourceStats:
				read(ctx, &fe, &sh.Stats, func(ctx context.Context) ([]hub.SystemStats, error) {
					return t.d.Hub.SystemStats(ctx, s.ID, w.Type, since, until)
				})
			case report.SourceContainers:
				read(ctx, &fe, &sh.Containers, func(ctx context.Context) ([]hub.ContainerStats, error) {
					return t.d.Hub.ContainerStats(ctx, s.ID, w.Type, since, until)
				})
			case report.SourceMonitors:
				read(ctx, &fe, &sh.MonitorStats, func(ctx context.Context) ([]hub.MonitorStats, error) {
					return t.d.Hub.MonitorStats(ctx, s.ID, w.Type, since, until)
				})
			case report.SourceGuests:
				read(ctx, &fe, &sh.Guests, func(ctx context.Context) ([]hub.GuestStats, error) {
					return t.d.Hub.GuestStats(ctx, s.ID, w.Type, since, until)
				})
			}
		}
	}
	fe.wait()

	res, err := report.History(input, report.HistoryOptions{Metrics: metrics, Points: in.Points, Top: in.Top})
	if err != nil {
		return nil, report.HistoryResult{}, err
	}
	return nil, res, nil
}
