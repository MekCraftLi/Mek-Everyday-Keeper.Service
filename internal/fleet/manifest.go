package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type resolvedDomain struct {
	Record     DomainRecord
	ResolvedIP string
	Dynamic    bool
}

func resolveDomainRecords(d DomainsFile) []resolvedDomain {
	hubIP := strings.TrimSpace(d.HubIP)
	out := make([]resolvedDomain, 0, len(d.Records))
	for _, r := range d.Records {
		target := strings.TrimSpace(r.Target)
		rd := resolvedDomain{Record: r}
		switch {
		case target == "@hub":
			rd.ResolvedIP = hubIP
		case strings.HasPrefix(target, "dynamic:"):
			rd.Dynamic = true
		default:
			rd.ResolvedIP = target
		}
		out = append(out, rd)
	}
	return out
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.TrimSpace(s)
	if s == "" {
		return "-"
	}
	return s
}

func formatBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func joinNonEmpty(sep string, items ...string) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it) != "" {
			out = append(out, it)
		}
	}
	return strings.Join(out, sep)
}

func nodeAddress(n NodeSpec) string {
	ips := make([]string, 0, 2)
	if n.Access.IP != "" {
		ips = append(ips, n.Access.IP)
	}
	if n.Access.StaticTargetIP != "" && n.Access.StaticTargetIP != n.Access.IP {
		ips = append(ips, "static="+n.Access.StaticTargetIP)
	}
	addr := strings.Join(ips, " / ")
	if len(n.Access.AltIPs) > 0 {
		addr += " (alt: " + strings.Join(n.Access.AltIPs, ", ") + ")"
	}
	return addr
}

func nodeHardwareSummary(n NodeSpec) string {
	c := n.Constraints
	parts := []string{}
	if c.RAMTotalMB > 0 {
		parts = append(parts, fmt.Sprintf("RAM %d MiB", c.RAMTotalMB))
	}
	if c.RAMServiceBudgetMB > 0 {
		parts = append(parts, fmt.Sprintf("budget %d MiB", c.RAMServiceBudgetMB))
	}
	if c.DiskWarnPct > 0 {
		parts = append(parts, fmt.Sprintf("disk warn %.0f%%", c.DiskWarnPct))
	}
	if c.SwapWarnPct > 0 {
		parts = append(parts, fmt.Sprintf("swap warn %.0f%%", c.SwapWarnPct))
	}
	if c.FlashRO {
		parts = append(parts, "flash_ro=true")
	}
	if c.ForbidFlashLogging {
		parts = append(parts, "forbid_flash_logging=true")
	}
	if c.PersistRoot != "" {
		parts = append(parts, "persist="+c.PersistRoot)
	}
	if c.VolatileRoot != "" {
		parts = append(parts, "volatile="+c.VolatileRoot)
	}
	if c.GPU != "" {
		parts = append(parts, "GPU: "+c.GPU)
	}
	return strings.Join(parts, "; ")
}

func nodePathsSummary(n NodeSpec) string {
	p := n.Paths
	parts := []string{}
	if p.MekRoot != "" {
		parts = append(parts, "root="+p.MekRoot)
	}
	if p.EtcDir != "" {
		parts = append(parts, "etc="+p.EtcDir)
	}
	if p.BinDir != "" {
		parts = append(parts, "bin="+p.BinDir)
	}
	if p.DataDir != "" {
		parts = append(parts, "data="+p.DataDir)
	}
	if p.LogDir != "" {
		parts = append(parts, "log="+p.LogDir)
	}
	if p.Workspace != "" {
		parts = append(parts, "workspace="+p.Workspace)
	}
	return strings.Join(parts, ", ")
}

