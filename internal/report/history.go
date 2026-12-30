package report

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
)

// Window is one metric_history time range, read from the stats type
// Beszel's own charts use for it (site utils.ts).
type Window struct {
	Name   string
	Type   hub.StatType
	Span   time.Duration
	Bucket time.Duration
	End    time.Time // zero: the window ends now
	Note   string    // why a past window has coarser buckets or a shorter span
}

// Windows lists the ranges metric_history accepts, shortest first.
var Windows = []Window{
	{Name: "1h", Type: hub.Stat1m, Span: time.Hour, Bucket: time.Minute},
	{Name: "12h", Type: hub.Stat10m, Span: 12 * time.Hour, Bucket: 10 * time.Minute},
	{Name: "24h", Type: hub.Stat20m, Span: 24 * time.Hour, Bucket: 20 * time.Minute},
	{Name: "7d", Type: hub.Stat120m, Span: 7 * 24 * time.Hour, Bucket: 2 * time.Hour},
	{Name: "30d", Type: hub.Stat480m, Span: 30 * 24 * time.Hour, Bucket: 8 * time.Hour},
}

// buckets is how many buckets a full window holds.
func (w Window) buckets() int { return int(w.Span / w.Bucket) }

// Bounds is the range to read: from since, up to until. A window ending now
// has a zero until, so the read has no end bound.
func (w Window) Bounds(now time.Time) (since, until time.Time) {
	return cmp.Or(w.End, now).Add(-w.Span), w.End
}

// DefaultWindow is used when the caller names none.
const DefaultWindow = "24h"

// History limits.
const (
	MaxHistorySystems = 5
	MaxMetrics        = 6
	MaxPoints         = 60
	pointBudget       = 360 // series x points
)

// MetricKind is what metric_history reads; container and monitor need a target.
type MetricKind string

// The metric kinds metric_history accepts.
const (
	MetricCPU       MetricKind = "cpu"
	MetricIOWait    MetricKind = "cpu_iowait"
	MetricMem       MetricKind = "mem"
	MetricSwap      MetricKind = "swap"
	MetricSwapIO    MetricKind = "swap_io" // Beszel 0.22.0+, Linux
	MetricDisk      MetricKind = "disk"
	MetricInodes    MetricKind = "inodes" // Beszel 0.22.0+
	MetricDiskIO    MetricKind = "disk_io"
	MetricNet       MetricKind = "net"
	MetricNetErrors MetricKind = "net_errors" // Beszel 0.22.0+
	MetricTCP       MetricKind = "tcp"        // Beszel 0.22.0+, Linux
	MetricLoad      MetricKind = "load"
	MetricTemp      MetricKind = "temp"
	MetricGPU       MetricKind = "gpu"
	MetricContainer MetricKind = "container"
	MetricTopCtrs   MetricKind = "top_containers" // one server's containers ranked by a measure
	MetricGuest     MetricKind = "guest"          // a Proxmox VM or LXC, by name or vmid; Beszel 0.22.0+
	MetricTopGuests MetricKind = "top_guests"     // one node's Proxmox guests ranked by a measure
	MetricMonitor   MetricKind = "monitor"
)

// topMeasures are what top_containers and top_guests rank by, and topUnits their units.
var (
	topMeasures = []string{"cpu", "mem", "net", "disk_io"}
	topUnits    = map[string]string{"cpu": "pct", "mem": "bytes", "net": "bytes_per_s", "disk_io": "bytes_per_s"}
)

// metricKinds lists every kind, in the order errors name them.
var metricKinds = []MetricKind{
	MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDisk, MetricInodes, MetricDiskIO,
	MetricNet, MetricNetErrors, MetricTCP, MetricLoad, MetricTemp, MetricGPU, MetricContainer, MetricTopCtrs,
	MetricGuest, MetricTopGuests, MetricMonitor,
}

// Metric is one requested metric: a kind and an optional target.
type Metric struct {
	Raw    string
	Kind   MetricKind
	Target string
}

// Source is a hub collection metric_history reads.
type Source int

// Sources of history.
const (
	SourceStats Source = iota
	SourceContainers
	SourceMonitors
	SourceGuests
)

// source is the collection metrics of kind k are read from.
func (k MetricKind) source() Source {
	switch k {
	case MetricContainer, MetricTopCtrs:
		return SourceContainers
	case MetricMonitor:
		return SourceMonitors
	case MetricGuest, MetricTopGuests:
		return SourceGuests
	case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDisk, MetricInodes, MetricDiskIO,
		MetricNet, MetricNetErrors, MetricTCP, MetricLoad, MetricTemp, MetricGPU:
		return SourceStats
	}
	panic("source: unhandled metric kind " + string(k)) // ParseMetrics admits only known kinds
}

