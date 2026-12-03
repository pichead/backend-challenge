package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pichead/backend-challenge/internal/adapter/bcrypt"
	"github.com/pichead/backend-challenge/internal/adapter/grpcapi"
	apphttp "github.com/pichead/backend-challenge/internal/adapter/http"
	"github.com/pichead/backend-challenge/internal/adapter/jwt"
	"github.com/pichead/backend-challenge/internal/adapter/mongodb"
	"github.com/pichead/backend-challenge/internal/config"
	"github.com/pichead/backend-challenge/internal/service"
	"github.com/pichead/backend-challenge/internal/worker"
)

const (
	connectTimeout  = 10 * time.Second
	shutdownTimeout = 10 * time.Second
	accessTokenTTL  = 15 * time.Minute
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// `api healthcheck` lets Docker probe the distroless image, which has no curl.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		return healthcheck(cfg.Port)
	}

	// One context for the whole process: cancelled on Ctrl+C or SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	db, err := mongodb.Connect(connectCtx, cfg.MongoURI, cfg.MongoDB)
	if err != nil {
		return err
	}
	// Deferred, so it runs after the HTTP server has stopped.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := db.Close(closeCtx); err != nil {
			log.Printf("mongodb close: %v", err)
		}
	}()

	if err := mongodb.EnsureIndexes(connectCtx, db.Database()); err != nil {
		return err
	}

	userRepo := mongodb.NewUserRepository(db.Database())
	users := service.NewUserService(userRepo, bcrypt.New(0))
	issuer, err := jwt.NewIssuer(cfg.JWTSecret, accessTokenTTL, time.Now)
	if err != nil {
		return err
	}
	auth := service.NewAuthService(users, issuer, mongodb.NewRefreshTokenStore(db.Database()),
		service.SystemClock{}, service.DefaultRefreshTTL)

	// The counter shares the process context, so it stops on Ctrl+C or SIGTERM.
	// This defer is registered after the database one, so it runs first: the job
	// has finished before the connection is closed.
	counterDone := make(chan struct{})
	counterCtx, stopCounter := context.WithCancel(ctx)
	go func() {
		defer close(counterDone)
		worker.UserCounter{Counter: userRepo}.Run(counterCtx)
	}()
	defer func() {
		stopCounter()
		<-counterDone
	}()

	app := apphttp.NewApp(db, apphttp.Deps{Users: users, Auth: auth})

	grpcListener, err := net.Listen("tcp", ":"+cfg.GRPCPort)
	if err != nil {
		return fmt.Errorf("grpc listen: %w", err)
	}
	grpcServer := grpcapi.NewServer(users, auth, nil)

	serveErr := make(chan error, 2)
	go func() { serveErr <- app.Listen(":" + cfg.Port) }()
	go func() {
		if err := grpcServer.Serve(grpcListener); err != nil {
			serveErr <- fmt.Errorf("grpc serve: %w", err)
		}
	}()

	select {
	case err := <-serveErr:
		return err // the server failed on its own (e.g. port already in use)
	case <-ctx.Done():
		log.Println("shutdown signal received, draining requests")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		return fmt.Errorf("http shutdown: %w", err)
	}
	// GracefulStop waits for running calls; if they overrun the deadline, cut them off.
	grpcStopped := make(chan struct{})
	go func() {
		grpcServer.GracefulStop()
		close(grpcStopped)
	}()
	select {
	case <-grpcStopped:
	case <-shutdownCtx.Done():
		grpcServer.Stop()
	}
	log.Println("shutdown complete")
	return nil
}

func healthcheck(port string) error {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: status %d", resp.StatusCode)
	}
	return nil
}
