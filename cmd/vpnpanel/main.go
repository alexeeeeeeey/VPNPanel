package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"vpnpanel/frontend"
	"vpnpanel/internal/access"
	"vpnpanel/internal/buildinfo"
	"vpnpanel/internal/cluster"
	"vpnpanel/internal/httpapi"
	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
	"vpnpanel/internal/update"
	"vpnpanel/internal/validation"
	"vpnpanel/internal/xray"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "recovery" {
		if err := cluster.RecoveryCLI(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	listen := flag.String("listen", "127.0.0.1:8090", "HTTP listen address (loopback only)")
	check := flag.Bool("check-install", false, "validate public URL and bind local listeners without opening SQLite")
	dbPath := flag.String("db", "data/panel.db", "SQLite database")
	web := flag.String("web", "", "external frontend directory (default: embedded frontend)")
	base := flag.String("base-path", "", "panel URL prefix")
	leaderPublic := flag.Bool("leader-public", false, "initialize the leader if standalone and print its Ed25519 public key")
	trust := flag.String("trust-leader", "", "trust this leader public key before joining")
	export := flag.String("connection-url", "", "print a connection code for this URL and exit")
	saveConnectionURL := flag.Bool("save-connection-url", false, "save the URL used to generate the connection code")
	nodeName := flag.String("node-name", "", "node name for the connection code")
	xrayBinary := flag.String("xray", "", "path to Xray executable for automatic configuration deployment")
	xrayAPI := flag.String("xray-api", "", "loopback Xray statistics API address")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(buildinfo.Version)
		return
	}
	prefix := strings.TrimRight(*base, "/")
	if prefix != "" && !validation.Path.MatchString(prefix) {
		log.Fatal("invalid base path")
	}
	if err := validateListeners(*listen, *xrayAPI); err != nil {
		log.Fatal(err)
	}
	if *check {
		if err := checkInstall(*export, prefix, *listen, *xrayAPI); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0700); err != nil {
		log.Fatal(err)
	}
	s, err := store.Open(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer s.DB.Close()
	identity, err := s.Identity()
	if err != nil {
		log.Fatal(err)
	}
	if *nodeName != "" {
		if err := s.SetNodeName(ctx, *nodeName); err != nil {
			log.Fatal(err)
		}
		identity.Name = *nodeName
	}
	if *leaderPublic || *trust != "" || *export != "" {
		if *leaderPublic && (*trust != "" || *export != "") {
			log.Fatal("используйте -leader-public отдельно")
		}
		address := strings.TrimRight(*export, "/")
		if *export != "" {
			u, e := (cluster.Peer{ID: identity.ID, URL: address}).Validate()
			if e != nil || u.Path != prefix {
				log.Fatal("проверьте URL и базовый путь")
			}
		}
		if *leaderPublic {
			if err := cluster.InitLeader(s.DB, identity.ID); err != nil {
				log.Fatal(err)
			}
		}
		if *trust != "" {
			if err := cluster.TrustLeader(s.DB, *trust); err != nil {
				log.Fatal(err)
			}
		}
		st, err := cluster.Load(s.DB)
		if err != nil {
			log.Fatal(err)
		}
		if *leaderPublic {
			fmt.Println(st.LeaderPublic())
			return
		}
		if *saveConnectionURL && address != "" {
			if err := s.SetNodeURL(ctx, address); err != nil {
				log.Fatal(err)
			}
		}
		if address == "" {
			address = identity.URL
		}
		if st.Role == "leader" {
			fmt.Println("Публичный ключ головной панели:", st.LeaderPublic())
			return
		}
		if st.LeaderPublic() == "" && *saveConnectionURL {
			fmt.Println("Привязка не настроена. Откройте раздел «Настройки».")
			return
		}
		code, err := st.ConnectionCode(cluster.Peer{ID: identity.ID, Name: identity.Name, URL: address}, prefix)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(code)
		return
	}
	var webFS fs.FS
	if *web != "" {
		webFS = os.DirFS(*web)
	} else {
		webFS, err = frontend.Assets()
		if err != nil {
			log.Fatal(err)
		}
	}
	if _, err := fs.Stat(webFS, "index.html"); err != nil {
		log.Fatalf("frontend index.html: %v", err)
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	// Stop background workers before closing SQLite.
	ctx, stop := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { stop(); workers.Wait() }()
	runtime, err := xray.NewRuntime(s.DB)
	if err != nil {
		log.Fatalf("Xray settings: %v", err)
	}
	log.SetOutput(io.MultiWriter(os.Stderr, runtime.Logs.Writer("VPNPanel")))
	log.Printf("VPNPanel %s", buildinfo.Version)
	collector := xray.NewCollector(*xrayBinary, *xrayAPI)
	subscriptions := subscription.Start(ctx, s)
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	updater := update.New(buildinfo.Version, executable)
	meter, err := metrics.NewProviderMeter(s.DB, *xrayBinary != "")
	if err != nil {
		log.Fatalf("provider quota: %v", err)
	}
	sample := metrics.NewSampler(ctx, filepath.Dir(*dbPath), s, meter)
	r := httpapi.New(httpapi.Dependencies{
		Store:         s,
		Listen:        listener.Addr().String(),
		BasePath:      prefix,
		Subscriptions: subscriptions,
		Sample:        sample,
		Provider:      meter,
		Updater:       updater,
		Context:       ctx,
		Runtime:       runtime,
		Collector:     collector,
	})
	httpapi.MountFrontend(r, webFS, prefix)
	handler, err := access.New(r, prefix)
	if err != nil {
		log.Fatal(err)
	}
	workers.Go(func() {
		runtime.Run(ctx, s, *xrayBinary, filepath.Join(filepath.Dir(*dbPath), "runtime"), collector, meter)
	})
	workers.Go(func() { collector.Run(ctx, s) })
	workers.Go(func() { cluster.Run(ctx, s) })
	workers.Go(func() {
		updater.Run(ctx, func() bool {
			state, err := cluster.Load(s.DB)
			return err == nil && state.Role == "leader"
		})
	})
	srv := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("VPNPanel: http://%s%s/", *listen, prefix)
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- srv.Serve(listener) }()
	restart := false
	select {
	case <-ctx.Done():
	case <-updater.Restart():
		restart = true
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP server: %v", err)
		}
	}
	shutdown, finish := context.WithTimeout(context.Background(), 15*time.Second)
	defer finish()
	if err := srv.Shutdown(shutdown); err != nil {
		_ = srv.Close()
	}
	stop()
	workers.Wait()
	updater.Wait()
	subscriptions.Close()
	_ = s.DB.Close()
	if restart {
		if err := update.RestartProcess(executable); err != nil {
			log.Fatal(err)
		}
	}
}