// ParseMetrics checks the requested metrics and returns them with the
// sources they need. It runs before any hub read.
func ParseMetrics(raw []string) ([]Metric, []Source, error) {
	if len(raw) == 0 || len(raw) > MaxMetrics {
		return nil, nil, fmt.Errorf("want 1-%d metrics, got %d", MaxMetrics, len(raw))
	}
	var out []Metric
	need := map[Source]bool{}
	for _, r := range raw {
		name, target, _ := strings.Cut(r, ":")
		kind := MetricKind(name)
		if !slices.Contains(metricKinds, kind) {
			return nil, nil, fmt.Errorf("unknown metric %q; kinds are %s", r, joinNames(metricKinds))
		}
		switch kind {
		case MetricContainer, MetricGuest, MetricMonitor:
			if target == "" {
				return nil, nil, fmt.Errorf("metric %q needs a target, e.g. %s:<name>", r, kind)
			}
		case MetricTopCtrs, MetricTopGuests:
			if !slices.Contains(topMeasures, target) {
				return nil, nil, fmt.Errorf("metric %q needs a measure: %s:cpu, mem, net or disk_io", r, kind)
			}
		case MetricDisk, MetricInodes, MetricNet, MetricNetErrors, MetricTemp, MetricGPU:
		case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDiskIO, MetricTCP, MetricLoad:
			if target != "" {
				return nil, nil, fmt.Errorf("metric %q takes no target", r)
			}
		}
		if slices.ContainsFunc(out, func(m Metric) bool { return m.Raw == r }) {
			return nil, nil, fmt.Errorf("metric %q given twice", r)
		}
		if (kind == MetricDisk || kind == MetricInodes) && target == "/" {
			target = "" // system_detail names the root filesystem "/"
		}
		out = append(out, Metric{Raw: r, Kind: kind, Target: target})
		need[kind.source()] = true
	}
	return out, slices.Sorted(maps.Keys(need)), nil
}

// retention is how long Beszel keeps history of any type (records.go).
const retention = 30 * 24 * time.Hour

/*
PastWindow moves w to end at end; a zero or future end leaves it ending now.

Beszel keeps each stats type exactly as long as the window that reads it
(1m for 1h, 10m for 12h, 20m for 24h, 120m for 7d, 480m for 30d), so a
window whose start is older than its own span is read from the next
coarser type that still holds the start. A start older than 30 days is
cut to 30 days ago. A span shorter than its bucket is widened to one
bucket, so the window holds a row. Note says which happened.
*/
func PastWindow(w Window, end, now time.Time) (Window, error) {
	if end.IsZero() {
		return w, nil
	}
	if !end.Before(now) {
		w.Note = "until is in the future, so this window ends now"
		return w, nil
	}
	if now.Sub(end) >= retention {
		return Window{}, fmt.Errorf("this window ends %s ago, but Beszel keeps 30 days of history; end it less than 30d ago", short(now.Sub(end)))
	}
	out := w
	out.End = end
	startAge := now.Sub(end) + w.Span
	i := slices.IndexFunc(Windows, func(x Window) bool { return x.Span >= startAge }) // the finest type that holds the start
	cut := i < 0
	if cut {
		i = len(Windows) - 1
		out.Span = retention - now.Sub(end)
	}
	out.Type, out.Bucket = Windows[i].Type, Windows[i].Bucket
	widen := out.Span < out.Bucket
	if widen {
		out.Span = out.Bucket
	}
	covers := fmt.Sprintf("covers the %s before its end", short(out.Span))
	switch {
	case cut && widen:
		out.Note = "Beszel keeps 30 days of history, so this window " + covers
	case cut:
		out.Note = "Beszel keeps 30 days of history, so this window starts 30d ago"
	case widen:
		out.Note = fmt.Sprintf("Beszel keeps %s data for %s, so this past window uses %s buckets and %s", w.Type, w.Name, out.Type, covers)
	case out.Type != w.Type:
		out.Note = fmt.Sprintf("Beszel keeps %s data for %s, so this past window uses %s buckets", w.Type, w.Name, out.Type)
	}
	return out, nil
}

// FindWindow returns the window named name; "" means DefaultWindow.
func FindWindow(name string) (Window, error) {
	if name == "" {
		name = DefaultWindow
	}
	i := slices.IndexFunc(Windows, func(w Window) bool { return w.Name == name })
	if i < 0 {
		return Window{}, fmt.Errorf("unknown window %q", name)
	}
	return Windows[i], nil
}

// HistoryInput is everything metric_history reads, already fetched.
type HistoryInput struct {
	Now            time.Time
	TokenExpiresAt time.Time
	Window         Window
	Systems        []SystemHistory // the requested systems, in request order
	Monitors       Read[[]hub.Monitor]
}

// SystemHistory is one system's rows in the window, oldest first. Only the
// sources the metrics need are read.
type SystemHistory struct {
	System       hub.System
	Stats        Read[[]hub.SystemStats]
	Containers   Read[[]hub.ContainerStats]
	MonitorStats Read[[]hub.MonitorStats]
	Guests       Read[[]hub.GuestStats]
}

// HistoryOptions picks the metrics and the point count.
type HistoryOptions struct {
	Metrics []Metric
	Points  int
	Top     int // series per top_containers or top_guests metric; 0 means DefaultTop
}

