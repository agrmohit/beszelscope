package report

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
)

// Section is a part of system_detail's answer.
type Section string

// Sections of system_detail, in the order of Beszel's system page tabs.
const (
	SectionSummary    Section = "summary"
	SectionCore       Section = "core"
	SectionNetwork    Section = "network"
	SectionDisk       Section = "disk"
	SectionGPU        Section = "gpu"
	SectionContainers Section = "containers"
	SectionServices   Section = "services"
	SectionUpdates    Section = "updates"
	SectionGuests     Section = "guests" // Proxmox VMs and LXC; Beszel 0.22.0+
)

// Sections lists every section system_detail accepts.
var Sections = []Section{SectionSummary, SectionCore, SectionNetwork, SectionDisk, SectionGPU, SectionContainers, SectionServices, SectionUpdates, SectionGuests}

// DetailInput is everything system_detail reads for one system, already
// fetched. FleetInput carries the problem sources the summary needs; its
// Systems is unused.
type DetailInput struct {
	FleetInput
	System   hub.System
	Details  Read[*hub.SystemDetails]  // nil when the hub has none
	Latest   Read[*hub.SystemStats]    // newest stats sample; nil when there is none
	Packages Read[*hub.PackageUpdates] // live from the agent
}

// DetailOptions picks what system_detail returns.
type DetailOptions struct {
	Sections []Section // empty means summary only
	// The list knobs shape containers and services only.
	Filter       string // case-insensitive substring of a name or container image; "" keeps all
	ProblemsOnly bool
	Sort         SortKey // SortCPU when ""
	Limit        int     // rows per list beyond problem rows; 0 means DefaultLimit
}

// DetailResult is the system_detail output. Only requested sections are set.
type DetailResult struct {
	AsOf       time.Time       `json:"as_of"`
	System     SystemRef       `json:"system"`
	Warnings   []string        `json:"warnings,omitempty"`
	Hints      []string        `json:"hints,omitempty"` // which list knob to change when rows were cut or nothing matched
	Summary    *Summary        `json:"summary,omitempty"`
	Core       *Core           `json:"core,omitempty"`
	Network    *Network        `json:"network,omitempty"`
	Disk       *Disk           `json:"disk,omitempty"`
	GPU        *GPUs           `json:"gpu,omitempty"`
	Containers *Containers     `json:"containers,omitempty"`
	Services   *Services       `json:"services,omitempty"`
	Updates    *UpdatesSection `json:"updates,omitempty"`
	Guests     *Guests         `json:"guests,omitempty"`
}

// SystemRef names the system and how fresh its data is.
type SystemRef struct {
	Name         string     `json:"name"`
	Status       hub.Status `json:"status"`
	AgeS         *int64     `json:"age_s,omitempty"`
	LastSeenAgoS *int64     `json:"last_seen_ago_s,omitempty"`
}

// Summary is Beszel's info bar plus the fleet row's numbers and problems.
// Live numbers are present only while the system is up.
type Summary struct {
	Tags          []string       `json:"tags,omitempty"`
	OS            string         `json:"os,omitempty"`
	Kernel        string         `json:"kernel,omitempty"`
	Hostname      string         `json:"hostname,omitempty"`
	Arch          string         `json:"arch,omitempty"`
	CPUModel      string         `json:"cpu_model,omitempty"`
	Cores         int            `json:"cores,omitempty"`
	Threads       int            `json:"threads,omitempty"`
	MemTotalBytes uint64         `json:"mem_total_bytes,omitempty"`
	Agent         string         `json:"agent,omitempty"`
	UptimeS       *uint64        `json:"uptime_s,omitempty"`
	CPUPct        *float64       `json:"cpu_pct,omitempty"`
	MemPct        *float64       `json:"mem_pct,omitempty"`
	DiskPct       *float64       `json:"disk_pct,omitempty"`
	DiskWorst     string         `json:"disk_worst,omitempty"`
	TempHottestC  *float64       `json:"temp_hottest_c,omitempty"`
	LoadAvg       []float64      `json:"load_avg,omitempty"` // 1, 5 and 15 minutes
	LoadPerThread *float64       `json:"load_per_thread,omitempty"`
	NetBytesPerS  *uint64        `json:"net_bytes_per_s,omitempty"`
	GPUPct        *float64       `json:"gpu_pct,omitempty"`
	Battery       *Battery       `json:"battery,omitempty"`
	Services      *ServiceCounts `json:"services,omitempty"`
	Updates       *Updates       `json:"updates,omitempty"`
	Guests        *GuestCounts   `json:"guests,omitempty"` // Proxmox VMs and LXC on this node
	Problems      []Problem      `json:"problems,omitempty"`
}

