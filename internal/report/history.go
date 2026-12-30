package report

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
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
	MetricMonitor   MetricKind = "monitor"
)

// metricKinds lists every kind, in the order errors name them.
var metricKinds = []MetricKind{
	MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDisk, MetricInodes, MetricDiskIO,
	MetricNet, MetricNetErrors, MetricTCP, MetricLoad, MetricTemp, MetricGPU, MetricContainer, MetricMonitor,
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
)

// source is the collection metrics of kind k are read from.
func (k MetricKind) source() Source {
	switch k {
	case MetricContainer:
		return SourceContainers
	case MetricMonitor:
		return SourceMonitors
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
		case MetricContainer, MetricMonitor:
			if target == "" {
				return nil, nil, fmt.Errorf("metric %q needs a target, e.g. %s:<name>", r, kind)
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
cut to 30 days ago. Note says which happened.
*/
func PastWindow(w Window, end, now time.Time) (Window, error) {
	if end.IsZero() || !end.Before(now) {
		return w, nil
	}
	if now.Sub(end) >= retention {
		return Window{}, fmt.Errorf("this window ends %s ago, but Beszel keeps 30 days of history", short(now.Sub(end)))
	}
	out := w
	out.End = end
	start := now.Sub(end) + w.Span // age of the window's start; never below w.Span
	for _, x := range Windows {    // shortest first, so the finest type that holds the start
		if x.Span >= start {
			out.Type, out.Bucket = x.Type, x.Bucket
			if x.Name != w.Name {
				out.Note = fmt.Sprintf("Beszel keeps %s data for %s, so this past window uses %s buckets", w.Type, w.Name, x.Type)
			}
			return out, nil
		}
	}
	last := Windows[len(Windows)-1]
	out.Type, out.Bucket, out.Span = last.Type, last.Bucket, retention-now.Sub(end)
	out.Note = "Beszel keeps 30 days of history, so this window starts 30d ago"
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
}

// HistoryOptions picks the metrics and the point count.
type HistoryOptions struct {
	Metrics []Metric
	Points  int
}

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
}

// History builds the metric_history result.
func History(in HistoryInput, o HistoryOptions) (HistoryResult, error) {
	if o.Points < 0 || o.Points > MaxPoints {
		return HistoryResult{}, fmt.Errorf("points %d out of range 0-%d", o.Points, MaxPoints)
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
			lines, note, err := readLines(in, sh, m)
			if err != nil {
				return HistoryResult{}, err
			}
			for _, l := range lines {
				item := summarise(in, l)
				item.System, item.Metric = sh.System.Name, m.Raw
				if note != "" {
					item.Note = note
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
	case MetricContainer:
		return []line{{part: "cpu", unit: "pct"}, {part: "mem", unit: "bytes"}}
	case MetricMonitor:
		return []line{{unit: "ms", peaks: true}}
	}
	panic("skeleton: unhandled metric kind " + string(m.Kind)) // ParseMetrics admits only known kinds
}

// readLines fills a metric's lines for one system. note explains an empty
// series; err is an unknown target, which lists the valid ones.
func readLines(in HistoryInput, sh SystemHistory, m Metric) (lines []line, note string, err error) {
	lines = skeleton(m)
	failed := func(err error) ([]line, string, error) {
		return lines, "could not read history: " + err.Error(), nil
	}
	switch m.Kind.source() {
	case SourceContainers:
		if err := sh.Containers.Err; err != nil {
			return failed(err)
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
	}
	panic("readLines: unhandled source") // source covers every kind
}

// targetCheck validates m.Target against the names seen in the window. With
// no rows there is nothing to check against, so the series is just empty.
func targetCheck(s hub.System, m Metric, what string, rows int, valid map[string]bool) (note string, err error) {
	switch {
	case m.Target == "" || valid[m.Target] || rows == 0:
		return "", nil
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
	case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDiskIO, MetricTCP, MetricLoad, MetricContainer, MetricMonitor:
	}
	return ""
}

// emptyNotes explain a stats series with rows but no samples.
var emptyNotes = map[MetricKind]string{
	MetricSwap:      "no swap on this server",
	MetricInodes:    "no inode counts in this window; agents before 0.22.0 send none, and ZFS has no fixed count",
	MetricTCP:       "no TCP counts in this window; only Linux agents 0.22.0+ count sockets",
	MetricSwapIO:    "no swap I/O in this window; only Linux agents 0.22.0+ report it",
	MetricNetErrors: "no interface error counts in this window; agents before 0.22.0 send none",
}

// statsLines fills a stats metric's lines. span is the window's bucket
// length: Beszel sums interface error counts over it, so dividing gives a
// per-minute rate that compares across windows.
func statsLines(rows []hub.SystemStats, s hub.System, m Metric, lines []line, span time.Duration) ([]line, string, error) {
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
	if note := emptyNotes[m.Kind]; note != "" && len(rows) > 0 && len(lines[0].samples) == 0 {
		return lines, note, nil
	}
	if m.Kind == MetricNetErrors {
		for i := range lines {
			perMinute(&lines[i], span)
		}
	}
	return lines, "", nil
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
	case MetricCPU, MetricIOWait, MetricMem, MetricSwap, MetricSwapIO, MetricDiskIO, MetricTCP, MetricLoad, MetricContainer, MetricMonitor: // no named targets
	}
	return nil
}

// perMinute turns a line of event counts per bucket into events per minute,
// keeping their sum as the window's count.
func perMinute(l *line, span time.Duration) {
	count := 0.0
	for j := range l.samples {
		count += l.samples[j].v
		l.samples[j].v /= span.Minutes()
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
	case MetricContainer, MetricMonitor: // not in stats rows
	}
	return 0, 0, false
}

// nicCount is one row's interface errors (part 0, sent + received) or
// discards (part 1), for one interface or summed over all. A row without
// counts (an agent before 0.22.0) has no sample.
func nicCount(nie map[string][4]uint64, target string, part int) (v, hi float64, ok bool) {
	if nie == nil {
		return 0, 0, false
	}
	for name, c := range nie {
		if target == "" || name == target {
			v += float64(c[2*part] + c[2*part+1])
		}
	}
	return v, 0, true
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

func monitorLines(in HistoryInput, sh SystemHistory, m Metric, lines []line) ([]line, string, error) {
	s := sh.System
	valid, ids := map[string]bool{}, map[string]bool{}
	l := &lines[0]
	for _, mon := range in.Monitors.Val {
		if mon.System == s.ID {
			valid[mon.Target] = true
			if mon.Target == m.Target {
				ids[mon.ID] = true
				// Rows exist only for minutes with a probe.
				if every := time.Duration(mon.Interval) * time.Second; every > in.Window.Bucket {
					l.expected = max(1, int(in.Window.Span/every))
				}
			}
		}
	}
	if len(valid) == 0 {
		return lines, "no network monitors configured for this server", nil
	}
	if !valid[m.Target] {
		return nil, "", fmt.Errorf("%s has no network monitor %q; valid: %s", s.Name, m.Target, keyList(valid))
	}
	var resSum float64
	for _, r := range sh.MonitorStats.Val {
		if !ids[r.Monitor] || r.Total <= 0 {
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
		return lines, "every probe in this window failed", nil
	}
	return lines, "", nil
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
