package report

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrmohit/beszelscope/internal/hub"
)

// guestStaleAfter is when a guest row is no longer live: the agent polls
// every 60 s, and Beszel deletes a row it stopped seeing only hourly.
const guestStaleAfter = 3 * time.Minute

// Guests is Beszel's Proxmox guests table for one node.
type Guests struct {
	Unavailable string      `json:"unavailable,omitempty"`
	Counts      *ListCounts `json:"counts,omitempty"`
	Running     *int        `json:"running,omitempty"`
	Stopped     int         `json:"stopped,omitempty"`
	Rows        []GuestRow  `json:"rows,omitempty"`
	Absent      []string    `json:"absent,omitempty"`
}

// GuestRow is one VM or LXC container. A stopped guest reports 0 for its
// live numbers.
type GuestRow struct {
	Name               string   `json:"name"`
	VMID               int      `json:"vmid"`
	Type               string   `json:"type"`   // qemu or lxc
	Status             string   `json:"status"` // running, stopped, paused, suspended or unknown
	HAState            string   `json:"ha_state,omitempty"`
	Tags               []string `json:"tags,omitempty"`
	CPUPct             *float64 `json:"cpu_pct,omitempty"` // of the host
	VCPUs              float64  `json:"vcpus"`
	MemBytes           uint64   `json:"mem_bytes"`
	MemMaxBytes        uint64   `json:"mem_max_bytes"`
	DiskBytes          uint64   `json:"disk_bytes,omitempty"` // LXC only; Proxmox reports none for VMs
	DiskMaxBytes       uint64   `json:"disk_max_bytes"`
	NetSentBytesPerS   uint64   `json:"net_sent_bytes_per_s"`
	NetRecvBytesPerS   uint64   `json:"net_recv_bytes_per_s"`
	DiskReadBytesPerS  uint64   `json:"disk_read_bytes_per_s"`
	DiskWriteBytesPerS uint64   `json:"disk_write_bytes_per_s"`
	UptimeS            uint64   `json:"uptime_s,omitempty"`
	AgeS               int64    `json:"age_s"`
	Problems           []Code   `json:"problems,omitempty"`
}

func guests(in DetailInput, o DetailOptions) (*Guests, string) {
	if u := in.unavailable(); u != "" {
		return &Guests{Unavailable: u}, ""
	}
	if err := in.Guests.Err; err != nil {
		return &Guests{Unavailable: "could not read Proxmox guests: " + err.Error()}, ""
	}
	out := &Guests{Running: new(0)}
	var all []GuestRow
	for _, g := range in.Guests.Val {
		if g.System != in.System.ID || guestStale(in.Now, g) {
			continue
		}
		row := GuestRow{
			Name: g.Name, VMID: g.VMID, Type: g.Type, Status: g.Status, HAState: g.HAState, Tags: splitTags(g.Tags),
			CPUPct: round(g.CPU, 2), VCPUs: g.MaxCPU, MemBytes: g.Mem, MemMaxBytes: g.MaxMem, DiskBytes: g.Disk, DiskMaxBytes: g.MaxDisk,
			NetSentBytesPerS: g.NetSent, NetRecvBytesPerS: g.NetRecv, DiskReadBytesPerS: g.DiskRead, DiskWriteBytesPerS: g.DiskWrite,
			UptimeS: g.Uptime, AgeS: ageS(in.Now, time.UnixMilli(g.Updated)),
		}
		if code := guestProblem(g); code != "" {
			row.Problems = []Code{code}
		}
		if g.Status == "running" {
			*out.Running++
		} else {
			out.Stopped++
		}
		all = append(all, row)
	}
	var hint string
	out.Rows, out.Counts, hint = pick(all, o, "guests", func(r GuestRow) listKey {
		also := append([]string{strconv.Itoa(r.VMID)}, r.Tags...)
		return listKey{r.Name, also, deref(r.CPUPct), float64(r.MemBytes), len(r.Problems) > 0, r.Status != "running"}
	})
	if len(all) == 0 {
		out.Absent = []string{"guests: none reported; Beszel reads Proxmox guests only from agents with PROXMOX_TOKEN (Beszel 0.22.0+)"}
	}
	return out, hint
}

// guestProblem is the problem code for a guest, or "". Only the Proxmox HA
// manager says a guest should be running: a stopped guest is often stopped
// on purpose.
func guestProblem(g hub.Guest) Code {
	switch {
	case g.HAState == "error" || g.HAState == "fence":
		return CodeGuestHAError
	case g.HAState == "started" && g.Status != "running":
		return CodeGuestDown
	}
	return ""
}

func guestStale(now time.Time, g hub.Guest) bool {
	return now.Sub(time.UnixMilli(g.Updated)) > guestStaleAfter
}

// splitTags splits Proxmox's ";" separated tags.
func splitTags(s string) []string {
	return slices.DeleteFunc(strings.Split(s, ";"), func(t string) bool { return t == "" })
}