// Ranking sizes.
const (
	DefaultTop = 5
	MaxTop     = 20
)

// HistoryResult is the metric_history output.
type HistoryResult struct {
	AsOf     time.Time    `json:"as_of"`
	Window   WindowRef    `json:"window"`
	Warnings []string     `json:"warnings,omitempty"`
	Hints    []string     `json:"hints,omitempty"`
	Series   []SeriesItem `json:"series"`
}

// WindowRef describes the window in seconds.
type WindowRef struct {
	SpanS       int64  `json:"span_s"`
	ResolutionS int64  `json:"resolution_s"`
	EndAgoS     *int64 `json:"end_ago_s,omitempty"` // a past window; ages elsewhere stay relative to now
	Note        string `json:"note,omitempty"`
}

// SeriesItem summarises one metric on one system. Peak is a true
// per-minute maximum and is set only where Beszel stores one;
// MaxBucketAvg is the highest bucket average otherwise.
type SeriesItem struct {
	System          string       `json:"system"`
	Metric          string       `json:"metric"`
	Part            string       `json:"part,omitempty"` // sent, recv, read, write, cpu or mem
	Unit            string       `json:"unit"`
	Avg             *float64     `json:"avg,omitempty"`
	MinBucketAvg    *float64     `json:"min_bucket_avg,omitempty"`
	Peak            *float64     `json:"peak,omitempty"`
	MaxBucketAvg    *float64     `json:"max_bucket_avg,omitempty"`
	HighAgoS        *int64       `json:"high_ago_s,omitempty"` // age of the bucket holding the high point
	Last            *float64     `json:"last,omitempty"`
	LastAgoS        *int64       `json:"last_ago_s,omitempty"`
	LossPct         *float64     `json:"loss_pct,omitempty"` // monitors only
	Count           *float64     `json:"count,omitempty"`    // net_errors: events in the window, beside the per-minute values
	Buckets         int          `json:"buckets"`
	ExpectedBuckets int          `json:"expected_buckets"`
	CoveragePct     float64      `json:"coverage_pct"`
	Note            string       `json:"note,omitempty"`
	Points          [][2]float64 `json:"points,omitempty"` // [age_s, value], oldest first
}

// bucket is one bucket's value. hi is the bucket's true maximum when the
// line has peaks.
type bucket struct {
	at    time.Time
	v, hi float64
}

// line is one series being built: a metric part and its samples.
type line struct {
	part, unit string
	peaks      bool
	samples    []bucket
	rows       int      // overrides len(samples) as the buckets with data (monitors count failed probes too)
	expected   int      // overrides the window's expected buckets (a monitor probing less often than the bucket)
	avg        *float64 // overrides the mean of samples (monitor latency is weighted)
	total      int64    // monitor probes, for loss
	success    int64
	count      *float64 // events in the window, for net_errors
	note       string   // this line's own note, over the metric's
}

// History builds the metric_history result.
func History(in HistoryInput, o HistoryOptions) (HistoryResult, error) {
	if o.Points < 0 || o.Points > MaxPoints {
		return HistoryResult{}, fmt.Errorf("points %d out of range 0-%d", o.Points, MaxPoints)
	}
	if o.Top < 0 || o.Top > MaxTop {
		return HistoryResult{}, fmt.Errorf("top %d out of range 1-%d", o.Top, MaxTop)
	}
	out := HistoryResult{
		AsOf:     in.Now.UTC().Truncate(time.Second),
		Window:   WindowRef{SpanS: int64(in.Window.Span / time.Second), ResolutionS: int64(in.Window.Bucket / time.Second), Note: in.Window.Note},
		Warnings: TokenWarning(in.Now, in.TokenExpiresAt),
		Series:   []SeriesItem{},
	}
	if !in.Window.End.IsZero() {
		out.Window.EndAgoS = new(ageS(in.Now, in.Window.End))
	}
	var samples [][]bucket
	for _, sh := range in.Systems {
		for _, m := range o.Metrics {
			lines, note, err := readLines(in, sh, m, cmp.Or(o.Top, DefaultTop))
			if err != nil {
				if len(in.Systems) == 1 {
					return HistoryResult{}, err
				}
				lines, note = skeleton(m), err.Error() // the other servers' series still count
			}
			for _, l := range lines {
				item := summarise(in, l)
				item.System, item.Metric = sh.System.Name, m.Raw
				if n := cmp.Or(l.note, note); n != "" {
					item.Note = n
				}
				out.Series = append(out.Series, item)
				samples = append(samples, l.samples)
			}
		}
	}
	points := o.Points
	if n := len(out.Series); points > 0 && n*points > pointBudget {
		points = pointBudget / n
		out.Hints = append(out.Hints, fmt.Sprintf("points lowered from %d to %d so %d series stay within %d values; ask for fewer series to get more points",
			o.Points, points, n, pointBudget))
	}
	if points > 0 {
		for i := range out.Series {
			out.Series[i].Points = downsample(in.Now, samples[i], points)
		}
	}
	return out, nil
}

