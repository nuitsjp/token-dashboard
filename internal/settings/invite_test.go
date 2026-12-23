package settings

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubwire"
)

func TestInviteTargetsAndSecrets(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s := newTestSettingsService(t)
	if view, err := s.Get(); err != nil || view.Roles.FirewallProfiles != 2 {
		t.Fatal("private must be the default", err)
	}
	roles := &RolesSave{HubEnabled: true, HubListen: "0.0.0.0:17321", HubIngestToken: "send&+", HubReadToken: "read=?", FirewallProfiles: 3}
	if _, err := s.Save(SaveRequest{Source: "Local", Roles: roles}); err != nil {
		t.Fatal(err)
	}
	s.Firewall = func(port uint16, profiles int, apply bool) (string, bool) {
		if port != 17321 || profiles != 3 || apply {
			t.Fatal("unexpected firewall write or target")
		}
		return "Allowed", true
	}
	a := s.HubAccess(false)
	if len(a.Addresses) == 0 || a.Addresses[0].Adapter != "Hostname" || !a.Broader || a.State != "Allowed" {
		t.Fatal("missing hostname or firewall status")
	}
	for _, v := range a.Addresses[1:] {
		u, err := url.Parse(v.Address)
		if err != nil || !net.ParseIP(u.Hostname()).IsGlobalUnicast() || v.Adapter == "" {
			t.Fatal("invalid network address")
		}
		fixed := hubinvite.Addresses(u.Host)
		if len(fixed) == 0 {
			t.Fatal("missing fixed address")
		}
		for _, target := range fixed {
			if target.Address != v.Address {
				t.Fatal("unbound address offered")
			}
		}
	}
	for _, listen := range []string{"localhost:17321", "127.0.0.1:1234", "[::1]:17321", "169.254.1.1:17321", "[fe80::1]:1234", "0.0.0.0:0"} {
		if len(hubinvite.Addresses(listen)) != 0 {
			t.Errorf("unexpected invitation for %s", listen)
		}
	}
	var text string
	s.WriteClipboard = func(value string) bool { text = value; return true }
	if err := s.CopyConnectionString(true, "http://other.invalid:17321", true); err == nil || text != "" {
		t.Fatal("unlisted destination accepted")
	}
	for _, display := range []bool{true, false} {
		addr := a.Addresses[len(a.Addresses)-1].Address
		if err := s.CopyConnectionString(true, addr, display); err != nil {
			t.Fatal(err)
		}
		fields, err := url.ParseQuery(strings.TrimPrefix(text, "td:"))
		if err != nil || !strings.HasPrefix(text, "td:") || fields.Get("hub") != addr || fields.Get("send") != roles.HubIngestToken || fields.Has("read") != display || display && fields.Get("read") != roles.HubReadToken {
			t.Fatal("wrong connection string")
		}
	}
	roles.FirewallProfiles = 0
	roles.HubEnabled = false
	if _, err := s.Save(SaveRequest{Source: "Local", Roles: roles}); err != nil {
		t.Fatal(err)
	}
	if port, p, err := FirewallTarget(s); err != nil || port != 0 || p != 0 {
		t.Fatal("firewall removal target not persisted")
	}
}

func TestConnectionProbe(t *testing.T) {
	s := newTestSettingsService(t)
	before, err := s.Get()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ send, read, want string }{
		{"bad", "", "Authentication failed"}, {"ok", "", "Connected"}, {"ok", "wrong", "Insufficient permissions"}, {"ok", "read", "Connected"}, {"redirect", "", "Connection failed"},
	} {
		t.Run(tc.send+tc.read, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != hubwire.Path || r.Header.Get(hubwire.IngestHeader) != "Bearer "+tc.send || (r.Header.Get(hubwire.ReadHeader) != "") != (tc.read != "") {
					t.Error("unexpected headers or redirect")
					w.WriteHeader(400)
					return
				}
				switch tc.send {
				case "bad":
					w.WriteHeader(http.StatusUnauthorized)
					return
				case "redirect":
					http.Redirect(w, r, "/elsewhere", http.StatusFound)
					return
				}
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer c.CloseNow()
				if err := hubwire.Write(r.Context(), c, hubwire.Ready, "", hubwire.Permissions{Send: true, Read: r.Header.Get(hubwire.ReadHeader) == "Bearer read"}); err != nil {
					t.Error(err)
					return
				}
				if _, _, err := c.Read(r.Context()); err == nil {
					t.Error("probe sent a message")
				}
			}))
			defer server.Close()
			if got := s.TestConnection(server.URL, tc.send, tc.read); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
	if after, err := s.Get(); err != nil || after.Generation != before.Generation {
		t.Fatal("probe changed settings")
	}
}
