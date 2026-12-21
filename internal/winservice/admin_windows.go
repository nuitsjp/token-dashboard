package winservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// The parent starts one elevated copy of itself for the duration of a change.
// The parent checks the returned process ID. The child checks the parent image
// and uses its token, even if a different administrator approved the UAC prompt.
type Admin struct {
	conn net.Conn
	in   *json.Decoder
}

type command struct{ Action, Argument string }
type result struct {
	Error    string
	Canceled bool
}

const adminPipe = `\\.\pipe\TokenDashboard-admin-`

func (l Local) Elevate() (*Admin, error) {
	id := rand.Text()
	ln, err := winio.ListenPipe(adminPipe+id, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;BA)(A;;GA;;;" + l.sid.String() + ")",
	})
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	process, err := runAs(id)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(process)
	child, err := windows.GetProcessId(process)
	if err != nil {
		return nil, err
	}
	timeout := time.AfterFunc(20*time.Second, func() { ln.Close() })
	defer timeout.Stop()
	conn, err := ln.Accept()
	if err != nil {
		return nil, fmt.Errorf("connect to administrator process: %w", err)
	}
	var pid uint32
	fd, ok := conn.(interface{ Fd() uintptr })
	if !ok || windows.GetNamedPipeClientProcessId(windows.Handle(fd.Fd()), &pid) != nil || pid != child {
		conn.Close()
		return nil, errors.New("unexpected administrator process")
	}
	return &Admin{conn: conn, in: json.NewDecoder(conn)}, nil
}

func (a *Admin) Close() error { return a.conn.Close() }

func (a *Admin) call(action, argument string) error {
	if err := json.NewEncoder(a.conn).Encode(command{action, argument}); err != nil {
		return err
	}
	var reply result
	if err := a.in.Decode(&reply); err != nil {
		return fmt.Errorf("administrator process disconnected: %w", err)
	}
	if reply.Canceled {
		return windows.ERROR_CANCELLED
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}

func (a *Admin) Register(dir string) error { return a.call("register", dir) }
func (a *Admin) Start() error              { return a.call("start", "") }
func (a *Admin) EnableAutoStart() error    { return a.call("auto", "") }
func (a *Admin) Stop() error               { return a.call("stop", "") }
func (a *Admin) Remove() error             { return a.call("remove", "") }
func (a *Admin) Update() error             { return a.call("update", "") }

type shellExecuteInfo struct {
	size, mask            uint32
	parent                windows.HWND
	verb, file, args, dir *uint16
	show                  int32
	instance              windows.Handle
	idList                uintptr
	class                 *uint16
	key                   windows.Handle
	hotKey                uint32
	icon, process         windows.Handle
}

func runAs(id string) (windows.Handle, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE also requires a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(1) {
		return 0, err
	}
	defer windows.CoUninitialize()
	const keepProcess, waitForLaunch, noErrorDialog = 0x40, 0x100, 0x400
	info := shellExecuteInfo{
		mask: keepProcess | waitForLaunch | noErrorDialog,
		verb: windows.StringToUTF16Ptr("runas"), file: windows.StringToUTF16Ptr(exe),
		args: windows.StringToUTF16Ptr("--service-admin " + id), show: windows.SW_SHOWNORMAL,
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, err
	}
	return info.process, nil
}

func parentAccount(conn net.Conn) (Local, error) {
	var pid uint32
	fd, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return Local{}, windows.ERROR_ACCESS_DENIED
	}
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(fd.Fd()), &pid); err != nil {
		return Local{}, err
	}
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Local{}, err
	}
	defer windows.CloseHandle(parent)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(parent, 0, &buf[0], &n); err != nil {
		return Local{}, err
	}
	exe, err := os.Executable()
	if err != nil || !strings.EqualFold(exe, windows.UTF16ToString(buf[:n])) {
		return Local{}, windows.ERROR_ACCESS_DENIED
	}
	var token windows.Token
	if err := windows.OpenProcessToken(parent, windows.TOKEN_QUERY, &token); err != nil {
		return Local{}, err
	}
	defer token.Close()
	return forToken(token)
}

func ServeAdmin(id, toolHash string) error {
	if !windows.GetCurrentProcessToken().IsElevated() || len(id) != 26 || strings.ContainsAny(id, `\/`) {
		return windows.ERROR_ACCESS_DENIED
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, adminPipe+id)
	if err != nil {
		return err
	}
	defer conn.Close()
	local, err := parentAccount(conn)
	if err != nil {
		return err
	}
	in := json.NewDecoder(io.LimitReader(conn, 128<<10))
	out := json.NewEncoder(conn)
	for {
		var req command
		if err := in.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE) {
				return nil
			}
			return err
		}
		err := local.execute(req, toolHash)
		var r result
		if err != nil {
			r.Error = err.Error()
			r.Canceled = errors.Is(err, windows.ERROR_CANCELLED)
		}
		if err := out.Encode(r); err != nil {
			return err
		}
	}
}

func (l Local) execute(req command, toolHash string) error {
	ctx := context.Background()
	switch req.Action {
	case "firewall":
		var target firewallRequest
		if err := json.Unmarshal([]byte(req.Argument), &target); err != nil {
			return err
		}
		_, err := l.firewall(target, true)
		return err
	case "register":
		return l.install(req.Argument, toolHash)
	case "start":
		return l.Start(ctx)
	case "auto":
		return l.EnableAutoStart()
	case "stop":
		return l.Stop(ctx)
	case "remove":
		if err := l.Unregister(ctx); err != nil {
			return err
		}
		return l.removeFiles()
	case "update":
		return l.update(ctx, toolHash)
	default:
		return windows.ERROR_INVALID_PARAMETER
	}
}