// skeleton returns the empty lines a metric produces. Directions are split
// because Beszel keeps a true peak per direction but none for the sum.
func skeleton(m Metric) []line {
	switch m.Kind {
	case MetricCPU, MetricMem:
		return []line{{unit: "pct", peaks: true}}
	case MetricIOWait, MetricSwap, MetricDisk, MetricInodes, MetricGPU:
		return []line{{unit: "pct"}}
	case MetricSwapIO:
		return []line{{part: "in", unit: "bytes_per_s"}, {part: "out", unit: "bytes_per_s"}}
	case MetricTCP:
		return []line{{part: "established", unit: "sockets"}, {part: "time_wait", unit: "sockets"}, {part: "total", unit: "sockets"}}
	case MetricNetErrors:
		return []line{{part: "errors", unit: "per_min"}, {part: "discards", unit: "per_min"}}
	case MetricDiskIO:
		return []line{{part: "read", unit: "bytes_per_s", peaks: true}, {part: "write", unit: "bytes_per_s", peaks: true}}
	case MetricNet:
		peaks := m.Target == "" // per-interface rows store no maxima
		return []line{{part: "sent", unit: "bytes_per_s", peaks: peaks}, {part: "recv", unit: "bytes_per_s", peaks: peaks}}
	case MetricLoad:
		return []line{{unit: "load"}}
	case MetricTemp:
		return []line{{unit: "celsius"}}
	case MetricContainer: // containerLines adds read and write where the agent reports disk I/O
		return []line{{part: "cpu", unit: "pct"}, {part: "mem", unit: "bytes"}}
	case MetricTopCtrs, MetricTopGuests: // one line per ranked one; this one stands in when there are none
		return []line{{unit: topUnits[m.Target]}}
	case MetricGuest:
		return []line{{part: "cpu", unit: "pct"}, {part: "mem", unit: "bytes"}, {part: "net", unit: "bytes_per_s"}, {part: "disk_io", unit: "bytes_per_s"}}
	case MetricMonitor:
		return []line{{unit: "ms", peaks: true}}
	}
	panic("skeleton: unhandled metric kind " + string(m.Kind)) // ParseMetrics admits only known kinds
}

// readLines fills a metric's lines for one system. note explains an empty
// series; err is an unknown target, which lists the valid ones.
func readLines(in HistoryInput, sh SystemHistory, m Metric, top int) (lines []line, note string, err error) {
	lines = skeleton(m)
	failed := func(err error) ([]line, string, error) {
		return lines, "could not read history: " + err.Error(), nil
	}
	switch m.Kind.source() {
	case SourceContainers:
		if err := sh.Containers.Err; err != nil {
			return failed(err)
		}
		if m.Kind == MetricTopCtrs {
			return topContainerLines(sh.Containers.Val, m, lines, top)
		}
		return containerLines(sh.Containers.Val, sh.System, m, lines)
	case SourceMonitors:
		if err := cmp.Or(in.Monitors.Err, sh.MonitorStats.Err); err != nil {
			return failed(err)
		}
		return monitorLines(in, sh, m, lines)
	case SourceStats:
		if err := sh.Stats.Err; err != nil {
			return failed(err)
		}
		return statsLines(sh.Stats.Val, sh.System, m, lines, in.Window.Bucket)
	case SourceGuests:
		if err := sh.Guests.Err; err != nil {
			return failed(err)
		}
		if m.Kind == MetricTopGuests {
			return topGuestLines(sh.Guests.Val, m, lines, top)
		}
		return guestLines(sh.Guests.Val, sh.System, m, lines)
	}
	panic("readLines: unhandled source") // source covers every kind
}

// targetCheck validates m.Target against the names seen in the window. With
// no rows there is nothing to check against, so the series is just empty.
func targetCheck(s hub.System, m Metric, what string, rows int, valid map[string]bool) (note string, err error) {
	switch {
	case m.Target == "" || valid[m.Target]:
		return "", nil
	case rows == 0:
		return fmt.Sprintf("no samples in this window, so %s %q could not be checked", what, m.Target), nil
	case len(valid) == 0:
		return "no " + what + " reported in this window", nil
	default:
		return "", fmt.Errorf("%s has no %s %q in this window; valid: %s", s.Name, what, m.Target, keyList(valid))
	}
}

// targetNoun names what a metric's target is, for messages; "" for kinds
// that take none.
func targetNoun(k MetricKind) string {
	switch k {
	case MetricDisk, MetricInodes:
		return "filesystem"
	case MetricNet, MetricNetErrors:
		return "interface"
	case MetricTemp:
		return "temperature sensor"
	case MetricGPU:
		return "GPU"
	case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDiskIO, MetricTCP, MetricLoad, MetricContainer, MetricTopCtrs, MetricGuest, MetricTopGuests, MetricMonitor:
	}
	return ""
}

