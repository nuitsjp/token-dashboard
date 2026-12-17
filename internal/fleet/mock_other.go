//go:build !server

package fleet

import "context"

type remoteConfigMock struct{}

func newRemoteConfigMock() *remoteConfigMock { return nil }

func (*remoteConfigMock) status() RemoteConfigStatus { return RemoteConfigStatus{} }
func (*remoteConfigMock) get(string, string) (RemoteConfigView, error) {
	return RemoteConfigView{}, nil
}
func (*remoteConfigMock) save(RemoteConfigSave) (RemoteConfigView, error) {
	return RemoteConfigView{}, nil
}

var _ context.Context
