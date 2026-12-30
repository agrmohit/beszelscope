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

// SortKey orders containers and services after their problem rows.
type SortKey string

// The orders system_detail accepts.
const (
	SortCPU  SortKey = "cpu"
	SortMem  SortKey = "mem"
	SortName SortKey = "name"
)

// List limits for containers and services.
const (
	DefaultLimit = 25
	MaxLimit     = 200
)

// Sorts lists every sort system_detail accepts.
var Sorts = []SortKey{SortCPU, SortMem, SortName}

// joinNames lists enum values for an error message.
func joinNames[T ~string](vs []T) string {
	names := make([]string, len(vs))
	for i, v := range vs {
		names[i] = string(v)
	}
	return strings.Join(names, ", ")
}

// GPUs is Beszel's GPU tab.
type GPUs struct {
	Unavailable string   `json:"unavailable,omitempty"`
	SampledAgoS *int64   `json:"sampled_ago_s,omitempty"`
	GPUs        []GPURow `json:"gpus,omitempty"`
	Absent      []string `json:"absent,omitempty"` // "part: why it is missing"
}

// GPURow is one GPU. Fields the agent does not report are omitted.
type GPURow struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	UsagePct      *float64 `json:"usage_pct,omitempty"`
	MemUsedBytes  *uint64  `json:"mem_used_bytes,omitempty"`
	MemTotalBytes *uint64  `json:"mem_total_bytes,omitempty"`
	PowerW        *float64 `json:"power_w,omitempty"`
}

// ListCounts says how much of a list is shown. Total counts every row on
// the server, before filter and problems_only.
type ListCounts struct {
	Total     int  `json:"total"`
	Shown     int  `json:"shown"`
	Truncated bool `json:"truncated"` // limit cut rows
}

// Containers is Beszel's Containers tab: running containers, and stopped
// ones when the agent sets DOCKER_STOPPED_CONTAINERS=true.
type Containers struct {
	Unavailable string         `json:"unavailable,omitempty"`
	Counts      *ListCounts    `json:"counts,omitempty"`
	Unhealthy   *int           `json:"unhealthy,omitempty"`
	Stopped     int            `json:"stopped,omitempty"`
	Crashed     int            `json:"crashed,omitempty"`
	Rows        []ContainerRow `json:"rows,omitempty"`
	Gone        []string       `json:"gone,omitempty"` // stopped within the last hour
	Absent      []string       `json:"absent,omitempty"`
}

// ContainerRow is one container.
type ContainerRow struct {
	Name         string   `json:"name"`
	Image        string   `json:"image"`
	Stack        string   `json:"stack,omitempty"` // Compose project or Swarm stack; Beszel 0.22.0+
	Status       string   `json:"status"`          // Docker's text, e.g. "Up 3 days"
	State        string   `json:"state,omitempty"` // stopped or crashed; absent means running; see hub.Container.State
	Health       string   `json:"health"`          // none, starting, healthy, unhealthy or unknown
	CPUPct       *float64 `json:"cpu_pct,omitempty"`
	MemBytes     uint64   `json:"mem_bytes"`
	NetBytesPerS uint64   `json:"net_bytes_per_s"`
	// Disk I/O is absent where the agent cannot read it (before 0.22.0, or a
	// runtime without block I/O stats).
	DiskReadBytesPerS  *uint64 `json:"disk_read_bytes_per_s,omitempty"`
	DiskWriteBytesPerS *uint64 `json:"disk_write_bytes_per_s,omitempty"`
	AgeS               int64   `json:"age_s"`
	Problems           []Code  `json:"problems,omitempty"`
}

// Services is Beszel's Services tab: systemd units.
type Services struct {
	Unavailable string       `json:"unavailable,omitempty"`
	Counts      *ListCounts  `json:"counts,omitempty"`
	Failed      *int         `json:"failed,omitempty"`
	Rows        []ServiceRow `json:"rows,omitempty"`
	Absent      []string     `json:"absent,omitempty"`
}

// ServiceRow is one systemd unit.
type ServiceRow struct {
	Name         string   `json:"name"`
	State        string   `json:"state"` // active, inactive, failed, activating, deactivating or reloading
	Sub          string   `json:"sub"`   // dead, running, exited, failed or unknown
	CPUPct       *float64 `json:"cpu_pct,omitempty"`
	MemBytes     uint64   `json:"mem_bytes"`
	MemPeakBytes uint64   `json:"mem_peak_bytes"`
	Problems     []Code   `json:"problems,omitempty"`
}

const mib = 1 << 20

