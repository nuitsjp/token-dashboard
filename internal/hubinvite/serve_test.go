package hubinvite

import (
	"encoding/json"
	"net"
	"slices"
	"testing"
)

func TestServeURLsOnlyMatchingHTTPSRoot(t *testing.T) {
	var cfg serveConfig
	if err := json.Unmarshal([]byte(`{
	"TCP":{"443":{"HTTPS":true},"9443":{"HTTPS":true},"80":{"HTTP":true}},
	"Web":{
	"home.example.ts.net:9443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:17321/"}}},
	"other.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:17322"}}},
	"remote.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://192.168.0.2:17321"}}},
	"path.example.ts.net:443":{"Handlers":{"/sub":{"Proxy":"17321"}}},
	"plain.example.ts.net:80":{"Handlers":{"/":{"Proxy":"127.0.0.1:17321"}}},
	"hidden@name:443":{"Handlers":{"/":{"Proxy":"17321"}}}
	},
	"Foreground":{"session":{"TCP":{"443":{"HTTPS":true}},"Web":{"home.example.ts.net:443":{"Handlers":{"/":{"Proxy":"localhost:17321"}}}}}}
	}`), &cfg); err != nil {
		t.Fatal(err)
	}
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 17321}
	urls := cfg.urls(addr)
	slices.Sort(urls)
	if !slices.Equal(urls, []string{"https://home.example.ts.net", "https://home.example.ts.net:9443"}) {
		t.Fatalf("unexpected URLs %v", urls)
	}
}

func TestProxyMustMatchListener(t *testing.T) {
	for _, tc := range []struct {
		listen, proxy string
		want          bool
	}{
		{"127.0.0.1:17321", "17321", true},
		{"[::1]:17321", "http://[::1]:17321", true},
		{"127.0.0.2:17321", "localhost:17321", false},
		{"0.0.0.0:17321", "http://127.0.0.1:17321", true},
		{"0.0.0.0:17321", "http://[::1]:17321", false},
		{"0.0.0.0:17321", "http://0.0.0.0:17321", false},
		{"127.0.0.1:17321", "http://user@127.0.0.1:17321", false},
		{"127.0.0.1:17321", "http://127.0.0.1:17321/other", false},
	} {
		addr, err := net.ResolveTCPAddr("tcp", tc.listen)
		if err != nil {
			t.Fatal(err)
		}
		if matchesProxy(tc.proxy, addr) != tc.want {
			t.Errorf("listen %s, proxy %s, want %t", tc.listen, tc.proxy, tc.want)
		}
	}
}

func TestServeCandidates(t *testing.T) {
	detect := func(*net.TCPAddr) ([]string, error) { return []string{"https://dashboard.example"}, nil }
	want := HubAddress{"https://dashboard.example", "Tailscale Serve", false}
	if got := addresses("127.0.0.1:17321", detect); !slices.Equal(got, []HubAddress{want}) {
		t.Fatal(got)
	}
	if got := addresses("127.0.0.1:17321", func(*net.TCPAddr) ([]string, error) { return nil, nil }); len(got) != 0 {
		t.Fatal(got)
	}
	got := addresses(":17321", detect)
	if len(got) < 2 || got[0].Adapter != "Hostname" || got[1] != want {
		t.Fatal(got)
	}
	virtual := false
	for _, a := range got {
		if virtual && !a.Virtual {
			t.Fatal(got)
		}
		virtual = a.Virtual
	}
}
