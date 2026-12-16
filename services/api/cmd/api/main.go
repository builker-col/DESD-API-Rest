package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"desd-api/internal/config"
	"desd-api/internal/db"
	"desd-api/internal/errreport"
	"desd-api/internal/hotfolder"
	"desd-api/internal/httpapi"
	"desd-api/internal/janitor"
	"desd-api/internal/queue"
	"desd-api/internal/version"
)

type apiStore interface {
	httpapi.Store
	hotfolder.Store
	Close()
}

func openStore(ctx context.Context, cfg config.Config) (apiStore, error) {
	switch cfg.DBEngine {
	case config.Postgres:
		if cfg.PostgresURI == "" {
			return nil, fmt.Errorf("POSTGRES_URI es obligatoria para usar PostgreSQL")
		}
		return db.New(ctx, cfg.PostgresURI)
	case config.SQLServer:
		return db.NewSQLServer(ctx, cfg.SQLServerURI)
	default:
		return nil, fmt.Errorf("DB_ENGINE inválido: %q (use postgres o sqlserver)", cfg.DBEngine)
	}
}

func runHealthcheck(addr string) int {
	url := "http://127.0.0.1" + addr + "/health"
	if len(addr) > 0 && addr[0] != ':' {
		url = "http://" + addr + "/health"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "Verifica /health local y termina con código 0 o 1")
	flag.Parse()

	cfg := config.Load()
	if *healthcheck {
		os.Exit(runHealthcheck(cfg.ListenAddr))
	}

	errreport.Init("api")
	defer errreport.Flush()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := openStore(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[api] Error inicializando la base de datos: %v\n", err)
		errreport.Fatal(err, "stage", "database")
		os.Exit(1)
	}
	defer store.Close()

	pub, err := queue.NewPublisher(ctx, cfg.RabbitMQHost, cfg.RabbitMQUser, cfg.RabbitMQPass, cfg.DLXExchange)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[api] Error conectando a RabbitMQ: %v\n", err)
		errreport.Fatal(err, "stage", "rabbitmq")
		os.Exit(1)
	}
	defer pub.Close()

	go janitor.Run(ctx, cfg.SharedDataDir, store.GetTaskStatusString)

	if cfg.HotfolderEnabled {
		go hotfolder.Run(ctx, cfg, store, pub)
	}

	srv := httpapi.NewServer(cfg, store, pub)
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           errreport.Middleware(srv.Routes()),
		ReadHeaderTimeout: 30 * time.Second,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	go func() {
		fmt.Printf("[api] Servidor REST Go %s escuchando en %s (mutool + pdfimages + libvips, max_dim=%dpx, dlx=%s)\n",
			version.API, cfg.ListenAddr, cfg.Converter.MaxDim, cfg.DLXExchange)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "[api] Error del servidor HTTP: %v\n", err)
			errreport.Capture(err, "stage", "http_server")
			stop()
		}
	}()

	<-ctx.Done()
	fmt.Println("[api] Apagando ordenadamente...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