// GuestCounts counts a Proxmox node's guests, templates left out.
type GuestCounts struct {
	Total   int `json:"total"`
	Running int `json:"running"`
}

// ServiceCounts counts systemd units.
type ServiceCounts struct {
	Total  int `json:"total"`
	Failed int `json:"failed"`
}

// Battery is the host's main battery.
type Battery struct {
	Pct   int    `json:"pct"`
	State string `json:"state"` // unknown, empty, full, charging, discharging or idle
}

// Core is Beszel's Core tab: CPU, load, memory, swap and sensors.
type Core struct {
	Unavailable     string             `json:"unavailable,omitempty"`
	SampledAgoS     *int64             `json:"sampled_ago_s,omitempty"`
	CPUPct          *float64           `json:"cpu_pct,omitempty"`
	CPUBreakdownPct map[string]float64 `json:"cpu_breakdown_pct,omitempty"`
	CPUCoresPct     []uint16           `json:"cpu_cores_pct,omitempty"`
	LoadAvg         []float64          `json:"load_avg,omitempty"`
	Mem             *Memory            `json:"mem,omitempty"`
	Swap            *Swap              `json:"swap,omitempty"`
	TCP             *TCP               `json:"tcp,omitempty"`
	TempsC          map[string]float64 `json:"temps_c,omitempty"`
	FansRPM         map[string]uint16  `json:"fans_rpm,omitempty"`
	Battery         *Battery           `json:"battery,omitempty"`
	Absent          []string           `json:"absent,omitempty"` // "part: why it is missing"
}

// Memory is RAM use in bytes.
type Memory struct {
	TotalBytes  uint64   `json:"total_bytes"`
	UsedBytes   uint64   `json:"used_bytes"`
	CacheBytes  uint64   `json:"cache_bytes"`
	ZFSArcBytes uint64   `json:"zfs_arc_bytes,omitempty"`
	Pct         *float64 `json:"pct,omitempty"`
}

// Swap is swap use in bytes, and paging in bytes per second where the
// agent reports it (Linux, Beszel 0.22.0+).
type Swap struct {
	TotalBytes   uint64  `json:"total_bytes"`
	UsedBytes    uint64  `json:"used_bytes"`
	InBytesPerS  *uint64 `json:"in_bytes_per_s,omitempty"`
	OutBytesPerS *uint64 `json:"out_bytes_per_s,omitempty"`
}

// TCP counts TCP sockets in the agent's network namespace (Linux, Beszel
// 0.22.0+). Established includes close_wait; total includes listeners.
type TCP struct {
	Established uint32 `json:"established"`
	TimeWait    uint32 `json:"time_wait"`
	Total       uint32 `json:"total"`
}

// Detail builds the system_detail result for in.System.
func Detail(in DetailInput, o DetailOptions) (DetailResult, error) {
	o.Sort = cmp.Or(o.Sort, SortCPU)
	if !slices.Contains(Sorts, o.Sort) {
		return DetailResult{}, fmt.Errorf("unknown sort %q; want one of %s", o.Sort, joinNames(Sorts))
	}
	if o.Limit < 0 || o.Limit > MaxLimit {
		return DetailResult{}, fmt.Errorf("limit %d out of range 1-%d", o.Limit, MaxLimit)
	}
	s := in.System
	fi := in.FleetInput
	if fi.LatestStats == nil { // the summary's problems read the same sample as the sections
		fi.LatestStats = map[string]Read[*hub.SystemStats]{s.ID: in.Latest}
	}
	row := buildRow(fi, s)
	out := DetailResult{
		AsOf:     in.Now.UTC().Truncate(time.Second),
		System:   SystemRef{Name: s.Name, Status: s.Status, AgeS: row.AgeS, LastSeenAgoS: row.LastSeenAgoS},
		Warnings: TokenWarning(in.Now, in.TokenExpiresAt),
	}
	out.Warnings = appendNonEmpty(out.Warnings, versionSkew(s, in.HubVersion))

	sections := o.Sections
	if len(sections) == 0 {
		sections = []Section{SectionSummary}
	}
	out.Warnings = append(out.Warnings, detailReadsFailed(in, slices.Contains(sections, SectionSummary))...)
	for _, sec := range sections {
		switch sec {
		case SectionSummary:
			out.Summary = summary(in, row)
		case SectionCore:
			out.Core = core(in)
		case SectionNetwork:
			out.Network = network(in)
		case SectionDisk:
			out.Disk = disk(in)
		case SectionGPU:
			out.GPU = gpus(in)
		case SectionContainers:
			var hint string
			out.Containers, hint = containers(in, o)
			out.Hints = appendNonEmpty(out.Hints, hint)
		case SectionServices:
			var hint string
			out.Services, hint = services(in, o)
			out.Hints = appendNonEmpty(out.Hints, hint)
		case SectionUpdates:
			out.Updates = updates(in)
		case SectionGuests:
			var hint string
			out.Guests, hint = guests(in, o)
			out.Hints = appendNonEmpty(out.Hints, hint)
		default:
			return DetailResult{}, fmt.Errorf("unknown section %q; want one of %s", sec, joinNames(Sections))
		}
	}
	return out, nil
}