func gpus(in DetailInput) *GPUs {
	if u := in.liveUnavailable(); u != "" {
		return &GPUs{Unavailable: u}
	}
	latest := in.Latest.Val
	g := &GPUs{SampledAgoS: new(ageS(in.Now, latest.Created.Time))}
	all := latest.Stats.GPU
	for _, id := range slices.Sorted(maps.Keys(all)) {
		x := all[id]
		row := GPURow{ID: id, Name: x.Name, UsagePct: round(x.Usage, 1)}
		if x.MemTotalMB > 0 {
			row.MemUsedBytes, row.MemTotalBytes = new(uint64(x.MemUsedMB*mib)), new(uint64(x.MemTotalMB*mib))
		}
		if x.PowerW > 0 {
			row.PowerW = round(x.PowerW, 2)
		}
		g.GPUs = append(g.GPUs, row)
	}
	if len(g.GPUs) == 0 {
		g.Absent = []string{"gpus: none reported by this host"}
	}
	return g
}

func containers(in DetailInput, o DetailOptions) (*Containers, string) {
	if u := in.unavailable(); u != "" {
		return &Containers{Unavailable: u}, ""
	}
	if err := in.Containers.Err; err != nil {
		return &Containers{Unavailable: "could not read containers: " + err.Error()}, ""
	}
	var all []ContainerRow
	out := &Containers{Unhealthy: new(0)}
	for _, c := range in.Containers.Val {
		if c.System != in.System.ID || rowStale(in.Now, c.Updated) {
			continue
		}
		state := c.State()
		row := ContainerRow{
			Name: c.Name, Image: c.Image, Stack: clip(c.Stack), Status: c.Status, Health: c.Health.String(),
			CPUPct: round(c.CPU, 2), MemBytes: uint64(c.MemoryMiB * mib), NetBytesPerS: uint64(c.NetBytes),
			AgeS: ageS(in.Now, time.UnixMilli(c.Updated)),
		}
		if state != hub.ContainerRunning {
			row.State = string(state)
		}
		if c.DiskIO {
			row.DiskReadBytesPerS, row.DiskWriteBytesPerS = new(uint64(c.DiskRead)), new(uint64(c.DiskWrite))
		}
		if code := containerProblem(c); code != "" {
			row.Problems = []Code{code}
			if code == CodeContainerUnhealthy {
				*out.Unhealthy++
			}
		}
		switch state {
		case hub.ContainerStopped:
			out.Stopped++
		case hub.ContainerCrashed:
			out.Crashed++
		case hub.ContainerRunning:
		}
		all = append(all, row)
	}
	for _, g := range goneContainers(in.FleetInput, in.System.ID) {
		if matches(g, o.Filter) {
			out.Gone = append(out.Gone, g)
		}
	}
	slices.Sort(out.Gone)
	key := func(r ContainerRow) listKey {
		return listKey{
			name: r.Name, also: []string{r.Image, r.Stack}, cpu: deref(r.CPUPct), mem: float64(r.MemBytes),
			problem: len(r.Problems) > 0, notRunning: r.State != "",
		}
	}
	var hint string
	out.Rows, out.Counts, hint = pick(all, o, "containers", key)
	switch {
	case len(all) == 0 && len(out.Gone) == 0:
		out.Absent = []string{"containers: none running; Beszel lists stopped containers only when the agent sets DOCKER_STOPPED_CONTAINERS=true"}
	case len(out.Gone) == 0 && !slices.ContainsFunc(all, func(r ContainerRow) bool { return key(r).matches(o.Filter) }):
		hint = fmt.Sprintf("containers: no container's name, image or stack contains %q", o.Filter)
	}
	return out, hint
}

// clip cuts free text that anyone able to start a container or join a
// network can set, such as a compose stack label, before it reaches the model.
func clip(s string) string {
	const maxLen = 64
	if r := []rune(s); len(r) > maxLen {
		return string(r[:maxLen-3]) + "..."
	}
	return s
}

func services(in DetailInput, o DetailOptions) (*Services, string) {
	if u := in.unavailable(); u != "" {
		return &Services{Unavailable: u}, ""
	}
	if err := in.Services.Err; err != nil {
		return &Services{Unavailable: "could not read services: " + err.Error()}, ""
	}
	var all []ServiceRow
	failed := 0
	for _, s := range in.Services.Val {
		if s.System != in.System.ID {
			continue
		}
		row := ServiceRow{
			Name: s.Name, State: s.State.String(), Sub: s.Sub.String(),
			CPUPct: round(s.CPU, 2), MemBytes: s.Memory, MemPeakBytes: s.MemPeak,
		}
		if s.State == hub.ServiceFailed {
			row.Problems = []Code{CodeServiceFailed}
			failed++
		}
		all = append(all, row)
	}
	if len(all) == 0 {
		return &Services{Absent: []string{"services: none reported; Beszel reads systemd units on Linux only"}}, ""
	}
	out := &Services{Failed: &failed}
	var hint string
	out.Rows, out.Counts, hint = pick(all, o, "services", func(r ServiceRow) listKey {
		return listKey{name: r.Name, cpu: deref(r.CPUPct), mem: float64(r.MemBytes), problem: len(r.Problems) > 0}
	})
	if o.Filter != "" && !slices.ContainsFunc(all, func(r ServiceRow) bool { return matches(r.Name, o.Filter) }) {
		hint = fmt.Sprintf("services: no unit name contains %q", o.Filter)
	}
	return out, hint
}

