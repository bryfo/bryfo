//go:build local_lite

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"
)

func applyLogLevel(lv *slog.LevelVar, raw string) {
	if lv == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		lv.Set(slog.LevelDebug)
	case "warn", "warning":
		lv.Set(slog.LevelWarn)
	case "error":
		lv.Set(slog.LevelError)
	default:
		lv.Set(slog.LevelInfo)
	}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "rotate-keys":
			os.Exit(runRotateKeysCLI(os.Args[2:]))
		case "migrate":
			os.Exit(runMigrateCLI(os.Args[2:]))
		}
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "err", err)
		os.Exit(1)
	}
	privacy.SetAllowPrivateNER(cfg.DeploymentMode == "self_hosted" || cfg.DeploymentMode == "local")

	logLevelVar := &slog.LevelVar{}
	applyLogLevel(logLevelVar, cfg.LogLevel)
	handlerOpts := &slog.HandlerOptions{Level: logLevelVar}
	var logHandler slog.Handler
	if cfg.LogFormat == "json" {
		logHandler = slog.NewJSONHandler(os.Stdout, handlerOpts)
	} else {
		logHandler = slog.NewTextHandler(os.Stdout, handlerOpts)
	}
	logger := slog.New(logHandler)

	if !cfg.IsLocal() {
		logger.Error("this binary was built with -tags local_lite and only supports DEPLOYMENT_MODE=local",
			"deployment_mode", cfg.DeploymentMode)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	keyring, err := crypto.NewKeyRing(cfg.CredentialsEncryptionKeys)
	if err != nil {
		logger.Error("init keyring failed", "err", err)
		os.Exit(1)
	}

	if err := runLocalMode(ctx, stop, cfg, keyring, logLevelVar, logger); err != nil {
		logger.Error("local mode failed", "err", err)
		os.Exit(1)
	}
}

func runMigrateCLI(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "list pending migrations and verify checksums without applying")
	statusOnly := fs.Bool("status", false, "print migration status for all embedded migrations")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("migrate: load config failed", "err", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	database, err := dbx.Open(ctx, cfg.DatabaseURL, dbx.OpenOptions{MaxConns: cfg.DBMaxConns})
	if err != nil {
		slog.Error("migrate: connect database failed", "err", err)
		return 1
	}
	defer func() { _ = database.Close() }()

	if *statusOnly {
		items, err := db.GetMigrationStatusDB(ctx, database)
		if err != nil {
			slog.Error("migrate: status failed", "err", err)
			return 1
		}
		out, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	if *dryRun {
		pending, err := db.MigrateDryRunDB(ctx, database)
		if err != nil {
			slog.Error("migrate: dry-run failed", "err", err)
			return 1
		}
		out, _ := json.MarshalIndent(pending, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	if err := db.MigrateDB(ctx, database, slog.Default()); err != nil {
		slog.Error("migrate: apply failed", "err", err)
		return 1
	}
	fmt.Println(`{"status":"ok","applied":true}`)
	return 0
}

func runRotateKeysCLI(args []string) int {
	fs := flag.NewFlagSet("rotate-keys", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "scan and report rows needing re-encryption without modifying the database")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("rotate-keys: load config failed", "err", err)
		return 1
	}
	keyring, err := crypto.NewKeyRing(cfg.CredentialsEncryptionKeys)
	if err != nil {
		slog.Error("rotate-keys: init keyring failed", "err", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	database, err := dbx.Open(ctx, cfg.DatabaseURL, dbx.OpenOptions{MaxConns: cfg.DBMaxConns})
	if err != nil {
		slog.Error("rotate-keys: connect database failed", "err", err)
		return 1
	}
	defer func() { _ = database.Close() }()

	report, err := crypto.RotateDatabaseKeysDB(ctx, database, keyring, *dryRun)
	if err != nil {
		slog.Error("rotate-keys: failed", "err", err)
		return 1
	}
	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
	return 0
}

type runtimeKillSwitches struct {
	EmergencyReadOnly  bool `json:"emergency_read_only"`
	OutboundSMTPPaused bool `json:"outbound_smtp_paused"`
	MCPDisabled        bool `json:"mcp_disabled"`
	AIDisabled         bool `json:"ai_disabled"`
}

func readRuntimeKillSwitches(ctx context.Context, st *settings.Store) runtimeKillSwitches {
	var ks runtimeKillSwitches
	if st == nil {
		return ks
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, ok, err := st.Get(ctx, settings.SitePolicyConfigKey)
	if err != nil {
		return runtimeKillSwitches{
			EmergencyReadOnly:  true,
			OutboundSMTPPaused: true,
			MCPDisabled:        true,
			AIDisabled:         true,
		}
	}
	if ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &ks)
	}
	return ks
}