// detailReadsFailed warns of failed reads that no section reports itself.
// The list sections report their own failure, so only the summary's
// problems need a warning for those reads.
func detailReadsFailed(in DetailInput, summary bool) []string {
	const rowsMissing = "its rows and related problems may be missing"
	s := in.System
	failed := lastSeenFailed(nil, in.FleetInput, s)
	failed = readFailed(failed, "system details", "the summary lacks OS and CPU facts", in.Details.Err)
	if summary {
		failed = readFailed(failed, "systemd services", problemsMissing, in.Services.Err)
		failed = readFailed(failed, "containers", problemsMissing, in.Containers.Err)
		failed = readFailed(failed, "the latest sample", problemsMissing, in.Latest.Err)
		failed = readFailed(failed, "Proxmox guests", problemsMissing, in.Guests.Err)
		if proxmoxPollFailed(s) {
			failed = append(failed, pollFailedWarning)
		}
	}
	failed = readFailed(failed, "container history", "stopped containers may be missing", in.RecentContainers[s.ID].Err)
	failed = readFailed(failed, "network monitors", rowsMissing, in.Monitors.Err)
	failed = readFailed(failed, "SMART devices", rowsMissing, in.Smart.Err)
	failed = readFailed(failed, "storage pools", rowsMissing, in.Pools.Err)
	slices.Sort(failed)
	return failed
}

func summary(in DetailInput, row Row) *Summary {
	out := &Summary{Tags: row.Tags, Problems: row.Problems}
	if d := in.Details.Val; d != nil {
		out.OS, out.Kernel, out.Hostname, out.Arch = osName(*d), d.Kernel, d.Hostname, d.Arch
		out.CPUModel, out.Cores, out.Threads, out.MemTotalBytes = d.CPU, d.Cores, d.Threads, d.Memory
	}
	if in.System.Status != hub.StatusUp {
		return out
	}
	i := in.System.Info
	out.Agent, out.UptimeS = row.Agent, row.UptimeS
	out.CPUPct, out.MemPct, out.DiskPct, out.DiskWorst = row.CPUPct, row.MemPct, row.DiskPct, row.DiskWorst
	out.TempHottestC, out.LoadPerThread, out.NetBytesPerS = row.TempHottestC, row.LoadPerThread, row.NetBytesPerS
	out.LoadAvg = loadAvg(i.LoadAvg)
	if i.GPUPct > 0 {
		out.GPUPct = round(i.GPUPct, 1)
	}
	out.Battery = battery(i.Battery)
	if len(i.Services) >= 2 {
		out.Services = &ServiceCounts{Total: int(i.Services[0]), Failed: int(i.Services[1])}
	}
	if len(i.Proxmox) >= 2 {
		out.Guests = &GuestCounts{Total: int(i.Proxmox[0]), Running: int(i.Proxmox[1])}
	}
	out.Updates = row.Updates
	return out
}