// emptyNote explains a stats series with rows but no samples, or "".
func emptyNote(k MetricKind, s hub.System) string {
	old := agentBefore022(s)
	switch k {
	case MetricSwap:
		return "no swap on this server"
	case MetricInodes:
		if old {
			return "no inode counts in this window; agents before 0.22.0 send none"
		}
		return "no inode counts in this window; this filesystem reports none, as ZFS does"
	case MetricNetErrors:
		if old {
			return "no interface error counts in this window; agents before 0.22.0 send none"
		}
		return "no interface error counts in this window; this host reports none"
	case MetricTCP:
		return "no TCP counts in this window; only Linux agents 0.22.0+ count sockets"
	case MetricSwapIO:
		return "no swap I/O in this window; only Linux agents 0.22.0+ report it"
	case MetricCPU, MetricIOWait, MetricMem, MetricDisk, MetricDiskIO, MetricNet, MetricLoad, MetricTemp, MetricGPU,
		MetricContainer, MetricTopCtrs, MetricGuest, MetricTopGuests, MetricMonitor:
	}
	return ""
}

// agentBefore022 reports an agent older than Beszel 0.22.0, which sends no
// inode, TCP, swap I/O or interface error counts. An unknown version counts
// as older.
func agentBefore022(s hub.System) bool {
	var major, minor int
	if _, err := fmt.Sscanf(s.Info.AgentVersion, "%d.%d", &major, &minor); err != nil {
		return true
	}
	return major == 0 && minor < 22
}

// statsLines fills a stats metric's lines. Beszel sums interface error
// counts over each bucket, so dividing by bucketLen gives a per-minute rate
// that compares across windows.
func statsLines(rows []hub.SystemStats, s hub.System, m Metric, lines []line, bucketLen time.Duration) ([]line, string, error) {
	what := targetNoun(m.Kind)
	valid := map[string]bool{}
	for _, r := range rows {
		for _, k := range targetNames(r.Stats, m.Kind) {
			valid[k] = true
		}
	}
	if note, err := targetCheck(s, m, what, len(rows), valid); note != "" || err != nil {
		return lines, note, err
	}
	if (m.Kind == MetricTemp || m.Kind == MetricGPU) && len(rows) > 0 && len(valid) == 0 {
		return lines, "no " + what + "s reported in this window", nil
	}
	for _, r := range rows {
		for i := range lines {
			if v, hi, ok := statValue(r.Stats, m, i); ok {
				lines[i].samples = append(lines[i].samples, bucket{at: r.Created.Time, v: v, hi: hi})
			}
		}
	}
	n := len(lines[0].samples)
	if note := emptyNote(m.Kind, s); note != "" && len(rows) > 0 && n == 0 {
		return lines, note, nil
	}
	if m.Kind == MetricNetErrors && n > 0 {
		for i := range lines {
			perMinute(&lines[i], bucketLen)
		}
	}
	if since022(m.Kind) && m.Target == "" && n > 0 && n < len(rows) { // a target's gaps are its own absence
		return lines, fmt.Sprintf("only %d of %d buckets carry this metric; agents send it from 0.22.0, so the gap may be from before an upgrade", n, len(rows)), nil
	}
	return lines, "", nil
}

// since022 reports the stats kinds agents send from Beszel 0.22.0.
func since022(k MetricKind) bool {
	return k == MetricInodes || k == MetricTCP || k == MetricSwapIO || k == MetricNetErrors
}

// targetNames are the names a metric of kind k can target in one row.
func targetNames(x hub.Stats, k MetricKind) []string {
	switch k {
	case MetricDisk, MetricInodes:
		return slices.Collect(maps.Keys(x.ExtraFs))
	case MetricNet:
		return slices.Collect(maps.Keys(x.Interfaces))
	case MetricNetErrors:
		return slices.Collect(maps.Keys(x.NICErrors))
	case MetricTemp:
		return slices.Collect(maps.Keys(x.Temps))
	case MetricGPU:
		return slices.Collect(maps.Keys(x.GPU))
	case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDiskIO, MetricTCP, MetricLoad, MetricContainer, MetricTopCtrs, MetricGuest, MetricTopGuests, MetricMonitor: // no named targets
	}
	return nil
}

// perMinute turns a line of event counts per bucket into events per minute,
// keeping their sum as the window's count.
func perMinute(l *line, bucketLen time.Duration) {
	count := 0.0
	for j := range l.samples {
		count += l.samples[j].v
		l.samples[j].v /= bucketLen.Minutes()
	}
	l.count = &count
}

