package fleet

import (
	"context"
	"testing"

	"token-monitor-turzx/internal/hubinvite"
)

func TestRemoteClipboardOnInteractiveSide(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const address = "http://home:17321"
	worker := NewWorker("1.0.0", nil)
	Attach(worker, t.Context(), Config{HubID: "home", Dir: t.TempDir(),
		GetConfig: func() (RemoteConfigView, error) { return RemoteConfigView{HubEnabled: true}, nil },
		SetConfig: func(RemoteConfigSave) (RemoteConfigView, func(), error) { return RemoteConfigView{}, nil, nil },
		Invite: func(addr string, display bool) (string, error) {
			return hubinvite.Invite("home:17321", addr, "secret+send", "secret&read", display)
		},
	})
	ui := NewService(nil, "1.0.0", nil)
	Route(ui, func(ctx context.Context, req Request) (Reply, error) { return Dispatch(ctx, worker, req) })
	var got string
	ui.WriteClipboard = func(s string) bool { got = s; return true }
	for _, display := range []bool{false, true} {
		if err := ui.CopyRemoteConnectionString(t.Context(), "hub:home", "", address, display); err != nil {
			t.Fatal(err)
		}
		want := "td:hub=http%3A%2F%2Fhome%3A17321&send=secret%2Bsend"
		if display {
			want += "&read=secret%26read"
		}
		if got != want {
			t.Fatal("incorrect clipboard payload")
		}
	}
}
