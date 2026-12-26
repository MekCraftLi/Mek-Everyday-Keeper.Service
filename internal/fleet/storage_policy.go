package fleet

import (
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Gateway path/prefix policy & red-line guards
// ---------------------------------------------------------------------------

func gatewayFromAny(cfg any) StorageGateway {
	switch v := cfg.(type) {
	case StorageFile:
		return v.Gateway
	case *StorageFile:
		if v != nil {
			return v.Gateway
		}
	case StorageGateway:
		return v
	case *StorageGateway:
		if v != nil {
			return *v
		}
	}
	return StorageGateway{}
}

func cleanGatewayPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsRune(p, '\x00') || strings.Contains(p, "\\") {
		return "", false
	}
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	clean := pathpkg.Clean(p)
	if clean == "/" || clean == "." {
		return "", false
	}
	return clean, true
}

func tier1GatewayPrefix(gw StorageGateway) string {
	p := strings.TrimSpace(gw.AllowedTier1Prefix)
	if p == "" {
		p = "/mnt/nas/mek-archive"
	}
	return pathpkg.Clean(p)
}

func tier2GatewayPrefixes(gw StorageGateway) []string {
	if len(gw.AllowedTier2Prefixes) == 0 {
		return []string{"/MekInfra", "/MekEverydayKeeper"}
	}
	out := make([]string, 0, len(gw.AllowedTier2Prefixes))
	for _, p := range gw.AllowedTier2Prefixes {
		if c := pathpkg.Clean(strings.TrimSpace(p)); c != "" && strings.HasPrefix(c, "/") {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return []string{"/MekInfra", "/MekEverydayKeeper"}
	}
	return out
}

func pathWithinPrefix(p, prefix string) bool {
	p = pathpkg.Clean(p)
	prefix = pathpkg.Clean(prefix)
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func pathWithinAnyPrefix(p string, prefixes []string) bool {
	for _, pref := range prefixes {
		if pathWithinPrefix(p, pref) {
			return true
		}
	}
	return false
}

// checkAllowedTier1Path verifies p stays within allowed_tier1_prefix.
func checkAllowedTier1Path(storageCfg any, p string) error {
	gw := gatewayFromAny(storageCfg)
	prefix := tier1GatewayPrefix(gw)
	clean, ok := cleanGatewayPath(p)
	if !ok || !pathWithinPrefix(clean, prefix) {
		return fmt.Errorf("%w: tier1 path %q outside allowed prefix %q", ErrForbidden, p, prefix)
	}
	return nil
}

// checkAllowedTier2Path verifies p stays within allowed_tier2_prefixes.
func checkAllowedTier2Path(storageCfg any, p string) error {
	gw := gatewayFromAny(storageCfg)
	prefixes := tier2GatewayPrefixes(gw)
	clean, ok := cleanGatewayPath(p)
	if !ok || !pathWithinAnyPrefix(clean, prefixes) {
		return fmt.Errorf("%w: tier2 path %q outside allowed prefixes %s", ErrForbidden, p, strings.Join(prefixes, ", "))
	}
	return nil
}

func tier1AllowedPrefix(st StorageFile) string {
	return tier1GatewayPrefix(st.Gateway)
}

func tier2AllowedPrefixes(st StorageFile) []string {
	return tier2GatewayPrefixes(st.Gateway)
}

func findTier(st StorageFile, tier int) (StorageTier, bool) {
	for _, t := range st.Tiers {
		if t.Tier == tier {
			return t, true
		}
	}
	return StorageTier{}, false
}

func (s *Service) tier0Root(st StorageFile) string {
	if root := strings.TrimSpace(st.Gateway.Tier0Root); root != "" {
		return root
	}
	if strings.TrimSpace(s.cfg.DataDir) != "" {
		return filepath.Join(filepath.Dir(s.cfg.DataDir), "storage")
	}
	return "/srv/mek/data/storage"
}

func tier1NamespaceRoot(st StorageFile) string {
	if root := strings.TrimSpace(st.Gateway.Tier1NSRoot); root != "" {
		return root
	}
	return pathpkg.Join(tier1AllowedPrefix(st), "namespaces")
}

func tier2NamespaceRoot(st StorageFile) string {
	if root := strings.TrimSpace(st.Gateway.Tier2NSRoot); root != "" {
		return root
	}
	if t, ok := findTier(st, 2); ok && strings.TrimSpace(t.BaseDir) != "" {
		return pathpkg.Join(t.BaseDir, "namespaces")
	}
	return "/MekInfra/namespaces"
}

func (s *Service) tier2Tool(st StorageFile) (string, StorageTier) {
	t, _ := findTier(st, 2)
	tool := strings.TrimSpace(t.ToolBin)
	if tool == "" {
		tool = "/home/mekli/.local/bin/BaiduPCS-Go"
	}
	return tool, t
}

func (s *Service) tempWorkDir(prefix string) (string, error) {
	if strings.TrimSpace(s.cfg.DataDir) != "" {
		if err := os.MkdirAll(s.cfg.DataDir, 0o755); err == nil {
			if d, err := os.MkdirTemp(s.cfg.DataDir, prefix); err == nil {
				return d, nil
			}
		}
	}
	return os.MkdirTemp("", prefix)
}