// statValue reads part i of metric m from one stats row. hi is the row's
// true maximum: rollups store it, and a 1m row is its own maximum.
func statValue(x hub.Stats, m Metric, i int) (v, hi float64, ok bool) {
	switch m.Kind {
	case MetricCPU:
		return x.CPU, max(x.MaxCPU, x.CPU), true
	case MetricIOWait:
		if len(x.CPUBreakdown) > 2 {
			return x.CPUBreakdown[2], 0, true
		}
	case MetricMem:
		if x.Mem[0] == 0 {
			return x.MemPct, x.MemPct, true // agents before 0.21.1 send no bytes
		}
		return x.MemPct, max(float64(x.MaxMemUsed)/float64(x.Mem[0])*100, x.MemPct), true
	case MetricSwap:
		if x.Swap[0] > 0 {
			return float64(x.Swap[1]) / float64(x.Swap[0]) * 100, 0, true
		}
	case MetricDisk:
		if m.Target == "" {
			return x.DiskPct, 0, true
		}
		if fs, found := x.ExtraFs[m.Target]; found && fs.TotalGB > 0 {
			return fs.UsedGB / fs.TotalGB * 100, 0, true
		}
	case MetricSwapIO:
		if x.SwapIO != nil {
			return float64(x.SwapIO[i]), 0, true
		}
	case MetricInodes:
		total, used := x.InodesTotal, x.InodesUsed
		if m.Target != "" {
			fs := x.ExtraFs[m.Target]
			total, used = fs.InodesTotal, fs.InodesUsed
		}
		if total > 0 {
			return used / total * 100, 0, true
		}
	case MetricTCP:
		if x.TCP != [3]uint32{} {
			return float64(x.TCP[i]), 0, true
		}
	case MetricNetErrors:
		return nicCount(x.NICErrors, m.Target, i)
	case MetricDiskIO:
		return float64(x.DiskIO[i]), float64(max(x.MaxDiskIO[i], x.DiskIO[i])), true
	case MetricNet:
		if m.Target == "" {
			return float64(x.Bandwidth[i]), float64(max(x.MaxBandwidth[i], x.Bandwidth[i])), true
		}
		if ni, found := x.Interfaces[m.Target]; found {
			return float64(ni[i]), 0, true
		}
	case MetricLoad:
		return x.LoadAvg[0], 0, true
	case MetricTemp:
		if m.Target != "" {
			t, found := x.Temps[m.Target]
			return t, 0, found
		}
		for _, t := range x.Temps { // from the first sensor: all may be below 0
			if !ok || t > v {
				v = t
			}
			ok = true
		}
		return v, 0, ok
	case MetricGPU:
		if m.Target != "" {
			g, found := x.GPU[m.Target]
			return g.Usage, 0, found
		}
		for _, g := range x.GPU {
			if !ok || g.Usage > v {
				v = g.Usage
			}
			ok = true
		}
		return v, 0, ok
	case MetricContainer, MetricTopCtrs, MetricGuest, MetricTopGuests, MetricMonitor: // not in stats rows
	}
	return 0, 0, false
}

// nicCount is one row's interface errors (part 0, sent + received) or
// discards (part 1), for one interface or summed over all. A row without
// counts (an agent before 0.22.0), or without the target interface, has no
// sample.
func nicCount(nie map[string][4]uint64, target string, part int) (v, hi float64, ok bool) {
	count := nicErrors
	if part == 1 {
		count = nicDiscards
	}
	if target != "" {
		c, found := nie[target]
		return float64(count(c)), 0, found
	}
	for _, c := range nie {
		v += float64(count(c))
	}
	return v, 0, nie != nil
}

/*
topContainerLines ranks one server's containers by the measure m.Target,
highest bucket first, ties by name, and keeps the top ones.

Beszel stores no per-minute container peaks, so the rank is by the highest
bucket average. net is sent plus received; disk_io is read plus write and
leaves out containers without readings (agents before 0.22.0).
*/
func topContainerLines(rows []hub.ContainerStats, m Metric, lines []line, top int) ([]line, string, error) {
	byKey := map[string]*line{}
	for _, r := range rows {
		for _, c := range r.Stats {
			if v, ok := topValue(c, m.Target); ok {
				addSample(byKey, c.Name, lines[0].unit, r.Created.Time, v)
			}
		}
	}
	if len(byKey) == 0 {
		if m.Target == "disk_io" && slices.ContainsFunc(rows, func(r hub.ContainerStats) bool { return len(r.Stats) > 0 }) {
			return lines, "no container reported disk I/O in this window; agents before 0.22.0 send none", nil
		}
		return lines, "no containers in this window", nil
	}
	return rank(byKey, top, "containers"), "", nil
}

// addSample appends v at at to the line named key, making the line first.
func addSample(byKey map[string]*line, key, unit string, at time.Time, v float64) {
	l := byKey[key]
	if l == nil {
		l = &line{part: key, unit: unit}
		byKey[key] = l
	}
	l.samples = append(l.samples, bucket{at: at, v: v})
}

// rank orders lines by their highest bucket, ties by name, keeps the top
// ones, and notes on the first how many there were. byKey is not empty.
func rank(byKey map[string]*line, top int, noun string) []line {
	ranked := make([]line, 0, len(byKey))
	for _, l := range byKey {
		ranked = append(ranked, *l)
	}
	highest := func(l line) float64 {
		return slices.MaxFunc(l.samples, func(a, b bucket) int { return cmp.Compare(a.v, b.v) }).v
	}
	slices.SortFunc(ranked, func(a, b line) int {
		return cmp.Or(cmp.Compare(highest(b), highest(a)), strings.Compare(a.part, b.part))
	})
	kept := ranked[:min(top, len(ranked))]
	kept[0].note = fmt.Sprintf("%d of %d %s, ranked by highest bucket", len(kept), len(ranked), noun)
	return kept
}

