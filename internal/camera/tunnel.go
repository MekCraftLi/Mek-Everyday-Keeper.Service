package camera

import "github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/sshtunnel"

// PersistentTunnel maintains a reusable SSH local port-forward to reach the
// camera on the home LAN (192.168.2.x) via SSH jump hosts (Mek-Host) when direct P2P is unavailable.
type PersistentTunnel struct {
	inner *sshtunnel.PersistentTunnel
}

func NewPersistentTunnel() *PersistentTunnel {
	return &PersistentTunnel{
		inner: sshtunnel.New(sshtunnel.Options{
			KeyDirs: []string{"/data/camera/ssh", "./data/camera/ssh", "/data/energy/ssh", "./data/energy/ssh"},
		}),
	}
}

func (t *PersistentTunnel) Close() {
	if t != nil && t.inner != nil {
		t.inner.Close()
	}
}

func (t *PersistentTunnel) LastTarget() (target, ip string, port int, alive bool) {
	if t == nil || t.inner == nil {
		return "", "", 0, false
	}
	return t.inner.LastTarget()
}

func (t *PersistentTunnel) Ensure(target, remoteIP string, remotePort, connectTimeout int) (string, int, error) {
	return t.inner.Ensure(target, remoteIP, remotePort, connectTimeout)
}
