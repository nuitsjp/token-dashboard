package settings

type HubAddress struct {
	Address string `json:"address"`
	Adapter string `json:"adapter"`
	Virtual bool   `json:"virtual"`
}
type HubAccess struct {
	Addresses []HubAddress `json:"addresses"`
	State     string       `json:"state"`
	Broader   bool         `json:"broader"`
}

func (s *Service) HubAccess(apply bool) HubAccess {
	if s.InvitePreview {
		return HubAccess{State: "Allowed", Addresses: []HubAddress{
			{"http://home-pc:17321", "Hostname", false},
			{"http://192.0.2.2:17321", "Ethernet", false},
			{"http://100.64.0.1:17321", "Tailscale", false},
			{"http://[2001:db8::2]:17321", "Ethernet", false},
			{"http://172.20.0.1:17321", "vEthernet (WSL)", true},
		}}
	}
	return HubAccess{State: "Unavailable"}
}

func (s *Service) TestConnection(address, send, read string) string {
	if s.InvitePreview {
		return "Connected"
	}
	return "Connection failed"
}