// guestLines fills guest:<vmid or name>. Proxmox keeps only vmids unique,
// so a vmid wins over a name, and a name two guests share is an error.
func guestLines(rows []hub.GuestStats, s hub.System, m Metric, lines []line) ([]line, string, error) {
	valid, vmids, named := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		for _, g := range r.Stats {
			id := strconv.Itoa(g.VMID)
			valid[g.Name], valid[id], vmids[id] = true, true, true
			if g.Name == m.Target {
				named[id] = true
			}
		}
	}
	if note, err := targetCheck(s, m, "guest", len(rows), valid); note != "" || err != nil {
		return lines, note, err
	}
	id := m.Target
	if !vmids[id] {
		if len(named) > 1 {
			return lines, "", fmt.Errorf("%s has %d guests named %q (vmid %s); use guest:<vmid>", s.Name, len(named), m.Target, keyList(named))
		}
		id = keyList(named) // the one guest of that name; "" when there are no rows
	}
	for _, r := range rows {
		i := slices.IndexFunc(r.Stats, func(g hub.GuestStat) bool { return strconv.Itoa(g.VMID) == id })
		if i < 0 {
			continue
		}
		for j := range lines { // the skeleton's parts are the measures
			lines[j].samples = append(lines[j].samples, bucket{at: r.Created.Time, v: guestValue(r.Stats[i], lines[j].part)})
		}
	}
	if n := len(lines[0].samples); n > 0 && n < len(rows) {
		return lines, "the guest was missing from some buckets; Beszel counts its missing minutes as 0, so buckets around a start or stop read low", nil
	}
	return lines, "", nil
}

// topGuestLines ranks one node's guests by the measure m.Target, like
// topContainerLines. Lines are "name (vmid)": names need not be unique.
func topGuestLines(rows []hub.GuestStats, m Metric, lines []line, top int) ([]line, string, error) {
	byKey := map[string]*line{}
	for _, r := range rows {
		for _, g := range r.Stats {
			addSample(byKey, fmt.Sprintf("%s (%d)", g.Name, g.VMID), lines[0].unit, r.Created.Time, guestValue(g, m.Target))
		}
	}
	if len(byKey) == 0 {
		return lines, "no running Proxmox guests in this window; Beszel keeps history only for running guests, from agents with PROXMOX_TOKEN (Beszel 0.22.0+)", nil
	}
	return rank(byKey, top, "guests"), "", nil
}

// guestValue is one guest's measure in one row: net is sent plus received,
// disk_io read plus write.
func guestValue(g hub.GuestStat, measure string) float64 {
	switch measure {
	case "cpu":
		return g.CPU
	case "mem":
		return g.MemMB * mib
	case "net":
		return float64(g.Net[0] + g.Net[1])
	case "disk_io":
		return float64(g.DiskIO[0] + g.DiskIO[1])
	}
	panic("guestValue: unknown measure " + measure) // ParseMetrics admits only topMeasures
}

// topValue is one container's measure in one row, or false when the row
// has none.
func topValue(c hub.ContainerStat, measure string) (float64, bool) {
	switch measure {
	case "cpu":
		return c.CPU, true
	case "mem":
		return c.MemMiB * mib, true
	case "net":
		if sum := c.Bandwidth[0] + c.Bandwidth[1]; sum > 0 {
			return float64(sum), true
		}
		return (c.SentMB + c.RecvMB) * mib, true // agents before 0.18.3
	case "disk_io":
		if c.DiskIO != nil {
			return float64(c.DiskIO[0] + c.DiskIO[1]), true
		}
	}
	return 0, false
}

func containerLines(rows []hub.ContainerStats, s hub.System, m Metric, lines []line) ([]line, string, error) {
	valid := map[string]bool{}
	for _, r := range rows {
		for _, c := range r.Stats {
			valid[c.Name] = true
		}
	}
	if note, err := targetCheck(s, m, "container", len(rows), valid); note != "" || err != nil {
		return lines, note, err
	}
	for _, r := range rows {
		i := slices.IndexFunc(r.Stats, func(c hub.ContainerStat) bool { return c.Name == m.Target })
		if i < 0 {
			continue
		}
		c := r.Stats[i]
		lines[0].samples = append(lines[0].samples, bucket{at: r.Created.Time, v: c.CPU})
		lines[1].samples = append(lines[1].samples, bucket{at: r.Created.Time, v: c.MemMiB * mib})
		if c.DiskIO != nil { // Beszel 0.22.0+: read and write follow cpu and mem
			if len(lines) == 2 {
				lines = append(lines, line{part: "read", unit: "bytes_per_s"}, line{part: "write", unit: "bytes_per_s"})
			}
			lines[2].samples = append(lines[2].samples, bucket{at: r.Created.Time, v: float64(c.DiskIO[0])})
			lines[3].samples = append(lines[3].samples, bucket{at: r.Created.Time, v: float64(c.DiskIO[1])})
		}
	}
	if n := len(lines[0].samples); n > 0 && n < len(rows) {
		return lines, "the container was missing from some buckets; Beszel counts its missing minutes as 0, so buckets around a start or stop read low", nil
	}
	return lines, "", nil
}

