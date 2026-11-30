package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const appVersion = "0.2.27"

func main() {
	if isSSHAskpassInvocation() {
		if err := runSSHAskpass(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	var (
		publicDir   = flag.String("public", "public", "static web root")
		dataDir     = flag.String("data", "", "persistent application data directory")
		addr        = flag.String("addr", "", "TCP listen address for local development")
		socket      = flag.String("socket", "", "Unix domain socket path")
		socketMode  = flag.String("socket-mode", "0600", "Unix domain socket permissions in octal")
		basePath    = flag.String("base-path", "", "MDesk URL prefix")
		resticBin   = flag.String("restic", "", "path to the restic executable")
		platform    = flag.String("platform", "MDesk MPK native", "runtime platform label shown in the UI")
		runtimeMode = flag.String("runtime-mode", "root", "runtime scope shown in the UI")
	)
	flag.Parse()

	log.SetFlags(log.Ldate | log.Ltime | log.LUTC | log.Lmsgprefix)
	log.SetPrefix("mdesk-restic: ")

	root, err := filepath.Abs(*publicDir)
	if err != nil {
		log.Fatalf("resolve public directory: %v", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		log.Fatalf("public directory is unavailable: %s", root)
	}

	persistentDir := strings.TrimSpace(*dataDir)
	if persistentDir == "" {
		persistentDir = strings.TrimSpace(os.Getenv("MDESK_DATA_DIR"))
	}
	if persistentDir == "" {
		persistentDir = ".mdesk-data"
	}
	persistentDir, err = filepath.Abs(persistentDir)
	if err != nil {
		log.Fatalf("resolve data directory: %v", err)
	}

	resolvedRestic, err := resolveRestic(*resticBin)
	if err != nil {
		log.Fatalf("resolve restic executable: %v", err)
	}
	if err := ensureResticExecutable(resolvedRestic); err != nil {
		log.Fatalf("prepare restic executable: %v", err)
	}

	store, err := openStore(persistentDir)
	if err != nil {
		log.Fatalf("open application data: %v", err)
	}

	resticVersion := detectResticVersion(resolvedRestic)
	jobs, err := newJobManager(persistentDir)
	if err != nil {
		log.Fatalf("open job history: %v", err)
	}
	service := &service{
		version:       appVersion,
		resticPath:    resolvedRestic,
		resticVersion: resticVersion,
		dataDir:       persistentDir,
		platform:      strings.TrimSpace(*platform),
		runtimeMode:   strings.TrimSpace(*runtimeMode),
		store:         store,
		jobs:          jobs,
		restic: &resticClient{
			path:           resolvedRestic,
			cacheRoot:      filepath.Join(persistentDir, "cache"),
			knownHostsPath: filepath.Join(persistentDir, "ssh", "known_hosts"),
		},
		httpClient:  &http.Client{Timeout: 10 * time.Second},
		healthCache: map[string]healthCheckCache{},
	}
	if service.platform == "" {
		service.platform = "MDesk MPK native"
	}
	if service.runtimeMode == "" {
		service.runtimeMode = "root"
	}
	recoveryCtx, cancelRecovery := context.WithTimeout(context.Background(), time.Minute)
	service.recoverInterruptedRepositories(recoveryCtx)
	cancelRecovery()
	base := strings.TrimSpace(*basePath)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("MDESK_BASE_PATH"))
	}
	handler, err := newHandler(root, cleanBasePath(base), service)
	if err != nil {
		log.Fatalf("create HTTP handler: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer jobs.shutdown(10 * time.Second)
	schedulerCtx, cancelScheduler := context.WithCancel(ctx)
	defer cancelScheduler()
	go service.runHealthAuditor(schedulerCtx)
	go service.runTaskScheduler(schedulerCtx)

	socketPath := strings.TrimSpace(*socket)
	if socketPath == "" {
		socketPath = strings.TrimSpace(os.Getenv("MDESK_SOCKET"))
	}
	listenAddr := strings.TrimSpace(*addr)
	if listenAddr == "" && socketPath == "" {
		port := strings.TrimSpace(os.Getenv("MDESK_PORT"))
		if port != "" {
			listenAddr = net.JoinHostPort("127.0.0.1", port)
		}
	}

	log.Printf("version=%s restic=%s data=%s go=%s", appVersion, resticVersion, persistentDir, runtime.Version())
	switch {
	case socketPath != "":
		mode, err := parseSocketMode(*socketMode)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("listening on UNIX socket %s", socketPath)
		err = serveUnix(ctx, socketPath, mode, handler)
	case listenAddr != "":
		log.Printf("listening on TCP %s", listenAddr)
		err = serveTCP(ctx, listenAddr, handler)
	default:
		err = errors.New("MDESK_SOCKET, MDESK_PORT or -addr is required")
	}
	if err != nil {
		log.Fatal(err)
	}
}

func parseSocketMode(value string) (os.FileMode, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(value), 8, 32)
	if err != nil || parsed > 0o777 {
		return 0, fmt.Errorf("invalid Unix socket mode %q: use an octal permission such as 0600 or 0666", value)
	}
	return os.FileMode(parsed), nil
}

func serveUnix(ctx context.Context, socketPath string, socketMode os.FileMode, handler http.Handler) error {
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}
	if info, err := os.Lstat(socketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("%s exists and is not a socket", socketPath)
		}
		if err := os.Remove(socketPath); err != nil {
			return fmt.Errorf("remove stale socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect socket path: %w", err)
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listen on socket: %w", err)
	}
	defer listener.Close()
	defer os.Remove(socketPath)
	if err := os.Chmod(socketPath, socketMode); err != nil {
		return fmt.Errorf("set socket permissions: %w", err)
	}
	return serveHTTP(ctx, listener, handler)
}

func serveTCP(ctx context.Context, addr string, handler http.Handler) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on TCP: %w", err)
	}
	defer listener.Close()
	return serveHTTP(ctx, listener, handler)
}

func serveHTTP(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      maintenanceTimeout,
		IdleTimeout:       90 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return err
		}
		err := <-errCh
		if errors.Is(err, http.ErrServerClosed) || err == nil {
			return nil
		}
		return err
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