// listKey is what the list knobs look at in a row.
type listKey struct {
	name       string
	also       []string // other text filter matches: a container's image and stack
	cpu, mem   float64
	problem    bool
	notRunning bool // listed after the running ones
}

/*
pick applies the list knobs to one section's rows.

Filter (on name, or a container's image or stack) and problems_only drop rows first. The rest are ordered problem rows
first, then rows not stopped, then by sort (cpu and mem descending, name ascending, ties by name).
The limit then cuts only rows without problems, so a problem is never hidden
by the limit; when problem rows alone exceed it, all of them are kept.
The hint names the knob to change when the limit cut rows.
*/
func pick[T any](rows []T, o DetailOptions, what string, key func(T) listKey) ([]T, *ListCounts, string) {
	counts := &ListCounts{Total: len(rows)}
	var kept []T
	problems := 0
	for _, r := range rows {
		k := key(r)
		if !k.matches(o.Filter) || o.ProblemsOnly && !k.problem {
			continue
		}
		kept = append(kept, r)
		if k.problem {
			problems++
		}
	}
	slices.SortStableFunc(kept, func(a, b T) int {
		ka, kb := key(a), key(b)
		var c int
		switch o.Sort {
		case SortMem:
			c = cmp.Compare(kb.mem, ka.mem)
		case SortName: // the name tie-break below decides
		case SortCPU:
			c = cmp.Compare(kb.cpu, ka.cpu)
		}
		return cmp.Or(trueFirst(ka.problem, kb.problem), trueFirst(!ka.notRunning, !kb.notRunning), c, strings.Compare(ka.name, kb.name))
	})
	limit := o.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	var hint string
	if keep := max(limit, problems); len(kept) > keep {
		hint = fmt.Sprintf("%s: %d of %d rows not shown; raise limit (max %d) or use filter", what, len(kept)-keep, len(kept), MaxLimit)
		kept = kept[:keep]
		counts.Truncated = true
	}
	counts.Shown = len(kept)
	return kept, counts, hint
}

// matches reports whether name contains filter, ignoring case. An empty
// filter matches everything.
func matches(name, filter string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(filter))
}

// matches reports whether the row's name or other text contains filter.
func (k listKey) matches(filter string) bool {
	return matches(k.name, filter) || slices.ContainsFunc(k.also, func(s string) bool { return matches(s, filter) })
}

// containerProblem is the problem code for a container's row, or "". As in
// Beszel's own counts, a stopped container's health is stale and ignored.
func containerProblem(c hub.Container) Code {
	switch c.State() {
	case hub.ContainerCrashed:
		return CodeContainerCrashed
	case hub.ContainerRunning:
		if c.Health == hub.HealthUnhealthy {
			return CodeContainerUnhealthy
		}
	case hub.ContainerStopped:
	}
	return ""
}

// rowStale reports a container or guest row the agent stopped reporting
// (updated is Unix ms). Beszel deletes such rows only hourly.
func rowStale(now time.Time, updated int64) bool {
	return now.Sub(time.UnixMilli(updated)) > staleAfter
}

// goneContainers lists the containers of system that stopped within the
// last hour: stale rows, and names in the 10m history with no row now. A
// recreated container has a new ID, so its stale old row sits beside a live
// one until Beszel's hourly cleanup; a name with a live row is never gone.
func goneContainers(in FleetInput, system string) []string {
	live, seen := map[string]bool{}, map[string]bool{}
	for _, c := range in.Containers.Val {
		if c.System == system && !rowStale(in.Now, c.Updated) {
			live[c.Name] = true
		}
	}
	var gone []string
	add := func(name string) {
		if !live[name] && !seen[name] {
			seen[name] = true
			gone = append(gone, name)
		}
	}
	for _, c := range in.Containers.Val {
		// A row that last said stopped or crashed went stale because the
		// container was removed after it stopped: not news.
		if c.System == system && rowStale(in.Now, c.Updated) && c.State() == hub.ContainerRunning {
			add(c.Name)
		}
	}
	for _, cs := range in.RecentContainers[system].Val {
		for _, st := range cs.Stats {
			add(st.Name)
		}
	}
	return gone
}