// monitorLines fills monitor:<target or label>. One target may carry
// several monitors (IPv4 and IPv6, or two ports): each gets its own line,
// with its label in part.
func monitorLines(in HistoryInput, sh SystemHistory, m Metric, lines []line) ([]line, string, error) {
	s := sh.System
	valid := map[string]bool{}
	var matched []hub.Monitor
	for _, mon := range in.Monitors.Val {
		if mon.System != s.ID {
			continue
		}
		valid[mon.Target], valid[monitorLabel(mon)] = true, true
		if mon.Target == m.Target || monitorLabel(mon) == m.Target {
			matched = append(matched, mon)
		}
	}
	if len(valid) == 0 {
		return lines, "no network monitors configured for this server", nil
	}
	if len(matched) == 0 {
		return nil, "", fmt.Errorf("%s has no network monitor %q; valid: %s", s.Name, m.Target, keyList(valid))
	}
	slices.SortFunc(matched, func(a, b hub.Monitor) int { return strings.Compare(monitorLabel(a), monitorLabel(b)) })
	lines = make([]line, len(matched))
	for i, mon := range matched {
		lines[i] = monitorLine(in.Window, sh.MonitorStats.Val, mon)
		if len(matched) > 1 {
			lines[i].part = monitorLabel(mon)
		}
	}
	return lines, "", nil
}

// monitorLine is one monitor's latency, weighted by successful probes, and
// its loss over every probe.
func monitorLine(w Window, rows []hub.MonitorStats, mon hub.Monitor) line {
	l := line{unit: "ms", peaks: true}
	// Rows exist only for minutes with a probe.
	if every := time.Duration(mon.Interval) * time.Second; every > w.Bucket {
		l.expected = max(1, int(w.Span/every))
	}
	var resSum float64
	for _, r := range rows {
		if r.Monitor != mon.ID || r.Total <= 0 {
			continue
		}
		l.rows++
		l.total += r.Total
		l.success += r.Success
		if r.Success > 0 {
			resSum += r.ResSum
			l.samples = append(l.samples, bucket{at: time.UnixMilli(r.Created), v: r.ResSum / float64(r.Success) / 1000, hi: r.ResMax / 1000})
		}
	}
	if l.success > 0 {
		l.avg = new(resSum / float64(l.success) / 1000)
	}
	if l.rows > 0 && l.success == 0 {
		l.note = "every probe in this window failed"
	}
	return l
}

func summarise(in HistoryInput, l line) SeriesItem {
	rows := cmp.Or(l.rows, len(l.samples))
	item := SeriesItem{Part: l.part, Unit: l.unit, Buckets: rows, ExpectedBuckets: cmp.Or(l.expected, in.Window.buckets())}
	item.CoveragePct = roundTo(min(100, float64(rows)/float64(item.ExpectedBuckets)*100), 0)
	if l.total > 0 {
		item.LossPct = round((1-float64(l.success)/float64(l.total))*100, 2)
	}
	if l.count != nil {
		item.Count = round(*l.count, 0)
	}
	if len(l.samples) == 0 {
		if rows == 0 {
			item.Note = "no samples in this window"
		}
		return item
	}
	// The high point is the true maximum when the line has peaks. Ties keep
	// the earlier bucket.
	top := func(b bucket) float64 {
		if l.peaks {
			return b.hi
		}
		return b.v
	}
	lo, high, sum := l.samples[0], l.samples[0], 0.0
	for _, x := range l.samples {
		sum += x.v
		if x.v < lo.v {
			lo = x
		}
		if top(x) > top(high) {
			high = x
		}
	}
	avg := sum / float64(len(l.samples))
	if l.avg != nil {
		avg = *l.avg
	}
	item.Avg, item.MinBucketAvg = round(avg, 2), round(lo.v, 2)
	if l.peaks {
		item.Peak = round(high.hi, 2)
	} else {
		item.MaxBucketAvg = round(high.v, 2)
	}
	item.HighAgoS = new(ageS(in.Now, high.at))
	last := l.samples[len(l.samples)-1]
	item.Last, item.LastAgoS = round(last.v, 2), new(ageS(in.Now, last.at))
	return item
}

// keyList lists the names in valid, sorted, for an error message.
func keyList(valid map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(valid)), ", ")
}

// downsample returns at most n points, averaging consecutive buckets.
func downsample(now time.Time, samples []bucket, n int) [][2]float64 {
	n = min(n, len(samples))
	out := make([][2]float64, 0, n)
	for i := range n {
		chunk := samples[i*len(samples)/n : (i+1)*len(samples)/n]
		sum := 0.0
		for _, x := range chunk {
			sum += x.v
		}
		out = append(out, [2]float64{float64(ageS(now, chunk[len(chunk)-1].at)), roundTo(sum/float64(len(chunk)), 2)})
	}
	return out
}
