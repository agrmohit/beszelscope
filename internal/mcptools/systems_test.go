package mcptools

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/hub"
)

func TestPickSystems(t *testing.T) {
	systems := []hub.System{
		{ID: "aaaaaaaaaaaaaa1", Name: "web", Tags: []string{"prod"}},
		{ID: "aaaaaaaaaaaaaa2", Name: "db", Tags: []string{"Prod", "data"}},
		{ID: "aaaaaaaaaaaaaa3", Name: "nas", Tags: []string{"home"}},
		{ID: "aaaaaaaaaaaaaa4", Name: "old"},
	}
	tests := []struct {
		name string
		refs []string
		tags []string
		want string // names joined by a space, or "error: " and the message
	}{
		{name: "neither means all", want: "web db nas old"},
		{name: "tags only", tags: []string{"prod"}, want: "web db"},
		{name: "names only", refs: []string{"nas", "web"}, want: "nas web"},
		{name: "names and tags must both match, name order kept", refs: []string{"db", "nas", "web"}, tags: []string{"PROD"}, want: "db web"},
		{name: "names and tags matching nothing", refs: []string{"nas", "old"}, tags: []string{"data"}, want: "error: no server matches both systems and tags; the named servers' tags: nas: home; old: none"},
		{name: "unknown tag lists every tag, not just the named systems'", refs: []string{"nas"}, tags: []string{"x"}, want: `error: no system has tag "x"; known tags: data, home, prod`},
		{name: "unknown name before tags are checked", refs: []string{"mail"}, tags: []string{"x"}, want: `error: no system "mail"; known: db, nas, old, web`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			all := slices.Clone(systems)
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
			picked, ask, err := pickSystems(req, all, tt.refs, tt.tags)
			if ask != nil {
				t.Fatalf("unexpected question %+v", ask)
			}
			got := "error: " + fmt.Sprint(err)
			if err == nil {
				names := make([]string, len(picked))
				for i, s := range picked {
					names[i] = s.Name
				}
				got = strings.Join(names, " ")
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if !reflect.DeepEqual(all, systems) {
				t.Errorf("the hub's system list was changed: %+v", all)
			}
		})
	}
}

// TestResolveAll covers name selection without ambiguity; asking the user
// is TestAmbiguousNameElicitation.
func TestResolveAll(t *testing.T) {
	systems := []hub.System{
		{ID: "aaaaaaaaaaaaaa1", Name: "web", Status: hub.StatusUp},
		{ID: "aaaaaaaaaaaaaa2", Name: "db", Status: "down"},
		{ID: "aaaaaaaaaaaaaa3", Name: "old", Status: "paused"},
	}
	tests := []struct {
		name    string
		refs    []string
		want    []string // system names, in order
		wantErr string
	}{
		{name: "no refs means all", want: []string{"web", "db", "old"}},
		{name: "empty refs means all", refs: []string{}, want: []string{"web", "db", "old"}},
		{name: "named systems ignore case", refs: []string{"WEB", "db"}, want: []string{"web", "db"}},
		{name: "request order kept", refs: []string{"old", "web"}, want: []string{"old", "web"}},
		{name: "name and ID of one system counted once", refs: []string{"web", "aaaaaaaaaaaaaa1"}, want: []string{"web"}},
		{name: "same name twice counted once", refs: []string{"db", "db"}, want: []string{"db"}},
		{name: "unknown name", refs: []string{"mail"}, wantErr: `"mail"`},
		{name: "unknown name after a known one", refs: []string{"web", "mail"}, wantErr: `"mail"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
			picked, ask, err := resolveAll(req, systems, tt.refs)
			if ask != nil {
				t.Fatalf("unexpected question %+v", ask)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %s", err, tt.wantErr)
				}
				return
			}
			var got []string
			for _, s := range picked {
				got = append(got, s.Name)
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q (err %v), want %q", got, err, tt.want)
			}
		})
	}
}
