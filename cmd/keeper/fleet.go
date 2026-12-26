package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/client"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fleet"
)

// loadDefaultTokenFromEnvFile reads KEEPER_AUTH_TOKEN from /srv/mek/config/keeper.env
// when the environment variable is unset so `keeper` / `mekctl` works ergonomically in any shell.
func loadDefaultTokenFromEnvFile() string {
	candidates := []string{
		"/srv/mek/config/keeper.env",
		filepath.Join(os.Getenv("HOME"), "workspace/projects/mek-everyday-keeper/src/service/deploy/.env"),
	}
	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			if strings.TrimSpace(k) == "KEEPER_AUTH_TOKEN" {
				_ = f.Close()
				return strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
		_ = f.Close()
	}
	return ""
}

func cmdFleet(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper fleet overview|nodes|services|domains|projects|toolchains|discovery|manifest|audit|watchdog|probe|sync-node|sync-domains|service|logs|net")
	}
	switch args[0] {
	case "overview", "nodes", "services", "domains", "projects", "toolchains", "discovery", "watchdog":
		fs := flag.NewFlagSet("fleet "+args[0], flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/fleet/"+args[0], nil, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "manifest":
		fs := flag.NewFlagSet("fleet manifest", flag.ContinueOnError)
		render := fs.Bool("render", false, "regenerate MANIFEST.md")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		method := http.MethodGet
		path := "/api/v1/fleet/manifest"
		if *render {
			method = http.MethodPost
			path = "/api/v1/fleet/manifest/render"
		}
		data, _, err := cli.DoJSON(ctx, method, path, nil, nil)
		if err != nil {
			return err
		}
		if *asJSON {
			return printResponse(stdout, data, true)
		}
		var out struct {
			Markdown string `json:"markdown"`
		}
		if json.Unmarshal(data, &out) == nil && out.Markdown != "" {
			_, _ = io.WriteString(stdout, out.Markdown)
			return nil
		}
		return printResponse(stdout, data, false)

	case "audit":
		fs := flag.NewFlagSet("fleet audit", flag.ContinueOnError)
		limit := fs.Int("limit", 30, "max events")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{"limit": {strconv.Itoa(*limit)}}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/fleet/audit", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "probe":
		if len(args) < 2 {
			return errors.New("usage: keeper fleet probe <node_id> [--json]")
		}
		nodeID := args[1]
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/fleet/nodes/"+url.PathEscape(nodeID)+"/probe", nil, map[string]any{})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "sync-node":
		if len(args) < 2 {
			return errors.New("usage: keeper fleet sync-node <node_id>")
		}
		nodeID := args[1]
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/fleet/nodes/"+url.PathEscape(nodeID)+"/sync", nil, map[string]any{})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "sync-domains":
		fs := flag.NewFlagSet("fleet sync-domains", flag.ContinueOnError)
		apply := fs.Bool("apply", false, "apply changes to hosts, SSH config, no-proxy and routers")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/fleet/domains/sync", nil, map[string]any{"apply": *apply})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "service":
		fs := flag.NewFlagSet("fleet service", flag.ContinueOnError)
		confirm := fs.Bool("confirm", false, "confirm stopping a protected service")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		pos := fs.Args()
		if len(pos) < 2 {
			return errors.New("usage: keeper fleet service <id> <start|stop|restart> [--confirm]")
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/fleet/services/"+url.PathEscape(pos[0])+"/action", nil, map[string]any{
			"action":  pos[1],
			"confirm": *confirm,
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "logs":
		fs := flag.NewFlagSet("fleet logs", flag.ContinueOnError)
		lines := fs.Int("lines", 80, "tail lines")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if len(fs.Args()) < 1 {
			return errors.New("usage: keeper fleet logs <service_id> [--lines 80]")
		}
		q := url.Values{"lines": {strconv.Itoa(*lines)}}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/fleet/services/"+url.PathEscape(fs.Args()[0])+"/logs", q, nil)
		if err != nil {
			return err
		}
		var out struct {
			Logs string `json:"logs"`
		}
		if json.Unmarshal(data, &out) == nil {
			_, _ = io.WriteString(stdout, out.Logs)
			if !strings.HasSuffix(out.Logs, "\n") {
				_, _ = io.WriteString(stdout, "\n")
			}
			return nil
		}
		return printResponse(stdout, data, true)

	case "net":
		if len(args) < 2 {
			return errors.New("usage: keeper fleet net <status|probe|pin|unpin> [link_id]")
		}
		linkID := ""
		if len(args) >= 3 {
			linkID = args[2]
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/fleet/net/control", nil, map[string]any{
			"action":  args[1],
			"link_id": linkID,
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	default:
		return fmt.Errorf("unknown fleet subcommand %q", args[0])
	}
}

func cmdStorage(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper storage overview|list|put|get|backup|hygiene ...")
	}
	switch args[0] {
	case "overview":
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/storage/overview", nil, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "list":
		fs := flag.NewFlagSet("storage list", flag.ContinueOnError)
		tier := fs.Int("tier", 0, "storage tier (0=SSD, 1=NAS, 2=BaiduPCS)")
		ns := fs.String("ns", "", "namespace")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *ns == "" && len(fs.Args()) > 0 {
			*ns = fs.Args()[0]
		}
		q := url.Values{
			"tier":      {strconv.Itoa(*tier)},
			"namespace": {*ns},
		}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/storage/list", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "put":
		fs := flag.NewFlagSet("storage put", flag.ContinueOnError)
		tier := fs.Int("tier", 1, "storage tier (0=SSD, 1=NAS, 2=BaiduPCS)")
		ns := fs.String("ns", "", "namespace (required)")
		name := fs.String("name", "", "remote object name (defaults to basename of source file)")
		verify := fs.Bool("verify", true, "verify SHA256 after upload")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *ns == "" || len(fs.Args()) < 1 {
			return errors.New("usage: keeper storage put --tier <0|1|2> --ns <namespace> [--name <name>] <local_file>")
		}
		absPath, err := filepath.Abs(fs.Args()[0])
		if err != nil {
			return err
		}
		objName := *name
		if objName == "" {
			objName = filepath.Base(absPath)
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/storage/put", nil, map[string]any{
			"tier":          *tier,
			"namespace":     *ns,
			"name":          objName,
			"source_path":   absPath,
			"verify_sha256": *verify,
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "get", "fetch":
		fs := flag.NewFlagSet("storage get", flag.ContinueOnError)
		tier := fs.Int("tier", 1, "storage tier (0=SSD, 1=NAS, 2=BaiduPCS)")
		ns := fs.String("ns", "", "namespace (required)")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		pos := fs.Args()
		if *ns == "" || len(pos) < 2 {
			return errors.New("usage: keeper storage get --tier <0|1|2> --ns <namespace> <object_name> <dest_path>")
		}
		absDest, err := filepath.Abs(pos[1])
		if err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/storage/fetch", nil, map[string]any{
			"tier":      *tier,
			"namespace": *ns,
			"name":      pos[0],
			"dest_path": absDest,
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "backup":
		jobID := "hub-control-plane"
		if len(args) >= 2 {
			jobID = args[1]
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/storage/backup", nil, map[string]any{"job_id": jobID})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	case "hygiene":
		fs := flag.NewFlagSet("storage hygiene", flag.ContinueOnError)
		apply := fs.Bool("apply", false, "execute safe podman dangling image prune")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/storage/hygiene", nil, map[string]any{"dry_run": !*apply})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, true)

	default:
		return fmt.Errorf("unknown storage subcommand %q", args[0])
	}
}

func loadToolchainsWithFallback(ctx context.Context, cli *client.Client) ([]fleet.ToolchainSpec, error) {
	if cli != nil {
		if data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/fleet/toolchains", nil, nil); err == nil {
			var tf fleet.ToolchainsFile
			if json.Unmarshal(data, &tf) == nil && len(tf.Toolchains) > 0 {
				return tf.Toolchains, nil
			}
		}
	}
	// Offline fallback directly to /srv/mek/fleet/toolchains.toml so `mek-env` works even if server is down.
	fleetDir := envOr("KEEPER_FLEET_DIR", fleet.DefaultFleetDir)
	var tf fleet.ToolchainsFile
	if _, err := toml.DecodeFile(filepath.Join(fleetDir, "toolchains.toml"), &tf); err != nil {
		return nil, err
	}
	return tf.Toolchains, nil
}

func cmdEnv(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "list" {
		tcs, err := loadToolchainsWithFallback(ctx, cli)
		if err != nil {
			return err
		}
		for _, tc := range tcs {
			fmt.Fprintf(stdout, "%-22s %-14s %-32s %s\n", tc.ID, tc.Category, tc.TargetArch, tc.Path)
		}
		return nil
	}
	switch args[0] {
	case "show", "shell", "use":
		if len(args) < 2 {
			return errors.New("usage: keeper env show|use <toolchain_id>")
		}
		tcs, err := loadToolchainsWithFallback(ctx, cli)
		if err != nil {
			return err
		}
		for _, tc := range tcs {
			if tc.ID == args[1] {
				if args[0] == "show" {
					return writePrettyJSON(stdout, tc)
				}
				if tc.BinDir != "" {
					fmt.Fprintf(stdout, "export PATH=%q:$PATH\n", tc.BinDir)
				}
				if tc.ActivateCmd != "" {
					fmt.Fprintf(stdout, "%s\n", tc.ActivateCmd)
				}
				if tc.RunPrefix != "" {
					fmt.Fprintf(stdout, "# container/prefix: %s\n", tc.RunPrefix)
				}
				return nil
			}
		}
		return fmt.Errorf("toolchain %q not found", args[1])

	case "run":
		if len(args) < 3 {
			return errors.New("usage: keeper env run <toolchain_id> -- <cmd...>")
		}
		tcID := args[1]
		cmdArgs := args[2:]
		if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
			cmdArgs = cmdArgs[1:]
		}
		if len(cmdArgs) == 0 {
			return errors.New("command is required after --")
		}
		tcs, err := loadToolchainsWithFallback(ctx, cli)
		if err != nil {
			return err
		}
		var target *fleet.ToolchainSpec
		for i := range tcs {
			if tcs[i].ID == tcID {
				target = &tcs[i]
				break
			}
		}
		if target == nil {
			return fmt.Errorf("toolchain %q not found", tcID)
		}
		if strings.HasPrefix(target.Path, "podman://") {
			img := strings.TrimPrefix(target.Path, "podman://")
			cwd, _ := os.Getwd()
			pArgs := append([]string{"run", "--rm", "-v", cwd + ":/work", "-w", "/work", img}, cmdArgs...)
			c := exec.CommandContext(ctx, "podman", pArgs...)
			c.Stdout = stdout
			c.Stderr = os.Stderr
			c.Stdin = os.Stdin
			return c.Run()
		}
		c := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
		env := os.Environ()
		if target.BinDir != "" {
			env = append(env, "PATH="+target.BinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		c.Env = env
		c.Stdout = stdout
		c.Stderr = os.Stderr
		c.Stdin = os.Stdin
		return c.Run()

	default:
		return fmt.Errorf("unknown env subcommand %q (use list|show|use|run)", args[0])
	}
}