// core reads the newest stats sample. Every sensor is returned: names such
// as "PMU tdie3" do not say what they measure, so a name filter misleads.
func core(in DetailInput) *Core {
	if u := in.liveUnavailable(); u != "" {
		return &Core{Unavailable: u}
	}
	x := in.Latest.Val.Stats
	c := &Core{
		SampledAgoS: new(ageS(in.Now, in.Latest.Val.Created.Time)),
		CPUPct:      round(x.CPU, 1),
		CPUCoresPct: x.CPUCores,
		LoadAvg:     loadAvg(x.LoadAvg),
		Swap:        &Swap{TotalBytes: x.Swap[0], UsedBytes: x.Swap[1]},
		Battery:     battery(x.Battery),
	}
	if len(x.CPUBreakdown) >= len(cpuParts) {
		c.CPUBreakdownPct = map[string]float64{}
		for i, part := range cpuParts {
			if v := round(x.CPUBreakdown[i], 2); v != nil {
				c.CPUBreakdownPct[part] = *v
			}
		}
	}
	if x.Mem[0] > 0 {
		c.Mem = &Memory{
			TotalBytes: x.Mem[0], UsedBytes: x.Mem[1], CacheBytes: x.Mem[2], ZFSArcBytes: x.Mem[3],
			Pct: round(x.MemPct, 1),
		}
	} else {
		c.Absent = append(c.Absent, "memory: agent older than 0.21.1 reports no byte counts")
	}

	for name, v := range x.Temps {
		if r := round(v, 1); r != nil {
			if c.TempsC == nil {
				c.TempsC = map[string]float64{}
			}
			c.TempsC[name] = *r
		}
	}
	c.FansRPM = x.Fans
	if io := x.SwapIO; io != nil {
		c.Swap.InBytesPerS, c.Swap.OutBytesPerS = new(io[0]), new(io[1])
	}
	if t := x.TCP; t != [3]uint32{} {
		c.TCP = &TCP{Established: t[0], TimeWait: t[1], Total: t[2]}
	}
	for part, present := range map[string]bool{
		"temperatures": len(x.Temps) > 0, "fans": len(x.Fans) > 0, "battery": c.Battery != nil,
		"swap I/O": x.SwapIO != nil, "tcp": c.TCP != nil,
	} {
		if !present {
			c.Absent = append(c.Absent, part+": not reported by this host")
		}
	}
	slices.Sort(c.Absent)
	return c
}

// cpuParts names Beszel's CPU breakdown, in its order.
var cpuParts = []string{"user", "system", "iowait", "steal", "idle", "irq", "softirq", "nice"}

// liveUnavailable explains why the sections read from the newest stats
// sample have no data, or is "".
func (in DetailInput) liveUnavailable() string {
	switch u := in.unavailable(); {
	case u != "":
		return u
	case in.Latest.Err != nil:
		return "could not read stats: " + in.Latest.Err.Error()
	case in.Latest.Val == nil:
		return "the hub has no stats sample from the last 5 minutes"
	default:
		return ""
	}
}

// unavailable explains why live data is missing, or is "" for an up system.
func (in DetailInput) unavailable() string {
	s := in.System
	if s.Status == hub.StatusUp {
		return ""
	}
	seen, none := in.lastSeen(s)
	if none {
		return fmt.Sprintf("system is %s, no data in the last 30 days", s.Status)
	}
	return fmt.Sprintf("system is %s, last seen %s ago", s.Status, short(in.Now.Sub(seen)))
}

func versionSkew(s hub.System, hubVersion string) string {
	v := s.Info.AgentVersion
	if s.Status != hub.StatusUp || hubVersion == "" || v == "" || v == hubVersion {
		return ""
	}
	return fmt.Sprintf("%s runs agent %s; hub is %s", s.Name, v, hubVersion)
}

func osName(d hub.SystemDetails) string {
	if d.OSName != "" {
		return d.OSName
	}
	switch d.OS {
	case hub.OSLinux:
		return "Linux"
	case hub.OSDarwin:
		return "macOS"
	case hub.OSWindows:
		return "Windows"
	case hub.OSFreeBSD:
		return "FreeBSD"
	case hub.OSOpenBSD:
		return "OpenBSD"
	default:
		return fmt.Sprintf("unknown (os %d)", d.OS)
	}
}

var batteryStates = []string{"unknown", "empty", "full", "charging", "discharging", "idle"}

// battery is nil when the host reports none.
func battery(b [2]uint8) *Battery {
	if b == [2]uint8{} {
		return nil
	}
	state := "unknown"
	if int(b[1]) < len(batteryStates) {
		state = batteryStates[b[1]]
	}
	return &Battery{Pct: int(b[0]), State: state}
}

func loadAvg(la [3]float64) []float64 {
	if la == [3]float64{} {
		return nil
	}
	out := make([]float64, 0, len(la))
	for _, v := range la {
		out = append(out, roundTo(v, 2))
	}
	return out
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func appendNonEmpty(s []string, v string) []string {
	if v == "" {
		return s
	}
	return append(s, v)
}
