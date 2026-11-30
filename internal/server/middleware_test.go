package server

import "testing"

func TestRedactTokenPaths_InviteRoutes(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/v1/invites/test-token", "/v1/invites/[redacted]"},
		{"/v1/invites/test-token/claim", "/v1/invites/[redacted]"},
		{"/admin/invite/test-token", "/admin/invite/[redacted]"},
		{"/v1/invites", "/v1/invites"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := redactTokenPaths(tc.path); got != tc.want {
				t.Errorf("redactTokenPaths(%q) = %q; want %q", tc.path, got, tc.want)
			}
		})
	}
}
