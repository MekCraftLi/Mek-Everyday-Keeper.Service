package fleet

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var fqdnPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,62}$`)

// ListNodes returns all node specs merged with live probe state.
func (s *Service) ListNodes(ctx context.Context) ([]NodeLive, error) {
	return s.ListNodesLive(ctx)
}

// GetNodeSpec loads one node specification.
func (s *Service) GetNodeSpec(ctx context.Context, id string) (NodeSpec, error) {
	return s.store.GetNode(ctx, id)
}

// DiscoveredDevices returns the last discovered-device snapshot.
func (s *Service) DiscoveredDevices() []DiscoveredDevice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]DiscoveredDevice(nil), s.lastDiscovery...)
}

func (s *Service) finalizeMutation(eventType, action, target, detail string) error {
	s.store.gitAutoCommit(action + ": " + target)
	if _, err := s.store.RenderManifest(); err != nil {
		s.store.RecordAudit("keeper", action, target, false, "render manifest: "+err.Error())
		return err
	}
	s.store.RecordAudit("keeper", action, target, true, detail)
	s.publish(eventType, map[string]any{
		"action": action,
		"target": target,
		"detail": detail,
		"ts":     time.Now().UTC().UnixMilli(),
	})
	return nil
}

func (s *Service) mutationFailure(action, target string, err error) {
	s.store.RecordAudit("keeper", action, target, false, err.Error())
}

// SaveNode validates, persists, commits, re-renders manifests and publishes.
func (s *Service) SaveNode(ctx context.Context, n NodeSpec) error {
	if err := ValidateNode(n); err != nil {
		s.mutationFailure("node.save", n.ID, err)
		return err
	}
	if err := s.store.SaveNode(ctx, n); err != nil {
		s.mutationFailure("node.save", n.ID, err)
		return err
	}
	s.mu.Lock()
	if live, ok := s.nodes[n.ID]; ok && live != nil {
		live.Spec = n
	} else {
		l := initialNodeLive(n)
		s.nodes[n.ID] = &l
	}
	if n.Watchdog != nil && n.Watchdog.Enabled {
		devID := n.Watchdog.KeeperDeviceID
		if devID == "" {
			devID = n.Access.KeeperDeviceID
		}
		if devID == "" {
			devID = n.ID
		}
		if _, exists := s.watchdog[n.ID]; !exists {
			s.watchdog[n.ID] = &WatchdogState{
				NodeID:       n.ID,
				DeviceID:     devID,
				TaskName:     n.Watchdog.TaskName,
				Enabled:      true,
				StaleSeconds: n.Watchdog.StaleSeconds,
				Status:       "pending",
			}
		}
	}
	s.mu.Unlock()
	return s.finalizeMutation("fleet.node", "node.save", n.ID, "updated node spec")
}

// CreateNode creates a new node spec, failing if it already exists.
func (s *Service) CreateNode(ctx context.Context, n NodeSpec) error {
	if _, err := s.store.GetNode(ctx, n.ID); err == nil {
		verr := fmt.Errorf("%w: node %s already exists", ErrInvalid, n.ID)
		s.mutationFailure("node.create", n.ID, verr)
		return verr
	}
	return s.SaveNode(ctx, n)
}

// UpdateNode updates an existing node spec.
func (s *Service) UpdateNode(ctx context.Context, n NodeSpec) error {
	return s.SaveNode(ctx, n)
}

// DeleteNodeByID removes a node spec, protecting hub/local nodes.
func (s *Service) DeleteNodeByID(ctx context.Context, id string) error {
	existing, err := s.store.GetNode(ctx, id)
	if err != nil {
		return err
	}
	if existing.Role == "hub" || existing.Management == "local" || id == "station" {
		verr := fmt.Errorf("%w: cannot delete active hub node %q", ErrForbidden, id)
		s.mutationFailure("node.delete", id, verr)
		return verr
	}
	if err := s.store.DeleteNode(ctx, id); err != nil {
		s.mutationFailure("node.delete", id, err)
		return err
	}
	s.mu.Lock()
	delete(s.nodes, id)
	delete(s.prev, id)
	delete(s.failures, id)
	delete(s.watchdog, id)
	s.mu.Unlock()
	return s.finalizeMutation("fleet.node", "node.delete", id, "deleted node spec")
}

// SaveService upserts a service registry entry.
func (s *Service) SaveService(ctx context.Context, svc ServiceSpec) error {
	if !idPattern.MatchString(svc.ID) {
		err := fmt.Errorf("%w: service id %q is invalid", ErrInvalid, svc.ID)
		s.mutationFailure("service.save", svc.ID, err)
		return err
	}
	file, err := s.store.LoadServices(ctx)
	if err != nil {
		return err
	}
	replaced := false
	for i := range file.Services {
		if file.Services[i].ID == svc.ID {
			file.Services[i] = svc
			replaced = true
			break
		}
	}
	if !replaced {
		file.Services = append(file.Services, svc)
	}
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveServices(ctx, file); err != nil {
		s.mutationFailure("service.save", svc.ID, err)
		return err
	}
	return s.finalizeMutation("fleet.service", "service.save", svc.ID, "updated service registry entry")
}

// DeleteService removes a service registry entry (keeper protected).
func (s *Service) DeleteService(ctx context.Context, id string) error {
	if id == "keeper" {
		err := fmt.Errorf("%w: service keeper cannot be removed from the registry", ErrForbidden)
		s.mutationFailure("service.delete", id, err)
		return err
	}
	file, err := s.store.LoadServices(ctx)
	if err != nil {
		return err
	}
	idx := -1
	for i := range file.Services {
		if file.Services[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: service %s", ErrNotFound, id)
	}
	file.Services = append(file.Services[:idx], file.Services[idx+1:]...)
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveServices(ctx, file); err != nil {
		s.mutationFailure("service.delete", id, err)
		return err
	}
	return s.finalizeMutation("fleet.service", "service.delete", id, "removed service registry entry")
}

// ListDomains loads domains.toml.
func (s *Service) ListDomains(ctx context.Context) (DomainsFile, error) {
	return s.store.LoadDomains(ctx)
}

// UpsertDomain creates or replaces a .mek domain record.
func (s *Service) UpsertDomain(ctx context.Context, rec DomainRecord) error {
	rec.FQDN = strings.ToLower(strings.TrimSpace(rec.FQDN))
	rec.Target = strings.TrimSpace(rec.Target)
	if rec.FQDN == "" || rec.Target == "" {
		err := fmt.Errorf("%w: fqdn and target are required", ErrInvalid)
		s.mutationFailure("domain.upsert", rec.FQDN, err)
		return err
	}
	file, err := s.store.LoadDomains(ctx)
	if err != nil {
		return err
	}
	tld := strings.TrimPrefix(strings.TrimSpace(file.TLD), ".")
	if tld == "" {
		tld = "mek"
	}
	if !strings.HasSuffix(rec.FQDN, "."+tld) {
		rec.FQDN = rec.FQDN + "." + tld
	}
	if !fqdnPattern.MatchString(rec.FQDN) {
		err := fmt.Errorf("%w: invalid fqdn %q", ErrInvalid, rec.FQDN)
		s.mutationFailure("domain.upsert", rec.FQDN, err)
		return err
	}
	if rec.Kind == "" {
		rec.Kind = "node"
	}
	replaced := false
	for i := range file.Records {
		if strings.EqualFold(file.Records[i].FQDN, rec.FQDN) {
			file.Records[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		file.Records = append(file.Records, rec)
	}
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveDomains(ctx, file); err != nil {
		s.mutationFailure("domain.upsert", rec.FQDN, err)
		return err
	}
	return s.finalizeMutation("fleet.domain", "domain.upsert", rec.FQDN, "target="+rec.Target)
}

// DeleteDomain removes a domain record (core domains protected).
func (s *Service) DeleteDomain(ctx context.Context, fqdn string) error {
	fqdn = strings.ToLower(strings.TrimSpace(fqdn))
	switch fqdn {
	case "station.mek", "host.mek", "fleet.mek":
		err := fmt.Errorf("%w: protected core domain %q cannot be deleted", ErrForbidden, fqdn)
		s.mutationFailure("domain.delete", fqdn, err)
		return err
	}
	file, err := s.store.LoadDomains(ctx)
	if err != nil {
		return err
	}
	idx := -1
	for i := range file.Records {
		if strings.EqualFold(file.Records[i].FQDN, fqdn) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: domain %s", ErrNotFound, fqdn)
	}
	file.Records = append(file.Records[:idx], file.Records[idx+1:]...)
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveDomains(ctx, file); err != nil {
		s.mutationFailure("domain.delete", fqdn, err)
		return err
	}
	return s.finalizeMutation("fleet.domain", "domain.delete", fqdn, "removed domain record")
}

// ListToolchains loads toolchains.toml.
func (s *Service) ListToolchains(ctx context.Context) (ToolchainsFile, error) {
	return s.store.LoadToolchains(ctx)
}

// SaveToolchain upserts a toolchain entry.
func (s *Service) SaveToolchain(ctx context.Context, tc ToolchainSpec) error {
	if !idPattern.MatchString(tc.ID) {
		err := fmt.Errorf("%w: toolchain id %q is invalid", ErrInvalid, tc.ID)
		s.mutationFailure("toolchain.save", tc.ID, err)
		return err
	}
	file, err := s.store.LoadToolchains(ctx)
	if err != nil {
		return err
	}
	replaced := false
	for i := range file.Toolchains {
		if file.Toolchains[i].ID == tc.ID {
			file.Toolchains[i] = tc
			replaced = true
			break
		}
	}
	if !replaced {
		file.Toolchains = append(file.Toolchains, tc)
	}
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveToolchains(ctx, file); err != nil {
		s.mutationFailure("toolchain.save", tc.ID, err)
		return err
	}
	return s.finalizeMutation("fleet.toolchain", "toolchain.save", tc.ID, "updated toolchain entry")
}

// DeleteToolchain removes a toolchain entry.
func (s *Service) DeleteToolchain(ctx context.Context, id string) error {
	file, err := s.store.LoadToolchains(ctx)
	if err != nil {
		return err
	}
	idx := -1
	for i := range file.Toolchains {
		if file.Toolchains[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: toolchain %s", ErrNotFound, id)
	}
	file.Toolchains = append(file.Toolchains[:idx], file.Toolchains[idx+1:]...)
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveToolchains(ctx, file); err != nil {
		s.mutationFailure("toolchain.delete", id, err)
		return err
	}
	return s.finalizeMutation("fleet.toolchain", "toolchain.delete", id, "removed toolchain entry")
}

// ListProjects loads projects.toml.
func (s *Service) ListProjects(ctx context.Context) (ProjectsFile, error) {
	return s.store.LoadProjects(ctx)
}

// SaveProject upserts a cross-device project entry.
func (s *Service) SaveProject(ctx context.Context, p ProjectSpec) error {
	if !idPattern.MatchString(p.ID) {
		err := fmt.Errorf("%w: project id %q is invalid", ErrInvalid, p.ID)
		s.mutationFailure("project.save", p.ID, err)
		return err
	}
	if p.StorageNamespace != "" {
		if err := ValidateNamespace(p.StorageNamespace); err != nil {
			s.mutationFailure("project.save", p.ID, err)
			return err
		}
	}
	file, err := s.store.LoadProjects(ctx)
	if err != nil {
		return err
	}
	replaced := false
	for i := range file.Projects {
		if file.Projects[i].ID == p.ID {
			file.Projects[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		file.Projects = append(file.Projects, p)
	}
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveProjects(ctx, file); err != nil {
		s.mutationFailure("project.save", p.ID, err)
		return err
	}
	return s.finalizeMutation("fleet.project", "project.save", p.ID, "updated project entry")
}

// DeleteProject removes a project entry.
func (s *Service) DeleteProject(ctx context.Context, id string) error {
	file, err := s.store.LoadProjects(ctx)
	if err != nil {
		return err
	}
	idx := -1
	for i := range file.Projects {
		if file.Projects[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("%w: project %s", ErrNotFound, id)
	}
	file.Projects = append(file.Projects[:idx], file.Projects[idx+1:]...)
	file.UpdatedAt = time.Now().UTC().Format("2006-01-02")
	if err := s.store.SaveProjects(ctx, file); err != nil {
		s.mutationFailure("project.delete", id, err)
		return err
	}
	return s.finalizeMutation("fleet.project", "project.delete", id, "removed project entry")
}
