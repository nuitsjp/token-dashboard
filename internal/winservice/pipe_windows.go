package winservice

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func (l Local) pipe() string {
	return `\\.\pipe\` + l.Name()
}

// ListenPipe rejects remote clients. The protected DACL also excludes other
// accounts on the same machine, including users of other desktop sessions.
func (l Local) Listen() (net.Listener, error) {
	return winio.ListenPipe(l.pipe(), &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;" + serviceSID + ")(A;;0x12008b;;;" + l.sid.String() + ")",
	})
}

// Dial authenticates the server before exposing the connection to callers.
// A process that bound the pipe while the service was stopped must not be
// able to collect settings or tokens from the desktop.
func (l Local) Dial(ctx context.Context) (net.Conn, error) {
	conn, err := winio.DialPipeAccess(ctx, l.pipe(), windows.FILE_GENERIC_READ|windows.FILE_WRITE_DATA)
	if err != nil {
		return nil, err
	}
	if err := l.checkServer(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func (l Local) checkServer(conn net.Conn) error {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return errors.New("cannot inspect the service pipe")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(pipe.Fd()), &pid); err != nil {
		return fmt.Errorf("identify service pipe owner: %w", err)
	}
	status, err := l.Status()
	if err != nil {
		return err
	}
	if !status.Registered || status.State != svc.Running || pid == 0 || status.ProcessId != pid {
		return errors.New("the pipe does not belong to the running Token Dashboard service")
	}
	return nil
}
