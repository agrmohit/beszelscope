package hub

import "testing"

// Rows from Beszel's own tables (internal/hub/systems/system_test.go at
// v0.22.0), plus edge cases.
func TestContainerState(t *testing.T) {
	tests := []struct {
		status string
		want   ContainerState
	}{
		{"", ContainerRunning}, // older agents send running containers without a status
		{"Up 2 hours", ContainerRunning},
		{"Up Less than a second", ContainerRunning},
		{"Up 3 days (healthy)", ContainerRunning},
		{"Up 2 days (Paused)", ContainerStopped},
		{"Created", ContainerStopped},
		{"Removing", ContainerStopped},
		{"Exited (0) 2 hours ago", ContainerStopped},
		{"Exited (143) 2 hours ago", ContainerStopped}, // SIGTERM from docker stop
		{"Exited (137) 2 hours ago", ContainerCrashed}, // SIGKILL, usually OOM
		{"Exited (1) 2 hours ago", ContainerCrashed},
		{"Exited (255) Less than a second ago", ContainerCrashed},
		{"Exited (1430) 2 hours ago", ContainerCrashed}, // 143 is a whole code, not a prefix
		{"Exited (", ContainerStopped},                  // no closing bracket: no code to judge
		{"Restarting (1) 5 seconds ago", ContainerCrashed},
		{"Dead", ContainerCrashed},
		{"up 2 hours", ContainerStopped}, // Docker capitalises; Beszel matches case
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			t.Parallel()
			if got := (Container{Status: tt.status}).State(); got != tt.want {
				t.Errorf("State() of %q = %q, want %q", tt.status, got, tt.want)
			}
		})
	}
}