func renderManifestMarkdown(nodes []NodeSpec, services ServicesFile, domains DomainsFile, storage StorageFile, toolchains ToolchainsFile, projects ProjectsFile, now time.Time) string {
	var b strings.Builder
	stamp := now.UTC().Format(time.RFC3339)

	b.WriteString("# MEK 全局环境、设备与三级存储说明书\n\n")
	fmt.Fprintf(&b, "> **自动生成时间**：`%s`  \n", stamp)
	b.WriteString("> **单一真源（SSOT）**：`/srv/mek/fleet/*.toml` 与 `nodes/*.toml`（由 MEK `keeper-server` 内置 `internal/fleet` 自动汇编，供人类与 AI Agent 直接理解全网环境。）\n\n")
	b.WriteString("---\n\n")

	// Hub section
	b.WriteString("## 一、中心节点（Hub）\n\n")
	hub := NodeSpec{}
	for _, n := range nodes {
		if n.Role == "hub" || n.ID == "station" {
			hub = n
			break
		}
	}
	if hub.ID != "" {
		fmt.Fprintf(&b, "- **节点**：`%s` — %s（%s）\n", hub.ID, hub.Name, hub.Domain)
		fmt.Fprintf(&b, "- **地址**：`%s`（备选：%s）\n", hub.Access.IP, strings.Join(hub.Access.AltIPs, ", "))
		fmt.Fprintf(&b, "- **系统**：`%s` · `%s` · init=`%s`\n", hub.Arch, hub.OS, hub.InitSystem)
		fmt.Fprintf(&b, "- **语义根**：`%s`（etc=`%s`, bin=`%s`, data=`%s`, log=`%s`）\n", hub.Paths.MekRoot, hub.Paths.EtcDir, hub.Paths.BinDir, hub.Paths.DataDir, hub.Paths.LogDir)
		fmt.Fprintf(&b, "- **MEK 中心服务**：`http://keeper.mek:8780`（宿主原生静态二进制 `/srv/mek/bin/keeper-server`，统一承担生活/家居业务 + 全网规范维护 + 三层存储网关 + 域名同步 + 跨机自愈 + 统一 MCP）\n")
		if hub.Notes.Summary != "" {
			fmt.Fprintf(&b, "- **说明**：%s\n", hub.Notes.Summary)
		}
	} else {
		b.WriteString("- 未在 `nodes/` 中声明 hub 节点（`role = \"hub\"`）。\n")
	}
	if domains.HubIP != "" {
		fmt.Fprintf(&b, "- **域名 Hub IP**：`%s`（`.%s` 语义域，服务别名统一解析至 `@hub`）\n", domains.HubIP, strings.TrimPrefix(domains.TLD, "."))
	}
	b.WriteString("\n")

	// Absolute red lines
	b.WriteString("## 二、绝对红线（Absolute Red Lines）\n\n")
	b.WriteString("1. **只读外部节点**：`management = \"passive\"` / `touch = \"never\"` 的节点（如 `lab3090`、摄像头）仅作单向档案记录，严禁自动轮询、SSH 探针下发或任何修改操作。\n")
	b.WriteString("2. **Flash 保护**：`forbid_flash_logging = true` 的 edge-tiny 设备严禁向 Flash/JFFS2/UBIFS 高频写日志、SQLite 或监控时序数据；`log_dir` 必须位于 `/tmp` 或 `/var/volatile`。\n")
	b.WriteString("3. **服务自保**：`keeper` 自身禁止 `stop`（只允许 `restart`）；`always-on` 或 `allow_stop = false` 的服务默认禁止停止，必须显式 `confirm=true`。\n")
	b.WriteString("4. **存储边界**：Tier 1 写入严格限定在 `allowed_tier1_prefix` 下；Tier 2 仅允许 `allowed_tier2_prefixes` 前缀，绝不触碰网盘个人目录；容器清理只允许 `podman image prune -f`，严禁 `-a`。\n")
	b.WriteString("5. **路由器底线**：`r2-mr3000d` 严禁修改 `mtd10(kernela)` / `mtd12(rootfsa)`；`/data` JFFS2 禁止高频写入；扩展服务总内存受 `ram_service_budget_mb` 约束。\n")
	if storage.Policy.FlashProtectionRule != "" {
		fmt.Fprintf(&b, "\n> **Flash 保护规范**：%s\n", storage.Policy.FlashProtectionRule)
	}
	b.WriteString("\n---\n\n")

	// Nodes table
	b.WriteString("## 三、全网设备清单（Nodes）\n\n")
	b.WriteString("| ID | 名称 | 域名 | 角色 / 分级 | 管控模式 | 架构 / 系统 | 地址 | 路径 | 硬件约束 | 说明与红线 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, n := range nodes {
		notes := joinNonEmpty(" ", n.Notes.Summary, n.Notes.Maintenance, n.Notes.Rollback)
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s / `%s` | `%s` / `%s` | `%s` · %s | `%s` | %s | %s | %s |\n",
			mdCell(n.ID), mdCell(n.Name), mdCell(n.Domain), mdCell(n.Role), mdCell(n.Tier),
			mdCell(n.Management), mdCell(n.Touch), mdCell(n.Arch), mdCell(n.OS),
			mdCell(nodeAddress(n)), mdCell(nodePathsSummary(n)), mdCell(nodeHardwareSummary(n)), mdCell(notes))
	}
	b.WriteString("\n> **安全红线**：凡标记为 `passive / never` 的外部节点，中心节点仅单向记录档案，严禁自动轮询、探针下发或任何修改操作。\n\n---\n\n")

	// Services
	b.WriteString("## 四、多节点服务注册表（Services）\n\n")
	b.WriteString("| ID | 名称 | 节点 | 生命周期 | 运行时 | 单元 / 容器 | 端口 | 可停止 | Web 入口 | 说明 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, svc := range services.Services {
		units := strings.Join(svc.Units, ", ")
		if len(svc.Containers) > 0 {
			units = joinNonEmpty(", ", units, fmt.Sprintf("containers:%d", len(svc.Containers)))
		}
		if svc.ProcessMatch != "" {
			units = joinNonEmpty(", ", units, "proc:"+svc.ProcessMatch)
		}
		ports := make([]string, 0, len(svc.Ports))
		for _, p := range svc.Ports {
			ports = append(ports, fmt.Sprintf("%d", p))
		}
		canStop := "true"
		if svc.ID == "keeper" {
			canStop = "restart-only"
		} else if svc.AllowStop != nil && !*svc.AllowStop {
			canStop = "confirm-required"
		} else if svc.Lifecycle == "always-on" {
			canStop = "confirm-required"
		}
		web := svc.WebURL
		if web == "" && len(svc.Ports) > 0 {
			web = fmt.Sprintf("port %v", svc.Ports)
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | `%s` | %s | %s | %s | %s | %s |\n",
			mdCell(svc.ID), mdCell(svc.Name), mdCell(svc.NodeID), mdCell(svc.Lifecycle),
			mdCell(svc.Runtime), mdCell(units), mdCell(strings.Join(ports, ",")), canStop,
			mdCell(web), mdCell(svc.Notes))
	}
	b.WriteString("\n---\n\n")

	// Domains
	b.WriteString("## 五、`.mek` 语义域名注册表（Domains）\n\n")
	fmt.Fprintf(&b, "Hub IP：`%s` · TLD：`.%s` · 同步目标：本机 `/etc/hosts`、`~/.ssh/config.d/mek-fleet.conf`、`/opt/mek-net/config/no-proxy.sh`、`r0-openwrt8` 与 `r2-mr3000d` dnsmasq。\n\n", domains.HubIP, strings.TrimPrefix(domains.TLD, "."))
	b.WriteString("| FQDN | 目标 / 解析结果 | 类型 | 关联 | 端口 | 同步路由器 | 说明 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, rd := range resolveDomainRecords(domains) {
		target := rd.Record.Target
		if rd.Record.Target == "@hub" {
			target = fmt.Sprintf("@hub → %s", rd.ResolvedIP)
		} else if rd.Dynamic {
			target = rd.Record.Target + " (由 mek-net 维护，同步跳过)"
		}
		if rd.Record.FallbackIP != "" {
			target += " (fallback " + rd.Record.FallbackIP + ")"
		}
		rel := joinNonEmpty(" / ", rd.Record.NodeID, rd.Record.ServiceID)
		port := ""
		if rd.Record.Port > 0 {
			port = fmt.Sprintf("%d", rd.Record.Port)
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s | %s | %s | %s |\n",
			mdCell(rd.Record.FQDN), mdCell(target), mdCell(rd.Record.Kind), mdCell(rel),
			mdCell(port), formatBool(rd.Record.SyncRoutersEnabled()), mdCell(rd.Record.Notes))
	}
	b.WriteString("\n---\n\n")

	// Storage gateway
	b.WriteString("## 六、三级公共存储网关（Storage Gateway）\n\n")
	if storage.Policy.PortabilityContract != "" {
		fmt.Fprintf(&b, "- **移植契约**：%s\n", storage.Policy.PortabilityContract)
	}
	if storage.Gateway.AllowedTier1Prefix != "" {
		fmt.Fprintf(&b, "- **Tier 1 允许前缀**：`%s` · **Tier 2 允许前缀**：%s · **默认 SHA256 校验**：%s\n",
			storage.Gateway.AllowedTier1Prefix, strings.Join(storage.Gateway.AllowedTier2Prefixes, ", "), formatBool(storage.Gateway.DefaultVerifySHA256))
	}
	b.WriteString("\n| 层级 | ID | 名称 | 载体节点 | 基础路径 | 接入方式 | 容量提示 (GB) | 定位与保留策略 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, t := range storage.Tiers {
		fmt.Fprintf(&b, "| **Tier %d** | `%s` | %s | `%s` | `%s` | `%s` | %.0f | %s |\n",
			t.Tier, mdCell(t.ID), mdCell(t.Name), mdCell(t.NodeID), mdCell(t.BaseDir),
			mdCell(t.AccessMethod), t.CapacityHintGB, mdCell(joinNonEmpty(" ", t.Purpose, t.Retention)))
	}
	if len(storage.BackupJobs) > 0 {
		b.WriteString("\n### 自动化备份任务矩阵\n\n")
		b.WriteString("| Job ID | 名称 | 计划 | 源 | 目标 | 保留天数 | SHA256 |\n")
		b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
		for _, job := range storage.BackupJobs {
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s | %s | %d | %s |\n",
				mdCell(job.ID), mdCell(job.Name), mdCell(job.Schedule),
				mdCell(strings.Join(job.Sources, ", ")), mdCell(strings.Join(job.Targets, ", ")),
				job.RetentionDays, formatBool(job.VerifySHA256))
		}
	}
	b.WriteString("\n### `keeper storage` 用法示例\n\n```sh\n")
	b.WriteString("keeper storage overview\n")
	b.WriteString("keeper storage list --tier 0 --namespace keeper\n")
	b.WriteString("keeper storage put --tier 1 --namespace keeper --name snapshot.tar.gz --file ./snapshot.tar.gz\n")
	b.WriteString("keeper storage fetch --tier 1 --namespace keeper --name snapshot.tar.gz --out ./snapshot.tar.gz\n")
	b.WriteString("keeper storage backup run hub-control-plane\n")
	b.WriteString("keeper storage hygiene --dry-run\n")
	b.WriteString("```\n\n---\n\n")

	// Toolchains
	b.WriteString("## 七、跨架构工具链（Toolchains）\n\n")
	b.WriteString("| ID | 名称 | 类别 | 目标架构 | 路径 / bin_dir | 验证命令 | 说明 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, tc := range toolchains.Toolchains {
		paths := joinNonEmpty(" / ", tc.Path, tc.BinDir, tc.ExtraPath)
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s | `%s` | `%s` | %s |\n",
			mdCell(tc.ID), mdCell(tc.Name), mdCell(tc.Category), mdCell(tc.TargetArch),
			mdCell(paths), mdCell(tc.VerifyCmd), mdCell(tc.Notes))
	}
	b.WriteString("\n### `keeper env` 用法示例\n\n```sh\n")
	b.WriteString("keeper env list\n")
	b.WriteString("keeper env show go-host\n")
	b.WriteString("keeper env verify arm-gnu-hf\n")
	b.WriteString("keeper env exec aarch64-musl -- go build ./...\n")
	b.WriteString("```\n\n---\n\n")

	// Projects
	b.WriteString("## 八、跨设备开发项目（Projects）\n\n")
	b.WriteString("| ID | 名称 | 类别 | 主节点 | 跨机路径 | 工具链 | 目标节点 | 关联服务 | 存储命名空间 | 说明 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, p := range projects.Projects {
		pathParts := make([]string, 0, len(p.Paths))
		for _, k := range sortedMapKeys(p.Paths) {
			pathParts = append(pathParts, k+"="+p.Paths[k])
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | %s | %s | %s | %s | `%s` | %s |\n",
			mdCell(p.ID), mdCell(p.Name), mdCell(p.Category), mdCell(p.PrimaryNode),
			mdCell(strings.Join(pathParts, "; ")), mdCell(strings.Join(p.Toolchains, ", ")),
			mdCell(strings.Join(p.TargetNodes, ", ")), mdCell(strings.Join(p.Services, ", ")),
			mdCell(p.StorageNamespace), mdCell(p.Notes))
	}
	b.WriteString("\n---\n\n")

	// Portability
	b.WriteString("## 九、可移植性契约（Portability Contract）\n\n")
	b.WriteString("- 所有有状态服务数据与编排配置统一收口于 `/srv/mek`（`fleet/`、`services/`、`data/`、`bin/`、`logs/`），禁止在 systemd unit 或配置中散落硬编码旧主机路径。\n")
	b.WriteString("- 服务逻辑别名在 `domains.toml` 中统一指向 `@hub`，更换中心节点时仅需修改 `hub_ip` 并同步域名即可整机迁移，客户端零改动。\n")
	b.WriteString("- 新中心节点迁移路径：从 Tier 1 NAS 内网 `rsync`/FastP2P 拉回 `/srv/mek` 快照与 `keeper.db`（整目录或在线 `.backup`），并以 Tier 2 百度网盘 `/MekInfra/hub-snapshots` 作为异地灾备。\n")
	b.WriteString("- 本文件与 `/srv/mek/fleet-context.json` 由 `keeper-server` 根据 `/srv/mek/fleet/*.toml` 自动生成，禁止手工修改。\n")

	return b.String()
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// simple insertion sort keeps output deterministic without importing sort
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// RenderManifest generates MANIFEST.md and fleet-context.json from the TOMLs.
func (s *Store) RenderManifest() (string, error) {
	ctx := context.Background()
	nodes, err := s.ListNodes(ctx)
	if err != nil {
		return "", err
	}
	services, err := s.LoadServices(ctx)
	if err != nil {
		return "", err
	}
	domains, err := s.LoadDomains(ctx)
	if err != nil {
		return "", err
	}
	storage, err := s.LoadStorage(ctx)
	if err != nil {
		return "", err
	}
	toolchains, err := s.LoadToolchains(ctx)
	if err != nil {
		return "", err
	}
	projects, err := s.LoadProjects(ctx)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	md := renderManifestMarkdown(nodes, services, domains, storage, toolchains, projects, now)
	if err := writeFileAtomic(s.cfg.ManifestPath, []byte(md), 0o644); err != nil {
		return "", err
	}

	// Compact machine-readable context JSON for AI Agents.
	resolved := make([]map[string]any, 0, len(domains.Records))
	for _, rd := range resolveDomainRecords(domains) {
		resolved = append(resolved, map[string]any{
			"fqdn":         rd.Record.FQDN,
			"target":       rd.Record.Target,
			"resolved_ip":  rd.ResolvedIP,
			"dynamic":      rd.Dynamic,
			"kind":         rd.Record.Kind,
			"node_id":      rd.Record.NodeID,
			"service_id":   rd.Record.ServiceID,
			"port":         rd.Record.Port,
			"sync_routers": rd.Record.SyncRoutersEnabled(),
		})
	}
	nodeSummaries := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		nodeSummaries = append(nodeSummaries, map[string]any{
			"id":                   n.ID,
			"name":                 n.Name,
			"domain":               n.Domain,
			"role":                 n.Role,
			"tier":                 n.Tier,
			"management":           n.Management,
			"touch":                n.Touch,
			"arch":                 n.Arch,
			"os":                   n.OS,
			"ip":                   n.Access.IP,
			"probe_mode":           n.Access.ProbeMode,
			"mek_root":             n.Paths.MekRoot,
			"etc_dir":              n.Paths.EtcDir,
			"log_dir":              n.Paths.LogDir,
			"ram_total_mb":         n.Constraints.RAMTotalMB,
			"forbid_flash_logging": n.Constraints.ForbidFlashLogging,
			"summary":              n.Notes.Summary,
		})
	}
	svcSummaries := make([]map[string]any, 0, len(services.Services))
	for _, svc := range services.Services {
		svcSummaries = append(svcSummaries, map[string]any{
			"id":            svc.ID,
			"name":          svc.Name,
			"node_id":       svc.NodeID,
			"lifecycle":     svc.Lifecycle,
			"runtime":       svc.Runtime,
			"ports":         svc.Ports,
			"web_url":       svc.WebURL,
			"backup_policy": svc.BackupPolicy,
		})
	}
	tierSummaries := make([]map[string]any, 0, len(storage.Tiers))
	for _, t := range storage.Tiers {
		tierSummaries = append(tierSummaries, map[string]any{
			"id":               t.ID,
			"tier":             t.Tier,
			"name":             t.Name,
			"node_id":          t.NodeID,
			"base_dir":         t.BaseDir,
			"access_method":    t.AccessMethod,
			"capacity_hint_gb": t.CapacityHintGB,
		})
	}
	projectSummaries := make([]map[string]any, 0, len(projects.Projects))
	for _, p := range projects.Projects {
		projectSummaries = append(projectSummaries, map[string]any{
			"id":                p.ID,
			"name":              p.Name,
			"category":          p.Category,
			"primary_node":      p.PrimaryNode,
			"paths":             p.Paths,
			"toolchains":        p.Toolchains,
			"target_nodes":      p.TargetNodes,
			"services":          p.Services,
			"storage_namespace": p.StorageNamespace,
		})
	}
	contextData := map[string]any{
		"generated_at": now.Format(time.RFC3339),
		"source_dir":   s.cfg.FleetDir,
		"hub": map[string]any{
			"ip":       domains.HubIP,
			"domain":   "keeper." + strings.TrimPrefix(domains.TLD, "."),
			"port":     8780,
			"mek_root": "/srv/mek",
			"manifest": s.cfg.ManifestPath,
		},
		"red_lines": []string{
			"passive/touch=never nodes (lab3090, cam-bk7252nl-01) are strictly read-only: never poll/probe/modify",
			"forbid_flash_logging nodes must log only to /tmp or /var/volatile; never write SQLite/metrics to flash",
			"keeper service can only be restarted, never stopped",
			"always-on or allow_stop=false services require explicit confirm=true to stop",
			"Tier1 NAS writes only under " + storage.Gateway.AllowedTier1Prefix,
			"Tier2 BaiduPCS writes only under " + strings.Join(storage.Gateway.AllowedTier2Prefixes, ", "),
			"r2-mr3000d mtd10/mtd12 must never be modified; podman image prune -f only (never -a)",
		},
		"nodes":    nodeSummaries,
		"services": svcSummaries,
		"domains":  resolved,
		"storage": map[string]any{
			"policy":      storage.Policy,
			"gateway":     storage.Gateway,
			"tiers":       tierSummaries,
			"backup_jobs": storage.BackupJobs,
		},
		"toolchains": toolchains.Toolchains,
		"projects":   projectSummaries,
	}
	raw, err := json.Marshal(contextData)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(s.cfg.ContextJSONPath, raw, 0o644); err != nil {
		return "", err
	}
	return md, nil
}

