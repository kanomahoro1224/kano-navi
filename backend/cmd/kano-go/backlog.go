package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yexca/kano-navi/backend/internal/config"
	"github.com/yexca/kano-navi/backend/internal/dotenv"
	"github.com/yexca/kano-navi/backend/internal/outboundproxy"
	"github.com/yexca/kano-navi/backend/internal/schedule"
	"github.com/yexca/kano-navi/backend/internal/store/sqlite"
)

// runTranslateBacklog translates every stored owner that lacks a machine
// translation, using the translate queue's targets with several calls in
// flight. It is the one-time pass for an imported history; the scheduled step
// keeps translating new wording within its own scan limit.
func runTranslateBacklog(args []string) int {
	if err := dotenv.Load(".env"); err != nil {
		return fail("environment file could not be read", 2)
	}
	flags := flag.NewFlagSet("kano-go translate-backlog", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	database := flags.String("database", config.DefaultDatabasePath, "path to the SQLite database")
	workers := flags.Int("workers", 6, "concurrent model calls")
	chunk := flags.Int("chunk", 2000, "candidates read per round")
	limit := flags.Int("max", 0, "stop after this many owners (0 means all)")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return fail("invalid arguments for translate-backlog", 2)
	}
	if *workers < 1 || *workers > 32 || *chunk < 100 || *limit < 0 {
		return fail("workers must be 1-32, chunk at least 100 and max not negative", 2)
	}
	key := strings.TrimSpace(os.Getenv("LLM_SECRETS_KEY"))
	if key == "" {
		return fail("LLM_SECRETS_KEY is not configured; refusing to start", 2)
	}
	store, err := sqlite.OpenStandalone(*database)
	if err != nil {
		return fail("database unavailable", 1)
	}
	defer store.Close()
	proxies := outboundproxy.NewPool(store.DB(), key)
	translator := schedule.NewTranslator(store, schedule.Options{SecretsKey: key, HTTPClient: proxies.Client(outboundproxy.AreaLLM)})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	started := time.Now()
	logf := func(format string, values ...any) {
		fmt.Printf("[%s] "+format+"\n", append([]any{time.Now().Format("2006-01-02 15:04:05")}, values...)...)
	}
	counts, err := translator.RunBacklog(ctx, *workers, *chunk, *limit, logf)
	if counts != nil {
		encoded, _ := json.Marshal(counts)
		fmt.Println(string(encoded))
	}
	if err != nil {
		return fail("translation backlog stopped: "+err.Error(), 1)
	}
	fmt.Println("elapsed", time.Since(started).Round(time.Second))
	return 0
}
