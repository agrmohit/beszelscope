package mcptools

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/hub"
	"github.com/agrmohit/beszelscope/internal/report"
)

// Sent to the model as the tool description; rewording changes behaviour.
const fleetDescription = "Health of every server monitored by the Beszel hub, one compact row per server. " +
	"Each row has status, Beszel tags, CPU %, memory %, the fullest disk %, the hottest temperature sensor, load per CPU thread, " +
	"network bytes per second, uptime, agent version and how old the data is. " +
	"It also lists problems: down, paused or pending servers, stale data, failed systemd units, " +
	"unhealthy, crashed or vanished containers, Proxmox guests in an HA error or that HA wants running but are not, SMART and storage-pool faults, packet errors on a network interface in the last sample, packet loss on network monitors in the last hour, " +
	"expiring certificates and pending security updates. Each problem names the system_detail section that explains it. " +
	`Use it for questions about the whole fleet, like "how are my servers" or "is anything wrong"; ` +
	"for one named server, call system_detail directly. " +
	"Values are the latest 60 s poll; for trends use metric_history."

type fleetIn struct {
	Systems      []string `json:"systems,omitempty" jsonschema:"Servers to include, by name or ID; omit for all. Names are case-insensitive and a unique prefix works; an unknown or ambiguous name returns an error listing the valid ones."`
	Tags         []string `json:"tags,omitempty" jsonschema:"Keep servers with any of these Beszel tags, ignoring case; with systems, a server must match both. An unknown tag returns an error listing the known ones."`
	ProblemsOnly bool     `json:"problems_only,omitempty" jsonschema:"Return only servers with problems. The counts block (total, up, down, with problems) still covers every server that systems and tags keep."`
}

const maxFleetSystems = 20

func addFleet(s *mcp.Server, t *tools) {
	in := inputSchema[fleetIn]("fleet_status")
	array(in.Properties["systems"], 0, maxFleetSystems)
	array(in.Properties["tags"], 0, maxTags)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "fleet_status",
		Description: fleetDescription,
		InputSchema: in,
		Annotations: readOnly,
	}, instrument(t, "fleet_status", t.fleet))
}

func (t *tools) fleet(ctx context.Context, req *mcp.CallToolRequest, in fleetIn) (*mcp.CallToolResult, report.FleetResult, error) {
	now := t.d.Now()
	systems, ask, err := t.systems(ctx, req)
	if ask != nil || err != nil {
		return ask, report.FleetResult{}, err
	}
	picked, ask, err := pickSystems(req, systems, in.Systems, in.Tags)
	if ask != nil || err != nil {
		return ask, report.FleetResult{}, err
	}

	input := report.FleetInput{
		Now: now, HubVersion: t.d.HubVersion, TokenExpiresAt: t.d.TokenExpiresAt, Systems: picked,
		RecentContainers: map[string]report.Read[[]hub.ContainerStats]{}, LastSeen: map[string]report.Read[time.Time]{},
		LatestStats: map[string]report.Read[*hub.SystemStats]{},
	}
	var fe fetcher
	read(ctx, &fe, &input.Services, t.d.Hub.Services)
	read(ctx, &fe, &input.Containers, t.d.Hub.Containers)
	read(ctx, &fe, &input.Smart, t.d.Hub.SmartDevices)
	read(ctx, &fe, &input.Pools, t.d.Hub.ZfsPools)
	read(ctx, &fe, &input.Monitors, t.d.Hub.Monitors)
	read(ctx, &fe, &input.Guests, t.d.Hub.Guests)
	for _, s := range picked {
		if s.Status != hub.StatusUp {
			t.readLastSeen(ctx, &fe, &input, s)
			continue
		}
		readKey(ctx, &fe, input.RecentContainers, s.ID, func(ctx context.Context) ([]hub.ContainerStats, error) {
			return t.d.Hub.ContainerStats(ctx, s.ID, hub.Stat10m, now.Add(-time.Hour), time.Time{})
		})
		readKey(ctx, &fe, input.LatestStats, s.ID, func(ctx context.Context) (*hub.SystemStats, error) { return t.latest(ctx, s.ID, now) })
	}
	fe.wait()
	return nil, report.Fleet(input, report.FleetOptions{ProblemsOnly: in.ProblemsOnly}), nil
}
