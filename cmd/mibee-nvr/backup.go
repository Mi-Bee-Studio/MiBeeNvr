package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/backup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// cmdBackup exports config + a consistent metadata DB snapshot (#1216).
//
//	mibee-nvr backup --config mibee-nvr.yaml --out backup.tar.gz [--include-secrets]
func cmdBackup() {
	var cfgPath, out string
	includeSecrets := false
	for i := 2; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--config", "-config":
			if i+1 < len(os.Args) {
				i++
				cfgPath = os.Args[i]
			}
		case "--out":
			if i+1 < len(os.Args) {
				i++
				out = os.Args[i]
			}
		case "--include-secrets":
			includeSecrets = true
		}
	}
	if cfgPath == "" {
		cfgPath = "mibee-nvr.yaml"
	}
	if out == "" {
		fmt.Fprintln(os.Stderr, "usage: mibee-nvr backup --config <yaml> --out <file.tar.gz> [--include-secrets]")
		os.Exit(2)
	}
	dataDir := backup.ResolveDataDir(cfgPath)
	dbPath := filepath.Join(dataDir, "mibee-nvr.db")
	if cfg, err := config.Load(cfgPath); err == nil && cfg.Storage.DBPath != "" {
		dbPath = cfg.Storage.DBPath
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "backup: %v\n", err)
		os.Exit(1)
	}
	manifest, err := backup.ExportTo(context.Background(), f, dbPath, cfgPath, appVersion, includeSecrets)
	if cerr := f.Close(); cerr != nil {
		fmt.Fprintf(os.Stderr, "backup: close output: %v", cerr)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "backup: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("backup written to %s (db schema %s, %d files, secrets=%v)\n",
		out, manifest.DBSchemaVersion, len(manifest.Files), includeSecrets)
	os.Exit(0)
}

// cmdRestore stages a bundle and installs it immediately. The service must be
// stopped; the presence of --yes is the deliberate anti-fat-finger guard.
//
//	mibee-nvr restore --config mibee-nvr.yaml --from backup.tar.gz --yes
func cmdRestore() {
	var cfgPath, from string
	yes := false
	for i := 2; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--config", "-config":
			if i+1 < len(os.Args) {
				i++
				cfgPath = os.Args[i]
			}
		case "--from":
			if i+1 < len(os.Args) {
				i++
				from = os.Args[i]
			}
		case "--yes":
			yes = true
		}
	}
	if cfgPath == "" {
		cfgPath = "mibee-nvr.yaml"
	}
	if from == "" || !yes {
		fmt.Fprintln(os.Stderr, "usage: mibee-nvr restore --config <yaml> --from <file.tar.gz> --yes (stop the service first)")
		os.Exit(2)
	}
	dataDir := backup.ResolveDataDir(cfgPath)
	dbPath := filepath.Join(dataDir, "mibee-nvr.db")
	if cfg, err := config.Load(cfgPath); err == nil && cfg.Storage.DBPath != "" {
		dbPath = cfg.Storage.DBPath
	}
	f, err := os.Open(from)
	if err != nil {
		fmt.Fprintf(os.Stderr, "restore: %v\n", err)
		os.Exit(1)
	}
	result, err := backup.Stage(context.Background(), f, dataDir, dbPath, cfgPath, storage.CurrentSchemaVersion())
	_ = f.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "restore: %v\n", err)
		os.Exit(1)
	}
	applied, err := backup.ApplyPending(dataDir, dbPath, cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "restore: %v\n", err)
		os.Exit(1)
	}
	if result.ConfigSkipped {
		fmt.Println("note: bundle config was redacted; the live config was kept")
	}
	fmt.Printf("restored bundle from %s (created %s); applied=%v\n", from, result.Manifest.CreatedAt, applied)
	os.Exit(0)
}
