package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/api"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/archive"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/camera"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fleet"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/jm"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/local"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/pica"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
)

func main() {
	cfgPath := flag.String("config", "", "path to YAML configuration file")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := sqlite.Open(cfg.Storage.DBPath)
	if err != nil {
		log.Fatalf("open sqlite: %v", err)
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			log.Printf("close sqlite: %v", cerr)
		}
	}()

	assetStore, err := assets.NewStore(cfg.Storage.AssetsDir)
	if err != nil {
		log.Fatalf("init asset store: %v", err)
	}

	apiSrv := api.NewServer(cfg, db, assetStore)
	if cfg.Archive.Enabled {
		archiver, err := archive.NewManager(db, assetStore, cfg.Storage.ColdDir, time.Duration(cfg.Archive.TaskTimeoutSec)*time.Second)
		if err != nil {
			log.Fatalf("init archive manager: %v", err)
		}
		apiSrv.SetArchiver(archiver)
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	db.StartMaintenanceLoop(bgCtx, sqlite.DefaultMaintenancePolicy())
	energySvc := energy.NewService(db, cfg.Storage.EnergyDir)
	defer energySvc.Close()
	apiSrv.SetEnergyService(energySvc)
	energySvc.Start(bgCtx)

	cameraSvc := camera.NewService(db, assetStore, cfg.Storage.CameraDir)
	defer cameraSvc.Close()
	apiSrv.SetCameraService(cameraSvc)
	cameraSvc.Start(bgCtx)

	routersSvc := routers.NewService(db, cfg.Storage.RoutersDir)
	defer routersSvc.Close()
	apiSrv.SetRoutersService(routersSvc)

	var fleetSvc *fleet.Service
	if cfg.Fleet.Enabled {
		fCfg := fleet.Config{
			FleetDir:          cfg.Fleet.FleetDir,
			ManifestPath:      cfg.Fleet.ManifestPath,
			ContextJSONPath:   cfg.Fleet.ContextJSONPath,
			DataDir:           cfg.Fleet.DataDir,
			AuditLogPath:      cfg.Fleet.AuditLogPath,
			PollInterval:      time.Duration(cfg.Fleet.PollIntervalSec) * time.Second,
			SSHTimeout:        time.Duration(cfg.Fleet.SSHTimeoutSec) * time.Second,
			MekNetBin:         cfg.Fleet.MekNetBin,
			MekNetNoProxyPath: cfg.Fleet.MekNetNoProxyPath,
		}
		fleetSvc, err = fleet.NewService(fCfg, db, apiSrv.Bus())
		if err != nil {
			log.Fatalf("init fleet service: %v", err)
		}
		defer fleetSvc.Close()
		apiSrv.SetFleetService(fleetSvc)
		fleetSvc.Start(bgCtx)
		log.Printf("fleet spec maintainer & public services enabled (dir=%s, router polling unified)", cfg.Fleet.FleetDir)
	} else {
		routersSvc.Start(bgCtx)
	}

	if cfg.Manga.Enabled {
		clashSel := clashproxy.New(clashproxy.Config{
			SocketPath:       cfg.Manga.MihomoSocket,
			Group:            cfg.Manga.MihomoGroup,
			ProxyURL:         cfg.Manga.ProxyURL,
			FallbackProxyURL: cfg.Manga.FallbackProxyURL,
			ProbeInterval:    time.Duration(cfg.Manga.ProbeIntervalMin) * time.Minute,
		})
		mangaReg := manga.NewRegistry()
		mangaReg.Register(jm.New(cfg.Manga.DataDir, clashSel))
		mangaReg.Register(pica.New(cfg.Manga.DataDir, clashSel))
		mangaReg.Register(local.New(cfg.Manga.LocalDir))
		dlMgr := manga.NewDownloadManager(filepath.Join(cfg.Manga.DataDir, "library"), mangaReg)
		mangaSvc := manga.NewService(cfg.Manga.DataDir, clashSel, mangaReg, dlMgr, cfg.Manga.RecordDB)
		mangaSvc.Translator = manga.NewTitleTranslator(cfg.Manga)
		apiSrv.SetMangaService(mangaSvc)
		mangaSvc.Start(bgCtx)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("%s v%s listening on %s (db=%s)", version.ServiceName, version.Version, cfg.Server.Listen, cfg.Storage.DBPath)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down...", sig)
	case err := <-errCh:
		if err != nil {
			log.Fatalf("http server error: %v", err)
		}
	}

	bgCancel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