// RenderManifest delegates manifest generation to the store.
func (s *Service) RenderManifest() (string, error) {
	return s.store.RenderManifest()
}

// RenderNodeReadme builds a compact (<4KB) README-MEK.md for a managed node.
func RenderNodeReadme(n NodeSpec, hubIP string, domains DomainsFile, storage StorageFile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# MEK Node Guide — %s (`%s`)\n\n", n.Name, n.ID)
	fmt.Fprintf(&b, "> Auto-generated by MEK keeper-server from /srv/mek/fleet. DO NOT EDIT MANUALLY.\n\n")

	b.WriteString("## Node\n\n")
	fmt.Fprintf(&b, "- id: `%s` · role: `%s` · tier: `%s` · site: `%s`\n", n.ID, n.Role, n.Tier, n.Site)
	fmt.Fprintf(&b, "- hostname: `%s` · domain: `%s` · arch: `%s`\n", n.Hostname, n.Domain, n.Arch)
	fmt.Fprintf(&b, "- os: %s · init: `%s`\n", n.OS, n.InitSystem)
	fmt.Fprintf(&b, "- access: `%s` · management: `%s` · touch: `%s`\n", nodeAddress(n), n.Management, n.Touch)
	fmt.Fprintf(&b, "- paths: %s\n", nodePathsSummary(n))
	if hw := nodeHardwareSummary(n); hw != "" {
		fmt.Fprintf(&b, "- constraints: %s\n", hw)
	}
	if n.Notes.Summary != "" {
		fmt.Fprintf(&b, "- summary: %s\n", n.Notes.Summary)
	}
	if n.Notes.Maintenance != "" {
		fmt.Fprintf(&b, "- maintenance: %s\n", n.Notes.Maintenance)
	}
	b.WriteString("\n## Hub\n\n")
	fmt.Fprintf(&b, "- hub IP: `%s` · keeper: `http://keeper.mek:8780` (`http://%s:8780`)\n", hubIP, hubIP)
	b.WriteString("- SSOT: `/srv/mek/fleet` on hub; this file is synced to `" + n.Paths.EtcDir + "/README-MEK.md`.\n\n")

	b.WriteString("## Red Lines\n\n")
	if n.Constraints.ForbidFlashLogging {
		b.WriteString("- **FLASH PROTECTION**: never write high-frequency logs/SQLite/metrics to flash (/data, /overlay, UBI). Logs MUST go to /tmp (tmpfs).\n")
	}
	if n.Management == "passive" || n.Touch == "never" || n.Management == "push-only" {
		b.WriteString("- **READ-ONLY NODE**: passive/push-only node. Hub must never poll, deploy probes or modify it.\n")
	}
	b.WriteString("- Never stop the `keeper` service on hub (restart only); always-on services require confirm=true.\n")
	b.WriteString("- Storage: Tier 1 writes only under `" + storage.Gateway.AllowedTier1Prefix + "`; Tier 2 only under `" + strings.Join(storage.Gateway.AllowedTier2Prefixes, ", ") + "`. Container cleanup: `podman image prune -f` (never `-a`).\n")
	if n.Notes.Rollback != "" {
		fmt.Fprintf(&b, "- rollback: %s\n", n.Notes.Rollback)
	}
	b.WriteString("\n## .mek Domains (LAN DNS)\n\n")
	count := 0
	for _, rd := range resolveDomainRecords(domains) {
		if rd.Dynamic || rd.ResolvedIP == "" {
			continue
		}
		fmt.Fprintf(&b, "- `%s` -> `%s`\n", rd.Record.FQDN, rd.ResolvedIP)
		count++
		if count >= 24 {
			b.WriteString("- ... (see hub MANIFEST.md for the full list)\n")
			break
		}
	}
	b.WriteString("\n## Services declared on this node\n\n")
	if len(n.Capabilities.Services) == 0 {
		b.WriteString("- (none)\n")
	} else {
		for _, svc := range n.Capabilities.Services {
			fmt.Fprintf(&b, "- `%s`\n", svc)
		}
	}
	if n.Access.ProbePath != "" {
		fmt.Fprintf(&b, "\n## Probe\n\n- `%s` (POSIX sh, read-only, zero flash writes)\n", n.Access.ProbePath)
	}
	out := b.String()
	if len(out) > 4096 {
		cut := 4000
		for cut > 0 && (out[cut]&0xC0) == 0x80 {
			cut--
		}
		out = out[:cut] + "\n... (truncated to 4KB limit; see hub MANIFEST.md)\n"
	}
	return out
}
